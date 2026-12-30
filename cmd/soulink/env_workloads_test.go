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

func newWorkloadTestServer(t *testing.T, s *workloadServer) *httptest.Server {
	t.Helper()
	return httptest.NewServer(s.handler(t))
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

type workloadServer struct {
	mu       sync.Mutex
	status   int
	errBody  string
	action   string
	target   string
	body     map[string]any
	requests []string
}

func (s *workloadServer) handler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces" {
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
			return
		}
		s.mu.Lock()
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			s.body = body
			s.target = r.URL.Path
			if r.URL.Query().Get("x") != "" {
				t.Logf("unexpected query: %v", r.URL.RawQuery)
			}
			status := s.status
			errBody := s.errBody
			s.mu.Unlock()
			if status == 0 {
				status = http.StatusNoContent
			}
			w.WriteHeader(status)
			if errBody != "" {
				fmt.Fprint(w, errBody)
			}
			return
		}
		s.mu.Unlock()
		t.Errorf("unexpected %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *workloadServer) postCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, req := range s.requests {
		if len(req) >= 4 && req[:4] == "POST" {
			n++
		}
	}
	return n
}

func TestEnvRestart(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")

	t.Run("non-interactive requires yes", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "restart", "proj/dev", "deployment/web")
		if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), "--yes") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if s.postCount() != 0 {
			t.Fatalf("post calls = %d", s.postCount())
		}
	})

	t.Run("interactive reject", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		allowInteractiveStdin(t)
		out, err := runCloudInput(t, srv.URL, "n\n", "environment", "restart", "proj/dev", "deployment/web")
		if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), "已取消") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if !contains(out, "将滚动重启 deployment/web（proj/dev），确认继续？[y/N] ") {
			t.Fatalf("prompt missing:\n%s", out)
		}
		if s.postCount() != 0 {
			t.Fatalf("post calls = %d", s.postCount())
		}
	})

	t.Run("deployment restart success", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "restart", "proj/dev", "deployment/web", "--yes")
		if err != nil {
			t.Fatal(err)
		}
		if !contains(out, "已提交重启：deployment/web（proj/dev）") {
			t.Fatalf("unexpected out: %s", out)
		}
		if s.target != "/v1/workspaces/alice/projects/proj/environments/dev/deployments/web/restart" || s.postCount() != 1 {
			t.Fatalf("target=%q calls=%d", s.target, s.postCount())
		}
	})

	t.Run("statefulset restart json", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "restart", "proj/dev", "statefulset/db", "--yes", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			OK     bool   `json:"ok"`
			Action string `json:"action"`
			Kind   string `json:"kind"`
			Name   string `json:"name"`
			Target string `json:"target"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if !got.OK || got.Action != "restart" || got.Kind != "statefulset" || got.Name != "db" || got.Target != "proj/dev" {
			t.Fatalf("unexpected json: %+v", got)
		}
		if s.target != "/v1/workspaces/alice/projects/proj/environments/dev/statefulsets/db/restart" {
			t.Fatalf("target=%q", s.target)
		}
	})

	t.Run("invalid targets", func(t *testing.T) {
		for _, target := range []string{"pod/web", "deployments/web", "deployment/", "deployment", "deployment/a b", "deployment/" + strings.Repeat("a", 254)} {
			_, err := runCloud(t, "http://127.0.0.1:1", "environment", "restart", "proj/dev", target, "--yes")
			if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), "deployment/<名称>") {
				t.Fatalf("target=%q err=%v code=%d", target, err, exitCodeOf(err))
			}
		}
	})

	t.Run("forbidden has role suffix", func(t *testing.T) {
		s := &workloadServer{status: http.StatusForbidden, errBody: `{"code":"forbidden","message":"Forbidden","request_id":"r1"}`}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "restart", "proj/dev", "deployment/web", "--yes")
		if err == nil || exitCodeOf(err) != exitAuth {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		for _, want := range []string{"当前账号没有执行该操作的权限", "重启仅 Editor 及以上角色可用", "forbidden", "HTTP 403"} {
			if !contains(err.Error(), want) {
				t.Fatalf("err %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("not found", func(t *testing.T) {
		s := &workloadServer{status: http.StatusNotFound, errBody: `{"code":"not_found","message":"Not Found","request_id":"r1"}`}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "restart", "proj/dev", "deployment/missing", "--yes")
		if err == nil || exitCodeOf(err) != exitConflict || !contains(err.Error(), "未找到") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}

func TestEnvScale(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")

	t.Run("replicas required and bounded", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"environment", "scale", "proj/dev", "deployment/web", "--yes"}, "replicas"},
			{[]string{"environment", "scale", "proj/dev", "deployment/web", "--replicas=-1", "--yes"}, "0 到 100"},
			{[]string{"environment", "scale", "proj/dev", "deployment/web", "--replicas=101", "--yes"}, "0 到 100"},
		} {
			_, err := runCloud(t, "http://127.0.0.1:1", tc.args...)
			if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), tc.want) {
				t.Fatalf("args=%v err=%v code=%d", tc.args, err, exitCodeOf(err))
			}
		}
	})

	t.Run("non-interactive requires yes and prompt", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "scale", "proj/dev", "deployment/web", "--replicas", "3")
		if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), "--yes") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		allowInteractiveStdin(t)
		out, err := runCloudInput(t, srv.URL, "n\n", "environment", "scale", "proj/dev", "deployment/web", "--replicas=3")
		if err == nil || exitCodeOf(err) != exitUsage || !contains(err.Error(), "已取消") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if !contains(out, "将 deployment/web（proj/dev）的副本数调整为 3，确认继续？[y/N] ") {
			t.Fatalf("prompt missing:\n%s", out)
		}
		if s.postCount() != 0 {
			t.Fatalf("post calls = %d", s.postCount())
		}
	})

	t.Run("scale success and boundaries", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "scale", "proj/dev", "deployment/web", "--replicas", "3", "--yes")
		if err != nil {
			t.Fatal(err)
		}
		if !contains(out, "已将 deployment/web（proj/dev）的副本数调整为 3") {
			t.Fatalf("unexpected out: %s", out)
		}
		if s.target != "/v1/workspaces/alice/projects/proj/environments/dev/deployments/web/scale" {
			t.Fatalf("target=%q", s.target)
		}
		if got, ok := s.body["replicas"].(float64); !ok || int(got) != 3 {
			t.Fatalf("body = %v", s.body)
		}
		for _, n := range []string{"0", "100"} {
			if _, err := runCloud(t, srv.URL, "environment", "scale", "proj/dev", "deployment/web", "--replicas", n, "--yes"); err != nil {
				t.Fatalf("replicas=%s err=%v", n, err)
			}
			if got, ok := s.body["replicas"].(float64); !ok || fmt.Sprint(int(got)) != n {
				t.Fatalf("replicas=%s body=%v", n, s.body)
			}
		}
	})

	t.Run("statefulset scale json", func(t *testing.T) {
		s := &workloadServer{}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "scale", "proj/dev", "statefulset/db", "--replicas", "2", "--yes", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			OK       bool   `json:"ok"`
			Action   string `json:"action"`
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			Replicas int    `json:"replicas"`
			Target   string `json:"target"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if !got.OK || got.Action != "scale" || got.Kind != "statefulset" || got.Name != "db" || got.Replicas != 2 || got.Target != "proj/dev" {
			t.Fatalf("unexpected json: %+v", got)
		}
		if s.target != "/v1/workspaces/alice/projects/proj/environments/dev/statefulsets/db/scale" {
			t.Fatalf("target=%q", s.target)
		}
	})

	t.Run("forbidden and not found", func(t *testing.T) {
		s := &workloadServer{status: http.StatusForbidden, errBody: `{"code":"forbidden","message":"Forbidden","request_id":"r1"}`}
		srv := newWorkloadTestServer(t, s)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "scale", "proj/dev", "deployment/web", "--replicas", "3", "--yes")
		if err == nil || exitCodeOf(err) != exitAuth || !contains(err.Error(), "扩缩容仅 Editor 及以上角色可用") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		s.mu.Lock()
		s.status = http.StatusNotFound
		s.errBody = `{"code":"not_found","message":"Not Found","request_id":"r1"}`
		s.mu.Unlock()
		_, err = runCloud(t, srv.URL, "environment", "scale", "proj/dev", "deployment/web", "--replicas", "3", "--yes")
		if err == nil || exitCodeOf(err) != exitConflict || !contains(err.Error(), "未找到") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}
