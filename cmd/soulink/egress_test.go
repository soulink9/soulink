package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const egressTestList = `{
  "approval_mode": "manual",
  "can_manage": %t,
  "public_services": [
    {"name":"github","display_name":"GitHub","description":"代码托管与依赖拉取","domains":["github.com","*.githubusercontent.com"],"billing_mode":"free"},
    {"name":"openai","display_name":"OpenAI API","description":"模型调用","domains":["api.openai.com"],"billing_mode":"metered"}
  ],
  "grants": [
    {"id":"11111111-1111-4111-8111-111111111111","workspace":"alice","allow_all":false,"domains":["api.partner.test"],"note":"对接合作方","state":"active","reason":"","requested_by":"alice","decided_by":"admin","decided_at":"2026-12-27T10:00:00Z","created_at":"2026-12-27T09:00:00Z","updated_at":"2026-12-27T10:00:00Z","revoked_at":null},
    {"id":"22222222-2222-4222-8222-222222222222","workspace":"alice","allow_all":false,"domains":["*.example.com"],"environments":[{"project":"app","environment":"dev"}],"note":"泛域名","state":"pending_approval","reason":"","requested_by":"alice","decided_by":null,"decided_at":null,"created_at":"2026-12-27T09:30:00Z","updated_at":"2026-12-27T09:30:00Z","revoked_at":null},
    {"id":"33333333-3333-4333-8333-333333333333","workspace":"alice","allow_all":false,"domains":["blocked.test"],"note":"","state":"rejected","reason":"不符合合规要求","requested_by":"alice","decided_by":"admin","decided_at":"2026-12-27T09:40:00Z","created_at":"2026-12-27T09:35:00Z","updated_at":"2026-12-27T09:40:00Z","revoked_at":null},
    {"id":"55555555-5555-4555-8555-555555555555","workspace":"alice","allow_all":true,"domains":[],"note":"重要任务全出网","state":"active","reason":"","requested_by":"alice","decided_by":"admin","decided_at":"2026-12-27T10:10:00Z","created_at":"2026-12-27T10:05:00Z","updated_at":"2026-12-27T10:10:00Z","revoked_at":null}
  ],
  "proxy_host": "cloud-egress.soulink-cloud-agent.svc.cluster.local",
  "proxy_port": 3128
}`

type egressTestCapture struct {
	mu            sync.Mutex
	canManage     bool
	createBody    []byte
	createInput   egressGrantInput
	idempotency   string
	idempotencyN  int
	lastRevokeID  string
	unexpectedReq string
}

func newEgressTestServer(t *testing.T, capture *egressTestCapture) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/alice/egress":
			capture.mu.Lock()
			canManage := capture.canManage
			capture.mu.Unlock()
			fmt.Fprintf(w, egressTestList, canManage)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/alice/egress/grants":
			var raw json.RawMessage
			body, _ := readAllBody(r)
			raw = body
			var input egressGrantInput
			if err := json.Unmarshal(raw, &input); err != nil {
				t.Errorf("bad create body: %v (%s)", err, raw)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			capture.mu.Lock()
			capture.createBody = raw
			capture.createInput = input
			capture.idempotency = r.Header.Get("Idempotency-Key")
			capture.idempotencyN++
			capture.mu.Unlock()
			for _, d := range input.Domains {
				switch d {
				case "bad.test":
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"code":"egress_domain_invalid","message":"Bad Request","request_id":"r1"}`)
					return
				case "conflict.test":
					w.WriteHeader(http.StatusConflict)
					fmt.Fprint(w, `{"code":"egress_grant_conflict","message":"Conflict","request_id":"r1"}`)
					return
				}
			}
			state := "active"
			if input.AllowAll || (len(input.Domains) > 0 && strings.HasPrefix(input.Domains[0], "*.")) {
				state = "pending_approval"
			}
			domains := input.Domains
			if domains == nil {
				domains = []string{}
			}
			w.WriteHeader(http.StatusCreated)
			out := map[string]any{
				"id": "44444444-4444-4444-8444-444444444444", "workspace": "alice",
				"allow_all": input.AllowAll, "domains": domains, "note": input.Note, "state": state, "reason": "",
				"requested_by": "alice", "decided_by": nil, "decided_at": nil,
				"created_at": "2026-12-27T11:00:00Z", "updated_at": "2026-12-27T11:00:00Z", "revoked_at": nil,
			}
			if len(input.Environments) > 0 {
				out["environments"] = input.Environments
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/workspaces/alice/egress/grants/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/workspaces/alice/egress/grants/")
			capture.mu.Lock()
			capture.lastRevokeID = id
			capture.mu.Unlock()
			if id != "11111111-1111-4111-8111-111111111111" {
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r1"}`)
				return
			}
			fmt.Fprint(w, `{"id":"11111111-1111-4111-8111-111111111111","workspace":"alice","domains":["api.partner.test"],"note":"对接合作方","state":"revoked","reason":"","requested_by":"alice","decided_by":null,"decided_at":null,"created_at":"2026-12-27T09:00:00Z","updated_at":"2026-12-27T11:05:00Z","revoked_at":"2026-12-27T11:05:00Z"}`)
		default:
			capture.mu.Lock()
			capture.unexpectedReq = r.Method + " " + r.URL.Path
			capture.mu.Unlock()
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r1"}`)
		}
	}))
}

func readAllBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	return io.ReadAll(r.Body)
}

func TestWorkspaceEgressShowAndList(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	capture := &egressTestCapture{canManage: true}
	srv := newEgressTestServer(t, capture)
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "workspace", "egress", "show")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"空间：alice", "审批模式：人工审批", "代理地址：cloud-egress.soulink-cloud-agent.svc.cluster.local:3128",
		"HTTP_PROXY=http://cloud-egress.soulink-cloud-agent.svc.cluster.local:3128",
		"HTTPS_PROXY=http://cloud-egress.soulink-cloud-agent.svc.cluster.local:3128",
		"NO_PROXY=localhost,127.0.0.1,.svc,.cluster.local",
		"公开服务（2）", "github", "GitHub", "*.githubusercontent.com", "免费", "计量",
		"我的许可（4）", "11111111-1111-4111-8111-111111111111", "api.partner.test", "已生效", "全部环境", "app/dev",
		"待审批", "已驳回", "不符合合规要求", "全域名（不限域名）",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("show missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "只读") {
		t.Fatalf("show should not mention read-only for manager:\n%s", out)
	}

	out, err = runCloud(t, srv.URL, "workspace", "egress", "show", "--json")
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"approval_mode": "manual"`) {
		t.Fatalf("show json err=%v out=%s", err, out)
	}

	capture.mu.Lock()
	capture.canManage = false
	capture.mu.Unlock()
	out, err = runCloud(t, srv.URL, "workspace", "egress", "show")
	if err != nil || !strings.Contains(out, "只读") {
		t.Fatalf("show read-only err=%v out=%s", err, out)
	}

	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"许可 ID", "22222222-2222-4222-8222-222222222222", "*.example.com", "待审批", "app/dev"} {
		if !strings.Contains(out, want) {
			t.Fatalf("grant list missing %q:\n%s", want, out)
		}
	}
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "ls", "--json")
	if err != nil {
		t.Fatalf("grant ls err=%v", err)
	}
	var listed struct {
		Items []cloudEgressGrant `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed.Items) != 4 || listed.Items[0].ID == "" {
		t.Fatalf("grant list json err=%v out=%s", err, out)
	}
}

