package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func observeTestServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces" {
			fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
			return
		}
		handler(w, r)
	}))
}

func TestEnvPods(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	podsJSON := `{"items":[` +
		`{"name":"web-1","phase":"Running","created_at":"2026-12-20T08:00:00Z","containers":[{"name":"app","image":"nginx","ready":true,"restart_count":0,"state":"running"}]},` +
		`{"name":"web-2","phase":"Pending","created_at":"2026-12-20T08:05:00Z","containers":[{"name":"init","ready":false,"restart_count":1,"state":"terminated","reason":"Error"},{"name":"app","ready":false,"restart_count":2,"state":"waiting","reason":"CrashLoopBackOff"}]}` +
		`],"observed_at":"2026-12-20T08:10:00Z","truncated":true}`
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/workspaces/alice/projects/proj/environments/dev/pods" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, podsJSON)
	})
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "pods", "proj/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Pod", "阶段", "就绪", "重启", "容器状态", "创建时间",
		"web-1", "Running", "1/1", "web-2", "Pending", "0/2",
		"init:terminated(Error)", "app:waiting(CrashLoopBackOff)", "，",
		"结果已截断（服务端返回上限），可用 --json 查看完整字段。",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("out missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "slc_fixture") {
		t.Fatalf("token leaked:\n%s", out)
	}

	out, err = runCloud(t, srv.URL, "environment", "pods", "proj/dev", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"truncated": true`) || !strings.Contains(out, `"name": "web-2"`) {
		t.Fatalf("unexpected json: %s", out)
	}
}

func TestEnvPodsEmpty(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z"}`)
	})
	defer srv.Close()
	out, err := runCloud(t, srv.URL, "environment", "pods", "proj/dev")
	if err != nil || !strings.Contains(out, "该环境没有 Pod。") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestEnvEvents(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var gotQuery url.Values
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/workspaces/alice/projects/proj/environments/dev/events" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotQuery = r.URL.Query()
		fmt.Fprint(w, `{"items":[{"type":"Warning","reason":"BackOff","message":"first line\nsecond line","object_kind":"Pod","object_name":"web-1","count":3,"last_at":"2026-12-20T08:10:00Z"}],"observed_at":"2026-12-20T08:10:00Z","truncated":false}`)
	})
	defer srv.Close()
	out, err := runCloud(t, srv.URL, "environment", "events", "proj/dev", "--kind", "Pod", "--name", "web-1", "--limit", "50")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("object_kind") != "Pod" || gotQuery.Get("object_name") != "web-1" || gotQuery.Get("limit") != "50" {
		t.Fatalf("query = %v", gotQuery)
	}
	for _, want := range []string{"最近发生", "类型", "原因", "对象", "次数", "消息", "Warning", "BackOff", "Pod/web-1", "3", "first line second line"} {
		if !strings.Contains(out, want) {
			t.Fatalf("out missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "first line\nsecond line") {
		t.Fatalf("message should be single line:\n%s", out)
	}
}

func TestEnvEventsValidationAndEmpty(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z","truncated":false}`)
	})
	defer srv.Close()

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"environment", "events", "proj/dev", "--kind", "pod"}, "--kind"},
		{[]string{"environment", "events", "proj/dev", "--kind", "Job"}, "--kind"},
		{[]string{"environment", "events", "proj/dev", "--limit", "0"}, "--limit"},
		{[]string{"environment", "events", "proj/dev", "--limit", "201"}, "--limit"},
		{[]string{"environment", "events", "proj/dev", "--name", strings.Repeat("a", 254)}, "--name"},
	} {
		_, err := runCloud(t, srv.URL, tc.args...)
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("args=%v err=%v code=%d", tc.args, err, exitCodeOf(err))
		}
	}

	out, err := runCloud(t, srv.URL, "environment", "events", "proj/dev")
	if err != nil || !strings.Contains(out, "该环境没有最近事件。") {
		t.Fatalf("err=%v out=%s", err, out)
	}
}

