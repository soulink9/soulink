package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestPKCEChallengeVector(t *testing.T) {
	// RFC 7636 Appendix B
	if got := pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Fatalf("PKCE challenge = %q", got)
	}
}

func TestRefreshRotationAndAccessToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var calls int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.FormValue("grant_type") != "refresh_token" || r.FormValue("client_id") != "soulink-cli" {
			t.Errorf("unexpected refresh form: %v", r.Form)
		}
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if r.FormValue("refresh_token") == "revoked" {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "refresh token is invalid or revoked"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token":       "access-" + string(rune('0'+n)),
			"refresh_token":      "refresh-" + string(rune('0'+n)),
			"id_token":           "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ1c2VyLTEiLCJwcmVmZXJyZWRfdXNlcm5hbWUiOiJqYXNvbiIsImVtYWlsIjoiYUBiLmMifQ.",
			"expires_in":         3600,
			"refresh_expires_in": 720 * 3600,
		})
	}))
	defer srv.Close()

	now := time.Now()
	if err := SaveSession(&Session{
		Issuer: "https://auth.example.test", ClientID: "soulink-cli",
		AccessToken: "old-access", RefreshToken: "old-refresh",
		RefreshEndpoint: srv.URL + "/refresh", ExpiresAt: now.Add(-time.Minute), UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	tok, err := AccessToken(context.Background(), false)
	if err != nil || tok != "access-1" {
		t.Fatalf("AccessToken = %q, err=%v", tok, err)
	}
	// 已保存轮换后的 refresh token 与元数据
	cur, _ := LoadCurrent()
	if cur.RefreshToken != "refresh-1" || cur.Email != "a@b.c" || cur.Subject != "user-1" || cur.Name != "jason" {
		t.Fatalf("rotated session not saved: %+v", cur)
	}
	if cur.Account() != "jason" {
		t.Fatalf("Account = %q, want jason", cur.Account())
	}
	if cur.RefreshUpdatedAt.IsZero() || time.Until(cur.RefreshExpiresAt) < 719*time.Hour {
		t.Fatalf("refresh metadata not updated: updated=%v expires=%v", cur.RefreshUpdatedAt, cur.RefreshExpiresAt)
	}
	pf, _ := Path()
	raw, _ := os.ReadFile(pf)
	if !strings.Contains(string(raw), "sub: user-1") || !strings.Contains(string(raw), "name: jason") || strings.Contains(string(raw), "subject:") {
		t.Fatalf("auth.yaml should persist sub and name keys: %s", raw)
	}
	// 未过期不再刷新
	if tok, err := AccessToken(context.Background(), false); err != nil || tok != "access-1" {
		t.Fatalf("cached AccessToken = %q, err=%v", tok, err)
	}
	if calls != 1 {
		t.Fatalf("refresh calls = %d, want 1", calls)
	}
	// forceRefresh 强制刷新并轮换
	if tok, err := AccessToken(context.Background(), true); err != nil || tok != "access-2" {
		t.Fatalf("force AccessToken = %q, err=%v", tok, err)
	}
	if calls != 2 {
		t.Fatalf("refresh calls = %d, want 2", calls)
	}
	// refresh token 已吊销 → ErrLoginRequired
	cur.RefreshToken = "revoked"
	cur.ExpiresAt = now.Add(-time.Minute)
	if err := SaveSession(cur); err != nil {
		t.Fatal(err)
	}
	if _, err := AccessToken(context.Background(), false); !errors.Is(err, ErrLoginRequired) {
		t.Fatalf("want ErrLoginRequired, got %v", err)
	}
	// 文件权限 0600
	p, _ := Path()
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("auth file perm = %v, err=%v", fi.Mode().Perm(), err)
	}
}

