package main

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

var cloudDomainPrefix = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

var domainStateLabels = map[string]string{
	"pending":  "待生效",
	"active":   "已生效",
	"failed":   "生效失败",
	"revoking": "撤销中",
	"revoked":  "已撤销",
}

var domainReasonLabels = map[string]string{
	"invalid_domain":              "域名参数不合法",
	"service_not_found":           "目标 Service 不存在",
	"service_invalid":             "目标 Service 不支持（需为带 selector 的 ClusterIP 且端口存在）",
	"namespace_not_found":         "环境 Namespace 不存在",
	"namespace_not_managed":       "环境 Namespace 未由 Cloud 托管",
	"namespace_conflict":          "环境 Namespace 状态冲突",
	"ownership_mismatch":          "集群对象归属标签不匹配，未执行操作",
	"access_denied":               "集群授权不足",
	"apply_failed":                "集群资源创建未完成",
	"apply_timeout":               "集群资源创建超时",
	"delete_failed":               "集群资源删除未完成",
	"delete_timeout":              "等待集群完成清理",
	"cluster_ingress_unavailable": "集群入口未配置或边缘未就绪",
	"cluster_disabled":            "集群已禁用",
	"cluster_paused":              "集群未启用",
	"cluster_waiting":             "集群等待接入",
	"cluster_offline":             "集群离线",
	"cluster_incompatible":        "集群能力不兼容",
	"environment_deleted":         "环境已删除",
}

var domainUnavailableLabels = map[string]string{
	"cluster_zone_unconfigured":   "集群尚未配置入口区域（zone）",
	"cluster_ingress_unavailable": "集群入口能力不可用",
	"edge_not_ready":              "集群边缘入口尚未就绪",
	"environment_not_ready":       "环境尚未就绪，暂不可管理域名",
	"environment_not_managed":     "该环境未由 Cloud 托管制备",
}