func TestEnvStorage(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var envCalls atomic.Int32
	pvcsJSON := `{"items":[` +
		`{"name":"pvc-1","phase":"Bound","storage_class_name":"local-path","requested_bytes":5368709120,"capacity_bytes":5368709120,"access_modes":["ReadWriteOnce"],"created_at":"2026-12-20T08:00:00Z"},` +
		`{"name":"pvc-2","phase":"Pending","storage_class_name":"","requested_bytes":1073741824,"access_modes":["ReadWriteMany","ReadOnlyMany"],"created_at":"2026-12-20T08:05:00Z"}` +
		`],"observed_at":"2026-12-20T08:10:00Z","total_requested_bytes":6442450944}`
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workspaces/alice/projects/proj/environments/dev/pvcs":
			fmt.Fprint(w, pvcsJSON)
		case "/v1/workspaces/alice/projects/proj/environments/dev":
			envCalls.Add(1)
			fmt.Fprint(w, envDetailFixture("small", true, true))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "storage", "proj/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"PVC", "状态", "StorageClass", "申请容量", "实际容量", "访问模式", "创建时间",
		"pvc-1", "Bound", "local-path", "5 GiB", "RWO",
		"pvc-2", "Pending", "-", "RWX,ROX",
		"合计申请 6 GiB / 环境持久存储配额 5 GiB（已超出）",
		"提醒：PVC 申请合计已超过环境持久存储配额",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("out missing %q:\n%s", want, out)
		}
	}
	if envCalls.Load() != 1 {
		t.Fatalf("env calls = %d, want 1", envCalls.Load())
	}

	envCalls.Store(0)
	out, err = runCloud(t, srv.URL, "environment", "storage", "proj/dev", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"total_requested_bytes": 6442450944`) || strings.Contains(out, "环境持久存储配额") {
		t.Fatalf("unexpected json: %s", out)
	}
	if envCalls.Load() != 0 {
		t.Fatalf("json mode should not fetch env detail, calls = %d", envCalls.Load())
	}
}

func TestEnvStorageWithoutQuotaAndEmpty(t *testing.T) {
	t.Run("quota unavailable falls back to total", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/workspaces/alice/projects/proj/environments/dev/pvcs":
				fmt.Fprint(w, `{"items":[{"name":"pvc-1","phase":"Bound","storage_class_name":"local-path","requested_bytes":1073741824,"capacity_bytes":1073741824,"access_modes":["ReadWriteOnce"],"created_at":"2026-12-20T08:00:00Z"}],"observed_at":"2026-12-20T08:10:00Z","total_requested_bytes":1073741824}`)
			case "/v1/workspaces/alice/projects/proj/environments/dev":
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"code":"not_found","message":"Not Found","request_id":"r1"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "storage", "proj/dev")
		if err != nil || !strings.Contains(out, "合计申请 1 GiB") || strings.Contains(out, "环境持久存储配额") {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})

	t.Run("empty", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z","total_requested_bytes":0}`)
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "storage", "proj/dev")
		if err != nil || !strings.Contains(out, "该环境没有持久卷声明（PVC）。") {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})
}

