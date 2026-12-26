package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soulink9/soulink/internal/auth"
	"github.com/soulink9/soulink/internal/config"
)

func TestTunnelTokenCommands(t *testing.T) {
	cloudTestEnv(t)
	const fixtureToken = "sk_fixture_token_value"
	var deleted string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureToken {
			t.Errorf("unexpected auth: %q", r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /_soulink/api/me/tokens":
			fmt.Fprint(w, `{"tokens":[{"id":1,"name":"macbook","token":"sk_full_token_one","created_at":"2026-01-01T00:00:00Z","last_used_at":null,"revoked":false},{"id":2,"name":"old","token":"","created_at":"2026-01-02T00:00:00Z","last_used_at":"2026-01-03T00:00:00Z","revoked":true}],"max":2}`)
		case "POST /_soulink/api/me/tokens":
			var body struct{ Name string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("bad body: %v", err)
			}
			if body.Name == "limit" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":"token limit reached"}`)
				return
			}
			fmt.Fprintf(w, `{"id":3,"name":%q,"token":"sk_new_token"}`, body.Name)
		case "DELETE /_soulink/api/me/tokens/1":
			mu.Lock()
			deleted = "1"
			mu.Unlock()
			fmt.Fprint(w, `{"ok":true}`)
		case "DELETE /_soulink/api/me/tokens/99":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	base := []string{"--tunnel-server", srv.URL, "--tunnel-token", fixtureToken}

	args := func(rest ...string) []string { return append(append([]string{}, base...), rest...) }

	out, err := runCloud(t, srv.URL, args("token", "tunnel", "list")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1", "macbook", "sk_full_", "2", "old", "有效", "已撤销"} {
		if !strings.Contains(out, want) {
			t.Fatalf("tunnel token list missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, "sk_full_token_one") {
		t.Fatalf("tunnel token list leaked plaintext: %s", out)
	}
	out, err = runCloud(t, srv.URL, args("token", "tunnel", "list", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || strings.Contains(out, "sk_full_token_one") {
		t.Fatalf("tunnel token list json err=%v out=%s", err, out)
	}
	var list struct {
		Items []tokenSummary `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Items) != 2 || list.Items[0].Prefix != "sk_full_…" || list.Items[1].Revoked == nil || !*list.Items[1].Revoked {
		t.Fatalf("unexpected tunnel list json: %s (%v)", out, err)
	}

	out, err = runCloud(t, srv.URL, args("token", "tunnel", "show", "macbook")...)
	if err != nil || !strings.Contains(out, "sk_full_token_one") || !strings.Contains(out, "macbook") {
		t.Fatalf("tunnel show err=%v out=%s", err, out)
	}
	out, err = runCloud(t, srv.URL, args("token", "tunnel", "show", "1", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"token": "sk_full_token_one"`) {
		t.Fatalf("tunnel show json err=%v out=%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "show", "old")...); err == nil || !strings.Contains(err.Error(), "撤销") {
		t.Fatalf("revoked tunnel show err=%v", err)
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "show", "missing")...); err == nil || exitCodeOf(err) != exitConflict {
		t.Fatalf("missing tunnel show err=%v code=%d", err, exitCodeOf(err))
	}

	out, err = runCloud(t, srv.URL, args("token", "tunnel", "create", "newbox")...)
	if err != nil || !strings.Contains(out, "sk_new_token") || !strings.Contains(out, "长期有效") {
		t.Fatalf("tunnel create err=%v out=%s", err, out)
	}
	out, err = runCloud(t, srv.URL, args("token", "tunnel", "create", "newbox", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"token": "sk_new_token"`) {
		t.Fatalf("tunnel create json err=%v out=%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "create", "  ")...); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("blank tunnel name err=%v code=%d", err, exitCodeOf(err))
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "create", "limit")...); err == nil || !strings.Contains(err.Error(), "token limit reached") {
		t.Fatalf("tunnel limit err=%v", err)
	}

	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "revoke", "1")...); err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("tunnel revoke without yes err=%v code=%d", err, exitCodeOf(err))
	}
	out, err = runCloud(t, srv.URL, args("token", "tunnel", "revoke", "1", "--yes")...)
	if err != nil || !strings.Contains(out, "已撤销令牌 1") {
		t.Fatalf("tunnel revoke err=%v out=%s", err, out)
	}
	mu.Lock()
	if deleted != "1" {
		t.Errorf("revoke not sent: %q", deleted)
	}
	mu.Unlock()
	out, err = runCloud(t, srv.URL, args("token", "tunnel", "revoke", "1", "--yes", "--json")...)
	if err != nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"revoked": true`) {
		t.Fatalf("tunnel revoke json err=%v out=%s", err, out)
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "revoke", "abc", "--yes")...); err == nil || exitCodeOf(err) != exitUsage {
		t.Fatalf("non-numeric tunnel id err=%v code=%d", err, exitCodeOf(err))
	}
	if _, err := runCloud(t, srv.URL, args("token", "tunnel", "revoke", "99", "--yes")...); err == nil || exitCodeOf(err) != exitConflict || !strings.Contains(err.Error(), "未找到") {
		t.Fatalf("tunnel revoke missing err=%v code=%d", err, exitCodeOf(err))
	}
}

func TestTunnelCredentialResolution(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"tokens":[],"max":2}`)
	}))
	defer srv.Close()

	cases := []struct {
		name      string
		config    *config.Config
		session   *auth.Session
		args      []string
		envNew    string
		envLegacy string
		flag      string
		wantAuth  string
	}{
		{name: "flag 优先", flag: "flagtok", envNew: "envtok", envLegacy: "legacytok", wantAuth: "Bearer flagtok"},
		{name: "新环境变量优先于旧变量", envNew: "envtok", envLegacy: "legacytok", wantAuth: "Bearer envtok"},
		{name: "旧环境变量兼容", envLegacy: "legacytok", wantAuth: "Bearer legacytok"},
		{name: "配置令牌按主机匹配", config: &config.Config{TunnelServer: srv.URL, TunnelToken: "cfgtok"}, wantAuth: "Bearer cfgtok"},
		{
			name:     "OIDC 会话复用",
			session:  &auth.Session{Issuer: auth.DefaultIssuer, ClientID: auth.DefaultClientID, AccessToken: "oidctok", ExpiresAt: time.Now().Add(time.Hour), ServerTunnel: srv.URL},
			wantAuth: "Bearer oidctok",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cloudTestEnv(t)
			if tc.config != nil {
				if err := config.Save(tc.config); err != nil {
					t.Fatal(err)
				}
			}
			if tc.session != nil {
				if err := auth.SaveSession(tc.session); err != nil {
					t.Fatal(err)
				}
			}
			if tc.envNew != "" {
				t.Setenv(envTunnelToken, tc.envNew)
			}
			if tc.envLegacy != "" {
				t.Setenv(envToken, tc.envLegacy)
			}
			args := []string{"--tunnel-server", srv.URL}
			if tc.flag != "" {
				args = append(args, "--tunnel-token", tc.flag)
			}
			args = append(args, "token", "tunnel", "list")
			gotAuth = ""
			if _, err := runCloud(t, srv.URL, args...); err != nil {
				t.Fatalf("err=%v", err)
			}
			if gotAuth != tc.wantAuth {
				t.Fatalf("Authorization=%q want %q", gotAuth, tc.wantAuth)
			}
		})
	}

	t.Run("配置令牌不发送到其他主机", func(t *testing.T) {
		cloudTestEnv(t)
		if err := config.Save(&config.Config{TunnelServer: "https://other.example.com", TunnelToken: "cfgtok"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		_, err := runCloud(t, srv.URL, "--tunnel-server", srv.URL, "token", "tunnel", "list")
		if err == nil || exitCodeOf(err) != exitAuth {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if gotAuth != "" {
			t.Fatalf("token sent to mismatched host: %q", gotAuth)
		}
	})

	t.Run("会话地址不一致拒绝", func(t *testing.T) {
		cloudTestEnv(t)
		if err := auth.SaveSession(&auth.Session{Issuer: auth.DefaultIssuer, ClientID: auth.DefaultClientID, AccessToken: "oidctok", ExpiresAt: time.Now().Add(time.Hour), ServerTunnel: "https://other.example.com"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		_, err := runCloud(t, srv.URL, "--tunnel-server", srv.URL, "token", "tunnel", "list")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "不一致") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if gotAuth != "" {
			t.Fatalf("token sent to mismatched host: %q", gotAuth)
		}
	})
}

func TestCloudCredentialResolution(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		fmt.Fprint(w, `{"id":"u1","display_name":"jason","created_at":"2026-01-01T00:00:00Z"}`)
	}))
	defer srv.Close()

	t.Run("--cloud-token 优先于环境变量与配置", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_env")
		if err := config.Save(&config.Config{CloudServer: srv.URL, CloudToken: "slc_cfg"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		if _, err := runCloud(t, srv.URL, "--cloud-server", srv.URL, "--cloud-token", "slc_flag", "whoami"); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "Bearer slc_flag" {
			t.Fatalf("auth=%q", gotAuth)
		}
	})

	t.Run("--cloud-token 前缀错误不回退", func(t *testing.T) {
		cloudTestEnv(t)
		t.Setenv(envCloudToken, "slc_env")
		gotAuth = ""
		_, err := runCloud(t, srv.URL, "--cloud-server", srv.URL, "--cloud-token", "bad", "whoami")
		if err == nil || exitCodeOf(err) != exitUsage || !strings.Contains(err.Error(), "slc_") {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if gotAuth != "" {
			t.Fatalf("request sent with invalid token: %q", gotAuth)
		}
	})

	t.Run("配置 cloud_token 按 cloud_server 匹配", func(t *testing.T) {
		cloudTestEnv(t)
		if err := config.Save(&config.Config{CloudServer: srv.URL, CloudToken: "slc_cfg"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		if _, err := runCloud(t, srv.URL, "whoami"); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "Bearer slc_cfg" {
			t.Fatalf("auth=%q", gotAuth)
		}
	})

	t.Run("未配 cloud_server 的配置令牌只匹配默认地址", func(t *testing.T) {
		cloudTestEnv(t)
		if err := config.Save(&config.Config{CloudToken: "slc_cfg"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		_, err := runCloud(t, defaultCloudBase, "--cloud-server", srv.URL, "whoami")
		if err == nil || exitCodeOf(err) != exitAuth {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if gotAuth != "" {
			t.Fatalf("unscoped token sent to custom host: %q", gotAuth)
		}
	})

	t.Run("cloud_server 不匹配不发送配置令牌", func(t *testing.T) {
		cloudTestEnv(t)
		if err := config.Save(&config.Config{CloudServer: "https://other.example.com", CloudToken: "slc_cfg"}); err != nil {
			t.Fatal(err)
		}
		gotAuth = ""
		_, err := runCloud(t, srv.URL, "--cloud-server", srv.URL, "whoami")
		if err == nil || exitCodeOf(err) != exitAuth {
			t.Fatalf("err=%v code=%d", err, exitCodeOf(err))
		}
		if gotAuth != "" {
			t.Fatalf("token sent to mismatched host: %q", gotAuth)
		}
	})
}
