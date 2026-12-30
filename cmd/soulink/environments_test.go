package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fastCloudPoll(t *testing.T) {
	t.Helper()
	oldInterval, oldTimeout := cloudPollInterval, cloudWaitTimeout
	cloudPollInterval = 5 * time.Millisecond
	cloudWaitTimeout = 300 * time.Millisecond
	t.Cleanup(func() {
		cloudPollInterval, cloudWaitTimeout = oldInterval, oldTimeout
	})
}

func TestProjectAndEnvCommands(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			t.Error("auth")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		key := r.Method + " " + r.URL.Path
		switch key {
		case "GET /v1/workspaces":
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal","owner_id":"u1","state":"active"}],"next_cursor":"alice"}`)
			} else {
				fmt.Fprint(w, `{"items":[{"name":"wk1","kind":"team","owner_id":"u2","state":"active"}],"next_cursor":null}`)
			}
		case "GET /v1/workspaces/alice/projects":
			fmt.Fprint(w, `{"projects":[{"name":"personal","environments":[{"name":"default","personal_default":true,"suggested_cluster":"west","status":"planned"}]}]}`)
		case "GET /v1/workspaces/wk1/projects":
			fmt.Fprint(w, `{"projects":[{"name":"proj1","can_create_environment":true,"environments":[{"name":"test","cluster":"local","status":"failed","namespace":"e-wk1-proj1-test"},{"name":"ready-env","cluster":"local","status":"ready","observed_status":"ready","namespace":"e-wk1-proj1-ready-env"}]},{"name":"empty","can_create_environment":true,"environments":[]}],"clusters":["local","west"],"inventory":[{"name":"local","region":"本地","state":"online","accepting":true,"ingress_zone":"cloud.soulink.cam"},{"name":"west","region":"西部","state":"offline","accepting":false}],"capacity":[{"cluster":"local","cpu_millicores":1000,"memory_bytes":1073741824,"ephemeral_storage_bytes":2147483648,"storage_bytes":5368709120,"remaining":{"cpu_millicores":1000,"memory_bytes":1073741824,"ephemeral_storage_bytes":2147483648,"storage_bytes":5368709120}}]}`)
		case "POST /v1/workspaces/wk1/projects":
			fmt.Fprint(w, `{"name":"proj1","environments":[]}`)
		case "POST /v1/workspaces/wk1/projects/proj1/environments":
			fmt.Fprint(w, `{"name":"test","cluster":"local","status":"planned"}`)
		case "GET /v1/workspaces/wk1/projects/proj1/environments/test":
			fmt.Fprint(w, `{"name":"test","cluster":"local","source":"provisioned","namespace":"e-wk1-proj1-test","status":"failed","observed_status":"failed","cluster_state":"online","spec":"small","ingress_zone":"cloud.soulink.cam","quota":{"cpu_millicores":1000,"memory_bytes":1073741824,"ephemeral_storage_bytes":2147483648,"storage_bytes":5368709120},"can":{"read_resources":true,"read_logs":false,"manage_resources":false,"admin_namespace":false,"retry":true,"delete":true},"diagnostics":{"step":"namespace","attempts":2,"lease_active":false,"retryable":true},"created_at":"2026-12-20T08:00:00Z","last_sync_at":"2026-12-20T08:05:00Z","reason":"执行失败"}`)
		case "GET /v1/workspaces/wk1/projects/proj1/environments/ready-env":
			fmt.Fprint(w, `{"name":"ready-env","cluster":"local","source":"provisioned","namespace":"e-wk1-proj1-ready-env","status":"ready","observed_status":"ready"}`)
		case "POST /v1/workspaces/wk1/projects/proj1/environments/test/provision",
			"POST /v1/workspaces/wk1/projects/proj1/environments/ready-env/provision":
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/workspaces/wk1/projects/proj1/environments/"), "/provision")
			fmt.Fprintf(w, `{"name":%q,"namespace":"e-wk1-proj1-%s","cluster":"local","status":"provisioning"}`, name, name)
		case "DELETE /v1/workspaces/wk1/projects/proj1/environments/test":
			fmt.Fprint(w, `{"name":"test","cluster":"local","namespace":"e-wk1-proj1-test","status":"deletion_pending"}`)
		case "DELETE /v1/workspaces/wk1/projects/empty":
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /v1/workspaces/wk1/projects/proj1":
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"code":"project_not_empty","message":"Conflict","request_id":"r1"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r1"}`)
		}
	}))
	defer srv.Close()

	longTarget := strings.Repeat("a", 40) + "/" + strings.Repeat("b", 40)
	cases := []struct {
		args []string
		want string
		fail bool
		code int
	}{
		{[]string{"environment", "list"}, "候选 west", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "入口区域", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "平台短域名", false, 0},
		{[]string{"cluster", "list", "--workspace", "wk1"}, "cloud.soulink.cam", false, 0},
		{[]string{"cluster", "list", "--workspace", "wk1"}, "推荐", false, 0},
		{[]string{"environment", "list", "--workspace", "wk1"}, "失败", false, 0},
		{[]string{"environment", "list", "--workspace", "wk1", "--json"}, `"projects"`, false, 0},
		{[]string{"project", "list", "--workspace", "wk1"}, "empty", false, 0},
		{[]string{"project", "list", "--workspace", "wk1", "--json"}, `"name": "empty"`, false, 0},
		{[]string{"project", "create", "proj1", "--workspace", "wk1"}, "已创建项目 proj1", false, 0},
		{[]string{"project", "create", "Bad"}, "名称", true, exitUsage},
		{[]string{"environment", "create", "proj1/test", "--workspace", "wk1", "--cluster", "local"}, "待开通", false, 0},
		{[]string{"environment", "create", "proj1/test", "--workspace", "wk1", "--cluster", "local", "--spec", "medium"}, "待开通", false, 0},
		{[]string{"environment", "create", "proj1/test", "--workspace", "wk1", "--cluster", "local", "--spec", "Bad_Name"}, "规格套餐名称", true, exitUsage},
		{[]string{"environment", "create", "proj1/test", "--workspace", "wk1"}, "自动选址", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "存储许可", false, 0},
		{[]string{"environment", "create", longTarget, "--workspace", "wk1", "--cluster", "local"}, "Namespace", true, exitUsage},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "e-wk1-proj1-test", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "查看资源=是", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "步骤 namespace", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1"}, "5 GiB 持久存储", false, 0},
		{[]string{"environment", "show", "proj1/test", "--workspace", "wk1", "--json"}, `"observed_status": "failed"`, false, 0},
		{[]string{"environment", "provision", "proj1/test", "--workspace", "wk1"}, "environment retry", true, exitFailure},
		{[]string{"environment", "provision", "proj1/ready-env", "--workspace", "wk1"}, "开通中", false, 0},
		{[]string{"environment", "retry", "proj1/ready-env", "--workspace", "wk1"}, "仅开通失败", true, exitFailure},
		{[]string{"environment", "retry", "proj1/test", "--workspace", "wk1"}, "开通中", false, 0},
		{[]string{"environment", "delete", "proj1/test", "--workspace", "wk1"}, "--yes", true, exitUsage},
		{[]string{"environment", "delete", "proj1/test", "--workspace", "wk1", "--yes"}, "待删除", false, 0},
		{[]string{"project", "delete", "proj1", "--workspace", "wk1", "--yes"}, "项目内仍有未删除的环境", true, exitConflict},
		{[]string{"project", "delete", "empty", "--workspace", "wk1"}, "--yes", true, exitUsage},
		{[]string{"project", "delete", "empty", "--workspace", "wk1", "--yes"}, "已删除项目 empty", false, 0},
		{[]string{"environment", "list", "--workspace", "missing"}, "未找到", true, exitConflict},
		{[]string{"environment", "list", "--workspace="}, "空间名称", true, exitUsage},
		{[]string{"environment", "--help"}, "delete", false, 0},
		{[]string{"environment", "--help"}, "show", false, 0},
		{[]string{"__complete", "environment", "pr"}, "provision", false, 0},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			out, err := runCloud(t, srv.URL, tc.args...)
			if err != nil {
				out += err.Error()
			}
			if (err != nil) != tc.fail || !strings.Contains(out, tc.want) || strings.Contains(out, "slc_fixture") {
				t.Fatalf("err=%v code=%d out=%s", err, exitCodeOf(err), out)
			}
			if tc.fail && exitCodeOf(err) != tc.code {
				t.Fatalf("exit code = %d, want %d (err=%v)", exitCodeOf(err), tc.code, err)
			}
		})
	}
}

