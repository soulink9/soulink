package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/auth"
	"github.com/soulink9/soulink/internal/config"
)

type cloudToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Token      *string    `json:"token"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type tokenSummary struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Revoked    *bool      `json:"revoked,omitempty"`
}

type tunnelToken struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Token      string     `json:"token"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Revoked    bool       `json:"revoked"`
}

func validTokenName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) == 0 || utf8.RuneCountInString(name) > 64 {
		return "", usagef("令牌名称需为 1–64 个字符")
	}
	return name, nil
}

func printTokenTable(cmd *cobra.Command, items []tokenSummary) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\t名称\t前缀\t创建时间\t最近使用\t状态")
	for _, item := range items {
		state := "有效"
		if item.Revoked != nil && *item.Revoked {
			state = "已撤销"
		}
		prefix := item.Prefix
		if prefix == "" {
			prefix = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", item.ID, item.Name, prefix, formatCloudTime(item.CreatedAt), formatCloudTimePtr(item.LastUsedAt), state)
	}
	return w.Flush()
}

func pickTokenByIDOrName[T any](items []T, key string, idOf func(T) string, nameOf func(T) string) (int, error) {
	for i, item := range items {
		if idOf(item) == key {
			return i, nil
		}
	}
	matches := []int{}
	for i, item := range items {
		if nameOf(item) == key {
			matches = append(matches, i)
		}
	}
	switch len(matches) {
	case 0:
		return -1, conflictError(fmt.Errorf("未找到令牌 %s（可用 `list` 查看 ID）", key))
	case 1:
		return matches[0], nil
	default:
		return -1, conflictError(fmt.Errorf("存在多个名为 %s 的令牌，请使用令牌 ID", key))
	}
}

