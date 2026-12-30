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

const cloudSpecsFixture = `{"items":[` +
	`{"name":"small","cpu_millicores":1000,"memory_bytes":1073741824,"ephemeral_storage_bytes":2147483648,"storage_bytes":5368709120,"is_minimum":true},` +
	`{"name":"medium","cpu_millicores":2000,"memory_bytes":2147483648,"ephemeral_storage_bytes":4294967296,"storage_bytes":10737418240,"is_minimum":false}]}`

func envDetailFixture(spec string, quota bool, changeSpec bool) string {
	specField := ""
	if spec != "" {
		specField = fmt.Sprintf(`"spec":%q,`, spec)
	}
	quotaField := ""
	if quota {
		quotaField = `"quota":{"cpu_millicores":1000,"memory_bytes":1073741824,"ephemeral_storage_bytes":2147483648,"storage_bytes":5368709120},`
	}
	return fmt.Sprintf(`{"name":"dev","cluster":"local","source":"provisioned","namespace":"e-alice-proj-dev","status":"ready",%s%s"can":{"read_resources":true,"read_logs":true,"manage_resources":true,"admin_namespace":true,"retry":false,"delete":true,"change_spec":%v}}`,
		specField, quotaField, changeSpec)
}

func TestEnvSpecList(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/environment-specs":
			fmt.Fprint(w, cloudSpecsFixture)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "spec", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"名称", "标记", "small", "最小档（缺省）", "1 核", "1 GiB", "2 GiB", "5 GiB", "medium", "2 核", "10 GiB"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "最小档（缺省）") != 1 {
		t.Fatalf("minimum mark should appear once:\n%s", out)
	}

	out, err = runCloud(t, srv.URL, "environment", "spec", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"is_minimum": true`) || !strings.Contains(out, `"name": "medium"`) {
		t.Fatalf("unexpected json: %s", out)
	}
}

func TestEnvSpecListEmptyAndError(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/environment-specs" {
				fmt.Fprint(w, `{"items":[]}`)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "spec", "list")
		if err != nil || !strings.Contains(out, "当前没有可用的环境规格套餐。") {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})
	t.Run("error", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"code":"internal_error","message":"Internal Server Error","request_id":"r1"}`)
		}))
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "spec", "list")
		if err == nil || exitCodeOf(err) != exitFailure || !strings.Contains(err.Error(), "内部错误") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}

type specSetServer struct {
	mu          sync.Mutex
	currentSpec string
	quota       bool
	putStatus   int
	putBody     string
	putCalls    int
	lastBody    map[string]any
}

func (s *specSetServer) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/environment-specs":
			fmt.Fprint(w, cloudSpecsFixture)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/alice/projects/proj/environments/dev":
			s.mu.Lock()
			body := envDetailFixture(s.currentSpec, s.quota, true)
			s.mu.Unlock()
			fmt.Fprint(w, body)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/workspaces/alice/projects/proj/environments/dev/spec":
			s.mu.Lock()
			s.putCalls++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			s.lastBody = body
			status, resp := s.putStatus, s.putBody
			s.mu.Unlock()
			if status == 0 {
				status = http.StatusOK
			}
			if resp != "" {
				w.WriteHeader(status)
				fmt.Fprint(w, resp)
				return
			}
			fmt.Fprint(w, `{"name":"dev","cluster":"local","namespace":"e-alice-proj-dev","status":"provisioning","spec":"medium","quota":{"cpu_millicores":2000,"memory_bytes":2147483648,"ephemeral_storage_bytes":4294967296,"storage_bytes":10737418240}}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestEnvSpecSet(t *testing.T) {
	t.Run("non-interactive requires --yes", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		s := &specSetServer{currentSpec: "small", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "medium")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--yes") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if s.putCalls != 0 {
			t.Fatalf("put calls = %d, want 0", s.putCalls)
		}
	})

	t.Run("interactive reject", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		allowInteractiveStdin(t)
		s := &specSetServer{currentSpec: "small", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		out, err := runCloudInput(t, srv.URL, "n\n", "environment", "spec", "set", "proj/dev", "medium")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "已取消") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		want := "将环境 proj/dev 的规格从 small 切换为 medium（配额 2 核 / 2 GiB / 4 GiB / 10 GiB），确认继续？[y/N] "
		if !strings.Contains(out, want) {
			t.Fatalf("prompt missing %q:\n%s", want, out)
		}
		if s.putCalls != 0 {
			t.Fatalf("put calls = %d, want 0", s.putCalls)
		}
	})

	t.Run("interactive accept", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		allowInteractiveStdin(t)
		s := &specSetServer{currentSpec: "small", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		out, err := runCloudInput(t, srv.URL, "y\n", "environment", "spec", "set", "proj/dev", "medium")
		if err != nil {
			t.Fatalf("err=%v out=%s", err, out)
		}
		for _, want := range []string{
			"确认继续？[y/N]",
			"已切换环境 proj/dev 的规格：small → medium",
			"状态：开通中（provisioning）",
			"配额：2 核 CPU / 2 GiB 内存 / 4 GiB 临时存储 / 10 GiB 持久存储",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("out missing %q:\n%s", want, out)
			}
		}
		if s.putCalls != 1 || s.lastBody["spec"] != "medium" {
			t.Fatalf("calls=%d body=%v", s.putCalls, s.lastBody)
		}
	})

	t.Run("yes with json", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		s := &specSetServer{currentSpec: "", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "medium", "--yes", "--json")
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid([]byte(out)) || !strings.Contains(out, `"spec": "medium"`) || strings.Contains(out, "已切换") {
			t.Fatalf("unexpected json: %s", out)
		}
		if s.putCalls != 1 {
			t.Fatalf("put calls = %d, want 1", s.putCalls)
		}
	})

	t.Run("custom quota prompt", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		allowInteractiveStdin(t)
		s := &specSetServer{currentSpec: "", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		out, err := runCloudInput(t, srv.URL, "n\n", "environment", "spec", "set", "proj/dev", "medium")
		if err == nil || exitCodeOf(err) != exitUsage {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if !strings.Contains(out, "从 自定义配额 切换为 medium") {
			t.Fatalf("prompt missing custom quota:\n%s", out)
		}
	})

	t.Run("already target spec skips put", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		s := &specSetServer{currentSpec: "medium", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "medium", "--yes")
		if err != nil || !strings.Contains(out, "环境已是该规格套餐，未做修改") {
			t.Fatalf("err=%v out=%s", err, out)
		}
		if s.putCalls != 0 {
			t.Fatalf("put calls = %d, want 0", s.putCalls)
		}
		out, err = runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "medium", "--yes", "--json")
		if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"spec": "medium"`) {
			t.Fatalf("json err=%v out=%s", err, out)
		}
		if s.putCalls != 0 {
			t.Fatalf("put calls = %d, want 0", s.putCalls)
		}
	})

	t.Run("unknown spec rejected locally", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		s := &specSetServer{currentSpec: "small", quota: true}
		srv := httptest.NewServer(s.handler(t))
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "huge", "--yes")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "未找到规格套餐 huge") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if s.putCalls != 0 {
			t.Fatalf("put calls = %d, want 0", s.putCalls)
		}
	})

	t.Run("invalid spec name", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		_, err := runCloud(t, "http://127.0.0.1:1", "environment", "spec", "set", "proj/dev", "Bad_Name", "--yes")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "规格套餐名称") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}

