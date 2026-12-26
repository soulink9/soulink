package main

import (
	"os"
	"testing"

	"github.com/soulink9/soulink/client"
	"github.com/soulink9/soulink/internal/auth"
	"github.com/soulink9/soulink/internal/config"
)

// isolateEnv 把两个 env 覆盖层置空，避免宿主机环境污染用例。
func isolateEnv(t *testing.T) {
	t.Helper()
	t.Setenv(envTunnelServer, "")
	t.Setenv(envTunnelToken, "")
	t.Setenv(envServer, "")
	t.Setenv(envToken, "")
	t.Setenv(envCloudServer, "")
	t.Setenv(envCloudToken, "")
}

// TestResolveDefaultsPrecedence 校验 flag > env > 配置文件 > 内置默认 的取值顺序。
func TestResolveDefaultsPrecedence(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir())
	if err := config.Save(&config.Config{Server: "https://cfg.example.com", Token: "cfg-token"}); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	cases := []struct {
		name       string
		opts       client.Options
		envServer  string
		envToken   string
		wantServer string
		wantToken  string
	}{
		{
			name:       "flag 优先于一切",
			opts:       client.Options{Server: "https://flag.example.com", Token: "flag-token"},
			envServer:  "https://env.example.com",
			envToken:   "env-token",
			wantServer: "https://flag.example.com",
			wantToken:  "flag-token",
		},
		{
			name:       "env 优先于配置文件",
			envServer:  "https://env.example.com",
			envToken:   "env-token",
			wantServer: "https://env.example.com",
			wantToken:  "env-token",
		},
		{
			name:       "无 flag 无 env 时回落配置文件",
			wantServer: "https://cfg.example.com",
			wantToken:  "cfg-token",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envServer, tc.envServer)
			t.Setenv(envToken, tc.envToken)
			opts := tc.opts
			if err := resolveDefaults(&opts); err != nil {
				t.Fatalf("resolveDefaults: %v", err)
			}
			if opts.Server != tc.wantServer {
				t.Errorf("Server = %q, want %q", opts.Server, tc.wantServer)
			}
			if opts.Token != tc.wantToken {
				t.Errorf("Token = %q, want %q", opts.Token, tc.wantToken)
			}
		})
	}
}

// TestResolveDefaultsBuiltinFallback 校验无配置无 flag 无 env 时落到内置默认与 guest。
func TestResolveDefaultsBuiltinFallback(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir()) // 无 ~/.soulink/config.yaml

	opts := client.Options{}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatalf("resolveDefaults: %v", err)
	}
	if opts.Server != defaultServer {
		t.Errorf("Server = %q, want 内置默认 %q", opts.Server, defaultServer)
	}
	if opts.Token != defaultGuestToken {
		t.Errorf("Token = %q, want guest %q", opts.Token, defaultGuestToken)
	}
}

// TestResolveDefaultsCorruptConfig 配置文件损坏时必须显式报错，不得静默回落默认值。
func TestResolveDefaultsCorruptConfig(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir())
	if err := config.Set("server", "https://ok.example.com"); err != nil {
		t.Fatal(err)
	}
	p, _ := config.Path()
	if err := os.WriteFile(p, []byte("server: [unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := client.Options{}
	if err := resolveDefaults(&opts); err == nil {
		t.Fatal("配置文件损坏时 resolveDefaults 应报错")
	}
}

// TestBuiltinDefaultsNonEmpty 守住官方构建的前提：内置 server 必须非空且带 scheme。
// 裸 host 会被 client 补成 ws://（明文），故此处强校验 https:// 前缀。
func TestBuiltinDefaultsNonEmpty(t *testing.T) {
	isolateEnv(t)
	if defaultServer == "" {
		t.Fatal("defaultServer 为空：官方构建必须带内置默认，仅自托管构建可用 -X main.defaultServer= 清空")
	}
	if len(defaultServer) < len("https://") || defaultServer[:len("https://")] != "https://" {
		t.Errorf("defaultServer = %q, 必须带 https:// 前缀", defaultServer)
	}
}

// TestMaskToken token 打码：长 token 保留首尾，短 token 整体打码。
func TestMaskToken(t *testing.T) {
	if got := maskToken("sk_abcdefgh1234"); got != "sk_a…1234" {
		t.Errorf("maskToken = %q", got)
	}
	if got := maskToken("short"); got != "****" {
		t.Errorf("maskToken(short) = %q", got)
	}
}

func TestHTTPCommandPaths(t *testing.T) {
	for _, path := range [][]string{{}, {"http"}, {"tunnel", "http"}} {
		root := newRootCmd()
		cmd, args, err := root.Find(append(path, "3000"))
		if err != nil || cmd == nil || cmd.RunE == nil || len(args) != 1 || args[0] != "3000" {
			t.Fatalf("resolve %v: %v %v", path, args, err)
		}
		if cmd.Flags().Lookup("server") == nil || cmd.Flags().Lookup("rewrite-host") == nil {
			t.Fatalf("missing HTTP flags for %v", path)
		}
	}
}

// TestResolveDefaultsPrefersOIDCSessionForOtherServer 校验：
// 配置文件里的旧 token 只用于它配置的旧 server；换到新 server 时自动使用 OIDC 登录会话。
func TestResolveDefaultsPrefersOIDCSessionForOtherServer(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir())
	if err := config.Save(&config.Config{Server: "https://old.example.com", Token: "old-token"}); err != nil {
		t.Fatal(err)
	}
	if err := auth.SaveSession(&auth.Session{Issuer: auth.DefaultIssuer, ClientID: auth.DefaultClientID, AccessToken: "oidc-token"}); err != nil {
		t.Fatal(err)
	}
	// 同一 server：仍用配置文件 token（显式配置的 token 优先）
	opts := client.Options{Server: "https://old.example.com"}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Token != "old-token" || opts.TokenSource != nil {
		t.Fatalf("same server should use config token, got token=%q source=%v", opts.Token, opts.TokenSource != nil)
	}
	// 新 server：旧 token 不发过去，改用 OIDC 会话
	opts = client.Options{Server: "https://tunnel.soulink.cam"}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Token != "" || opts.TokenSource == nil {
		t.Fatalf("new server should use OIDC session, got token=%q source=%v", opts.Token, opts.TokenSource != nil)
	}
	// 显式 --token 优先级最高
	opts = client.Options{Server: "https://tunnel.soulink.cam", Token: "explicit"}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Token != "explicit" || opts.TokenSource != nil {
		t.Fatalf("explicit token should win, got token=%q", opts.Token)
	}
}