func TestEnvWorkloads(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var depCalls, stsCalls, svcCalls atomic.Int32
	depJSON := `{"items":[{"name":"web","desired_replicas":1,"ready_replicas":1,"available_replicas":1,"images":["nginx:1.25"],"created_at":"2026-12-20T08:00:00Z"}],"observed_at":"2026-12-20T08:10:00Z","truncated":false}`
	stsJSON := `{"items":[{"name":"db","desired_replicas":1,"ready_replicas":1,"current_replicas":1,"images":["postgres:16"],"created_at":"2026-12-20T08:00:00Z"}],"observed_at":"2026-12-20T08:10:00Z","truncated":false}`
	svcJSON := `{"items":[{"name":"web","type":"ClusterIP","ports":[{"name":"http","port":80,"target_port":"8080","protocol":"TCP"},{"name":"https","port":443,"target_port":"https","protocol":"TCP"}],"created_at":"2026-12-20T08:00:00Z"}],"observed_at":"2026-12-20T08:10:00Z","truncated":false}`
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/workspaces/alice/projects/proj/environments/dev/deployments":
			depCalls.Add(1)
			fmt.Fprint(w, depJSON)
		case "/v1/workspaces/alice/projects/proj/environments/dev/statefulsets":
			stsCalls.Add(1)
			fmt.Fprint(w, stsJSON)
		case "/v1/workspaces/alice/projects/proj/environments/dev/services":
			svcCalls.Add(1)
			fmt.Fprint(w, svcJSON)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "workloads", "proj/dev")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Deployment", "名称", "副本（期望/就绪/可用）", "镜像", "创建时间", "web", "1/1/1", "nginx:1.25",
		"StatefulSet", "副本（期望/就绪/当前）", "db", "postgres:16",
		"Service", "类型", "端口", "ClusterIP", "80→8080/TCP,443→https/TCP",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("out missing %q:\n%s", want, out)
		}
	}
	if depCalls.Load() != 1 || stsCalls.Load() != 1 || svcCalls.Load() != 1 {
		t.Fatalf("calls dep=%d sts=%d svc=%d", depCalls.Load(), stsCalls.Load(), svcCalls.Load())
	}

	depCalls.Store(0)
	stsCalls.Store(0)
	svcCalls.Store(0)
	out, err = runCloud(t, srv.URL, "environment", "workloads", "proj/dev", "--type", "services")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "80→8080/TCP") || strings.Contains(out, "Deployment") {
		t.Fatalf("unexpected services output:\n%s", out)
	}
	if depCalls.Load() != 0 || stsCalls.Load() != 0 || svcCalls.Load() != 1 {
		t.Fatalf("calls dep=%d sts=%d svc=%d", depCalls.Load(), stsCalls.Load(), svcCalls.Load())
	}

	depCalls.Store(0)
	stsCalls.Store(0)
	svcCalls.Store(0)
	out, err = runCloud(t, srv.URL, "environment", "workloads", "proj/dev", "--type", "deployments", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"desired_replicas": 1`) || strings.Contains(out, `"deployments"`) {
		t.Fatalf("unexpected single type json: %s", out)
	}
	if depCalls.Load() != 1 || stsCalls.Load() != 0 || svcCalls.Load() != 0 {
		t.Fatalf("calls dep=%d sts=%d svc=%d", depCalls.Load(), stsCalls.Load(), svcCalls.Load())
	}

	out, err = runCloud(t, srv.URL, "environment", "workloads", "proj/dev", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var bundle map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &bundle); err != nil {
		t.Fatalf("invalid bundle json: %v\n%s", err, out)
	}
	for _, key := range []string{"deployments", "statefulsets", "services"} {
		if _, ok := bundle[key]; !ok {
			t.Fatalf("bundle missing %q: %s", key, out)
		}
	}
	if !strings.Contains(string(bundle["deployments"]), `"name": "web"`) {
		t.Fatalf("unexpected deployments raw: %s", bundle["deployments"])
	}

	_, err = runCloud(t, srv.URL, "environment", "workloads", "proj/dev", "--type", "pods")
	if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--type") {
		t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
	}
}

func TestEnvWorkloadsEmptyAndTruncated(t *testing.T) {
	t.Run("all empty sections", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z"}`)
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "workloads", "proj/dev")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Deployment\n无", "StatefulSet\n无", "Service\n无"} {
			if !strings.Contains(out, want) {
				t.Fatalf("out missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("single empty and truncated footer", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/workspaces/alice/projects/proj/environments/dev/deployments":
				fmt.Fprint(w, `{"items":[{"name":"web","desired_replicas":1,"ready_replicas":0,"available_replicas":0,"images":["nginx"],"created_at":"2026-12-20T08:00:00Z"}],"observed_at":"2026-12-20T08:10:00Z","truncated":true}`)
			case "/v1/workspaces/alice/projects/proj/environments/dev/statefulsets":
				fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z"}`)
			default:
				fmt.Fprint(w, `{"items":[],"observed_at":"2026-12-20T08:10:00Z"}`)
			}
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "workloads", "proj/dev")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(out, "结果已截断") != 1 {
			t.Fatalf("truncated note should appear once:\n%s", out)
		}
		out, err = runCloud(t, srv.URL, "environment", "workloads", "proj/dev", "--type", "services")
		if err != nil || !strings.Contains(out, "该环境没有 Service。") {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})
}

