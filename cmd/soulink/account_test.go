package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestWorkspaceListAndWhoami(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/workspaces":
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal","owner_id":"u1","state":"active","created_at":"2026-01-01T00:00:00Z"}],"next_cursor":"alice"}`)
			} else {
				fmt.Fprint(w, `{"items":[{"name":"wk1","kind":"team","owner_id":"u2","state":"active","created_at":"2026-01-02T00:00:00Z"}],"next_cursor":null}`)
			}
		case "GET /v1/me":
			fmt.Fprint(w, `{"id":"11111111-1111-4111-8111-111111111111","display_name":"jason","email":"j@example.com","created_at":"2026-01-01T00:00:00Z"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "workspace", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"个人", "alice", "团队", "wk1"} {
		if !strings.Contains(out, want) {
			t.Fatalf("workspace list output missing %q: %s", want, out)
		}
	}
	out, err = runCloud(t, srv.URL, "workspace", "list", "--json")
	if err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("json err=%v out=%s", err, out)
	}
	var ws struct {
		Items []cloudWorkspace `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &ws); err != nil || len(ws.Items) != 2 || ws.Items[0].Name != "alice" || ws.Items[1].Kind != "team" {
		t.Fatalf("unexpected workspace json: %s (%v)", out, err)
	}

	out, err = runCloud(t, srv.URL, "whoami")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"jason", "j@example.com", "11111111-1111-4111-8111-111111111111"} {
		if !strings.Contains(out, want) {
			t.Fatalf("whoami output missing %q: %s", want, out)
		}
	}
	out, err = runCloud(t, srv.URL, "whoami", "--json")
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"display_name": "jason"`) {
		t.Fatalf("whoami json err=%v out=%s", err, out)
	}
}

func TestTokenCommands(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var revoked atomicString
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/me/tokens":
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"items":[{"id":"id1","name":"ci","prefix":"slc_abc","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-06-30T00:00:00Z","last_used_at":null}],"next_cursor":"id1"}`)
			} else {
				fmt.Fprint(w, `{"items":[{"id":"id2","name":"laptop","prefix":"slc_def","created_at":"2026-01-02T00:00:00Z","expires_at":"2026-07-01T00:00:00Z","last_used_at":"2026-01-03T00:00:00Z"}],"next_cursor":null}`)
			}
		case "POST /v1/me/tokens":
			var body struct{ Name string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error("bad token body")
			}
			if body.Name == "limit" {
				w.WriteHeader(http.StatusTooManyRequests)
				fmt.Fprint(w, `{"code":"token_limit","message":"Too Many Requests","request_id":"r"}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"slc_secret_token","info":{"id":"id3","name":%q,"prefix":"slc_secret","created_at":"2026-01-04T00:00:00Z","expires_at":"2026-07-03T00:00:00Z"}}`, body.Name)
		case "DELETE /v1/me/tokens/id1":
			revoked.set("id1")
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /v1/me/tokens/missing":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "token", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"id1", "ci", "slc_abc", "id2", "laptop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("token list output missing %q: %s", want, out)
		}
	}
	out, err = runCloud(t, srv.URL, "token", "list", "--json")
	if err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("json err=%v out=%s", err, out)
	}
	var list struct {
		Items []cloudToken `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Items) != 2 || list.Items[1].Name != "laptop" {
		t.Fatalf("unexpected token list json: %s (%v)", out, err)
	}

	out, err = runCloud(t, srv.URL, "token", "create", "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "slc_secret_token") != 1 || !strings.Contains(out, "仅显示这一次") {
		t.Fatalf("unexpected create output: %s", out)
	}
	out, err = runCloud(t, srv.URL, "token", "create", "laptop", "--json")
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"token": "slc_secret_token"`) {
		t.Fatalf("create json err=%v out=%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, "token", "create", "   "); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("blank token name err=%v code=%d", err, exitCodeOf(err))
	}
	if _, err := runCloud(t, srv.URL, "token", "create", strings.Repeat("x", 65)); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("long token name err=%v code=%d", err, exitCodeOf(err))
	}
	if _, err := runCloud(t, srv.URL, "token", "create", "limit"); err == nil || exitCodeOf(err) != exitFailure || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("token limit err=%v code=%d", err, exitCodeOf(err))
	}

	if _, err := runCloud(t, srv.URL, "token", "revoke", "id1"); err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("revoke without yes err=%v code=%d", err, exitCodeOf(err))
	}
	if revoked.get() != "" {
		t.Fatalf("revoke request sent without confirmation: %q", revoked.get())
	}
	out, err = runCloud(t, srv.URL, "token", "revoke", "id1", "--yes")
	if err != nil || !strings.Contains(out, "已撤销令牌 id1") {
		t.Fatalf("revoke err=%v out=%s", err, out)
	}
	if revoked.get() != "id1" {
		t.Fatalf("revoke not sent: %q", revoked.get())
	}
	out, err = runCloud(t, srv.URL, "token", "revoke", "id1", "--yes", "--json")
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"revoked": true`) {
		t.Fatalf("revoke json err=%v out=%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, "token", "revoke", "missing", "--yes"); err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("revoke missing err=%v code=%d", err, exitCodeOf(err))
	}
}

type atomicString struct {
	mu sync.Mutex
	v  string
}

func (a *atomicString) set(v string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.v = v
}

func (a *atomicString) get() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.v
}