func TestAuthCommandsRegistered(t *testing.T) {
	root := newRootCmd()
	for _, path := range [][]string{{"auth", "login"}, {"auth", "status"}, {"auth", "logout"}, {"auth", "kube-token"}, {"login"}} {
		cmd, _, err := root.Find(path)
		if err != nil || cmd == nil || cmd.Name() != path[len(path)-1] {
			t.Fatalf("command %v not registered: %v", path, err)
		}
	}
	n := 0
	for _, c := range root.Commands() {
		if c.Name() == "auth" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("expected exactly one auth command, got %d", n)
	}
}

// TestResolveDefaultsOIDCUsesTunnelServer 校验已登录 OIDC 且未指定 server 时，
// 默认采用登录会话的服务入口（官方部署 auth.soulink.cam → tunnel.soulink.cam），
// 不被配置文件中仅有的旧 token 抢占。
func TestResolveDefaultsOIDCUsesTunnelServer(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir())
	if err := config.Save(&config.Config{Token: "old-token"}); err != nil {
		t.Fatal(err)
	}
	if err := auth.SaveSession(&auth.Session{Issuer: auth.DefaultIssuer, ClientID: auth.DefaultClientID, AccessToken: "oidc-token"}); err != nil {
		t.Fatal(err)
	}
	opts := client.Options{}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Server != "https://tunnel.soulink.cam" {
		t.Fatalf("Server = %q, want tunnel default", opts.Server)
	}
	if opts.Token != "" || opts.TokenSource == nil {
		t.Fatalf("should use OIDC session, got token=%q source=%v", opts.Token, opts.TokenSource != nil)
	}
	// 显式 --server 仍然优先
	opts = client.Options{Server: "https://custom.example.com"}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Server != "https://custom.example.com" {
		t.Fatalf("explicit Server overwritten: %q", opts.Server)
	}
}

// TestResolveDefaultsNewEnvAliases 校验规范环境变量优先于旧别名，旧别名仍可用。
func TestResolveDefaultsNewEnvAliases(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(envTunnelServer, "https://new-tunnel.example.com")
	t.Setenv(envServer, "https://old-tunnel.example.com")
	t.Setenv(envTunnelToken, "new-token")
	t.Setenv(envToken, "old-token")
	opts := client.Options{}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Server != "https://new-tunnel.example.com" || opts.Token != "new-token" {
		t.Fatalf("new env should win: server=%q token=%q", opts.Server, opts.Token)
	}
	// 仅旧别名时仍生效
	t.Setenv(envTunnelServer, "")
	t.Setenv(envTunnelToken, "")
	opts = client.Options{}
	if err := resolveDefaults(&opts); err != nil {
		t.Fatal(err)
	}
	if opts.Server != "https://old-tunnel.example.com" || opts.Token != "old-token" {
		t.Fatalf("legacy env fallback failed: server=%q token=%q", opts.Server, opts.Token)
	}
}

// TestServiceFlagsRegistered 校验对称参数与统一 token 命令结构。
func TestServiceFlagsRegistered(t *testing.T) {
	root := newRootCmd()
	for _, name := range []string{"tunnel-server", "tunnel-token", "cloud-server", "cloud-token"} {
		if root.PersistentFlags().Lookup(name) == nil {
			t.Errorf("missing persistent flag --%s", name)
		}
	}
	for _, path := range [][]string{
		{"token", "cloud", "list"}, {"token", "cloud", "show"}, {"token", "cloud", "create"}, {"token", "cloud", "revoke"},
		{"token", "tunnel", "list"}, {"token", "tunnel", "show"}, {"token", "tunnel", "create"}, {"token", "tunnel", "revoke"},
	} {
		cmd, _, err := root.Find(path)
		if err != nil || cmd == nil || cmd.Name() != path[len(path)-1] {
			t.Fatalf("command %v not registered: %v", path, err)
		}
	}
}
