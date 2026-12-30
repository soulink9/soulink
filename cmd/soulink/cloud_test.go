package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/auth"
)

func cloudTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(envCloudToken, "")
	t.Setenv(envCloudServer, "")
	t.Setenv(envTunnelToken, "")
	t.Setenv(envTunnelServer, "")
	t.Setenv("SOULINK_TOKEN", "")
	t.Setenv("SOULINK_SERVER", "")
}

func runCloud(t *testing.T, defaultBase string, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "soulink", SilenceErrors: true, SilenceUsage: true}
	addCloudCommands(root, nil, defaultBase)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// runCloudInput 与 runCloud 相同，但可指定标准输入内容（用于确认交互测试）。
func runCloudInput(t *testing.T, defaultBase, input string, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "soulink", SilenceErrors: true, SilenceUsage: true}
	addCloudCommands(root, nil, defaultBase)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(input))
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// runCloudContext 使用可取消的 context 执行命令（用于日志跟随中断测试）。
func runCloudContext(t *testing.T, ctx context.Context, defaultBase string, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "soulink", SilenceErrors: true, SilenceUsage: true}
	addCloudCommands(root, nil, defaultBase)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	return out.String(), err
}

// allowInteractiveStdin 让 confirmAction 在测试中按交互终端处理，读取指定输入。
func allowInteractiveStdin(t *testing.T) {
	t.Helper()
	old := stdinIsTerminal
	stdinIsTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { stdinIsTerminal = old })
}

