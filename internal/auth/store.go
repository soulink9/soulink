// Package auth 管理 soulink-cli 的 OIDC 登录会话：令牌本地存储、浏览器回环登录、
// 刷新令牌轮换。所有交互都直接与平台的 Casdoor（issuer）完成，不经过业务服务。
package auth

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultIssuer 是平台 Casdoor 的 issuer；所有第一方服务共用该 issuer。
	DefaultIssuer = "https://auth.soulink.cam"
	// DefaultClientID 是 Casdoor 里 CLI 公共客户端的 client_id（无 clientSecret，PKCE）。
	DefaultClientID = "soulink-cli"
	// CallbackAddr / RedirectURI 是 CLI 登录时的本机回环回调，需与 Casdoor 应用白名单一致。
	CallbackAddr = "127.0.0.1:53682"
	RedirectURI  = "http://" + CallbackAddr + "/callback"
)

// Session 是一次 CLI 登录获得的 OIDC 会话（按 issuer 保存）。
// Sub 是 Casdoor 签发的用户唯一 ID（JWT sub，各服务以它映射身份）；
// Name 是登录用户名（JWT preferred_username / name，例如 jason），用于展示；
// ServerTunnel 记录该部署的 Tunnel 服务入口，后续其他服务入口可按 server_<service> 扩展。
type Session struct {
	Issuer             string    `yaml:"issuer"`
	ClientID           string    `yaml:"client_id"`
	Subject            string    `yaml:"sub,omitempty"`
	Name               string    `yaml:"name,omitempty"`
	Email              string    `yaml:"email,omitempty"`
	ServerTunnel       string    `yaml:"server_tunnel,omitempty"`
	ServerCloud        string    `yaml:"server_cloud,omitempty"`
	AccessToken        string    `yaml:"access_token"`
	RefreshToken       string    `yaml:"refresh_token,omitempty"`
	IDToken            string    `yaml:"id_token,omitempty"`
	TokenEndpoint      string    `yaml:"token_endpoint,omitempty"`
	RefreshEndpoint    string    `yaml:"refresh_endpoint,omitempty"`
	RevocationEndpoint string    `yaml:"revocation_endpoint,omitempty"`
	ExpiresAt          time.Time `yaml:"expires_at"`
	UpdatedAt          time.Time `yaml:"updated_at"`
	RefreshUpdatedAt   time.Time `yaml:"refresh_updated_at,omitempty"`
	RefreshExpiresAt   time.Time `yaml:"refresh_expires_at,omitempty"`
}

// UnmarshalYAML 兼容早期会话字段名：subject → sub、server → server_tunnel。
func (s *Session) UnmarshalYAML(n *yaml.Node) error {
	type sessionAlias Session
	var aux struct {
		sessionAlias `yaml:",inline"`
		LegacySub    string `yaml:"subject"`
		LegacyServer string `yaml:"server"`
	}
	if err := n.Decode(&aux); err != nil {
		return err
	}
	*s = Session(aux.sessionAlias)
	if s.Subject == "" {
		s.Subject = aux.LegacySub
	}
	if s.ServerTunnel == "" {
		s.ServerTunnel = aux.LegacyServer
	}
	return nil
}

// Account 返回用于展示的账号标识（优先用户名 name，其次邮箱，最后 sub）。
func (s *Session) Account() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Email != "" {
		return s.Email
	}
	if s.Subject != "" {
		return s.Subject
	}
	return "unknown"
}

// TunnelServer 返回该会话对应的 Tunnel 入口：优先登录时记录的 server_tunnel，
// 否则按 issuer 的 auth.<域名> → tunnel.<域名> 约定推导；无法推导时返回空。
func (s *Session) TunnelServer() string {
	if s == nil {
		return ""
	}
	if s.ServerTunnel != "" {
		return s.ServerTunnel
	}
	return DeriveTunnelServer(s.Issuer)
}

// CloudServer 返回该会话对应的 Cloud 入口：优先登录时记录的 server_cloud，
// 否则按 issuer 的 auth.<域名> → cloud.<域名> 约定推导；无法推导时返回空。
func (s *Session) CloudServer() string {
	if s == nil {
		return ""
	}
	if s.ServerCloud != "" {
		return s.ServerCloud
	}
	return DeriveCloudServer(s.Issuer)
}

