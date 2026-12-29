package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvDomainCommands(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var lastBody map[string]string
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			t.Error("auth")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		lastBody = nil
		if r.Body != nil && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
			if r.Method == http.MethodPost {
				posts++
			}
		}
		base := "/v1/workspaces/alice/projects/app/environments/dev/domains"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodGet && r.URL.Path == base:
			fmt.Fprint(w, `{"items":[`+
				`{"prefix":"app","hostname":"app-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"active","reason":"","revision":1,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:01:00Z","observed_at":"2026-12-26T01:01:00Z","revoked_at":null},`+
				`{"prefix":"old","hostname":"old-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"failed","reason":"service_not_found","revision":2,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:02:00Z","observed_at":"2026-12-26T01:02:00Z","revoked_at":null},`+
				`{"prefix":"gone","hostname":"gone-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"revoked","reason":"","revision":3,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:03:00Z","observed_at":null,"revoked_at":"2026-12-26T01:03:00Z"},`+
				`{"kind":"platform","prefix":"docs","hostname":"docs.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"pending_approval","reason":"","revision":1,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:01:00Z","observed_at":null,"revoked_at":null},`+
				`{"prefix":"hold","hostname":"hold-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"blocked","reason":"","revision":2,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:02:00Z","observed_at":"2026-12-26T01:02:00Z","revoked_at":null,"blocked_reason":"违规内容","blocked_at":"2026-12-26T01:02:00Z"},`+
				`{"prefix":"hold2","hostname":"hold2-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"blocking","reason":"","revision":2,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:02:00Z","observed_at":null,"revoked_at":null,"blocked_reason":"等待清理","blocked_at":"2026-12-26T01:02:00Z"}`+
				`],"zone":"cloud.soulink.cam","available":true,"environment_limit":5,"can_manage":true}`)
		case r.Method == http.MethodPost && r.URL.Path == base:
			if lastBody["prefix"] == "www" {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"code":"domain_reserved","message":"Conflict","request_id":"r1"}`)
				return
			}
			if lastBody["kind"] == "platform" {
				fmt.Fprintf(w, `{"kind":"platform","prefix":%q,"hostname":%q,"zone":"cloud.soulink.cam","service":%q,"port":%q,"state":"pending_approval","reason":"","revision":1,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:00:00Z","observed_at":null,"revoked_at":null}`,
					lastBody["prefix"], lastBody["prefix"]+".cloud.soulink.cam", lastBody["service"], lastBody["port"])
				return
			}
			fmt.Fprintf(w, `{"prefix":%q,"hostname":%q,"zone":"cloud.soulink.cam","service":%q,"port":%q,"state":"pending","reason":"","revision":1,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:00:00Z","observed_at":null,"revoked_at":null}`,
				lastBody["prefix"], lastBody["prefix"]+"-alice.cloud.soulink.cam", lastBody["service"], lastBody["port"])
		case r.Method == http.MethodPatch && r.URL.Path == base+"/app":
			if lastBody["service"] == "deny" {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"code":"domain_blocked","message":"Conflict","request_id":"r1"}`)
				return
			}
			fmt.Fprintf(w, `{"prefix":"app","hostname":"app-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":%q,"port":%q,"state":"pending","reason":"","revision":2,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:04:00Z","observed_at":null,"revoked_at":null}`,
				lastBody["service"], lastBody["port"])
		case r.Method == http.MethodDelete && r.URL.Path == base+"/app":
			fmt.Fprint(w, `{"prefix":"app","hostname":"app-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"revoking","reason":"","revision":3,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:05:00Z","observed_at":null,"revoked_at":null}`)
		case r.Method == http.MethodDelete && r.URL.Path == base+"/gone":
			fmt.Fprint(w, `{"prefix":"gone","hostname":"gone-alice.cloud.soulink.cam","zone":"cloud.soulink.cam","service":"web","port":"80","state":"revoked","reason":"","revision":4,"created_at":"2026-12-26T01:00:00Z","updated_at":"2026-12-26T01:06:00Z","observed_at":"2026-12-26T01:06:00Z","revoked_at":"2026-12-26T01:06:00Z"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r1"}`)
		}
	}))
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "ingress", "list", "app/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"入口区域：cloud.soulink.cam", "上限：5", "已用：5", "https://app-alice.cloud.soulink.cam", "已生效", "生效失败", "目标 Service 不存在", "已撤销", "web:80", "平台短域名", "待平台审批", "租户域名：<前缀>-alice.cloud.soulink.cam", "已封禁", "封禁中", "违规内容", "等待清理"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list missing %q:\n%s", want, out)
		}
	}
	out, err = runCloud(t, srv.URL, "environment", "ingress", "list", "app/dev", "--json")
	if err != nil || !strings.Contains(out, `"hostname": "app-alice.cloud.soulink.cam"`) || !strings.Contains(out, `"can_manage": true`) {
		t.Fatalf("json list err=%v out=%s", err, out)
	}

	out, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "web", "--service", "web", "--port", "80")
	if err != nil || !strings.Contains(out, "已提交域名 web-alice.cloud.soulink.cam") || !strings.Contains(out, "待生效") ||
		!strings.Contains(out, "申请 租户域名：https://web-alice.cloud.soulink.cam -> web:80") {
		t.Fatalf("create err=%v out=%s", err, out)
	}
	if lastBody["prefix"] != "web" || lastBody["service"] != "web" || lastBody["port"] != "80" || lastBody["kind"] != "workspace" {
		t.Fatalf("create body %+v", lastBody)
	}

	// --dry-run previews without POST; --platform previews a platform short name.
	before := posts
	out, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "portal", "--platform", "--service", "web", "--port", "80", "--dry-run")
	if err != nil || !strings.Contains(out, "预览：平台短域名 https://portal.cloud.soulink.cam -> web:80") ||
		!strings.Contains(out, "可申请") || !strings.Contains(out, "需平台管理员审批") {
		t.Fatalf("dry-run err=%v out=%s", err, out)
	}
	if posts != before {
		t.Fatalf("dry-run sent %d POST requests", posts-before)
	}
	_, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "sub.docs", "--platform", "--service", "web", "--port", "80")
	if err == nil || !strings.Contains(err.Error(), "平台短域名") {
		t.Fatalf("invalid platform prefix err=%v", err)
	}

	// Platform short name: submitted for admin approval and not yet active.
	out, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "docs", "--platform", "--service", "web", "--port", "80")
	if err != nil || !strings.Contains(out, "已提交平台短域名 docs.cloud.soulink.cam") || !strings.Contains(out, "待平台审批") ||
		!strings.Contains(out, "平台管理员审批") {
		t.Fatalf("platform create err=%v out=%s", err, out)
	}
	if lastBody["kind"] != "platform" || lastBody["prefix"] != "docs" {
		t.Fatalf("platform create body %+v", lastBody)
	}
	out, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "web", "--service", "web", "--port", "80", "--json")
	if err != nil || !strings.Contains(out, `"prefix": "web"`) {
		t.Fatalf("create json err=%v out=%s", err, out)
	}

	_, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "Bad_Prefix", "--service", "web", "--port", "80")
	if err == nil || !strings.Contains(err.Error(), "前缀") {
		t.Fatalf("invalid prefix err=%v", err)
	}
	_, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "web", "--service", "web")
	if err == nil {
		t.Fatal("missing port accepted")
	}
	_, err = runCloud(t, srv.URL, "environment", "ingress", "create", "app/dev", "www", "--service", "web", "--port", "80")
	if err == nil || !strings.Contains(err.Error(), "保留词") || exitCodeOf(err) != exitConflict {
		t.Fatalf("reserved err=%v code=%d", err, exitCodeOf(err))
	}

	out, err = runCloud(t, srv.URL, "environment", "ingress", "update", "app/dev", "app", "--service", "api", "--port", "8080")
	if err != nil || !strings.Contains(out, "改绑") || !strings.Contains(out, "api:8080") || !strings.Contains(out, "版本 2") {
		t.Fatalf("update err=%v out=%s", err, out)
	}
	if lastBody["service"] != "api" || lastBody["port"] != "8080" {
		t.Fatalf("update body %+v", lastBody)
	}
	_, err = runCloud(t, srv.URL, "environment", "ingress", "update", "app/dev", "app", "--service", "deny", "--port", "80")
	if err == nil || !strings.Contains(err.Error(), "封禁") || exitCodeOf(err) != exitConflict {
		t.Fatalf("blocked update err=%v code=%d", err, exitCodeOf(err))
	}

	_, err = runCloud(t, srv.URL, "environment", "ingress", "remove", "app/dev", "app")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("remove without yes err=%v", err)
	}
	out, err = runCloud(t, srv.URL, "environment", "ingress", "remove", "app/dev", "app", "--yes")
	if err != nil || !strings.Contains(out, "撤销已受理") || !strings.Contains(out, "撤销中") {
		t.Fatalf("remove err=%v out=%s", err, out)
	}
	out, err = runCloud(t, srv.URL, "environment", "ingress", "remove", "app/dev", "gone", "--yes", "--json")
	if err != nil || !strings.Contains(out, `"state": "revoked"`) {
		t.Fatalf("remove json err=%v out=%s", err, out)
	}
	out, err = runCloud(t, srv.URL, "environment", "ingress", "remove", "app/dev", "gone", "--yes")
	if err != nil || !strings.Contains(out, "已撤销") {
		t.Fatalf("remove revoked err=%v out=%s", err, out)
	}

	out, err = runCloud(t, srv.URL, "environment", "ingress", "--help")
	if err != nil || !strings.Contains(out, "create") || !strings.Contains(out, "remove") {
		t.Fatalf("domain help err=%v out=%s", err, out)
	}
}