func TestCloudKubeSessionAndKubeconfig(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	var kubeCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer slc_fixture" {
			t.Error("wrong credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":"alice"}`)
			} else {
				fmt.Fprint(w, `{"items":[{"name":"wk1","kind":"team"}],"next_cursor":null}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/v1/kube-sessions":
			kubeCalls.Add(1)
			var body struct{ Workspace, Project, Environment string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error("bad kube session body")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Project != "personal" || body.Environment != "default" || (body.Workspace != "alice" && body.Workspace != "wk1") {
				t.Errorf("unexpected kube session body: %+v", body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ns := "u-" + body.Workspace
			personal := body.Workspace == "alice"
			if !personal {
				ns = "e-" + body.Workspace + "-" + body.Project + "-" + body.Environment
			}
			fmt.Fprintf(w, `{"workspace":%q,"project":%q,"environment":%q,"personal_default":%v,"server":%q,"namespace":%q,"token":"slck_fixture","expiresAt":%q}`,
				body.Workspace, body.Project, body.Environment, personal, kubeBase+body.Workspace+"/"+body.Project+"/"+body.Environment, ns, time.Now().Add(10*time.Minute).UTC().Format(time.RFC3339))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	out, err := runCloud(t, srv.URL, "environment", "kubeconfig", "personal/default")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(out)) || strings.Contains(out, "slc_fixture") {
		t.Fatalf("unexpected kubeconfig output: %s", out)
	}
	var cfg struct {
		Clusters []struct {
			Cluster struct {
				Server string `json:"server"`
			} `json:"cluster"`
		} `json:"clusters"`
		Contexts []struct {
			Context struct {
				Namespace string `json:"namespace"`
			} `json:"context"`
		} `json:"contexts"`
		Users []struct {
			User struct {
				Exec struct {
					Command string   `json:"command"`
					Args    []string `json:"args"`
				} `json:"exec"`
			} `json:"user"`
		} `json:"users"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Clusters) != 1 || cfg.Clusters[0].Cluster.Server != kubeBase+"alice/personal/default" {
		t.Fatalf("unexpected cluster: %+v", cfg.Clusters)
	}
	if len(cfg.Contexts) != 1 || cfg.Contexts[0].Context.Namespace != "u-alice" {
		t.Fatalf("unexpected context: %+v", cfg.Contexts)
	}
	if len(cfg.Users) != 1 || cfg.Users[0].User.Exec.Command != "soulink" {
		t.Fatalf("unexpected exec: %+v", cfg.Users)
	}
	joined := strings.Join(cfg.Users[0].User.Exec.Args, " ")
	for _, want := range []string{
		"--workspace alice", "--project personal", "--environment default",
		"--cloud-server " + srv.URL,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("exec args %q missing %q", joined, want)
		}
	}

	// 指定团队空间时通过分页解析空间名称并请求对应环境。
	out, err = runCloud(t, srv.URL, "environment", "kubeconfig", "personal/default", "--workspace", "wk1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, kubeBase+"wk1/personal/default") || !strings.Contains(out, `"namespace": "e-wk1-personal-default"`) {
		t.Fatalf("unexpected team kubeconfig: %s", out)
	}

	// ExecCredential 插件使用同名凭据路径输出短期令牌。
	out, err = runCloud(t, srv.URL, "auth", "kube-token", "--workspace", "alice", "--project", "personal", "--environment", "default")
	if err != nil {
		t.Fatal(err)
	}
	var cred struct {
		Kind   string `json:"kind"`
		Status struct {
			Token          string `json:"token"`
			ExpirationTime string `json:"expirationTimestamp"`
		} `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &cred); err != nil || cred.Kind != "ExecCredential" || cred.Status.Token != "slck_fixture" || cred.Status.ExpirationTime == "" {
		t.Fatalf("unexpected ExecCredential: %s (%v)", out, err)
	}
	if strings.Contains(out, "slc_fixture") {
		t.Fatal("api token leaked into ExecCredential")
	}
	if kubeCalls.Load() != 3 {
		t.Fatalf("kube session calls = %d, want 3", kubeCalls.Load())
	}
}

func TestCloudCredentials(t *testing.T) {
	t.Run("explicit token invalid prefix does not fall back", func(t *testing.T) {
		cloudTestEnv(t)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		if err := auth.SaveSession(&auth.Session{
			Issuer: "https://auth.example.test", ClientID: "soulink-cli",
			AccessToken: "oidc-access", ExpiresAt: time.Now().Add(time.Hour), ServerCloud: srv.URL,
		}); err != nil {
			t.Fatal(err)
		}
		t.Setenv(envCloudToken, "bad-prefix")
		_, err := runCloud(t, srv.URL, "whoami")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "slc_") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if hits.Load() != 0 {
			t.Fatalf("server hits = %d, want 0", hits.Load())
		}
	})

	t.Run("explicit token failure does not use or refresh oidc session", func(t *testing.T) {
		cloudTestEnv(t)
		var hits, refreshes atomic.Int32
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			refreshes.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer provider.Close()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"unauthenticated","message":"Unauthorized","request_id":"r1"}`)
		}))
		defer srv.Close()
		if err := auth.SaveSession(&auth.Session{
			Issuer: "https://auth.example.test", ClientID: "soulink-cli",
			AccessToken: "oidc-access", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour),
			RefreshEndpoint: provider.URL, ServerCloud: srv.URL,
		}); err != nil {
			t.Fatal(err)
		}
		t.Setenv(envCloudToken, "slc_bad")
		_, err := runCloud(t, srv.URL, "whoami")
		if err == nil || exitCodeOf(err) != exitAuth || !strings.Contains(err.Error(), "未认证") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if hits.Load() != 1 || refreshes.Load() != 0 {
			t.Fatalf("hits=%d refreshes=%d", hits.Load(), refreshes.Load())
		}
	})

	t.Run("cross origin session is rejected before request", func(t *testing.T) {
		cloudTestEnv(t)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		defer srv.Close()
		if err := auth.SaveSession(&auth.Session{
			Issuer: "https://auth.example.test", ClientID: "soulink-cli",
			AccessToken: "oidc-access", ExpiresAt: time.Now().Add(time.Hour), ServerCloud: "https://other.example.invalid",
		}); err != nil {
			t.Fatal(err)
		}
		_, err := runCloud(t, srv.URL, "whoami", "--cloud-server", srv.URL)
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "不一致") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if hits.Load() != 0 {
			t.Fatalf("server hits = %d, want 0", hits.Load())
		}
	})

	t.Run("flag overrides env and matches session", func(t *testing.T) {
		cloudTestEnv(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer oidc-access" {
				t.Errorf("authorization = %q", r.Header.Get("Authorization"))
			}
			fmt.Fprint(w, `{"id":"u1","display_name":"jason","created_at":"2026-01-01T00:00:00Z"}`)
		}))
		defer srv.Close()
		if err := auth.SaveSession(&auth.Session{
			Issuer: "https://auth.example.test", ClientID: "soulink-cli",
			AccessToken: "oidc-access", ExpiresAt: time.Now().Add(time.Hour), ServerCloud: srv.URL,
		}); err != nil {
			t.Fatal(err)
		}
		t.Setenv(envCloudServer, "https://wrong.example.invalid")
		out, err := runCloud(t, "https://default.example.invalid", "whoami", "--cloud-server", srv.URL)
		if err != nil || !strings.Contains(out, "jason") {
			t.Fatalf("err=%v out=%s", err, out)
		}
	})

	t.Run("no credentials", func(t *testing.T) {
		cloudTestEnv(t)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "environment", "list")
		if err == nil || exitCodeOf(err) != exitAuth || !strings.Contains(err.Error(), "未登录") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if hits.Load() != 0 {
			t.Fatalf("server hits = %d, want 0", hits.Load())
		}
	})
}

func TestCloudOIDCRefreshOnce(t *testing.T) {
	cloudTestEnv(t)
	var hits, refreshes atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		_ = r.ParseForm()
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("refresh_token") != "refresh-1" || r.FormValue("client_id") != "soulink-cli" {
			t.Errorf("unexpected refresh form: %v", r.Form)
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"new-access","refresh_token":"refresh-2","expires_in":3600}`)
	}))
	defer provider.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.Header.Get("Authorization") {
		case "Bearer old-access":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"unauthenticated","message":"Unauthorized","request_id":"r1"}`)
		case "Bearer new-access":
			fmt.Fprint(w, `{"id":"u1","display_name":"jason","email":"j@example.com","created_at":"2026-01-01T00:00:00Z"}`)
		default:
			t.Errorf("unexpected authorization: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	if err := auth.SaveSession(&auth.Session{
		Issuer: "https://auth.example.test", ClientID: "soulink-cli",
		AccessToken: "old-access", RefreshToken: "refresh-1", ExpiresAt: time.Now().Add(time.Hour),
		RefreshEndpoint: provider.URL + "/refresh", ServerCloud: srv.URL,
	}); err != nil {
		t.Fatal(err)
	}
	out, err := runCloud(t, srv.URL, "whoami")
	if err != nil || !strings.Contains(out, "jason") {
		t.Fatalf("err=%v out=%s", err, out)
	}
	if hits.Load() != 2 || refreshes.Load() != 1 {
		t.Fatalf("hits=%d refreshes=%d, want 2/1", hits.Load(), refreshes.Load())
	}
	cur, err := auth.LoadCurrent()
	if err != nil || cur == nil || cur.AccessToken != "new-access" || cur.RefreshToken != "refresh-2" {
		t.Fatalf("refreshed session not saved: %+v err=%v", cur, err)
	}

	// 重试后仍 401 时不再继续刷新或重试。
	t.Run("persistent 401 stops after one retry", func(t *testing.T) {
		cloudTestEnv(t)
		var retryHits, retryRefreshes atomic.Int32
		p2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			retryRefreshes.Add(1)
			fmt.Fprint(w, `{"access_token":"another-access","refresh_token":"refresh-3","expires_in":3600}`)
		}))
		defer p2.Close()
		s2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			retryHits.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"unauthenticated","message":"Unauthorized","request_id":"r1"}`)
		}))
		defer s2.Close()
		if err := auth.SaveSession(&auth.Session{
			Issuer: "https://auth.example.test", ClientID: "soulink-cli",
			AccessToken: "old-access", RefreshToken: "refresh-1", ExpiresAt: time.Now().Add(time.Hour),
			RefreshEndpoint: p2.URL, ServerCloud: s2.URL,
		}); err != nil {
			t.Fatal(err)
		}
		_, err := runCloud(t, s2.URL, "whoami")
		if err == nil || exitCodeOf(err) != exitAuth {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if retryHits.Load() != 2 || retryRefreshes.Load() != 1 {
			t.Fatalf("hits=%d refreshes=%d, want 2/1", retryHits.Load(), retryRefreshes.Load())
		}
	})
}