func TestLoginLoopbackPKCE(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var issuer string
	var seenChallenge, seenVerifier string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]string{
				"issuer": issuer, "authorization_endpoint": issuer + "/autorize",
				"token_endpoint": issuer + "/token", "revocation_endpoint": issuer + "/revoke",
			})
		case "/token":
			r.ParseForm()
			seenVerifier = r.FormValue("code_verifier")
			if r.FormValue("code") != "code-123" || r.FormValue("client_id") != "soulink-cli" || r.FormValue("redirect_uri") != RedirectURI {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
				return
			}
			if pkceChallenge(seenVerifier) != seenChallenge {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "pkce mismatch"})
				return
			}
			idTok := "eyJhbGciOiJub25lIn0." + b64json(map[string]any{"sub": "sub-1", "name": "jason", "email": "User@Example.org"}) + "."
			json.NewEncoder(w).Encode(map[string]any{
				"access_token": "access-xyz", "refresh_token": "refresh-xyz", "id_token": idTok,
				"token_type": "Bearer", "expires_in": 3600, "refresh_expires_in": 720 * 3600,
			})
		default:
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	issuer = provider.URL

	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		_, err := Login(context.Background(), issuer, "soulink-cli", "https://tunnel.soulink.cam/", "https://cloud.soulink.cam/", true, out)
		done <- err
	}()
	var loginURL string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(out.String(), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
				loginURL = line
				break
			}
		}
		if loginURL != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if loginURL == "" {
		t.Fatalf("login url not printed: %q", out.String())
	}
	u, err := url.Parse(loginURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	seenChallenge = q.Get("code_challenge")
	if q.Get("client_id") != "soulink-cli" || q.Get("redirect_uri") != RedirectURI || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("unexpected authorize params: %v", q)
	}
	// 模拟浏览器带着授权码回调 CLI 的回环地址（端口被外部占用时跳过）
	resp, err := http.Get("http://" + CallbackAddr + "/callback?code=code-123&state=" + url.QueryEscape(q.Get("state")))
	if err != nil {
		t.Skipf("loopback listener unavailable: %v", err)
	}
	resp.Body.Close()
	if err := <-done; err != nil {
		t.Fatalf("Login: %v", err)
	}
	s, err := LoadCurrent()
	if err != nil || s == nil {
		t.Fatalf("LoadCurrent: %+v, %v", s, err)
	}
	if s.AccessToken != "access-xyz" || s.RefreshToken != "refresh-xyz" || s.Email != "user@example.org" || s.Subject != "sub-1" || s.Name != "jason" || s.ServerTunnel != "https://tunnel.soulink.cam" || s.ServerCloud != "https://cloud.soulink.cam" {
		t.Fatalf("unexpected session: %+v", s)
	}
	p, _ := Path()
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), "server_tunnel: https://tunnel.soulink.cam") || !strings.Contains(string(raw), "server_cloud: https://cloud.soulink.cam") || !strings.Contains(string(raw), "name: jason") {
		t.Fatalf("auth.yaml fields wrong: %s", raw)
	}
	if s.RefreshUpdatedAt.IsZero() || time.Until(s.RefreshExpiresAt) < 719*time.Hour {
		t.Fatalf("refresh metadata missing: updated=%v expires=%v", s.RefreshUpdatedAt, s.RefreshExpiresAt)
	}
	if seenVerifier == "" || pkceChallenge(seenVerifier) != seenChallenge {
		t.Fatalf("code_verifier mismatch")
	}
	if s.RefreshEndpoint != issuer+"/refresh_token" && !strings.HasSuffix(s.RefreshEndpoint, "/refresh_token") {
		t.Fatalf("refresh endpoint = %q", s.RefreshEndpoint)
	}
}

func TestLoginPersistsNameAndTunnelServer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := &Session{Issuer: "https://auth.soulink.cam", ClientID: "soulink-cli", AccessToken: "access-xyz", Name: "jason", ServerTunnel: "https://tunnel.soulink.cam"}
	if err := SaveSession(s); err != nil {
		t.Fatal(err)
	}
	p, _ := Path()
	raw, _ := os.ReadFile(p)
	if !strings.Contains(string(raw), "name: jason") || !strings.Contains(string(raw), "server_tunnel: https://tunnel.soulink.cam") || strings.Contains(string(raw), "\n    server:") {
		t.Fatalf("unexpected auth.yaml keys: %s", raw)
	}
}

func b64json(v any) string {
	data, _ := json.Marshal(v)
	return strings.TrimRight(base64URLEncode(data), "=")
}

func base64URLEncode(data []byte) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var out strings.Builder
	for i := 0; i < len(data); i += 3 {
		var b [3]byte
		n := copy(b[:], data[i:])
		out.WriteByte(alphabet[b[0]>>2])
		out.WriteByte(alphabet[(b[0]&0x03)<<4|b[1]>>4])
		if n > 1 {
			out.WriteByte(alphabet[(b[1]&0x0f)<<2|b[2]>>6])
		}
		if n > 2 {
			out.WriteByte(alphabet[b[2]&0x3f])
		}
	}
	return out.String()
}

func TestClearSessionRemovesEmptyFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := SaveSession(&Session{Issuer: DefaultIssuer, ClientID: DefaultClientID, AccessToken: "a"}); err != nil {
		t.Fatal(err)
	}
	p, _ := Path()
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if err := ClearSession(DefaultIssuer); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("auth.yaml should be removed after last logout, stat err=%v", err)
	}
	s, err := LoadCurrent()
	if err != nil || s != nil {
		t.Fatalf("LoadCurrent after clear = %+v, %v", s, err)
	}
}

func TestLegacyFieldsAndDerivedTunnelServer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p, _ := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("current: https://auth.soulink.cam\nsessions:\n  https://auth.soulink.cam:\n    issuer: https://auth.soulink.cam\n    subject: legacy-sub\n    server: https://legacy-tunnel.example.com\n    access_token: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadCurrent()
	if err != nil || s == nil || s.Subject != "legacy-sub" || s.ServerTunnel != "https://legacy-tunnel.example.com" {
		t.Fatalf("legacy fields not loaded: %+v, %v", s, err)
	}
	if got := s.TunnelServer(); got != "https://legacy-tunnel.example.com" {
		t.Fatalf("legacy recorded TunnelServer = %q", got)
	}
	s.ServerTunnel = ""
	if got := s.TunnelServer(); got != "https://tunnel.soulink.cam" {
		t.Fatalf("TunnelServer = %q", got)
	}
	for _, tc := range []struct{ issuer, want string }{
		{"https://auth.soulink.cam", "https://tunnel.soulink.cam"},
		{"https://auth.overseas.example.com/", "https://tunnel.overseas.example.com"},
		{"http://127.0.0.1:8080", ""},
	} {
		if got := DeriveTunnelServer(tc.issuer); got != tc.want {
			t.Errorf("DeriveTunnelServer(%q) = %q, want %q", tc.issuer, got, tc.want)
		}
	}
	s.ServerTunnel = "https://custom.example.com"
	if got := s.TunnelServer(); got != "https://custom.example.com" {
		t.Fatalf("recorded server should win, got %q", got)
	}
	if got := s.CloudServer(); got != "https://cloud.soulink.cam" {
		t.Fatalf("derived CloudServer = %q", got)
	}
	for _, tc := range []struct{ issuer, want string }{
		{"https://auth.soulink.cam", "https://cloud.soulink.cam"},
		{"https://auth.overseas.example.com/", "https://cloud.overseas.example.com"},
		{"https://auth.example.com:8443", "https://cloud.example.com:8443"},
		{"http://127.0.0.1:8080", ""},
	} {
		if got := DeriveCloudServer(tc.issuer); got != tc.want {
			t.Errorf("DeriveCloudServer(%q) = %q, want %q", tc.issuer, got, tc.want)
		}
	}
	s.ServerCloud = "https://custom-cloud.example.com"
	if got := s.CloudServer(); got != "https://custom-cloud.example.com" {
		t.Fatalf("recorded CloudServer should win, got %q", got)
	}
}

func TestApplyClaimsNameAndLegacySession(t *testing.T) {
	// 优先 preferred_username，其次 name，最后 displayName；sub 保持 Casdoor 用户唯一 ID。
	tok := "eyJhbGciOiJub25lIn0." + b64json(map[string]any{
		"sub": "182378cf-af5e-4fc1-99eb-ea8ad1b1a1a9", "preferred_username": "jason", "name": "jason-name", "displayName": "Jason Display",
	}) + "."
	s := &Session{AccessToken: tok}
	applyClaims(s)
	if s.Subject != "182378cf-af5e-4fc1-99eb-ea8ad1b1a1a9" || s.Name != "jason" || s.Account() != "jason" {
		t.Fatalf("claims parsed wrong: %+v", s)
	}
	// 无 preferred_username 时退回 name
	tok2 := "eyJhbGciOiJub25lIn0." + b64json(map[string]any{"sub": "u1", "name": "jason2"}) + "."
	s2 := &Session{AccessToken: tok2}
	applyClaims(s2)
	if s2.Name != "jason2" {
		t.Fatalf("fallback name = %q", s2.Name)
	}
}

func TestRefreshExpiryFallsBackToJWTClaim(t *testing.T) {
	exp := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	tok := "eyJhbGciOiJub25lIn0." + b64json(map[string]any{"exp": exp.Unix()}) + "."
	got := refreshExpiryOf(&tokenResponse{RefreshToken: tok}, time.Now())
	if !got.Equal(exp) {
		t.Fatalf("refreshExpiryOf = %v, want %v", got, exp)
	}
}