func TestWorkspaceEgressGrantCreateAndRevoke(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	capture := &egressTestCapture{canManage: true}
	srv := newEgressTestServer(t, capture)
	defer srv.Close()

	// 普通域名：自动生效，不传 environments/note 时请求体应省略它们。
	out, err := runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--domains", "api.partner2.test,cdn.partner2.test", "--note", "合作方接口")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "已创建出口许可") || !strings.Contains(out, "已生效") || !strings.Contains(out, "44444444-4444-4444-8444-444444444444") {
		t.Fatalf("create active output: %s", out)
	}
	capture.mu.Lock()
	body, input, key, keyN := string(capture.createBody), capture.createInput, capture.idempotency, capture.idempotencyN
	capture.mu.Unlock()
	if len(input.Domains) != 2 || input.Domains[0] != "api.partner2.test" || input.Domains[1] != "cdn.partner2.test" || input.Note != "合作方接口" {
		t.Fatalf("create input: %+v", input)
	}
	if len(input.Environments) != 0 || strings.Contains(body, "environments") {
		t.Fatalf("unexpected environments in body: %s", body)
	}
	if len(key) != 36 || keyN != 1 {
		t.Fatalf("idempotency key=%q calls=%d", key, keyN)
	}

	// 泛域名 + 作用域（重复 --environment 去重）：必须人工审核。
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--domains", "*.example.com", "--environment", "app/dev", "--environment", "app/prod", "--environment", "app/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"已提交出口许可", "待审批", "泛域名", "人工审核", "app/dev, app/prod"} {
		if !strings.Contains(out, want) {
			t.Fatalf("create pending missing %q:\n%s", want, out)
		}
	}
	capture.mu.Lock()
	body, input, key2, keyN := string(capture.createBody), capture.createInput, capture.idempotency, capture.idempotencyN
	capture.mu.Unlock()
	if len(input.Environments) != 2 || input.Environments[0] != (cloudEgressScope{"app", "dev"}) || input.Environments[1] != (cloudEgressScope{"app", "prod"}) {
		t.Fatalf("environments: %+v", input.Environments)
	}
	if strings.Contains(body, `"note"`) {
		t.Fatalf("empty note should be omitted: %s", body)
	}
	if len(key2) != 36 || key2 == key || keyN != 2 {
		t.Fatalf("idempotency key2=%q prev=%q calls=%d", key2, key, keyN)
	}

	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--domains", "*.example.com", "--json")
	if err != nil || !strings.Contains(out, `"state": "pending_approval"`) {
		t.Fatalf("create json err=%v out=%s", err, out)
	}

	// 全域名许可：不带 domains，必须人工审核。
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--all", "--env", "app/dev", "--note", "重要任务全出网")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"已提交出口许可", "待审批", "全域名（不限域名）", "人工审核", "app/dev"} {
		if !strings.Contains(out, want) {
			t.Fatalf("create allow_all missing %q:\n%s", want, out)
		}
	}
	capture.mu.Lock()
	body, input, key3, keyN := string(capture.createBody), capture.createInput, capture.idempotency, capture.idempotencyN
	capture.mu.Unlock()
	if !input.AllowAll || len(input.Domains) != 0 || input.Note != "重要任务全出网" || len(input.Environments) != 1 {
		t.Fatalf("allow_all input: %+v", input)
	}
	if !strings.Contains(body, `"allow_all":true`) || strings.Contains(body, `"domains"`) {
		t.Fatalf("allow_all body: %s", body)
	}
	if len(key3) != 36 || key3 == key || keyN != 4 {
		t.Fatalf("idempotency key3=%q calls=%d", key3, keyN)
	}
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--all", "--note", "重要任务全出网", "--json")
	if err != nil || !strings.Contains(out, `"allow_all": true`) || !strings.Contains(out, `"state": "pending_approval"`) {
		t.Fatalf("create allow_all json err=%v out=%s", err, out)
	}

	// 用法错误（不请求服务端）。
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"missing domains", []string{"workspace", "egress", "grant", "create"}, "domains"},
		{"blank domains", []string{"workspace", "egress", "grant", "create", "--domains", " , "}, "至少一个"},
		{"all with domains", []string{"workspace", "egress", "grant", "create", "--all", "--domains", "ok.test"}, "不能同时使用"},
		{"bad env", []string{"workspace", "egress", "grant", "create", "--domains", "ok.test", "--environment", "app"}, "项目/环境"},
		{"scheme in domain", []string{"workspace", "egress", "grant", "create", "--domains", "http://ok.test"}, "不要包含协议"},
	} {
		_, err := runCloud(t, srv.URL, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err=%v want %q", tc.name, err, tc.want)
		}
		if exitCodeOf(err) != exitUsage {
			t.Fatalf("%s: exit code=%d want %d", tc.name, exitCodeOf(err), exitUsage)
		}
	}

	// 服务端错误码映射。
	_, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--domains", "bad.test")
	if err == nil || !strings.Contains(err.Error(), "出口域名不合法") || exitCodeOf(err) != exitUsage {
		t.Fatalf("bad domain err=%v code=%d", err, exitCodeOf(err))
	}
	_, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "create", "--domains", "conflict.test")
	if err == nil || !strings.Contains(err.Error(), "已有相同或重叠域名") || exitCodeOf(err) != exitConflict {
		t.Fatalf("conflict err=%v code=%d", err, exitCodeOf(err))
	}

	// 撤销：非交互需 --yes。
	_, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "revoke", "11111111-1111-4111-8111-111111111111")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("revoke without yes err=%v", err)
	}
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "revoke", "11111111-1111-4111-8111-111111111111", "--yes")
	if err != nil || !strings.Contains(out, "已撤销") || !strings.Contains(out, "api.partner.test") {
		t.Fatalf("revoke err=%v out=%s", err, out)
	}
	capture.mu.Lock()
	lastID := capture.lastRevokeID
	capture.mu.Unlock()
	if lastID != "11111111-1111-4111-8111-111111111111" {
		t.Fatalf("revoke id=%q", lastID)
	}
	out, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "rm", "11111111-1111-4111-8111-111111111111", "--yes", "--json")
	if err != nil || !strings.Contains(out, `"state": "revoked"`) {
		t.Fatalf("revoke json err=%v out=%s", err, out)
	}
	_, err = runCloud(t, srv.URL, "workspace", "egress", "grant", "revoke", "missing", "--yes")
	if err == nil || !strings.Contains(err.Error(), "未找到目标资源") || exitCodeOf(err) != exitConflict {
		t.Fatalf("revoke missing err=%v code=%d", err, exitCodeOf(err))
	}
}

func TestWorkspaceEgressHelp(t *testing.T) {
	cloudTestEnv(t)
	out, err := runCloud(t, "http://127.0.0.1:1", "workspace", "--help")
	if err != nil || !strings.Contains(out, "egress") {
		t.Fatalf("workspace help err=%v out=%s", err, out)
	}
	out, err = runCloud(t, "http://127.0.0.1:1", "workspace", "egress", "--help")
	if err != nil {
		t.Fatalf("egress help err=%v", err)
	}
	for _, want := range []string{"show", "grant", "HTTP_PROXY"} {
		if !strings.Contains(out, want) {
			t.Fatalf("egress help missing %q:\n%s", want, out)
		}
	}
	out, err = runCloud(t, "http://127.0.0.1:1", "workspace", "egress", "grant", "--help")
	if err != nil {
		t.Fatalf("grant help err=%v", err)
	}
	for _, want := range []string{"create", "list", "revoke", "泛域名"} {
		if !strings.Contains(out, want) {
			t.Fatalf("grant help missing %q:\n%s", want, out)
		}
	}
}
