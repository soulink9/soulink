package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/auth"
	"github.com/soulink9/soulink/internal/config"
)

// 固定退出码：0 成功、1 请求/服务失败、2 用法错误、3 未认证/无权限、4 不存在/冲突。
const (
	exitFailure  = 1
	exitUsage    = 2
	exitAuth     = 3
	exitConflict = 4
)

const (
	defaultCloudBase = "https://cloud.soulink.cam"
	envCloudToken    = "SOULINK_CLOUD_TOKEN"
	envCloudServer   = "SOULINK_CLOUD_SERVER"
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }
func (e *exitError) ExitCode() int { return e.code }

func usagef(format string, args ...any) error {
	return &exitError{code: exitUsage, err: fmt.Errorf(format, args...)}
}

func authError(err error) error {
	return &exitError{code: exitAuth, err: err}
}

func conflictError(err error) error {
	return &exitError{code: exitConflict, err: err}
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		return coded.ExitCode()
	}
	s := err.Error()
	for _, prefix := range []string{
		"unknown command", "unknown flag", "unknown shorthand flag", "flag needs an argument",
		"invalid argument", "accepts ", "requires ", "required flag(s)",
	} {
		if strings.Contains(s, prefix) {
			return exitUsage
		}
	}
	return exitFailure
}

var cloudErrorHints = map[string]string{
	"unauthenticated":              "未认证：请执行 `soulink auth login`，或设置有效的 SOULINK_CLOUD_TOKEN",
	"forbidden":                    "当前账号没有执行该操作的权限",
	"not_found":                    "未找到目标资源（空间、项目、环境或令牌不存在，或当前账号无权访问）",
	"confirmation_required":        "删除生产环境需要通过 --confirm 输入环境名确认",
	"protected_environment":        "个人默认环境或受保护环境不能删除",
	"project_not_empty":            "项目内仍有未删除的环境，请先执行 `soulink environment delete`",
	"workspace_not_empty":          "空间内仍有未删除的环境，无法删除",
	"personal_workspace_protected": "个人空间不能删除",
	"billing_outstanding":          "空间存在未结清的账单占用，暂不能删除",
	"invalid_request":              "请求参数不合法",
	"invalid_input":                "请求参数不合法",
	"validation_failed":            "请求参数校验失败",
	"invalid_token_request":        "令牌名称需为 1–64 个字符",
	"token_limit":                  "API 令牌数量已达上限（最多 50 个有效令牌）",
	"capacity_exhausted":           "环境名额不足或空间容量许可不足",
	"quota_exhausted":              "空间可用余额不足",
	"cluster_unavailable":          "暂无可用集群或目标集群暂不可用",
	"cluster_conflict":             "集群、名称或归属冲突",
	"kube_session_unavailable":     "环境未就绪或暂不可访问",
	"internal_error":               "Cloud 服务内部错误，请稍后重试",
	"project_failed":               "Cloud 服务处理失败，请稍后重试",
	"rate_limited":                 "请求过于频繁，请稍后重试",
	"too_many_requests":            "请求过于频繁，请稍后重试",
	"domain_invalid":               "入口域名参数不合法：前缀需为小写字母、数字或连字符（≤30，平台短域名须为单个标签），端口需为 1–65535 或合法端口名",
	"domain_reserved":              "该前缀为平台保留词，请更换前缀",
	"domain_conflict":              "该前缀已被占用或已退役（租户域名按空间不可复用，平台短域名全局唯一）",
	"domain_limit":                 "该环境的入口域名数量已达上限",
	"domain_blocked":               "入口域名已被平台封禁，请联系平台管理员",
	"cluster_ingress_unavailable":  "集群入口未配置或边缘未就绪，暂不可管理域名",
	"environment_not_ready":        "环境尚未就绪，暂不可管理域名",
	"environment_not_managed":      "该环境未由 Cloud 托管制备，不能管理域名",
	"egress_domain_invalid":        "出口域名不合法：仅支持小写域名或单级泛域名（*.example.com），不能是 IP、localhost、内部后缀或 soulink.cam",
	"egress_grant_conflict":        "该空间已有相同或重叠域名的待审批/生效出口许可",
	"egress_grant_limit":           "该空间的出口许可数量已达上限（最多 20 条未撤销许可）",
	"egress_scope_invalid":         "许可的环境作用范围不合法：格式为 项目/环境，且环境须存在（最多 50 个）",
	"egress_grant_state":           "出口许可当前状态不允许该操作",
}

