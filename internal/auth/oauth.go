package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ErrLoginRequired 表示 refresh 已失效（被吊销/过期/轮换重放）或缺少 refresh token，
// 需要用户重新执行 soulink auth login。
var ErrLoginRequired = errors.New("登录已失效")

type discovery struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
}

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	IDToken          string `json:"id_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	RefreshExpiresIn int64  `json:"refresh_expires_in"`
	Scope            string `json:"scope"`
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

// Login 通过浏览器授权码 + PKCE（本机回环回调）向 issuer 登录，保存并返回会话。
// server 与 cloudServer 分别是登录后记录的 Tunnel / Cloud 入口；为空时按 issuer
// （auth.X → tunnel.X / cloud.X）推导。
func Login(ctx context.Context, issuer, clientID, server, cloudServer string, noBrowser bool, out io.Writer) (*Session, error) {
	issuer = normalizeIssuer(issuer)
	if clientID == "" {
		clientID = DefaultClientID
	}
	d, err := fetchDiscovery(ctx, issuer)
	if err != nil {
		return nil, err
	}
	state := randomToken()
	verifier := randomToken()
	challenge := pkceChallenge(verifier)

	ln, err := net.Listen("tcp", CallbackAddr)
	if err != nil {
		return nil, fmt.Errorf("本机回环回调 %s 不可用（请关闭占用该端口的程序）: %w", CallbackAddr, err)
	}
	type callbackResult struct {
		code string
		err  error
	}
	resultCh := make(chan callbackResult, 1)
	var once sync.Once
	send := func(r callbackResult) { once.Do(func() { resultCh <- r }) }

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if q.Get("state") != state {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, "<h3>登录失败：state 不匹配</h3>")
			send(callbackResult{err: errors.New("回调 state 不匹配")})
			return
		}
		if e := q.Get("error"); e != "" {
			desc := q.Get("error_description")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, "<h3>登录未完成</h3>")
			send(callbackResult{err: fmt.Errorf("授权失败: %s %s", e, desc)})
			return
		}
		code := q.Get("code")
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, "<h3>登录失败：缺少授权码</h3>")
			send(callbackResult{err: errors.New("回调缺少授权码")})
			return
		}
		io.WriteString(w, "<!doctype html><meta charset=utf-8><title>Soulink 登录完成</title><h3>登录完成，可以关闭此页面并返回终端。</h3>")
		send(callbackResult{code: code})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	authURL := d.AuthorizationEndpoint + "?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {RedirectURI},
		"scope":                 {"openid profile email"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}.Encode()
	fmt.Fprintf(out, "请在浏览器中完成登录（%s）：\n  %s\n", issuer, authURL)
	if !noBrowser {
		if err := openBrowser(authURL); err != nil {
			fmt.Fprintln(out, "无法自动打开浏览器，请手动复制上面的链接。")
		}
	}

	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var res callbackResult
	select {
	case res = <-resultCh:
	case <-waitCtx.Done():
		return nil, errors.New("等待浏览器登录超时，请重试")
	}
	if res.err != nil {
		return nil, res.err
	}

	tr, err := exchangeCode(waitCtx, d.TokenEndpoint, redirectURIFor(clientID), clientID, res.code, verifier)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" {
		server = DeriveTunnelServer(issuer)
	}
	cloudServer = strings.TrimRight(strings.TrimSpace(cloudServer), "/")
	if cloudServer == "" {
		cloudServer = DeriveCloudServer(issuer)
	}
	sess := &Session{
		Issuer:             issuer,
		ClientID:           clientID,
		ServerTunnel:       server,
		ServerCloud:        cloudServer,
		AccessToken:        tr.AccessToken,
		RefreshToken:       tr.RefreshToken,
		IDToken:            tr.IDToken,
		TokenEndpoint:      d.TokenEndpoint,
		RefreshEndpoint:    deriveRefreshEndpoint(issuer, d.TokenEndpoint),
		RevocationEndpoint: d.RevocationEndpoint,
		ExpiresAt:          expiryOf(tr, now),
		UpdatedAt:          now,
	}
	if tr.RefreshToken != "" {
		sess.RefreshUpdatedAt = now
		sess.RefreshExpiresAt = refreshExpiryOf(tr, now)
	}
	applyClaims(sess)
	if sess.AccessToken == "" {
		return nil, errors.New("Token 端点未返回 access_token")
	}
	if err := SaveSession(sess); err != nil {
		return nil, err
	}
	return sess, nil
}

// redirectURIFor 保留 clientID 参数位置，便于后续多客户端扩展；当前回调固定。
func redirectURIFor(string) string { return RedirectURI }

func fetchDiscovery(ctx context.Context, issuer string) (*discovery, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接身份服务发现文档失败: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("身份服务发现文档返回 HTTP %d", res.StatusCode)
	}
	var d discovery
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&d); err != nil {
		return nil, fmt.Errorf("解析身份服务发现文档失败: %w", err)
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" {
		return nil, errors.New("身份服务发现文档缺少授权或 Token 端点")
	}
	return &d, nil
}

func exchangeCode(ctx context.Context, tokenEndpoint, redirectURI, clientID, code, verifier string) (*tokenResponse, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	return postToken(ctx, tokenEndpoint, form)
}

// Refresh 用 refresh token 向 Casdoor 换取新令牌；Casdoor 默认轮换 refresh token，
// 这里同步更新 session 中的两枚令牌与过期时间。调用方需持有会话锁。
func Refresh(ctx context.Context, s *Session) error {
	if s.RefreshEndpoint == "" {
		s.RefreshEndpoint = deriveRefreshEndpoint(s.Issuer, s.TokenEndpoint)
	}
	if s.RefreshToken == "" {
		return fmt.Errorf("%w: 本地没有 refresh token，请重新 soulink auth login", ErrLoginRequired)
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {s.RefreshToken},
		"client_id":     {s.ClientID},
	}
	res, err := postToken(ctx, s.RefreshEndpoint, form)
	if err != nil {
		var oe *oauthError
		if errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "invalid_client") {
			return fmt.Errorf("%w: %s", ErrLoginRequired, oe.Description)
		}
		return err
	}
	now := time.Now()
	s.AccessToken = res.AccessToken
	if res.RefreshToken != "" {
		s.RefreshToken = res.RefreshToken
		s.RefreshUpdatedAt = now
		s.RefreshExpiresAt = refreshExpiryOf(res, now)
	}
	if res.IDToken != "" {
		s.IDToken = res.IDToken
	}
	s.ExpiresAt = expiryOf(res, now)
	s.UpdatedAt = now
	applyClaims(s)
	if s.AccessToken == "" {
		return errors.New("刷新响应缺少 access_token")
	}
	return nil
}

type oauthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *oauthError) Error() string {
	if e.Description != "" {
		return e.Code + ": " + e.Description
	}
	return e.Code
}

func postToken(ctx context.Context, endpoint string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求身份服务失败: %w", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var oe oauthError
		if json.Unmarshal(body, &oe) == nil && (oe.Code != "" || oe.Description != "") {
			return nil, &oe
		}
		return nil, fmt.Errorf("身份服务返回 HTTP %d", res.StatusCode)
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return nil, fmt.Errorf("解析令牌响应失败: %w", err)
	}
	return &tr, nil
}

// AccessToken 返回可用的 access token；临近过期或 forceRefresh 时用 refresh token 续期。
// 刷新在跨进程文件锁内重新读取会话，避免并发刷新把已轮换的 refresh token 重放成失效。
func AccessToken(ctx context.Context, forceRefresh bool) (string, error) {
	s, err := LoadCurrent()
	if err != nil {
		return "", err
	}
	if s == nil {
		return "", fmt.Errorf("%w: 尚未登录，请执行 soulink auth login", ErrLoginRequired)
	}
	if !forceRefresh && s.AccessToken != "" && time.Until(s.ExpiresAt) > time.Minute {
		return s.AccessToken, nil
	}
	var token string
	err = withLock(func() error {
		cur, err := LoadCurrent()
		if err != nil {
			return err
		}
		if cur == nil || cur.Issuer != s.Issuer {
			return fmt.Errorf("%w: 登录状态已变化，请重新 soulink auth login", ErrLoginRequired)
		}
		// 其他进程已完成刷新：直接复用新令牌
		if cur.AccessToken != s.AccessToken && cur.AccessToken != "" && time.Until(cur.ExpiresAt) > time.Minute {
			token = cur.AccessToken
			return nil
		}
		if !forceRefresh && cur.AccessToken != "" && time.Until(cur.ExpiresAt) > time.Minute {
			token = cur.AccessToken
			return nil
		}
		if err := Refresh(ctx, cur); err != nil {
			return err
		}
		if err := saveSessionLocked(cur); err != nil {
			return err
		}
		token = cur.AccessToken
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// TokenSource 适配 client.Options.TokenSource：每次建连前取有效令牌，401 时强制刷新一次。
func TokenSource(ctx context.Context, forceRefresh bool) (string, error) {
	return AccessToken(ctx, forceRefresh)
}

// Revoke 尽力向 Casdoor 撤销当前会话的 refresh token；失败不阻断本地登出。
func Revoke(ctx context.Context, s *Session) error {
	if s == nil || s.RefreshToken == "" || s.RevocationEndpoint == "" {
		return nil
	}
	form := url.Values{
		"token":           {s.RefreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {s.ClientID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.RevocationEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 204 {
		return fmt.Errorf("撤销端点返回 HTTP %d", res.StatusCode)
	}
	return nil
}

func deriveRefreshEndpoint(issuer, tokenEndpoint string) string {
	if i := strings.LastIndex(tokenEndpoint, "/access_token"); i > 0 {
		return tokenEndpoint[:i] + "/refresh_token"
	}
	return strings.TrimRight(issuer, "/") + "/api/login/oauth/refresh_token"
}

// refreshExpiryOf 优先读响应的 refresh_expires_in，其次读 refresh token JWT 的 exp；
// 都缺失时返回零值，由展示层提示未知。
func refreshExpiryOf(tr *tokenResponse, now time.Time) time.Time {
	if tr.RefreshExpiresIn > 0 {
		return now.Add(time.Duration(tr.RefreshExpiresIn) * time.Second)
	}
	if c := tokenClaims(tr.RefreshToken); c != nil {
		if exp, ok := c["exp"].(float64); ok && exp > 0 {
			return time.Unix(int64(exp), 0)
		}
	}
	return time.Time{}
}

func expiryOf(tr *tokenResponse, now time.Time) time.Time {
	if tr.ExpiresIn > 0 {
		return now.Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	if c := tokenClaims(tr.AccessToken); c != nil {
		if exp, ok := c["exp"].(float64); ok && exp > 0 {
			return time.Unix(int64(exp), 0)
		}
	}
	return now.Add(30 * time.Minute)
}

func applyClaims(s *Session) {
	for _, tok := range []string{s.IDToken, s.AccessToken} {
		c := tokenClaims(tok)
		if c == nil {
			continue
		}
		if s.Subject == "" {
			if v, ok := c["sub"].(string); ok {
				s.Subject = strings.TrimSpace(v)
			}
		}
		if s.Name == "" {
			for _, key := range []string{"preferred_username", "name", "displayName"} {
				if v, ok := c[key].(string); ok && strings.TrimSpace(v) != "" {
					s.Name = strings.TrimSpace(v)
					break
				}
			}
		}
		if s.Email == "" {
			if v, ok := c["email"].(string); ok {
				s.Email = strings.ToLower(strings.TrimSpace(v))
			}
		}
	}
}

func tokenClaims(tok string) map[string]any {
	parts := strings.Split(tok, ".")
	if len(parts) < 3 {
		return nil
	}
	payload := parts[1]
	if raw, err := base64.RawURLEncoding.DecodeString(payload); err == nil {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			return m
		}
	}
	if raw, err := base64.URLEncoding.DecodeString(payload); err == nil {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			return m
		}
	}
	return nil
}

func randomToken() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
