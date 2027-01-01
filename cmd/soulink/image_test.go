package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type imageAPIFake struct {
	mu         sync.Mutex
	deletes    []string
	revokes    []string
	createReqs []map[string]any
	workspaces []map[string]any
	repos      map[string][]map[string]any
	tags       map[string][]map[string]any
	lastQuery  map[string]string
}

func newImageAPIFake(t *testing.T) (*imageAPIFake, *httptest.Server) {
	t.Helper()
	f := &imageAPIFake{
		workspaces: []map[string]any{
			{"name": "alice", "kind": "personal", "owner_id": "u-alice", "state": "active"},
			{"name": "shop", "kind": "team", "owner_id": "u-alice", "state": "active"},
			{"name": "soulink", "kind": "team", "owner_id": "u-alice", "state": "active"},
		},
		repos: map[string][]map[string]any{
			"alice": {
				{"name": "alice/app", "workspace": "alice", "address": "registry.soulink.cam/alice/app", "size_bytes": int64(13107200), "updated_at": "2026-12-30T10:00:00Z"},
				{"name": "alice/tool", "workspace": "alice", "address": "registry.soulink.cam/alice/tool"},
			},
			"shop": {
				{"name": "shop/web", "workspace": "shop", "address": "registry.soulink.cam/shop/web", "size_bytes": int64(2048), "updated_at": "2026-12-29T08:30:00Z"},
			},
		},
		lastQuery: map[string]string{},
		tags: map[string][]map[string]any{
			"shop/web": {
				{"tag": "v2", "digest": "sha256:bbbb", "size_bytes": int64(2048), "created_at": "2026-12-29T08:30:00Z"},
				{"tag": "v1", "digest": "sha256:aaaa", "size_bytes": int64(1024), "created_at": "2026-12-28T08:30:00Z"},
			},
			"alice/app": {},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			w.WriteHeader(401)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		writeErr := func(status int, code string) {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"code": code, "message": "fixture"})
		}
		writeJSON := func(v any) { json.NewEncoder(w).Encode(v) }
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			writeJSON(map[string]any{"items": f.workspaces})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/registry/repositories"):
			ws := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/workspaces/"), "/")[0]
			if ws == "soulink" {
				writeErr(400, "registry_namespace_reserved")
				return
			}
			items, ok := f.repos[ws]
			if !ok {
				writeErr(404, "not_found")
				return
			}
			q := r.URL.Query().Get("q")
			f.lastQuery[ws] = q
			out := []map[string]any{}
			for _, item := range items {
				if q != "" && !strings.Contains(item["name"].(string), strings.ToLower(q)) {
					continue
				}
				out = append(out, item)
			}
			writeJSON(map[string]any{"items": out})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/registry/repository"):
			ws := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/workspaces/"), "/")[0]
			name := r.URL.Query().Get("name")
			if ws == "soulink" {
				writeErr(400, "registry_namespace_reserved")
				return
			}
			if !strings.HasPrefix(name, ws+"/") {
				writeErr(404, "registry_not_found")
				return
			}
			tags, ok := f.tags[name]
			if !ok {
				writeErr(404, "registry_not_found")
				return
			}
			writeJSON(map[string]any{"name": name, "workspace": ws, "address": "registry.soulink.cam/" + name, "tags": tags})
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/registry/repository"):
			name := r.URL.Query().Get("name")
			if name == "shop/missing" {
				writeErr(404, "registry_not_found")
				return
			}
			f.deletes = append(f.deletes, name+"|"+r.URL.Query().Get("tag")+"|"+r.URL.Query().Get("digest"))
			w.WriteHeader(204)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/registry/credentials":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.createReqs = append(f.createReqs, body)
			label, _ := body["label"].(string)
			if label == "" {
				label = "default"
			}
			w.WriteHeader(201)
			writeJSON(map[string]any{"id": "cred-1", "label": label, "username": "alice", "api_key": "zak_secret",
				"created_at": "2026-12-31T00:00:00Z", "expires_at": "2026-12-31T12:00:00Z"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/registry/credentials":
			writeJSON(map[string]any{"items": []map[string]any{
				{"id": "cred-1", "label": "laptop", "username": "alice", "created_at": "2026-12-31T00:00:00Z", "expires_at": "2026-12-31T12:00:00Z", "status": "active"},
				{"id": "cred-2", "label": "old", "username": "alice", "created_at": "2026-12-01T00:00:00Z", "expires_at": "2026-12-02T00:00:00Z", "status": "expired"},
				{"id": "cred-3", "label": "gone", "username": "alice", "created_at": "2026-12-01T00:00:00Z", "revoked_at": "2026-12-03T00:00:00Z", "status": "revoked"},
			}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/registry/credentials/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/registry/credentials/")
			if id == "missing" {
				writeErr(404, "credential_not_found")
				return
			}
			f.revokes = append(f.revokes, id)
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func TestImageListSearchShow(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	f, srv := newImageAPIFake(t)

	out, err := runCloud(t, srv.URL, "image", "list")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, out)
	}
	if !strings.Contains(out, "app") || !strings.Contains(out, "12.5 MiB") || !strings.Contains(out, "registry.soulink.cam/alice/app") || !strings.Contains(out, "tool") {
		t.Fatalf("list output:\n%s", out)
	}
	if strings.Contains(out, "shop/web") {
		t.Fatalf("default list leaked other workspace:\n%s", out)
	}

	out, err = runCloud(t, srv.URL, "image", "list", "--workspace", "shop")
	if err != nil || !strings.Contains(out, "web") || !strings.Contains(out, "2.0 KiB") {
		t.Fatalf("workspace list: %v\n%s", err, out)
	}

	out, err = runCloud(t, srv.URL, "image", "list", "--all")
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if !strings.Contains(out, "空间 alice") || !strings.Contains(out, "空间 shop") || strings.Contains(out, "空间 soulink") {
		t.Fatalf("list --all output:\n%s", out)
	}

	out, err = runCloud(t, srv.URL, "image", "list", "--query", "web")
	if err != nil || !strings.Contains(out, "没有匹配") {
		t.Fatalf("list --query: %v\n%s", err, out)
	}
	f.mu.Lock()
	if f.lastQuery["alice"] != "web" {
		t.Fatalf("query not forwarded: %v", f.lastQuery)
	}
	f.mu.Unlock()

	out, err = runCloud(t, srv.URL, "image", "search", "web", "--all")
	if err != nil || !strings.Contains(out, "空间 shop") || !strings.Contains(out, "web") || strings.Contains(out, "空间 alice") {
		t.Fatalf("search --all: %v\n%s", err, out)
	}

	// JSON mode preserves the API payload shape.
	out, err = runCloud(t, srv.URL, "image", "list", "--workspace", "shop", "--json")
	if err != nil {
		t.Fatalf("list json: %v", err)
	}
	var parsed struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil || len(parsed.Items) != 1 || parsed.Items[0]["name"] != "shop/web" {
		t.Fatalf("list json %s err=%v", out, err)
	}

	if _, err := runCloud(t, srv.URL, "image", "list", "--all", "--workspace", "shop"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("--all with --workspace should be a usage error: %v", err)
	}
	if _, err := runCloud(t, srv.URL, "image", "list", "--limit", "-1"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("negative limit should be a usage error: %v", err)
	}

	out, err = runCloud(t, srv.URL, "image", "show", "shop/web")
	if err != nil || !strings.Contains(out, "标签（2 个）") || !strings.Contains(out, "v2") || !strings.Contains(out, "sha256:bbbb") || !strings.Contains(out, "registry.soulink.cam/shop/web") {
		t.Fatalf("show repo: %v\n%s", err, out)
	}
	out, err = runCloud(t, srv.URL, "image", "show", "shop/web:v2")
	if err != nil || !strings.Contains(out, "标签: v2") || !strings.Contains(out, "Digest: sha256:bbbb") || !strings.Contains(out, "拉取地址: registry.soulink.cam/shop/web:v2") {
		t.Fatalf("show tag: %v\n%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, "image", "show", "shop/web:nope"); err == nil || exitCodeOf(err) != exitConflict {
		t.Fatalf("missing tag should be conflict: %v", err)
	}
	if _, err := runCloud(t, srv.URL, "image", "show", "web"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("bad target should be usage: %v", err)
	}
	if _, err := runCloud(t, srv.URL, "image", "show", "shop/missing"); err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "镜像仓库") {
		t.Fatalf("missing repo error %v", err)
	}
}

func TestImageDelete(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	f, srv := newImageAPIFake(t)

	if _, err := runCloud(t, srv.URL, "image", "delete", "shop/web:v1"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("non-interactive delete without --yes should fail: %v", err)
	}
	if _, err := runCloud(t, srv.URL, "image", "delete", "shop/web"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("delete without tag/digest should be usage error: %v", err)
	}

	// Interactive cancel exits with code 2 and sends no request.
	allowInteractiveStdin(t)
	out, err := runCloudInput(t, srv.URL, "n\n", "image", "delete", "shop/web:v1")
	if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(out, "确认删除 tag shop/web:v1") {
		t.Fatalf("cancel delete: %v\n%s", err, out)
	}
	f.mu.Lock()
	if len(f.deletes) != 0 {
		t.Fatalf("cancelled delete sent request: %v", f.deletes)
	}
	f.mu.Unlock()

	out, err = runCloud(t, srv.URL, "image", "delete", "shop/web:v1", "--yes")
	if err != nil || !strings.Contains(out, "已删除 tag shop/web:v1") {
		t.Fatalf("delete tag: %v\n%s", err, out)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	out, err = runCloud(t, srv.URL, "image", "delete", "shop/web@"+digest, "--yes", "--json")
	if err != nil {
		t.Fatalf("delete digest: %v\n%s", err, out)
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(out), &payload); err != nil || payload["workspace"] != "shop" || payload["repository"] != "shop/web" || payload["digest"] != digest {
		t.Fatalf("delete json %s err=%v", out, err)
	}
	f.mu.Lock()
	if len(f.deletes) != 2 || f.deletes[0] != "shop/web|v1|" || f.deletes[1] != "shop/web||"+digest {
		t.Fatalf("delete calls %v", f.deletes)
	}
	f.mu.Unlock()
	if _, err := runCloud(t, srv.URL, "image", "delete", "shop/missing:v1", "--yes"); err == nil || !strings.Contains(err.Error(), "镜像仓库") {
		t.Fatalf("missing delete error %v", err)
	}
}

func TestImageCredentials(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	f, srv := newImageAPIFake(t)

	out, err := runCloud(t, srv.URL, "image", "credential", "create")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "API Key: zak_secret") || !strings.Contains(out, "docker login registry.soulink.cam -u alice --password-stdin") || !strings.Contains(out, "仅本次显示") {
		t.Fatalf("create output:\n%s", out)
	}
	f.mu.Lock()
	if len(f.createReqs) != 1 || f.createReqs[0]["ttl_seconds"] != float64(43200) {
		t.Fatalf("default create body %v", f.createReqs)
	}
	if _, ok := f.createReqs[0]["label"]; ok {
		t.Fatalf("default label should be omitted: %v", f.createReqs[0])
	}
	f.mu.Unlock()

	out, err = runCloud(t, srv.URL, "image", "credential", "create", "--label", "laptop", "--ttl", "7d", "--json")
	if err != nil {
		t.Fatalf("create json: %v", err)
	}
	var created map[string]any
	if err := json.Unmarshal([]byte(out), &created); err != nil || created["api_key"] != "zak_secret" || created["label"] != "laptop" {
		t.Fatalf("create json %s err=%v", out, err)
	}
	f.mu.Lock()
	if len(f.createReqs) != 2 || f.createReqs[1]["label"] != "laptop" || f.createReqs[1]["ttl_seconds"] != float64(604800) {
		t.Fatalf("create body %v", f.createReqs)
	}
	f.mu.Unlock()

	for _, bad := range []string{"4m", "169h", "abc", "0d", "-1h"} {
		if _, err := runCloud(t, srv.URL, "image", "credential", "create", "--ttl", bad); err == nil || exitCodeOf(err) != exitUsage {
			t.Fatalf("ttl %s should be a usage error: %v", bad, err)
		}
	}
	if _, err := runCloud(t, srv.URL, "image", "credential", "create", "--label", strings.Repeat("x", 65)); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("long label should be a usage error: %v", err)
	}

	// --write-docker-config merges into ~/.docker/config.json keeping other entries.
	home := os.Getenv("HOME")
	cfgPath := filepath.Join(home, ".docker", "config.json")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"auths":{"other.example":{"auth":"eA=="}},"credsStore":"desktop"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = runCloud(t, srv.URL, "image", "credential", "create", "--label", "ci", "--write-docker-config")
	if err != nil {
		t.Fatalf("write docker config: %v\n%s", err, out)
	}
	if !strings.Contains(out, cfgPath) {
		t.Fatalf("write output missing path:\n%s", out)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var dc map[string]any
	if err := json.Unmarshal(raw, &dc); err != nil {
		t.Fatal(err)
	}
	if dc["credsStore"] != "desktop" {
		t.Fatalf("docker config lost unrelated field: %v", dc)
	}
	auths := dc["auths"].(map[string]any)
	if auths["other.example"].(map[string]any)["auth"] != "eA==" {
		t.Fatalf("docker config lost other auth: %v", auths)
	}
	wantAuth := base64.StdEncoding.EncodeToString([]byte("alice:zak_secret"))
	if got := auths["registry.soulink.cam"].(map[string]any)["auth"]; got != wantAuth {
		t.Fatalf("docker auth %v want %v", got, wantAuth)
	}
	if info, err := os.Stat(cfgPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("docker config permissions %v %v", info.Mode().Perm(), err)
	}

	out, err = runCloud(t, srv.URL, "image", "credential", "list")
	if err != nil {
		t.Fatalf("credential list: %v", err)
	}
	for _, want := range []string{"cred-1", "laptop", "有效", "已过期", "已吊销", "alice"} {
		if !strings.Contains(out, want) {
			t.Fatalf("credential list missing %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "zak_") {
		t.Fatalf("credential list leaked secret:\n%s", out)
	}

	if _, err := runCloud(t, srv.URL, "image", "credential", "revoke", "cred-1"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("non-interactive revoke without --yes should fail: %v", err)
	}
	out, err = runCloud(t, srv.URL, "image", "credential", "revoke", "cred-1", "--yes")
	if err != nil || !strings.Contains(out, "已吊销镜像仓库凭据 cred-1") {
		t.Fatalf("revoke: %v\n%s", err, out)
	}
	out, err = runCloud(t, srv.URL, "image", "credential", "revoke", "cred-2", "--yes", "--json")
	var revoked map[string]any
	if err != nil || json.Unmarshal([]byte(out), &revoked) != nil || revoked["revoked"] != true || revoked["id"] != "cred-2" {
		t.Fatalf("revoke json: %v\n%s", err, out)
	}
	f.mu.Lock()
	if len(f.revokes) != 2 || f.revokes[0] != "cred-1" || f.revokes[1] != "cred-2" {
		t.Fatalf("revoke calls %v", f.revokes)
	}
	f.mu.Unlock()
	if _, err := runCloud(t, srv.URL, "image", "credential", "revoke", "missing", "--yes"); err == nil || exitCodeOf(err) != exitConflict {
		t.Fatalf("missing credential error %v", err)
	}
	// Interactive cancel.
	allowInteractiveStdin(t)
	out, err = runCloudInput(t, srv.URL, "n\n", "image", "credential", "revoke", "cred-9")
	if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(out, "确认吊销镜像仓库凭据 cred-9") {
		t.Fatalf("cancel revoke: %v\n%s", err, out)
	}
}
