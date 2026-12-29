package main

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

const egressNoProxyHint = "localhost,127.0.0.1,.svc,.cluster.local"

type cloudEgressScope struct {
	Project     string `json:"project"`
	Environment string `json:"environment"`
}

type cloudEgressPublicService struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Description string   `json:"description"`
	Domains     []string `json:"domains"`
	BillingMode string   `json:"billing_mode"`
}

type cloudEgressGrant struct {
	ID           string             `json:"id"`
	Workspace    string             `json:"workspace"`
	AllowAll     bool               `json:"allow_all"`
	Domains      []string           `json:"domains"`
	Environments []cloudEgressScope `json:"environments"`
	Note         string             `json:"note"`
	State        string             `json:"state"`
	Reason       string             `json:"reason"`
	RequestedBy  string             `json:"requested_by"`
	DecidedBy    *string            `json:"decided_by"`
	DecidedAt    *time.Time         `json:"decided_at"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
	RevokedAt    *time.Time         `json:"revoked_at"`
}

type cloudWorkspaceEgress struct {
	ApprovalMode   string                     `json:"approval_mode"`
	CanManage      bool                       `json:"can_manage"`
	PublicServices []cloudEgressPublicService `json:"public_services"`
	Grants         []cloudEgressGrant         `json:"grants"`
	ProxyHost      string                     `json:"proxy_host"`
	ProxyPort      int                        `json:"proxy_port"`
}

type egressGrantInput struct {
	AllowAll     bool               `json:"allow_all,omitempty"`
	Domains      []string           `json:"domains,omitempty"`
	Environments []cloudEgressScope `json:"environments,omitempty"`
	Note         string             `json:"note,omitempty"`
}

var egressGrantStateLabels = map[string]string{
	"pending_approval": "待审批",
	"active":           "已生效",
	"rejected":         "已驳回",
	"disabled":         "已禁用",
	"revoked":          "已撤销",
}

func egressApprovalModeLabel(mode string) string {
	switch mode {
	case "auto":
		return "自动生效（普通域名提交即生效，泛域名仍需人工审核）"
	case "manual":
		return "人工审批（提交后需平台管理员审核）"
	}
	return mode
}

func egressGrantStateLabel(state string) string {
	if label := egressGrantStateLabels[state]; label != "" {
		return label
	}
	return state
}

func egressBillingLabel(mode string) string {
	switch mode {
	case "free":
		return "免费"
	case "metered":
		return "计量"
	}
	return mode
}

func egressBasePath(workspace string) string {
	return "/v1/workspaces/" + url.PathEscape(workspace) + "/egress"
}

func egressGrantPath(workspace, id string) string {
	return egressBasePath(workspace) + "/grants/" + url.PathEscape(id)
}

func egressProxyAddress(e cloudWorkspaceEgress) string {
	if e.ProxyHost == "" {
		return "-"
	}
	if e.ProxyPort <= 0 {
		return e.ProxyHost
	}
	return fmt.Sprintf("%s:%d", e.ProxyHost, e.ProxyPort)
}

func egressProxyURL(e cloudWorkspaceEgress) string {
	if e.ProxyHost == "" || e.ProxyPort <= 0 {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", e.ProxyHost, e.ProxyPort)
}

func egressScopeText(scopes []cloudEgressScope) string {
	if len(scopes) == 0 {
		return "全部环境"
	}
	parts := make([]string, 0, len(scopes))
	for _, s := range scopes {
		parts = append(parts, s.Project+"/"+s.Environment)
	}
	return strings.Join(parts, ", ")
}

func egressGrantTargetText(g cloudEgressGrant) string {
	if g.AllowAll {
		return "全域名（不限域名）"
	}
	return strings.Join(g.Domains, ", ")
}

func writeEgressGrantTable(cmd *cobra.Command, grants []cloudEgressGrant) error {
	if len(grants) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "当前空间还没有出口许可；使用 `soulink workspace egress grant create --domains <域名>` 申请，或用 `--all` 申请全域名许可。")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "许可 ID\t域名\t状态\t作用范围\t原因\t申请时间")
	for _, g := range grants {
		reason := "-"
		if g.Reason != "" {
			reason = g.Reason
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			g.ID, egressGrantTargetText(g), egressGrantStateLabel(g.State),
			egressScopeText(g.Environments), reason, formatCloudTime(g.CreatedAt))
	}
	return w.Flush()
}

func resolveEgressWorkspace(cmd *cobra.Command, defaultBase string) (*cloudClient, cloudSpace, error) {
	client, err := newCloudClient(cmd, defaultBase)
	if err != nil {
		return nil, cloudSpace{}, err
	}
	space, err := resolveWorkspace(cmd, client)
	if err != nil {
		return nil, cloudSpace{}, err
	}
	return client, space, nil
}

func normalizeEgressDomains(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, raw := range values {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d == "" {
			continue
		}
		if strings.ContainsAny(d, " \t/") || strings.Contains(d, ":") {
			return nil, usagef("域名格式不合法：%q（请填写 example.com 或 *.example.com，不要包含协议、端口或路径）", raw)
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, usagef("请通过 --domains 指定至少一个外部域名（如 example.com 或 *.example.com）")
	}
	return out, nil
}

func egressScopesFromFlags(values []string) ([]cloudEgressScope, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make([]cloudEgressScope, 0, len(values))
	seen := map[string]bool{}
	for _, raw := range values {
		project, environment, err := splitEnvTarget(strings.TrimSpace(raw))
		if err != nil {
			return nil, err
		}
		key := project + "/" + environment
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, cloudEgressScope{Project: project, Environment: environment})
	}
	return out, nil
}

func newIdempotencyKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("生成幂等键失败：%w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// addWorkspaceEgressCommands 挂载 workspace egress 子命令组。
func addWorkspaceEgressCommands(workspace *cobra.Command, defaultBase string) {
	egress := &cobra.Command{
		Use:   "egress",
		Short: "查看出口代理并管理外部域名许可",
		Long: "查看集群内受控出口代理（HTTP/HTTPS 正向代理）、平台公开服务目录，并申请、查看、撤销本空间的外部域名访问许可。\n\n" +
			"租户环境默认阻断外部出站。应用 Pod 需设置 HTTP_PROXY/HTTPS_PROXY 指向代理，且访问的域名在平台公开服务或本空间已生效许可中，" +
			"才会被代理放行；未授权域名、非 80/443 端口与内网目标会被拒绝。",
	}
	workspace.AddCommand(egress)

	show := &cobra.Command{
		Use:   "show",
		Short: "查看出口代理配置、公开服务与我的许可",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, space, err := resolveEgressWorkspace(cmd, defaultBase)
			if err != nil {
				return err
			}
			var out cloudWorkspaceEgress
			raw, err := client.request(cmd.Context(), http.MethodGet, egressBasePath(space.name), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			stdout := cmd.OutOrStdout()
			fmt.Fprintf(stdout, "空间：%s\n", space.name)
			fmt.Fprintf(stdout, "审批模式：%s\n", egressApprovalModeLabel(out.ApprovalMode))
			fmt.Fprintf(stdout, "代理地址：%s\n", egressProxyAddress(out))
			if proxyURL := egressProxyURL(out); proxyURL != "" {
				fmt.Fprintln(stdout, "应用 Pod 需显式配置代理才会经出口代理访问外部（环境变量示例）：")
				fmt.Fprintf(stdout, "  HTTP_PROXY=%s\n", proxyURL)
				fmt.Fprintf(stdout, "  HTTPS_PROXY=%s\n", proxyURL)
				fmt.Fprintf(stdout, "  NO_PROXY=%s\n", egressNoProxyHint)
			}
			if !out.CanManage {
				fmt.Fprintln(stdout, "当前账号只读：需空间 Owner 或 Manager 才能申请或撤销出口许可。")
			}

			fmt.Fprintf(stdout, "\n公开服务（%d）：\n", len(out.PublicServices))
			if len(out.PublicServices) == 0 {
				fmt.Fprintln(stdout, "平台暂未配置公开服务。")
			} else {
				w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
				fmt.Fprintln(w, "名称\t显示名\t域名\t计费\t说明")
				for _, s := range out.PublicServices {
					desc := s.Description
					if desc == "" {
						desc = "-"
					}
					name := s.DisplayName
					if name == "" {
						name = s.Name
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Name, name, strings.Join(s.Domains, ", "), egressBillingLabel(s.BillingMode), desc)
				}
				if err := w.Flush(); err != nil {
					return err
				}
			}

			fmt.Fprintf(stdout, "\n我的许可（%d）：\n", len(out.Grants))
			return writeEgressGrantTable(cmd, out.Grants)
		},
	}
	workspaceFlag(show)
	addJSONFlag(show)
	egress.AddCommand(show)

	grant := &cobra.Command{
		Use:   "grant",
		Short: "管理本空间的外部域名访问许可",
		Long: "管理本空间的外部域名访问许可。许可按空间归属，可用 --environment 限定到若干 项目/环境（不指定则对整个空间生效；--env 为弃用别名）。\n\n" +
			"普通域名（example.com）与单级泛域名（*.example.com）均可申请；泛域名必须由平台管理员人工审核，即使平台处于自动生效模式。" +
			"也可用 `grant create --all` 申请全域名许可（不限域名），仍经由出口代理且仅支持公网 HTTP/HTTPS 80/443，必须人工审核，每个空间同时只能有 1 条未撤销的全域名许可。" +
			"同一空间内待审批/已生效许可的域名不可重叠；空间最多 20 条未撤销许可，单个许可最多 50 个域名。",
	}
	egress.AddCommand(grant)

	list := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "列出本空间的出口许可及状态",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, space, err := resolveEgressWorkspace(cmd, defaultBase)
			if err != nil {
				return err
			}
			var out cloudWorkspaceEgress
			if _, err := client.request(cmd.Context(), http.MethodGet, egressBasePath(space.name), nil, nil, &out); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []cloudEgressGrant `json:"items"`
				}{out.Grants})
			}
			return writeEgressGrantTable(cmd, out.Grants)
		},
	}
	workspaceFlag(list)
	addJSONFlag(list)
	grant.AddCommand(list)

	create := &cobra.Command{
		Use:     "create",
		Aliases: []string{"request"},
		Short:   "申请出口许可（指定域名，或用 --all 申请全域名许可）",
		Long: "申请出口许可。域名以 --domains 提供（逗号分隔或重复指定），例如：\n" +
			"  soulink workspace egress grant create --domains api.example.com\n" +
			"  soulink workspace egress grant create --domains '*.example.com' --environment app/dev --note 对接外部 API\n\n" +
			"也可用 --all 申请全域名许可（不限域名），仍经由出口代理、仅 80/443、保留 SSRF 防护与审计：\n" +
			"  soulink workspace egress grant create --all --environment app/dev --note 重要任务需要访问多个外部 API\n" +
			"全域名许可必须由平台管理员人工审核；每个空间同一时间只能有 1 条未撤销的全域名许可，可用 --environment 限定作用环境。\n\n" +
			"域名不支持 IP、localhost、内部后缀（.local/.internal/.svc/.cluster.local）与 *.soulink.cam。\n" +
			"平台为自动审批模式时，普通域名提交后立即生效；泛域名、全域名或人工审批模式需平台管理员审核，之后通过 `grant list` 查看状态。",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			allowAll, _ := cmd.Flags().GetBool("all")
			rawDomains, _ := cmd.Flags().GetStringSlice("domains")
			var domains []string
			if allowAll {
				if len(rawDomains) > 0 {
					return usagef("--all 与 --domains 不能同时使用：全域名许可不接受域名列表")
				}
			} else {
				var err error
				domains, err = normalizeEgressDomains(rawDomains)
				if err != nil {
					return err
				}
			}
			rawScopes, _ := cmd.Flags().GetStringArray("environment")
			legacyScopes, _ := cmd.Flags().GetStringArray("env")
			rawScopes = append(rawScopes, legacyScopes...)
			scopes, err := egressScopesFromFlags(rawScopes)
			if err != nil {
				return err
			}
			note, _ := cmd.Flags().GetString("note")
			note = strings.TrimSpace(note)
			client, space, err := resolveEgressWorkspace(cmd, defaultBase)
			if err != nil {
				return err
			}
			key, err := newIdempotencyKey()
			if err != nil {
				return err
			}
			input := egressGrantInput{AllowAll: allowAll, Domains: domains, Environments: scopes, Note: note}
			headers := http.Header{}
			headers.Set("Idempotency-Key", key)
			var out cloudEgressGrant
			raw, err := client.requestWithHeaders(cmd.Context(), http.MethodPost, egressBasePath(space.name)+"/grants", nil, input, &out, headers)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			stdout := cmd.OutOrStdout()
			scopeText := ""
			if len(out.Environments) > 0 {
				scopeText = fmt.Sprintf("，作用范围：%s", egressScopeText(out.Environments))
			}
			target := egressGrantTargetText(out)
			switch out.State {
			case "active":
				_, err = fmt.Fprintf(stdout, "已创建出口许可 %s（状态：%s，域名：%s%s）\n",
					out.ID, egressGrantStateLabel(out.State), target, scopeText)
			case "pending_approval":
				if _, err = fmt.Fprintf(stdout, "已提交出口许可 %s（状态：%s，域名：%s%s）\n",
					out.ID, egressGrantStateLabel(out.State), target, scopeText); err != nil {
					return err
				}
				switch {
				case out.AllowAll:
					_, err = fmt.Fprintln(stdout, "全域名许可必须由平台管理员人工审核；批准后才会生效，可通过 `soulink workspace egress show` 查看状态。")
				case egressHasWildcard(out.Domains):
					_, err = fmt.Fprintln(stdout, "泛域名必须由平台管理员人工审核；审批通过后才会生效，可通过 `soulink workspace egress show` 查看状态。")
				default:
					_, err = fmt.Fprintln(stdout, "当前空间需人工审批；审批通过后才会生效，可通过 `soulink workspace egress show` 查看状态。")
				}
			default:
				_, err = fmt.Fprintf(stdout, "已提交出口许可 %s（状态：%s，域名：%s%s）\n",
					out.ID, egressGrantStateLabel(out.State), target, scopeText)
			}
			return err
		},
	}
	workspaceFlag(create)
	create.Flags().StringSlice("domains", nil, "外部域名列表，逗号分隔或重复指定（如 example.com,*.example.com）")
	create.Flags().Bool("all", false, "申请全域名许可（不限域名；仍需人工审核，仅公网 HTTP/HTTPS 80/443，经出口代理）")
	create.Flags().StringArray("environment", nil, "限定生效的环境，格式为 项目/环境，可重复指定；不指定则整个空间生效")
	create.Flags().StringArray("env", nil, "已弃用：请改用 --environment")
	_ = create.Flags().MarkDeprecated("env", "请使用 --environment")
	create.Flags().String("note", "", "申请说明（最多 300 个字符）")
	addJSONFlag(create)
	grant.AddCommand(create)

	revoke := &cobra.Command{
		Use:     "revoke <许可ID>",
		Aliases: []string{"remove", "rm", "delete"},
		Short:   "撤销出口许可（立即从代理策略移除）",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return usagef("请指定要撤销的许可 ID（可通过 `soulink workspace egress grant list` 查看）")
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, space, err := resolveEgressWorkspace(cmd, defaultBase)
			if err != nil {
				return err
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认撤销出口许可 %s？撤销后使用该许可的出站访问将立即失效，输入 y 确认: ", id)); err != nil {
				return err
			}
			var out cloudEgressGrant
			raw, err := client.request(cmd.Context(), http.MethodDelete, egressGrantPath(space.name, id), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "出口许可 %s 已撤销（域名：%s）\n", out.ID, egressGrantTargetText(out))
			return err
		},
	}
	workspaceFlag(revoke)
	revoke.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(revoke)
	grant.AddCommand(revoke)
}

func egressHasWildcard(domains []string) bool {
	for _, d := range domains {
		if strings.HasPrefix(d, "*.") {
			return true
		}
	}
	return false
}
