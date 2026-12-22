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
			"access_token":  "access-" + string(rune('0'+n)),
			"refresh_token": "refresh-" + string(rune('0'+n)),
			"id_token":      "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ1c2VyLTEiLCJlbWFpbCI6ImFAYi5jIn0.",
			"expires_in":    3600,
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
	// 已保存轮换后的 refresh token
	cur, _ := LoadCurrent()
	if cur.RefreshToken != "refresh-1" || cur.Email != "a@b.c" || cur.Subject != "user-1" {
		t.Fatalf("rotated session not saved: %+v", cur)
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
			idTok := "eyJhbGciOiJub25lIn0." + b64json(map[string]any{"sub": "sub-1", "email": "User@Example.org"}) + "."
			json.NewEncoder(w).Encode(map[string]any{
				"access_token": "access-xyz", "refresh_token": "refresh-xyz", "id_token": idTok,
				"token_type": "Bearer", "expires_in": 3600,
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
		_, err := Login(context.Background(), issuer, "soulink-cli", true, out)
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
	if s.AccessToken != "access-xyz" || s.RefreshToken != "refresh-xyz" || s.Email != "user@example.org" || s.Subject != "sub-1" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if seenVerifier == "" || pkceChallenge(seenVerifier) != seenChallenge {
		t.Fatalf("code_verifier mismatch")
	}
	if s.RefreshEndpoint != issuer+"/refresh_token" && !strings.HasSuffix(s.RefreshEndpoint, "/refresh_token") {
		t.Fatalf("refresh endpoint = %q", s.RefreshEndpoint)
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