func TestCloudErrorMappingAndExitCodes(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		code   int
		want   string
	}{
		{403, `{"code":"forbidden","message":"Forbidden","request_id":"r"}`, exitAuth, "权限"},
		{404, `{"code":"not_found","message":"Not Found","request_id":"r"}`, exitConflict, "未找到"},
		{401, `{"code":"unauthenticated","message":"Unauthorized","request_id":"r"}`, exitAuth, "未认证"},
		{500, `{"code":"internal_error","message":"Internal Server Error","request_id":"r"}`, exitFailure, "内部错误"},
		{429, `{"code":"token_limit","message":"Too Many Requests","request_id":"r"}`, exitFailure, "上限"},
	} {
		t.Run(fmt.Sprintf("status %d", tc.status), func(t *testing.T) {
			cloudTestEnv(t)
			t.Setenv(envCloudToken, "slc_fixture")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			_, err := runCloud(t, srv.URL, "whoami")
			if err == nil || exitCodeOf(err) != tc.code || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v code=%d want code=%d msg=%q", err, exitCodeOf(err), tc.code, tc.want)
			}
		})
	}

	t.Run("project not empty conflict", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_fixture")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/workspaces":
				fmt.Fprint(w, `{"items":[{"name":"alice","kind":"personal"}],"next_cursor":null}`)
			case r.Method == http.MethodDelete && r.URL.Path == "/v1/workspaces/alice/projects/proj":
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"code":"project_not_empty","message":"Conflict","request_id":"r"}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()
		_, err := runCloud(t, srv.URL, "project", "delete", "proj", "--workspace", "alice", "--yes")
		if err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "项目内仍有未删除的环境") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
	})
}