func TestEnvSpecSetErrors(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		code     int
		contains []string
	}{
		{
			name:   "quota below usage dimensions",
			status: http.StatusConflict,
			body:   `{"code":"quota_below_usage","message":"目标配额低于环境当前已用量","details":{"dimensions":{"cpu_millicores":{"used":1500,"target":1000},"memory_bytes":{"used":3221225472,"target":2147483648}}},"request_id":"r1"}`,
			code:   exitConflict,
			contains: []string{
				"目标配额低于环境当前已用量：CPU（当前 1500 毫核 > 目标 1 核）；内存（当前 3 GiB > 目标 2 GiB）。请先缩减工作负载或删除多余 PVC 后再调整。",
				"quota_below_usage",
			},
		},
		{
			name:   "quota usage unavailable reason",
			status: http.StatusServiceUnavailable,
			body:   `{"code":"quota_usage_unavailable","message":"无法读取环境当前配额用量","details":{"reason":"upstream_timeout"},"request_id":"r1"}`,
			code:   exitFailure,
			contains: []string{
				"无法读取环境当前配额用量（原因：upstream_timeout），暂不能调整，请稍后重试",
				"quota_usage_unavailable",
			},
		},
		{
			name:     "environment immutable",
			status:   http.StatusConflict,
			body:     `{"code":"environment_immutable","message":"环境不可修改","request_id":"r1"}`,
			code:     exitConflict,
			contains: []string{"外部维护（已有 Namespace）环境不支持该操作", "environment_immutable"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cloudTestEnv(t)
			t.Setenv(envCloudToken, "slc_fixture")
			s := &specSetServer{currentSpec: "small", quota: true, putStatus: tc.status, putBody: tc.body}
			srv := httptest.NewServer(s.handler(t))
			defer srv.Close()
			_, err := runCloud(t, srv.URL, "environment", "spec", "set", "proj/dev", "medium", "--yes")
			if err == nil {
				t.Fatal("expected error")
			}
			if exitCodeOf(err) != tc.code {
				t.Fatalf("exit=%d want %d err=%v", exitCodeOf(err), tc.code, err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("err %q missing %q", err.Error(), want)
				}
			}
		})
	}
}

func TestEnvShowSpecCapabilities(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/alice/projects":
			fmt.Fprint(w, `{"projects":[],"clusters":[],"inventory":[],"capacity":[]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces/alice/projects/proj/environments/dev":
			fmt.Fprint(w, envDetailFixture("", true, true))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	out, err := runCloud(t, srv.URL, "environment", "show", "proj/dev")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "自定义配额") || !strings.Contains(out, "切换规格=是") {
		t.Fatalf("unexpected show output:\n%s", out)
	}
}
