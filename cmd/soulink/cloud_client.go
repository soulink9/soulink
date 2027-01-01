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
	"quota_below_usage":            "目标配额低于环境当前已用量，请先缩减工作负载或删除多余 PVC 后再调整",
	"quota_usage_unavailable":      "无法读取环境当前配额用量，暂不能调整配额，请稍后重试",
	"environment_immutable":        "外部维护（已有 Namespace）环境不支持该操作",
	"environment_busy":             "环境正在开通或同步中，暂不能执行该操作",
	"external_environment":         "外部维护的环境不提供资源视图",
	"log_not_available":            "该容器没有上一次终止的日志",
	"too_many_streams":             "日志流连接数已达上限，请关闭其他日志窗口",
	"stream_rate_limited":          "日志输出速率超过限制",
	"slow_consumer":                "日志流读取过慢，已断开",
	"stream_expired":               "日志流已达到最长持续时间，请重新连接",
	"registry_unavailable":         "镜像仓库暂不可用或尚未启用，请稍后重试",
	"registry_not_found":           "镜像仓库、标签或 digest 不存在（或不属于当前空间）",
	"access_denied":                "当前空间角色无权执行该操作（删除镜像需要 Manager 及以上权限）",
	"registry_namespace_reserved":  "该空间是平台保留命名空间，未启用独立镜像仓库",
	"invalid_registry_request":     "镜像仓库请求参数不合法：请检查仓库名、tag/digest 格式、label 长度与凭据有效期（5 分钟–168 小时）",
	"credential_limit":             "本人有效的镜像仓库凭据已达上限（最多 20 个），请先吊销不再使用的凭据",
	"credential_not_found":         "凭据不存在或不属于当前账号",
	"upstream_forbidden":           "集群未授予当前角色该资源的操作权限",
	"upstream_timeout":             "集群接口响应超时，请稍后重试",
	"upstream_error":               "集群接口返回异常，请稍后重试",
	"service_unavailable":          "Cloud 服务暂时不可用，请稍后重试",
}

type cloudError struct {
	Status    int             `json:"-"`
	Code      string          `json:"code"`
	Message   string          `json:"message"`
	Details   json.RawMessage `json:"details,omitempty"`
	RequestID string          `json:"request_id"`

	// hintSuffix 由具体命令补充的上下文文案，追加在通用提示之后，不改变全局映射。
	hintSuffix string
}

func (e *cloudError) hint() string {
	switch e.Code {
	case "quota_below_usage":
		return quotaBelowUsageHint(e.Details)
	case "quota_usage_unavailable":
		if reason := quotaUsageUnavailableReason(e.Details); reason != "" {
			return "无法读取环境当前配额用量（原因：" + reason + "），暂不能调整，请稍后重试"
		}
	case "invalid_request":
		if strings.Contains(e.Message, "多个容器") {
			return "请求参数不合法：该 Pod 包含多个容器，请用 -c 指定容器"
		}
	}
	if hint := cloudErrorHints[e.Code]; hint != "" {
		return hint
	}
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("Cloud 请求失败（HTTP %d）", e.Status)
}

// quotaBelowUsageHint 按 details.dimensions 渲染逐维用量提示，字段与 Cloud 前端一致。
func quotaBelowUsageHint(raw json.RawMessage) string {
	fallback := "目标配额低于环境当前已用量，请先缩减工作负载或删除多余 PVC 后再调整"
	if len(raw) == 0 {
		return fallback
	}
	var payload struct {
		Dimensions map[string]struct {
			Used   int64 `json:"used"`
			Target int64 `json:"target"`
		} `json:"dimensions"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || len(payload.Dimensions) == 0 {
		return fallback
	}
	dims := []struct {
		key   string
		label string
		unit  func(int64) string
	}{
		{"cpu_millicores", "CPU", formatCPU},
		{"memory_bytes", "内存", formatBytes},
		{"ephemeral_storage_bytes", "临时盘", formatBytes},
		{"storage_bytes", "持久存储", formatBytes},
	}
	parts := make([]string, 0, len(dims))
	for _, d := range dims {
		v, ok := payload.Dimensions[d.key]
		if !ok {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s（当前 %s > 目标 %s）", d.label, d.unit(v.Used), d.unit(v.Target)))
	}
	if len(parts) == 0 {
		return fallback
	}
	return "目标配额低于环境当前已用量：" + strings.Join(parts, "；") + "。请先缩减工作负载或删除多余 PVC 后再调整。"
}

func quotaUsageUnavailableReason(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Reason)
}

func (e *cloudError) Error() string {
	hint := e.hint()
	if e.hintSuffix != "" {
		hint += "（" + e.hintSuffix + "）"
	}
	if e.Code != "" && e.Code != "http_error" {
		return fmt.Sprintf("%s（%s，HTTP %d）", hint, e.Code, e.Status)
	}
	return fmt.Sprintf("%s（HTTP %d）", hint, e.Status)
}

// withErrorSuffix 为指定错误码补充命令上下文文案；非该错误码时原样返回。
func withErrorSuffix(err error, code, suffix string) error {
	var ce *cloudError
	if errors.As(err, &ce) && ce.Code == code {
		clone := *ce
		clone.hintSuffix = suffix
		return &clone
	}
	return err
}

// parseCloudError 从非 2xx 响应体解析 Cloud 错误对象，普通请求与流式请求共用。
func parseCloudError(status int, body []byte) *cloudError {
	ce := &cloudError{Status: status, Code: "http_error"}
	if len(bytes.TrimSpace(body)) > 0 {
		_ = json.Unmarshal(body, ce)
		if ce.Code == "" {
			ce.Code = "http_error"
		}
	}
	return ce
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
		return nil, parseCloudError(res.StatusCode, body)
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

// stdinIsTerminal 判断输入是否为交互终端；测试可替换以覆盖确认交互。
var stdinIsTerminal = func(r io.Reader) bool {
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
		return usagef("已取消")
	}
	return nil
}