type cloudError struct {
	Status    int    `json:"-"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func (e *cloudError) Error() string {
	hint := cloudErrorHints[e.Code]
	if hint == "" {
		if e.Message != "" {
			hint = e.Message
		} else {
			hint = fmt.Sprintf("Cloud 请求失败（HTTP %d）", e.Status)
		}
	}
	if e.Code != "" && e.Code != "http_error" {
		return fmt.Sprintf("%s（%s，HTTP %d）", hint, e.Code, e.Status)
	}
	return fmt.Sprintf("%s（HTTP %d）", hint, e.Status)
}

func (e *cloudError) ExitCode() int {
	switch {
	case e.Status == http.StatusUnauthorized, e.Status == http.StatusForbidden:
		return exitAuth
	case e.Status == http.StatusNotFound, e.Status == http.StatusConflict:
		return exitConflict
	case e.Status == http.StatusBadRequest:
		return exitUsage
	default:
		return exitFailure
	}
}

type cloudClient struct {
	base  string
	token string
	oidc  bool
	http  *http.Client
}

// flagString 读取指定 flag 的非空字符串值；兼容持久参数与根级参数。
func flagString(cmd *cobra.Command, name string) string {
	if cmd == nil {
		return ""
	}
	if f := cmd.Flags().Lookup(name); f != nil {
		if v, err := cmd.Flags().GetString(name); err == nil && v != "" {
			return v
		}
	}
	if f := cmd.InheritedFlags().Lookup(name); f != nil {
		if v, err := cmd.InheritedFlags().GetString(name); err == nil && v != "" {
			return v
		}
	}
	if r := cmd.Root(); r != nil {
		if f := r.PersistentFlags().Lookup(name); f != nil {
			if v, err := r.PersistentFlags().GetString(name); err == nil && v != "" {
				return v
			}
		}
		if f := r.Flags().Lookup(name); f != nil {
			if v, err := r.Flags().GetString(name); err == nil && v != "" {
				return v
			}
		}
	}
	return ""
}

// cloudServerOverride 读取 --cloud-server（根命令持久参数，子命令与 root 均可命中）。
func cloudServerOverride(cmd *cobra.Command) string {
	return flagString(cmd, "cloud-server")
}

func validCloudToken(token string) bool {
	return strings.HasPrefix(token, "slc_")
}

func normalizeCloudBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", usagef("Cloud 地址不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", usagef("无效的 Cloud 地址：%s", raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, "/v1")
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String(), nil
}

// newCloudClient 解析 Cloud 地址与凭据：
// 地址优先级：--cloud-server > SOULINK_CLOUD_SERVER > 配置文件 cloud_server >
// 登录会话记录/推导 > 内置默认。
// 凭据优先级：--cloud-token > SOULINK_CLOUD_TOKEN > 与目标主机匹配的配置文件 cloud_token >
// OIDC 登录会话（目标地址须与会话记录一致）。显式令牌失败不回退登录会话。
func newCloudClient(cmd *cobra.Command, defaultBase string) (*cloudClient, error) {
	sess, err := auth.LoadCurrent()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	cfgServer, _ := cfg.EffectiveCloudServer()
	raw := firstNonEmpty(flagString(cmd, "cloud-server"), os.Getenv(envCloudServer), cfgServer)
	if raw == "" && sess != nil {
		raw = sess.CloudServer()
	}
	if raw == "" {
		raw = defaultBase
	}
	base, err := normalizeCloudBase(raw)
	if err != nil {
		return nil, err
	}
	client := &cloudClient{
		base: base,
		http: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	if token := flagString(cmd, "cloud-token"); token != "" {
		if !validCloudToken(token) {
			return nil, usagef("--cloud-token 必须是 slc_ 开头的 Cloud API 令牌")
		}
		client.token = token
		return client, nil
	}
	if token := os.Getenv(envCloudToken); token != "" {
		if !validCloudToken(token) {
			return nil, usagef("%s 必须是 slc_ 开头的 Cloud API 令牌", envCloudToken)
		}
		client.token = token
		return client, nil
	}
	cfgToken, _ := cfg.EffectiveCloudToken()
	if cfgToken != "" && sameCloudHost(cfgServerOr(cfgServer, defaultBase), base) {
		if !validCloudToken(cfgToken) {
			return nil, usagef("配置文件 cloud_token 必须是 slc_ 开头的 Cloud API 令牌")
		}
		client.token = cfgToken
		return client, nil
	}
	if sess == nil {
		return nil, authError(fmt.Errorf("未登录 Soulink Cloud：请执行 `soulink auth login`，或设置 %s / --cloud-token", envCloudToken))
	}
	expectedRaw := sess.CloudServer()
	if expectedRaw == "" {
		return nil, usagef("登录会话缺少 Cloud 地址，请重新执行 `soulink auth login`，或设置 %s", envCloudToken)
	}
	expected, err := normalizeCloudBase(expectedRaw)
	if err != nil {
		return nil, usagef("登录会话记录的 Cloud 地址无效：%s", expectedRaw)
	}
	if base != expected {
		return nil, usagef("当前登录会话对应的 Cloud 地址是 %s，与目标 %s 不一致；请重新 `soulink auth login` 或设置 %s", expected, base, envCloudToken)
	}
	client.oidc = true
	return client, nil
}

// cfgServerOr 返回配置文件 Cloud 地址；未配置时视为只匹配内置默认地址。
func cfgServerOr(cfgServer, defaultBase string) string {
	if cfgServer != "" {
		return cfgServer
	}
	return defaultBase
}

// sameCloudHost 判断两个 Cloud 地址归一化后是否一致。
func sameCloudHost(a, b string) bool {
	na, err1 := normalizeCloudBase(a)
	nb, err2 := normalizeCloudBase(b)
	if err1 != nil || err2 != nil {
		return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
	}
	return na == nb
}

func (c *cloudClient) bearer(ctx context.Context, forceRefresh bool) (string, error) {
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

// do 发送请求并返回原始响应体；OIDC 会话遇 401 时强制刷新并重试一次。
func (c *cloudClient) do(ctx context.Context, method, path string, query url.Values, input any) ([]byte, error) {
	return c.doWithHeaders(ctx, method, path, query, input, nil)
}

// doWithHeaders 与 do 相同，但附加额外请求头（如 Idempotency-Key）。
func (c *cloudClient) doWithHeaders(ctx context.Context, method, path string, query url.Values, input any, headers http.Header) ([]byte, error) {
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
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
		for name, values := range headers {
			for _, value := range values {
				req.Header.Set(name, value)
			}
		}
		res, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("无法连接 Soulink Cloud（%s）：%w", c.base, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if readErr != nil {
			return nil, errors.New("读取 Cloud 响应失败")
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return body, nil
		}
		if res.StatusCode == http.StatusUnauthorized && c.oidc && !retried {
			retried = true
			continue
		}
		ce := cloudError{Status: res.StatusCode, Code: "http_error"}
		if len(bytes.TrimSpace(body)) > 0 {
			_ = json.Unmarshal(body, &ce)
			if ce.Code == "" {
				ce.Code = "http_error"
			}
		}
		return nil, &ce
	}
}

func (c *cloudClient) request(ctx context.Context, method, path string, query url.Values, input, out any) ([]byte, error) {
	return c.requestWithHeaders(ctx, method, path, query, input, out, nil)
}

func (c *cloudClient) requestWithHeaders(ctx context.Context, method, path string, query url.Values, input, out any, headers http.Header) ([]byte, error) {
	raw, err := c.doWithHeaders(ctx, method, path, query, input, headers)
	if err != nil {
		return nil, err
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return raw, errors.New("无法解析 Cloud 响应")
		}
	}
	return raw, nil
}

func addJSONFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, "以 JSON 输出原始响应")
}

func wantJSON(cmd *cobra.Command) bool {
	v, _ := cmd.Flags().GetBool("json")
	return v
}

func writeRawJSON(cmd *cobra.Command, raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	var buf bytes.Buffer
	if len(trimmed) == 0 {
		buf.WriteString("{}")
	} else if err := json.Indent(&buf, trimmed, "", "  "); err != nil {
		buf.Write(trimmed)
	}
	buf.WriteByte('\n')
	_, err := cmd.OutOrStdout().Write(buf.Bytes())
	return err
}

func writeJSONValue(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func stdinIsTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok || f.Name() == os.DevNull {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// confirmAction 在非 --yes 时要求交互终端用户输入 y 确认，避免脚本中误删。
func confirmAction(cmd *cobra.Command, yes bool, prompt string) error {
	if yes {
		return nil
	}
	if !stdinIsTerminal(cmd.InOrStdin()) {
		return usagef("非交互模式需要 --yes 确认")
	}
	fmt.Fprint(cmd.ErrOrStderr(), prompt)
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	if answer != "y" && answer != "yes" {
		return errors.New("已取消")
	}
	return nil
}

func formatCloudTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func formatCloudTimePtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return formatCloudTime(*t)
}