// addTokenCommands 注册统一的令牌管理入口：soulink token {tunnel|cloud} {list|show|create|revoke}。
func addTokenCommands(root *cobra.Command, defaultBase string) {
	tokenCmd := &cobra.Command{
		Use:   "token",
		Short: "管理 Tunnel 与 Cloud 的个人 API 令牌（自动化凭据）",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	tokenCmd.AddCommand(newTunnelTokenCmd(), newCloudTokenCmd(defaultBase))
	root.AddCommand(tokenCmd)
}

// ---------- Cloud 令牌 ----------

func newCloudTokenCmd(defaultBase string) *cobra.Command {
	cloud := &cobra.Command{Use: "cloud", Short: "管理 Cloud 个人 API 令牌（slc_，长期有效）"}

	list := &cobra.Command{
		Use:   "list",
		Short: "列出当前用户的 Cloud API 令牌（不显示明文）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			raws, err := client.listAll(cmd.Context(), "/v1/me/tokens")
			if err != nil {
				return err
			}
			summaries := make([]tokenSummary, 0, len(raws))
			for _, raw := range raws {
				var item cloudToken
				if err := json.Unmarshal(raw, &item); err != nil {
					return errors.New("无法解析 Cloud 响应")
				}
				summaries = append(summaries, tokenSummary{
					ID: item.ID, Name: item.Name, Prefix: item.Prefix,
					CreatedAt: item.CreatedAt, ExpiresAt: item.ExpiresAt, LastUsedAt: item.LastUsedAt,
				})
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []tokenSummary `json:"items"`
				}{summaries})
			}
			return printTokenTable(cmd, summaries)
		},
	}
	addJSONFlag(list)

	show := &cobra.Command{
		Use:   "show <ID|名称>",
		Short: "显示 Cloud API 令牌完整明文，供复制使用",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			raws, err := client.listAll(cmd.Context(), "/v1/me/tokens")
			if err != nil {
				return err
			}
			items := make([]cloudToken, 0, len(raws))
			for _, raw := range raws {
				var item cloudToken
				if err := json.Unmarshal(raw, &item); err != nil {
					return errors.New("无法解析 Cloud 响应")
				}
				items = append(items, item)
			}
			idx, err := pickTokenByIDOrName(items, strings.TrimSpace(args[0]), func(t cloudToken) string { return t.ID }, func(t cloudToken) string { return t.Name })
			if err != nil {
				return err
			}
			item := items[idx]
			if item.Token == nil || *item.Token == "" {
				return errors.New("该令牌为旧版仅哈希令牌，无法显示明文，请重新创建")
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raws[idx])
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "令牌      %s\n", *item.Token)
			fmt.Fprintf(out, "名称      %s\n", item.Name)
			fmt.Fprintf(out, "ID        %s\n", item.ID)
			fmt.Fprintf(out, "前缀      %s\n", item.Prefix)
			fmt.Fprintf(out, "创建时间  %s\n", formatCloudTime(item.CreatedAt))
			fmt.Fprintf(out, "最近使用  %s\n", formatCloudTimePtr(item.LastUsedAt))
			return nil
		},
	}
	addJSONFlag(show)

	create := &cobra.Command{
		Use:   "create <名称>",
		Short: "创建 Cloud API 令牌（长期有效，可随时查看复制）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := validTokenName(args[0])
			if err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			var issued struct {
				Token string     `json:"token"`
				Info  cloudToken `json:"info"`
			}
			raw, err := client.request(cmd.Context(), http.MethodPost, "/v1/me/tokens", nil, map[string]string{"name": name}, &issued)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "已创建 Cloud API 令牌：%s\n", issued.Info.Name)
			fmt.Fprintf(out, "  令牌      %s\n", issued.Token)
			fmt.Fprintf(out, "  前缀      %s\n", issued.Info.Prefix)
			fmt.Fprintf(out, "  ID        %s\n", issued.Info.ID)
			fmt.Fprintln(out, "  有效期    长期有效，可随时用 `soulink token cloud show <ID|名称>` 查看复制。")
			return nil
		},
	}
	addJSONFlag(create)

	revoke := &cobra.Command{
		Use:   "revoke <ID>",
		Short: "撤销 Cloud API 令牌（立即生效）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return usagef("请指定要撤销的令牌 ID")
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认撤销令牌 %s？输入 y 确认: ", id)); err != nil {
				return err
			}
			if _, err := client.request(cmd.Context(), http.MethodDelete, "/v1/me/tokens/"+url.PathEscape(id), nil, nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{"id": id, "revoked": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已撤销令牌 %s\n", id)
			return err
		},
	}
	revoke.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(revoke)

	cloud.AddCommand(list, show, create, revoke)
	return cloud
}

// ---------- Tunnel 令牌 ----------

type tunnelClient struct {
	base  string
	token string
	oidc  bool
	http  *http.Client
}

func normalizeTunnelBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", usagef("Tunnel 地址不能为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", usagef("无效的 Tunnel 地址：%s", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// newTunnelClient 解析 Tunnel 地址与凭据（用于令牌管理）：
// 地址优先级：--tunnel-server > SOULINK_TUNNEL_SERVER > SOULINK_SERVER >
// 配置文件 tunnel_server / server > 登录会话 server_tunnel > 内置默认。
// 凭据优先级：--tunnel-token > SOULINK_TUNNEL_TOKEN > SOULINK_TOKEN > 匹配主机的配置令牌 >
// OIDC 登录会话（目标地址须与会话记录一致）。显式令牌失败不回退登录会话。
func newTunnelClient(cmd *cobra.Command) (*tunnelClient, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	sess, err := auth.LoadCurrent()
	if err != nil {
		return nil, err
	}
	cfgServer, _ := cfg.EffectiveTunnelServer()
	cfgToken, _ := cfg.EffectiveTunnelToken()
	raw := firstNonEmpty(flagString(cmd, "tunnel-server"), os.Getenv(envTunnelServer), os.Getenv(envServer), cfgServer)
	if raw == "" && sess != nil {
		raw = sess.TunnelServer()
	}
	if raw == "" {
		raw = defaultServer
	}
	base, err := normalizeTunnelBase(raw)
	if err != nil {
		return nil, err
	}
	client := &tunnelClient{
		base: base,
		http: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if token := firstNonEmpty(flagString(cmd, "tunnel-token"), os.Getenv(envTunnelToken), os.Getenv(envToken)); token != "" {
		client.token = token
		return client, nil
	}
	if cfgToken != "" && cfgServer != "" && sameServerHost(cfgServer, base) {
		client.token = cfgToken
		return client, nil
	}
	if cfgToken != "" && cfgServer == "" && cfg.TunnelToken != "" && sameServerHost(defaultServer, base) {
		client.token = cfgToken
		return client, nil
	}
	if sess != nil {
		expected := sess.TunnelServer()
		if expected != "" && sameServerHost(expected, base) {
			client.oidc = true
			return client, nil
		}
		if cfgToken == "" || cfgServer != "" {
			return nil, usagef("当前登录会话对应的 Tunnel 地址是 %s，与目标 %s 不一致；请重新 `soulink auth login` 或使用 --tunnel-token / SOULINK_TUNNEL_TOKEN", expected, base)
		}
	}
	if cfgToken != "" && cfgServer == "" && cfg.TunnelToken == "" {
		client.token = cfgToken
		return client, nil
	}
	return nil, authError(fmt.Errorf("未登录 Soulink Tunnel：请执行 `soulink auth login`，或设置 SOULINK_TUNNEL_TOKEN / --tunnel-token"))
}

func (c *tunnelClient) bearer(ctx context.Context, forceRefresh bool) (string, error) {
	if !c.oidc {
		return c.token, nil
	}
	token, err := auth.AccessToken(ctx, forceRefresh)
	if err != nil {
		if errors.Is(err, auth.ErrLoginRequired) {
			return "", authError(fmt.Errorf("登录已失效，请重新执行 `soulink auth login`：%w", err))
		}
		return "", fmt.Errorf("刷新登录凭据失败：%w", err)
	}
	if token == "" {
		return "", authError(errors.New("登录凭据为空，请重新执行 `soulink auth login`"))
	}
	return token, nil
}

func (c *tunnelClient) do(ctx context.Context, method, path string, input, out any) ([]byte, error) {
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	target := c.base + "/_soulink/api" + path
	retried := false
	for {
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		token, err := c.bearer(ctx, retried)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("无法连接 Soulink Tunnel（%s）：%w", c.base, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if readErr != nil {
			return nil, errors.New("读取 Tunnel 响应失败")
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			if out != nil && len(bytes.TrimSpace(body)) > 0 {
				if err := json.Unmarshal(body, out); err != nil {
					return body, errors.New("无法解析 Tunnel 响应")
				}
			}
			return body, nil
		}
		if res.StatusCode == http.StatusUnauthorized && c.oidc && !retried {
			retried = true
			continue
		}
		msg := ""
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			if msg == "" {
				msg = "未认证或无权限"
			}
			return nil, authError(fmt.Errorf("Tunnel 认证失败：%s（HTTP %d）", msg, res.StatusCode))
		case http.StatusNotFound:
			if msg == "" {
				return nil, conflictError(fmt.Errorf("未找到目标或令牌（HTTP %d）", res.StatusCode))
			}
			return nil, conflictError(fmt.Errorf("未找到目标或令牌（%s，HTTP %d）", msg, res.StatusCode))
		case http.StatusBadRequest:
			if msg == "" {
				msg = "请求参数不合法"
			}
			return nil, usagef("Tunnel 请求失败：%s（HTTP %d）", msg, res.StatusCode)
		default:
			if msg == "" {
				msg = fmt.Sprintf("Tunnel 请求失败（HTTP %d）", res.StatusCode)
			}
			return nil, errors.New(msg)
		}
	}
}

func (c *tunnelClient) listTokens(ctx context.Context) ([]tunnelToken, int, error) {
	var res struct {
		Tokens []tunnelToken `json:"tokens"`
		Max    int           `json:"max"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/me/tokens", nil, &res); err != nil {
		return nil, 0, err
	}
	return res.Tokens, res.Max, nil
}

func tunnelTokenPrefix(token string) string {
	if token == "" {
		return ""
	}
	if len(token) > 8 {
		return token[:8] + "…"
	}
	return token
}

func newTunnelTokenCmd() *cobra.Command {
	tunnel := &cobra.Command{Use: "tunnel", Short: "管理 Tunnel 个人 API 令牌（sk_，长期有效）"}

	list := &cobra.Command{
		Use:   "list",
		Short: "列出当前 Tunnel 账号的 API 令牌（不显示明文）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			tokens, _, err := client.listTokens(cmd.Context())
			if err != nil {
				return err
			}
			summaries := make([]tokenSummary, 0, len(tokens))
			for _, t := range tokens {
				revoked := t.Revoked
				summaries = append(summaries, tokenSummary{
					ID: strconv.FormatInt(t.ID, 10), Name: t.Name, Prefix: tunnelTokenPrefix(t.Token),
					CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, Revoked: &revoked,
				})
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []tokenSummary `json:"items"`
				}{summaries})
			}
			return printTokenTable(cmd, summaries)
		},
	}
	addJSONFlag(list)

	show := &cobra.Command{
		Use:   "show <ID|名称>",
		Short: "显示 Tunnel API 令牌完整明文，供复制使用",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			tokens, _, err := client.listTokens(cmd.Context())
			if err != nil {
				return err
			}
			idx, err := pickTokenByIDOrName(tokens, strings.TrimSpace(args[0]),
				func(t tunnelToken) string { return strconv.FormatInt(t.ID, 10) },
				func(t tunnelToken) string { return t.Name })
			if err != nil {
				return err
			}
			item := tokens[idx]
			if item.Revoked || item.Token == "" {
				return errors.New("令牌已撤销或不可用，无法显示明文")
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{
					"id": strconv.FormatInt(item.ID, 10), "name": item.Name, "token": item.Token,
					"created_at": item.CreatedAt, "last_used_at": item.LastUsedAt,
				})
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "令牌      %s\n", item.Token)
			fmt.Fprintf(out, "名称      %s\n", item.Name)
			fmt.Fprintf(out, "ID        %d\n", item.ID)
			fmt.Fprintf(out, "创建时间  %s\n", formatCloudTime(item.CreatedAt))
			fmt.Fprintf(out, "最近使用  %s\n", formatCloudTimePtr(item.LastUsedAt))
			return nil
		},
	}
	addJSONFlag(show)

	create := &cobra.Command{
		Use:   "create <名称>",
		Short: "创建 Tunnel API 令牌（长期有效，可随时查看复制）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := validTokenName(args[0])
			if err != nil {
				return err
			}
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			var issued struct {
				ID    int64  `json:"id"`
				Name  string `json:"name"`
				Token string `json:"token"`
			}
			raw, err := client.do(cmd.Context(), http.MethodPost, "/me/tokens", map[string]string{"name": name}, &issued)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "已创建 Tunnel API 令牌：%s\n", issued.Name)
			fmt.Fprintf(out, "  令牌      %s\n", issued.Token)
			fmt.Fprintf(out, "  ID        %d\n", issued.ID)
			fmt.Fprintln(out, "  有效期    长期有效，可随时用 `soulink token tunnel show <ID|名称>` 查看复制。")
			return nil
		},
	}
	addJSONFlag(create)

	revoke := &cobra.Command{
		Use:   "revoke <ID>",
		Short: "撤销 Tunnel API 令牌（立即生效）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return usagef("请指定要撤销的令牌 ID")
			}
			if _, err := strconv.ParseInt(id, 10, 64); err != nil {
				return usagef("Tunnel 令牌 ID 必须为数字：%s", id)
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认撤销令牌 %s？输入 y 确认: ", id)); err != nil {
				return err
			}
			if _, err := client.do(cmd.Context(), http.MethodDelete, "/me/tokens/"+url.PathEscape(id), nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{"id": id, "revoked": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已撤销令牌 %s\n", id)
			return err
		},
	}
	revoke.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(revoke)

	tunnel.AddCommand(list, show, create, revoke)
	return tunnel
}