func TestKubeSessionValidation(t *testing.T) {
	cloudTestEnv(t)
	t.Setenv(envCloudToken, "slc_fixture")
	type resp struct {
		Workspace       string `json:"workspace"`
		Project         string `json:"project"`
		Environment     string `json:"environment"`
		PersonalDefault bool   `json:"personal_default"`
		Server          string `json:"server"`
		Namespace       string `json:"namespace"`
		Token           string `json:"token"`
		ExpiresAt       string `json:"expiresAt"`
	}
	base := func() resp {
		return resp{
			Workspace: "alice", Project: "personal", Environment: "default", PersonalDefault: true,
			Server: kubeBase + "alice/personal/default", Namespace: "u-alice", Token: "slck_fixture",
			ExpiresAt: time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
		}
	}
	cases := []struct {
		name   string
		mutate func(*resp)
	}{
		{"workspace mismatch", func(r *resp) { r.Workspace = "bob" }},
		{"project mismatch", func(r *resp) { r.Project = "other" }},
		{"environment mismatch", func(r *resp) { r.Environment = "other" }},
		{"server mismatch", func(r *resp) { r.Server = "https://other.example/e/alice/personal/default" }},
		{"invalid namespace", func(r *resp) { r.Namespace = "Bad_NS" }},
		{"invalid token prefix", func(r *resp) { r.Token = "bad_token" }},
		{"expired", func(r *resp) { r.ExpiresAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := base()
			tc.mutate(&body)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(body)
			}))
			defer srv.Close()
			_, err := runCloud(t, srv.URL, "auth", "kube-token", "--workspace", "alice", "--project", "personal", "--environment", "default")
			if err == nil || !strings.Contains(err.Error(), "凭据") {
				t.Fatalf("err=%v", err)
			}
		})
	}
}
