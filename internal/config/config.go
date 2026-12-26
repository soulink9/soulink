// Package config 管理 local 的用户级配置（~/.soulink/config.yaml）。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config 是 local 持久化的用户配置。
// 规范键按服务成对命名：tunnel_server/tunnel_token、cloud_server/cloud_token。
// Server/Token 为旧版键（只读兼容，写入统一落到规范键）。
type Config struct {
	TunnelServer string `yaml:"tunnel_server,omitempty"`
	TunnelToken  string `yaml:"tunnel_token,omitempty"`
	CloudServer  string `yaml:"cloud_server,omitempty"`
	CloudToken   string `yaml:"cloud_token,omitempty"`

	Server string `yaml:"server,omitempty"` // 旧版 Tunnel 地址
	Token  string `yaml:"token,omitempty"`  // 旧版 Tunnel 令牌
}

// ValidKeys 是 config set/unset 推荐的规范键；旧键 server/token 仍作为别名接受。
var ValidKeys = []string{"tunnel_server", "tunnel_token", "cloud_server", "cloud_token"}

var keyAliases = map[string]string{
	"tunnel_server": "tunnel_server",
	"tunnel-server": "tunnel_server",
	"server":        "tunnel_server",
	"tunnel_token":  "tunnel_token",
	"tunnel-token":  "tunnel_token",
	"token":         "tunnel_token",
	"cloud_server":  "cloud_server",
	"cloud-server":  "cloud_server",
	"cloud_token":   "cloud_token",
	"cloud-token":   "cloud_token",
}

var legacyKeys = map[string]string{
	"tunnel_server": "server",
	"tunnel_token":  "token",
}

// CanonicalKey 把规范键或旧别名归一为规范键。
func CanonicalKey(key string) (string, bool) {
	k, ok := keyAliases[key]
	return k, ok
}

// EffectiveTunnelServer 返回 Tunnel 地址配置（规范键优先，旧键兜底）及来源。
func (c *Config) EffectiveTunnelServer() (string, string) {
	if c.TunnelServer != "" {
		return c.TunnelServer, "file"
	}
	if c.Server != "" {
		return c.Server, "file (legacy server)"
	}
	return "", ""
}

// EffectiveTunnelToken 返回 Tunnel 令牌配置（规范键优先，旧键兜底）及来源。
func (c *Config) EffectiveTunnelToken() (string, string) {
	if c.TunnelToken != "" {
		return c.TunnelToken, "file"
	}
	if c.Token != "" {
		return c.Token, "file (legacy token)"
	}
	return "", ""
}

// EffectiveCloudServer 返回 Cloud 地址配置及来源。
func (c *Config) EffectiveCloudServer() (string, string) {
	if c.CloudServer != "" {
		return c.CloudServer, "file"
	}
	return "", ""
}

// EffectiveCloudToken 返回 Cloud 令牌配置及来源。
func (c *Config) EffectiveCloudToken() (string, string) {
	if c.CloudToken != "" {
		return c.CloudToken, "file"
	}
	return "", ""
}

// Path 返回配置文件路径：~/.soulink/config.yaml。
func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".soulink", "config.yaml"), nil
}

// Load 读取配置；文件不存在时返回空配置（非错误）。
// 文件存在但损坏/不可读时返回带路径的错误，调用方应显式呈现而非静默忽略。
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取配置文件 %s: %w", p, err)
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s: %w（请修复或删除该文件）", p, err)
	}
	return cfg, nil
}

// Save 整体写配置：目录 0700、文件 0600（含 token）。
// 注意会丢弃文件中的注释与未知字段；单键修改请用 Set/Unset。
func Save(cfg *Config) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return writeFile(data)
}

// Set 更新单个配置键（读-改-写经 yaml.Node，保留注释与未知字段）。
// 接受规范键与旧别名，统一写入规范键并清理同一项的旧键。
func Set(key, value string) error {
	canon, ok := CanonicalKey(key)
	if !ok {
		return fmt.Errorf("未知配置键 %q（可用：%s）", key, strings.Join(ValidKeys, ", "))
	}
	return update(func(m *yaml.Node) {
		if legacy := legacyKeys[canon]; legacy != "" {
			// 旧键原地改名为规范键以保留注释与位置；规范键已存在时清理旧键。
			if !nodeRenameKey(m, legacy, canon) {
				nodeUnset(m, legacy)
			}
		}
		nodeSet(m, canon, value)
	})
}

// Unset 删除单个配置键（规范键与旧别名一并清理）；键不存在时为无操作。
func Unset(key string) error {
	canon, ok := CanonicalKey(key)
	if !ok {
		return fmt.Errorf("未知配置键 %q（可用：%s）", key, strings.Join(ValidKeys, ", "))
	}
	return update(func(m *yaml.Node) {
		nodeUnset(m, canon)
		if legacy := legacyKeys[canon]; legacy != "" {
			nodeUnset(m, legacy)
		}
	})
}

// update 读-改-写配置文件的顶层 mapping；文件不存在时从空 mapping 起步。
func update(mut func(m *yaml.Node)) error {
	p, err := Path()
	if err != nil {
		return err
	}
	doc := &yaml.Node{Kind: yaml.DocumentNode}
	data, err := os.ReadFile(p)
	switch {
	case os.IsNotExist(err):
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	case err != nil:
		return fmt.Errorf("读取配置文件 %s: %w", p, err)
	default:
		if err := yaml.Unmarshal(data, doc); err != nil {
			return fmt.Errorf("解析配置文件 %s: %w（请修复或删除该文件）", p, err)
		}
		if len(doc.Content) == 0 {
			doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
		}
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode {
		return fmt.Errorf("配置文件 %s 顶层必须是键值映射（请修复或删除该文件）", p)
	}
	mut(m)
	out, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	return writeFile(out)
}

func writeFile(data []byte) error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return err
	}
	// WriteFile 的权限只在创建时生效；文件被手工建过（umask 0644）时也要压回 0600（含 token）
	return os.Chmod(p, 0o600)
}

// nodeSet 在 mapping 上设置键值；已存在则原地改值（保留该键上的注释）。
func nodeSet(m *yaml.Node, key, value string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			v.Kind = yaml.ScalarNode
			v.Tag = "!!str"
			v.Value = value
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value},
	)
}

// nodeRenameKey 把旧键原地改名为新键；新键已存在时返回 false 交给调用方清理旧键。
func nodeRenameKey(m *yaml.Node, from, to string) bool {
	fromIdx := -1
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch m.Content[i].Value {
		case to:
			return false
		case from:
			fromIdx = i
		}
	}
	if fromIdx < 0 {
		return true
	}
	m.Content[fromIdx].Value = to
	return true
}

func nodeUnset(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}