// DeriveTunnelServer 从身份服务 issuer 推导同部署的 Tunnel 入口（auth.X → tunnel.X）。
// 非 auth.<域名> 形式的 issuer 返回空，由调用方用显式 --server 或内置默认兜底。
func DeriveTunnelServer(issuer string) string {
	return deriveServiceServer(issuer, "tunnel.")
}

// DeriveCloudServer 从身份服务 issuer 推导同部署的 Cloud 入口（auth.X → cloud.X）。
func DeriveCloudServer(issuer string) string {
	return deriveServiceServer(issuer, "cloud.")
}

func deriveServiceServer(issuer, targetPrefix string) string {
	u, err := url.Parse(strings.TrimSpace(issuer))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	if !strings.HasPrefix(strings.ToLower(host), "auth.") {
		return ""
	}
	out := targetPrefix + host[len("auth."):]
	if u.Port() != "" {
		out += ":" + u.Port()
	}
	return u.Scheme + "://" + out
}

type fileData struct {
	Current  string              `yaml:"current,omitempty"`
	Sessions map[string]*Session `yaml:"sessions,omitempty"`
}

// Path 返回登录会话文件路径：~/.soulink/auth.yaml。
func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".soulink", "auth.yaml"), nil
}

func normalizeIssuer(issuer string) string {
	issuer = strings.TrimSpace(issuer)
	if issuer == "" {
		return DefaultIssuer
	}
	return strings.TrimRight(issuer, "/")
}

func loadFile() (*fileData, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &fileData{Sessions: map[string]*Session{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取登录凭据 %s: %w", p, err)
	}
	f := &fileData{}
	if err := yaml.Unmarshal(data, f); err != nil {
		return nil, fmt.Errorf("解析登录凭据 %s: %w（可删除该文件后重新 soulink auth login）", p, err)
	}
	if f.Sessions == nil {
		f.Sessions = map[string]*Session{}
	}
	return f, nil
}

func saveFile(f *fileData) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Chmod(p, 0o600)
}

// LoadCurrent 返回当前登录的 OIDC 会话；未登录返回 (nil, nil)。
func LoadCurrent() (*Session, error) {
	f, err := loadFile()
	if err != nil {
		return nil, err
	}
	issuer := normalizeIssuer(f.Current)
	if s := f.Sessions[issuer]; s != nil {
		applyClaims(s)
		return s, nil
	}
	if s := f.Sessions[DefaultIssuer]; s != nil {
		applyClaims(s)
		return s, nil
	}
	return nil, nil
}

// SaveSession 写入/更新某个 issuer 的会话并设为当前。
func SaveSession(s *Session) error {
	return withLock(func() error { return saveSessionLocked(s) })
}

// saveSessionLocked 在已持有会话锁时写入，避免与 AccessToken 内的锁重入。
func saveSessionLocked(s *Session) error {
	f, err := loadFile()
	if err != nil {
		return err
	}
	issuer := normalizeIssuer(s.Issuer)
	s.Issuer = issuer
	f.Sessions[issuer] = s
	f.Current = issuer
	return saveFile(f)
}

// ClearSession 移除指定 issuer 的本地会话（不涉及服务端吊销）。
func ClearSession(issuer string) error {
	return withLock(func() error {
		f, err := loadFile()
		if err != nil {
			return err
		}
		issuer = normalizeIssuer(issuer)
		delete(f.Sessions, issuer)
		if normalizeIssuer(f.Current) == issuer {
			f.Current = ""
		}
		if len(f.Sessions) == 0 {
			p, err := Path()
			if err != nil {
				return err
			}
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		return saveFile(f)
	})
}

// withLock 用目录锁串行化跨进程的会话读写与刷新，避免 refresh token 轮换时并发使用同一令牌。
func withLock(fn func() error) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	lock := p + ".lock"
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := os.Mkdir(lock, 0o700)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return fmt.Errorf("获取登录凭据锁失败: %w", err)
		}
		if st, statErr := os.Stat(lock); statErr == nil && time.Since(st.ModTime()) > 30*time.Second {
			os.Remove(lock) // 清理异常退出遗留的陈旧锁
			continue
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("等待登录凭据锁超时（%s）", lock)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer os.Remove(lock)
	return fn()
}