func TestEnvLogsSnapshot(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var gotQuery url.Values
	srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/workspaces/alice/projects/proj/environments/dev/pods/web-1/logs" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotQuery = r.URL.Query()
		fmt.Fprint(w, `{"container":"app","previous":true,"lines":["line1","","line3"],"truncated":true,"observed_at":"2026-12-20T08:10:00Z"}`)
	})
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "-c", "app", "--previous", "--tail", "50")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("tail_lines") != "50" || gotQuery.Get("container") != "app" || gotQuery.Get("previous") != "true" || gotQuery.Get("follow") != "" {
		t.Fatalf("query = %v", gotQuery)
	}
	if !strings.Contains(out, "line1\n\nline3\n") {
		t.Fatalf("unexpected lines output: %q", out)
	}
	if !strings.Contains(out, "日志已截断，仅显示末尾 3 行（--tail 最大 1000）") {
		t.Fatalf("missing truncated note: %q", out)
	}

	out, err = runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"truncated": true`) || !strings.Contains(out, `"previous": true`) {
		t.Fatalf("unexpected json: %s", out)
	}
}

func TestEnvLogsValidationAndErrors(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"environment", "logs", "proj/dev", "web-1", "--tail", "0"}, "--tail"},
		{[]string{"environment", "logs", "proj/dev", "web-1", "--tail", "1001"}, "--tail"},
		{[]string{"environment", "logs", "proj/dev", "web-1", "--follow", "--json"}, "--follow"},
		{[]string{"environment", "logs", "proj/dev", "web-1", "--previous", "--follow"}, "--previous"},
		{[]string{"environment", "logs", "proj/dev", "bad/name"}, "Pod 名称"},
	} {
		_, err := runCloud(t, "http://127.0.0.1:1", tc.args...)
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("args=%v err=%v code=%d", tc.args, err, exitCodeOf(err))
		}
	}

	t.Run("multi container hint", func(t *testing.T) {
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"code":"invalid_request","message":"该 Pod 包含多个容器，请指定容器名称","request_id":"r1"}`)
		})
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "多个容器") || !strings.Contains(err.Error(), "-c 指定容器") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})

	t.Run("previous log not available", func(t *testing.T) {
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"code":"log_not_available","message":"该容器没有上一次终止的日志","request_id":"r1"}`)
		})
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--previous")
		if err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "没有上一次终止的日志") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}

func sseServer(t *testing.T, frames string, check func(*http.Request)) *httptest.Server {
	t.Helper()
	return observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, frames)
		if flusher != nil {
			flusher.Flush()
		}
	})
}

func TestEnvLogsFollow(t *testing.T) {
	t.Run("lines heartbeat and end", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		var gotQuery url.Values
		frames := ": ping\n\n" +
			"event: ready\ndata: {\"container\":\"app\",\"previous\":false}\n\n" +
			"event: line\ndata: {\"line\":\"hello\"}\n\n" +
			": ping\n\n" +
			"event: line\ndata: {\"line\":\"world\"}\n\n" +
			"event: end\ndata: {}\n\n"
		srv := sseServer(t, frames, func(r *http.Request) {
			gotQuery = r.URL.Query()
			if r.Header.Get("Accept") != "text/event-stream" {
				t.Errorf("accept = %q", r.Header.Get("Accept"))
			}
		})
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "-c", "app", "--follow", "--tail", "10")
		if err != nil {
			t.Fatalf("err=%v out=%q", err, out)
		}
		if out != "hello\nworld\n" {
			t.Fatalf("follow output = %q", out)
		}
		if gotQuery.Get("follow") != "true" || gotQuery.Get("container") != "app" || gotQuery.Get("tail_lines") != "10" {
			t.Fatalf("query = %v", gotQuery)
		}
	})

	t.Run("stream expired exits zero", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		frames := "event: ready\ndata: {\"container\":\"app\"}\n\n" +
			"event: error\ndata: {\"code\":\"stream_expired\",\"message\":\"日志流已达到最长持续时间，请重新连接\",\"request_id\":\"r1\"}\n\n"
		srv := sseServer(t, frames, nil)
		defer srv.Close()
		out, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--follow")
		if err != nil {
			t.Fatalf("err=%v out=%q", err, out)
		}
		if !strings.Contains(out, "日志跟随已达单路时长上限，已结束；如需继续请重新执行。") {
			t.Fatalf("missing expiry note: %q", out)
		}
	})

	t.Run("error event maps exit code", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		frames := "event: ready\ndata: {}\n\n" +
			"event: error\ndata: {\"code\":\"environment_not_ready\",\"message\":\"环境尚未就绪，无法读取资源\",\"request_id\":\"r1\"}\n\n"
		srv := sseServer(t, frames, nil)
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--follow")
		if err == nil || exitCodeOf(err) != exitConflict {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		for _, want := range []string{"环境尚未就绪", "environment_not_ready", "HTTP 409"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("err %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("http error before stream", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"code":"forbidden","message":"Forbidden","request_id":"r1"}`)
		})
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--follow")
		if err == nil || exitCodeOf(err) != exitAuth || !strings.Contains(err.Error(), "权限") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})

	t.Run("too many streams", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"code":"too_many_streams","message":"日志流连接数已达上限","request_id":"r1"}`)
		})
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "logs", "proj/dev", "web-1", "--follow")
		if err == nil || exitCodeOf(err) != exitFailure || !strings.Contains(err.Error(), "日志流连接数已达上限") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})

	t.Run("context cancel stops follow", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		started := make(chan struct{})
		var once = make(chan struct{})
		srv := observeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, "event: ready\ndata: {}\n\nevent: line\ndata: {\"line\":\"before\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			close(started)
			<-r.Context().Done()
			close(once)
		})
		defer srv.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			<-started
			time.Sleep(50 * time.Millisecond)
			cancel()
		}()
		type result struct {
			out string
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := runCloudContext(t, ctx, srv.URL, "environment", "logs", "proj/dev", "web-1", "--follow")
			done <- result{out, err}
		}()
		select {
		case res := <-done:
			if res.err != nil {
				t.Fatalf("cancelled follow should exit cleanly, err=%v", res.err)
			}
			if !strings.Contains(res.out, "before") {
				t.Fatalf("expected line before cancel, out=%q", res.out)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("follow did not stop after context cancel")
		}
		select {
		case <-once:
		case <-time.After(2 * time.Second):
			t.Fatal("server request was not cancelled")
		}
	})
}