type cloudDomain struct {
	Prefix     string     `json:"prefix"`
	Hostname   string     `json:"hostname"`
	Zone       string     `json:"zone"`
	Service    string     `json:"service"`
	Port       string     `json:"port"`
	State      string     `json:"state"`
	Reason     string     `json:"reason"`
	Revision   int        `json:"revision"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	ObservedAt *time.Time `json:"observed_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

type cloudDomainList struct {
	Items             []cloudDomain `json:"items"`
	Zone              string        `json:"zone"`
	Available         bool          `json:"available"`
	UnavailableReason *string       `json:"unavailable_reason"`
	EnvironmentLimit  int           `json:"environment_limit"`
	CanManage         bool          `json:"can_manage"`
}

func domainStateLabel(state string) string {
	if label := domainStateLabels[state]; label != "" {
		return label
	}
	return state
}

func domainReasonLabel(reason string) string {
	if label := domainReasonLabels[reason]; label != "" {
		return label
	}
	return reason
}

func validDomainPrefixCmd(prefix, workspace string) bool {
	return len(prefix) > 0 && len(prefix) <= 30 && len(prefix)+1+len(workspace) <= 63 && cloudDomainPrefix.MatchString(prefix)
}

func resolveDomainTarget(cmd *cobra.Command, defaultBase, target string) (*cloudClient, string, string, string, error) {
	project, environment, err := splitEnvTarget(target)
	if err != nil {
		return nil, "", "", "", err
	}
	client, err := newCloudClient(cmd, defaultBase)
	if err != nil {
		return nil, "", "", "", err
	}
	space, err := resolveWorkspace(cmd, client)
	if err != nil {
		return nil, "", "", "", err
	}
	return client, space.name, project, environment, nil
}

func domainBasePath(workspace, project, environment string) string {
	return envPath(workspace, project, environment) + "/domains"
}

func domainDetailPath(workspace, project, environment, prefix string) string {
	return domainBasePath(workspace, project, environment) + "/" + url.PathEscape(prefix)
}

func domainTargetText(d cloudDomain) string {
	return d.Service + ":" + d.Port
}

func domainLastObserved(d cloudDomain) string {
	if d.ObservedAt != nil {
		return formatCloudTime(*d.ObservedAt)
	}
	if d.UpdatedAt != nil {
		return formatCloudTime(*d.UpdatedAt)
	}
	return "-"
}

func addDomainCommands(env *cobra.Command, defaultBase string) {
	domain := &cobra.Command{
		Use:   "domain",
		Short: "管理环境域名与入口访问",
		Long: "管理环境域名（<前缀>-<空间>.<zone>）。域名由平台托管 Ingress 与入口网络策略；" +
			"创建、改绑与撤销均通过 Cloud API 完成，集群侧异步生效。",
	}
	env.AddCommand(domain)

	list := &cobra.Command{
		Use:   "list <项目>/<环境>",
		Short: "列出环境域名及状态",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, workspace, project, environment, err := resolveDomainTarget(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			var out cloudDomainList
			raw, err := client.request(cmd.Context(), http.MethodGet, domainBasePath(workspace, project, environment), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			used := 0
			for _, item := range out.Items {
				if item.State != "revoked" {
					used++
				}
			}
			if out.Zone == "" {
				fmt.Fprintln(cmd.OutOrStdout(), "集群尚未配置域名入口区域（zone）")
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "入口区域：%s  上限：%d  已用：%d\n", out.Zone, out.EnvironmentLimit, used)
			}
			if !out.Available {
				reason := "环境或集群入口未就绪"
				if out.UnavailableReason != nil && *out.UnavailableReason != "" {
					if label := domainUnavailableLabels[*out.UnavailableReason]; label != "" {
						reason = label
					} else {
						reason = *out.UnavailableReason
					}
				}
				fmt.Fprintf(cmd.OutOrStdout(), "当前不可创建域名：%s\n", reason)
			}
			if !out.CanManage {
				fmt.Fprintln(cmd.OutOrStdout(), "当前账号只读：需环境 Editor 及以上角色才能新增或调整域名")
			}
			if len(out.Items) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "该环境还没有申请域名。")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "前缀\t访问地址\t目标\t状态\t原因\t版本\t最近观测")
			for _, d := range out.Items {
				reason := "-"
				if d.Reason != "" {
					reason = domainReasonLabel(d.Reason)
				}
				fmt.Fprintf(w, "%s\thttps://%s\t%s\t%s\t%s\t%d\t%s\n",
					d.Prefix, d.Hostname, domainTargetText(d), domainStateLabel(d.State), reason, d.Revision, domainLastObserved(d))
			}
			return w.Flush()
		},
	}
	workspaceFlag(list)
	addJSONFlag(list)
	domain.AddCommand(list)

	create := &cobra.Command{
		Use:   "create <项目>/<环境> <前缀>",
		Short: "申请环境域名（异步生效）",
		Long: "申请域名 <前缀>-<空间>.<zone>，绑定到同环境内的 ClusterIP Service 端口。" +
			"前缀需为小写字母、数字或连字符（≤30 字符），不可使用平台保留词。",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			service, _ := cmd.Flags().GetString("service")
			port, _ := cmd.Flags().GetString("port")
			service, port = strings.TrimSpace(service), strings.TrimSpace(port)
			if service == "" || port == "" {
				return usagef("请通过 --service 与 --port 指定目标 Service 与端口")
			}
			client, workspace, project, environment, err := resolveDomainTarget(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			prefix := args[1]
			if !validDomainPrefixCmd(prefix, workspace) {
				return usagef("前缀须为 1–30 位小写字母、数字或内部短横线，且总主机名标签不超过 63 字符")
			}
			var out cloudDomain
			raw, err := client.request(cmd.Context(), http.MethodPost, domainBasePath(workspace, project, environment), nil,
				map[string]string{"prefix": prefix, "service": service, "port": port}, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已提交域名 %s（状态：%s，目标：%s，版本 %d）\n",
				out.Hostname, domainStateLabel(out.State), domainTargetText(out), out.Revision)
			return err
		},
	}
	workspaceFlag(create)
	create.Flags().String("service", "", "同环境内 ClusterIP Service 名称")
	create.Flags().String("port", "", "Service 端口号或端口名")
	_ = create.MarkFlagRequired("service")
	_ = create.MarkFlagRequired("port")
	addJSONFlag(create)
	domain.AddCommand(create)

	update := &cobra.Command{
		Use:   "update <项目>/<环境> <前缀>",
		Short: "调整域名的目标 Service 与端口",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			service, _ := cmd.Flags().GetString("service")
			port, _ := cmd.Flags().GetString("port")
			service, port = strings.TrimSpace(service), strings.TrimSpace(port)
			if service == "" || port == "" {
				return usagef("请通过 --service 与 --port 指定目标 Service 与端口")
			}
			client, workspace, project, environment, err := resolveDomainTarget(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			prefix := args[1]
			if !validDomainPrefixCmd(prefix, workspace) {
				return usagef("前缀格式不合法")
			}
			var out cloudDomain
			raw, err := client.request(cmd.Context(), http.MethodPatch, domainDetailPath(workspace, project, environment, prefix), nil,
				map[string]string{"service": service, "port": port}, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已提交域名 %s 的改绑（状态：%s，目标：%s，版本 %d）\n",
				out.Hostname, domainStateLabel(out.State), domainTargetText(out), out.Revision)
			return err
		},
	}
	workspaceFlag(update)
	update.Flags().String("service", "", "同环境内 ClusterIP Service 名称")
	update.Flags().String("port", "", "Service 端口号或端口名")
	_ = update.MarkFlagRequired("service")
	_ = update.MarkFlagRequired("port")
	addJSONFlag(update)
	domain.AddCommand(update)

	remove := &cobra.Command{
		Use:     "remove <项目>/<环境> <前缀>",
		Aliases: []string{"rm", "delete"},
		Short:   "撤销环境域名（前缀退役后不可复用）",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			yes, _ := cmd.Flags().GetBool("yes")
			client, workspace, project, environment, err := resolveDomainTarget(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			prefix := args[1]
			if !validDomainPrefixCmd(prefix, workspace) {
				return usagef("前缀格式不合法")
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认撤销 %s/%s 的域名前缀 %s？撤销后公网访问不可用且前缀不再复用，输入 y 确认: ", project, environment, prefix)); err != nil {
				return err
			}
			var out cloudDomain
			raw, err := client.request(cmd.Context(), http.MethodDelete, domainDetailPath(workspace, project, environment, prefix), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			if out.State == "revoked" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "域名 %s 已撤销\n", out.Hostname)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "域名 %s 撤销已受理（当前状态：%s，版本 %d）\n",
				out.Hostname, domainStateLabel(out.State), out.Revision)
			return err
		},
	}
	workspaceFlag(remove)
	remove.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(remove)
	domain.AddCommand(remove)
}