func TestEnvDeleteProductionConfirmation(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var deletes, gotConfirm atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/workspaces/alice/projects/app/environments/prod":
			deletes.Add(1)
			if r.URL.Query().Get("confirm") == "prod" {
				gotConfirm.Add(1)
			}
			fmt.Fprint(w, `{"name":"prod","cluster":"local","namespace":"e-alice-app-prod","status":"deletion_pending"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	for _, args := range [][]string{
		{"environment", "delete", "app/prod"},
		{"environment", "delete", "app/prod", "--confirm", "other"},
	} {
		_, err := runCloud(t, srv.URL, args...)
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--confirm prod") {
			t.Fatalf("args=%v err=%v code=%d", args, err, exitCodeOf(err))
		}
	}
	if deletes.Load() != 0 {
		t.Fatalf("delete request sent without valid confirm: %d", deletes.Load())
	}
	out, err := runCloud(t, srv.URL, "environment", "delete", "app/prod", "--confirm", "prod", "--purge")
	if err != nil || !strings.Contains(out, "待删除") {
		t.Fatalf("err=%v out=%s", err, out)
	}
	if !strings.Contains(out, "待删除") {
		t.Fatalf("out=%s", out)
	}
	if deletes.Load() != 1 || gotConfirm.Load() != 1 {
		t.Fatalf("deletes=%d confirm=%d", deletes.Load(), gotConfirm.Load())
	}
}

func TestEnvDeleteWait(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")

	newServer := func(getStatus func(call int32) string) (*httptest.Server, *atomic.Int32) {
		var gets atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
				fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
			case r.Method == http.MethodDelete && r.URL.Path == "/v1/workspaces/alice/projects/app/environments/dev":
				if r.URL.Query().Get("confirm") != "" {
					t.Error("unexpected confirm query")
				}
				fmt.Fprint(w, `{"name":"dev","cluster":"local","namespace":"e-alice-app-dev","status":"deletion_pending"}`)
			case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/alice/projects/app/environments/dev":
				status := getStatus(gets.Add(1))
				fmt.Fprintf(w, `{"name":"dev","cluster":"local","namespace":"e-alice-app-dev","status":%q,"observed_status":%q,"reason":"Namespace 回收失败"}`, status, status)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		return srv, &gets
	}

	t.Run("success with json", func(t *testing.T) {
		fastCloudPoll(t)
		srv, gets := newServer(func(call int32) string {
			if call == 1 {
				return "deleting"
			}
			return "deleted"
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "delete", "app/dev", "--yes", "--wait", "--json")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, `"status": "deleted"`) || !strings.Contains(out, `"name": "dev"`) {
			t.Fatalf("unexpected json: %s", out)
		}
		if gets.Load() != 2 {
			t.Fatalf("gets = %d, want 2", gets.Load())
		}
	})

	t.Run("failure", func(t *testing.T) {
		fastCloudPoll(t)
		srv, _ := newServer(func(int32) string { return "delete_failed" })
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "delete", "app/dev", "--yes", "--wait")
		if err == nil || exitCodeOf(err) != exitFailure || !strings.Contains(err.Error(), "环境删除失败：Namespace 回收失败") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})

	t.Run("timeout", func(t *testing.T) {
		fastCloudPoll(t)
		cloudWaitTimeout = 20 * time.Millisecond
		srv, _ := newServer(func(int32) string { return "deleting" })
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "delete", "app/dev", "--yes", "--wait")
		if err == nil || !strings.Contains(err.Error(), "等待环境删除超时") {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestEnvCreateSpecSelection(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var spec atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/workspaces/alice/projects/proj/environments":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
			}
			if _, exists := body["storage_bytes"]; exists {
				t.Errorf("storage_bytes must not be sent")
			}
			if s, ok := body["spec"].(string); ok {
				spec.Store(s)
			} else {
				spec.Store("")
			}
			fmt.Fprint(w, `{"name":"dev","cluster":"local","status":"planned"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if out, err := runCloud(t, srv.URL, "environment", "create", "proj/dev"); err != nil || !strings.Contains(out, "待开通") {
		t.Fatalf("default err=%v out=%s", err, out)
	}
	if got := spec.Load(); got != "" {
		t.Fatalf("default spec = %v, want omitted", got)
	}
	if out, err := runCloud(t, srv.URL, "environment", "create", "proj/dev", "--spec", "medium"); err != nil || !strings.Contains(out, "待开通") {
		t.Fatalf("medium err=%v out=%s", err, out)
	}
	if got := spec.Load(); got != "medium" {
		t.Fatalf("spec = %v, want medium", got)
	}
	if _, err := runCloud(t, srv.URL, "environment", "create", "proj/dev", "--spec", "Bad_Name"); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("invalid spec err=%v code=%d", err, exitCodeOf(err))
	}
}
