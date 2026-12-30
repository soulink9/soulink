package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

var cloudName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func validCloudName(s string) bool { return len(s) > 0 && len(s) <= 57 && cloudName.MatchString(s) }

var (
	cloudPollInterval = 2 * time.Second
	cloudWaitTimeout  = 5 * time.Minute
)

type cloudQuota struct {
	CPUMillicores         int64 `json:"cpu_millicores"`
	MemoryBytes           int64 `json:"memory_bytes"`
	EphemeralStorageBytes int64 `json:"ephemeral_storage_bytes"`
	StorageBytes          int64 `json:"storage_bytes"`
}

type cloudCapabilities struct {
	ReadResources   bool `json:"read_resources"`
	ReadLogs        bool `json:"read_logs"`
	ManageResources bool `json:"manage_resources"`
	AdminNamespace  bool `json:"admin_namespace"`
	Retry           bool `json:"retry"`
	Delete          bool `json:"delete"`
}

type cloudDiagnostics struct {
	Step               string     `json:"step"`
	Attempts           int        `json:"attempts"`
	LeaseUntil         *time.Time `json:"lease_until"`
	LeaseActive        bool       `json:"lease_active"`
	Retryable          bool       `json:"retryable"`
	RetryBlockedReason string     `json:"retry_blocked_reason"`
}

type cloudEnv struct {
	Name             string             `json:"name"`
	Cluster          string             `json:"cluster"`
	Source           string             `json:"source"`
	Namespace        string             `json:"namespace"`
	Status           string             `json:"status"`
	ObservedStatus   string             `json:"observed_status"`
	ClusterState     string             `json:"cluster_state"`
	LastSyncAt       *time.Time         `json:"last_sync_at"`
	Quota            *cloudQuota        `json:"quota"`
	Spec             string             `json:"spec"`
	Can              *cloudCapabilities `json:"can"`
	Diagnostics      *cloudDiagnostics  `json:"diagnostics"`
	CreatedAt        *time.Time         `json:"created_at"`
	PersonalDefault  bool               `json:"personal_default"`
	SuggestedCluster string             `json:"suggested_cluster"`
	IngressZone      string             `json:"ingress_zone"`
	Reason           string             `json:"reason"`
}

type cloudProject struct {
	Name                 string     `json:"name"`
	CanCreateEnvironment bool       `json:"can_create_environment"`
	Environments         []cloudEnv `json:"environments"`
}

type cloudClusterInfo struct {
	Name        string `json:"name"`
	Region      string `json:"region"`
	State       string `json:"state"`
	Accepting   *bool  `json:"accepting"`
	IngressZone string `json:"ingress_zone"`
}

type cloudCapacityAmount struct {
	CPUMillicores         int64 `json:"cpu_millicores"`
	MemoryBytes           int64 `json:"memory_bytes"`
	EphemeralStorageBytes int64 `json:"ephemeral_storage_bytes"`
	StorageBytes          int64 `json:"storage_bytes"`
}

type cloudWorkspaceCapacity struct {
	Cluster               string              `json:"cluster"`
	CPUMillicores         int64               `json:"cpu_millicores"`
	MemoryBytes           int64               `json:"memory_bytes"`
	EphemeralStorageBytes int64               `json:"ephemeral_storage_bytes"`
	StorageBytes          int64               `json:"storage_bytes"`
	Remaining             cloudCapacityAmount `json:"remaining"`
}

type cloudOverview struct {
	Projects  []cloudProject           `json:"projects"`
	Clusters  []string                 `json:"clusters"`
	Inventory []cloudClusterInfo       `json:"inventory"`
	Capacity  []cloudWorkspaceCapacity `json:"capacity"`
}

type cloudSpace struct {
	name string
}

func workspaceFlag(cmd *cobra.Command) {
	cmd.Flags().String("workspace", "", "空间名称，默认使用个人空间")
}

func projectsPath(workspace string) string {
	return "/v1/workspaces/" + url.PathEscape(workspace) + "/projects"
}

func envsPath(workspace, project string) string {
	return projectsPath(workspace) + "/" + url.PathEscape(project) + "/environments"
}

func envPath(workspace, project, environment string) string {
	return envsPath(workspace, project) + "/" + url.PathEscape(environment)
}

func splitProjectTarget(target string) (string, error) {
	if !validCloudName(target) {
		return "", usagef("名称须为 1–57 位小写字母、数字或内部短横线")
	}
	return target, nil
}

func splitEnvTarget(target string) (string, string, error) {
	project, environment, has := strings.Cut(target, "/")
	if !validCloudName(project) || !has || !validCloudName(environment) || strings.Contains(environment, "/") {
		return "", "", usagef("名称须为 1–57 位小写字母、数字或内部短横线，环境格式为 项目/环境")
	}
	return project, environment, nil
}

func resolveWorkspace(cmd *cobra.Command, client *cloudClient) (cloudSpace, error) {
	wanted, _ := cmd.Flags().GetString("workspace")
	wanted = strings.TrimSpace(wanted)
	if cmd.Flags().Changed("workspace") && !validCloudName(wanted) {
		return cloudSpace{}, usagef("请指定有效的空间名称")
	}
	cursor := ""
	for {
		q := url.Values{}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Items      []cloudWorkspace `json:"items"`
			NextCursor *string          `json:"next_cursor"`
		}
		if _, err := client.request(cmd.Context(), http.MethodGet, "/v1/workspaces", q, nil, &page); err != nil {
			return cloudSpace{}, err
		}
		for _, w := range page.Items {
			if (wanted == "" && w.Kind == "personal") || (wanted != "" && w.Name == wanted) {
				if !validCloudName(w.Name) {
					return cloudSpace{}, errors.New("无效的空间名称")
				}
				return cloudSpace{name: w.Name}, nil
			}
		}
		next := ""
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		if next == "" {
			return cloudSpace{}, conflictError(errors.New("未找到可访问的空间"))
		}
		if next <= cursor {
			return cloudSpace{}, errors.New("无效的分页游标")
		}
		cursor = next
	}
}

var envStatusLabels = map[string]string{
	"planned":          "待开通",
	"provisioning":     "开通中",
	"ready":            "就绪",
	"failed":           "失败",
	"deletion_pending": "待删除",
	"deleting":         "删除中",
	"deleted":          "已删除",
	"delete_failed":    "删除失败",
	"unknown":          "未知",
}

var clusterStateLabels = map[string]string{
	"disabled":     "已禁用",
	"paused":       "已暂停",
	"waiting":      "等待中",
	"offline":      "离线",
	"incompatible": "不兼容",
	"online":       "在线",
}

func envStatusLabel(code string) string {
	if label, ok := envStatusLabels[code]; ok {
		return label
	}
	if code == "" {
		return "-"
	}
	return code
}

func envEffectiveStatus(e cloudEnv) string {
	if e.ObservedStatus != "" {
		return e.ObservedStatus
	}
	return e.Status
}

func yesNo(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

func formatCPU(millicores int64) string {
	if millicores%1000 == 0 {
		return fmt.Sprintf("%d 核", millicores/1000)
	}
	return fmt.Sprintf("%d 毫核", millicores)
}

func formatBytes(n int64) string {
	const gib = int64(1 << 30)
	const mib = int64(1 << 20)
	switch {
	case n >= gib && n%gib == 0:
		return fmt.Sprintf("%d GiB", n/gib)
	case n >= mib && n%mib == 0:
		return fmt.Sprintf("%d MiB", n/mib)
	default:
		return fmt.Sprintf("%d 字节", n)
	}
}

func printEnvs(cmd *cobra.Command, projects []cloudProject) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "项目/环境\t集群\tNamespace\t入口区域\t状态")
	for _, p := range projects {
		for _, e := range p.Environments {
			target := p.Name + "/" + e.Name
			if e.PersonalDefault {
				target += "（默认）"
			}
			cluster := e.Cluster
			if cluster == "" {
				cluster = "待分配"
				if e.SuggestedCluster != "" {
					cluster += "（候选 " + e.SuggestedCluster + "）"
				}
			}
			ns := e.Namespace
			if ns == "" {
				ns = "-"
			}
			state := envStatusLabel(envEffectiveStatus(e))
			if e.Reason != "" {
				state += "（" + e.Reason + "）"
			}
			zone := e.IngressZone
			if zone == "" {
				zone = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", target, cluster, ns, zone, state)
		}
	}
	return w.Flush()
}

func printEnvDetail(cmd *cobra.Command, space string, project string, e cloudEnv, capacity []cloudWorkspaceCapacity) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	line := func(key, value string) { fmt.Fprintf(w, "%s\t%s\n", key, value) }
	line("环境", project+"/"+e.Name)
	line("空间", space)
	cluster := e.Cluster
	if cluster == "" {
		cluster = "待分配"
		if e.SuggestedCluster != "" {
			cluster += "（候选 " + e.SuggestedCluster + "）"
		}
	}
	line("集群", cluster)
	ns := e.Namespace
	if ns == "" {
		ns = "-"
	}
	line("Namespace", ns)
	source := e.Source
	switch source {
	case "provisioned":
		source = "由 Cloud 制备"
	case "existing":
		source = "已有 Namespace"
	case "":
		source = "-"
	}
	line("来源", source)
	line("状态", envStatusLabel(e.Status)+"（"+e.Status+"）")
	if e.ObservedStatus != "" && e.ObservedStatus != e.Status {
		line("实际状态", envStatusLabel(e.ObservedStatus)+"（"+e.ObservedStatus+"）")
	}
	if e.ClusterState != "" {
		label := clusterStateLabels[e.ClusterState]
		if label == "" {
			label = e.ClusterState
		}
		line("集群状态", label)
	}
	if e.IngressZone != "" {
		line("入口区域", e.IngressZone+"（租户域名 <前缀>-"+space+"."+e.IngressZone+"；平台短域名 <前缀>."+e.IngressZone+" 需平台审批）")
	} else {
		line("入口区域", "未配置（无法申请入口域名）")
	}
	if e.Spec != "" {
		line("规格", e.Spec)
	}
	if e.Quota != nil {
		line("配额", fmt.Sprintf("%s CPU / %s 内存 / %s 临时存储 / %s 持久存储", formatCPU(e.Quota.CPUMillicores), formatBytes(e.Quota.MemoryBytes), formatBytes(e.Quota.EphemeralStorageBytes), formatBytes(e.Quota.StorageBytes)))
	}
	for _, c := range capacity {
		if c.Cluster == "" || c.Cluster != e.Cluster {
			continue
		}
		line("存储许可", fmt.Sprintf("剩余 %s / 上限 %s（空间 %s，集群 %s）", formatBytes(c.Remaining.StorageBytes), formatBytes(c.StorageBytes), space, c.Cluster))
		break
	}
	if e.CreatedAt != nil {
		line("创建时间", formatCloudTime(*e.CreatedAt))
	}
	line("最近同步", formatCloudTimePtr(e.LastSyncAt))
	if e.PersonalDefault {
		line("个人默认", "是")
	}
	if e.Reason != "" {
		line("原因", e.Reason)
	}
	if d := e.Diagnostics; d != nil {
		parts := []string{fmt.Sprintf("尝试 %d 次", d.Attempts)}
		if d.Step != "" {
			parts = append(parts, "步骤 "+d.Step)
		}
		parts = append(parts, "可重试 "+yesNo(d.Retryable))
		if d.LeaseActive {
			parts = append(parts, "执行中")
		}
		if d.RetryBlockedReason != "" {
			parts = append(parts, "阻塞原因 "+d.RetryBlockedReason)
		}
		line("诊断", strings.Join(parts, "，"))
	}
	if c := e.Can; c != nil {
		line("能力", fmt.Sprintf("查看资源=%s，日志=%s，管理资源=%s，管理 Namespace=%s，重试=%s，删除=%s",
			yesNo(c.ReadResources), yesNo(c.ReadLogs), yesNo(c.ManageResources), yesNo(c.AdminNamespace), yesNo(c.Retry), yesNo(c.Delete)))
	}
	return w.Flush()
}

func clusterAccepts(info cloudClusterInfo) bool {
	return info.Accepting == nil || *info.Accepting
}

// clusterCovers reports whether remaining capacity on a cluster fits the
// built-in minimum spec (1 core / 1 GiB memory / 2 GiB ephemeral / 500 MiB
// persistent storage). Administrators may tune the minimum spec in Cloud.
func clusterCovers(remaining cloudCapacityAmount) bool {
	return remaining.CPUMillicores >= 1000 && remaining.MemoryBytes >= 1<<30 &&
		remaining.EphemeralStorageBytes >= 2<<30 && remaining.StorageBytes >= 500<<20
}

func printClusters(cmd *cobra.Command, overview cloudOverview) error {
	inventory := map[string]cloudClusterInfo{}
	for _, c := range overview.Inventory {
		inventory[c.Name] = c
	}
	capacity := map[string]cloudWorkspaceCapacity{}
	for _, c := range overview.Capacity {
		capacity[c.Cluster] = c
	}
	names := overview.Clusters
	if len(names) == 0 && len(overview.Inventory) > 0 {
		for _, c := range overview.Inventory {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "当前没有可供租户使用的集群。")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "集群\t区域\t状态\t接纳\t入口区域\t剩余容量\t推荐")
	recommended := ""
	type row struct {
		name    string
		info    cloudClusterInfo
		cap     *cloudWorkspaceCapacity
		usable  bool
		zone    string
		accepts bool
	}
	rows := make([]row, 0, len(names))
	for _, name := range names {
		info, hasInfo := inventory[name]
		if !hasInfo {
			info = cloudClusterInfo{Name: name}
		}
		r := row{name: name, info: info, accepts: clusterAccepts(info)}
		r.zone = info.IngressZone
		if r.zone == "" {
			r.zone = "-"
		}
		if c, ok := capacity[name]; ok {
			r.cap = &c
		}
		r.usable = r.accepts && info.State == "online" && r.cap != nil && clusterCovers(r.cap.Remaining)
		if r.usable && recommended == "" {
			recommended = name
		}
		rows = append(rows, r)
	}
	for _, r := range rows {
		state := clusterStateLabels[r.info.State]
		if state == "" {
			if r.info.State == "" {
				state = "未知"
			} else {
				state = r.info.State
			}
		}
		accepts := "是"
		if !r.accepts {
			accepts = "否"
		}
		remaining := "未配置容量许可"
		if r.cap != nil {
			remaining = fmt.Sprintf("%s / %s 内存 / %s 临时盘 / %s 持久存储",
				formatCPU(r.cap.Remaining.CPUMillicores), formatBytes(r.cap.Remaining.MemoryBytes),
				formatBytes(r.cap.Remaining.EphemeralStorageBytes), formatBytes(r.cap.Remaining.StorageBytes))
			if !clusterCovers(r.cap.Remaining) {
				remaining += "（small 不足）"
			}
		}
		recommendedText := "-"
		if r.name == recommended {
			recommendedText = "推荐"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.name, r.info.Region, state, accepts, r.zone, remaining, recommendedText)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if recommended != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "推荐顺序按平台优先级、在线状态与空间容量（默认 small 规格）计算；创建环境时省略 --cluster 即自动选择。\n")
	}
	return nil
}

func addEnvironmentCommands(root, env *cobra.Command, defaultBase string) {
	project := &cobra.Command{Use: "project", Short: "管理 Soulink Cloud 项目"}
	root.AddCommand(project)
	root.AddCommand(env)

	// 项目命令
	projectCreate := &cobra.Command{
		Use:   "create <项目>",
		Short: "创建项目，名称创建后不可修改",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := splitProjectTarget(args[0])
			if err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var out cloudProject
			raw, err := client.request(cmd.Context(), http.MethodPost, projectsPath(space.name), nil, map[string]string{"name": name}, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已创建项目 %s（空间 %s）\n", out.Name, space.name)
			return err
		},
	}
	workspaceFlag(projectCreate)
	addJSONFlag(projectCreate)
	project.AddCommand(projectCreate)

	projectList := &cobra.Command{
		Use:   "list",
		Short: "列出空间内的项目",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var overview cloudOverview
			raw, err := client.request(cmd.Context(), http.MethodGet, projectsPath(space.name), nil, nil, &overview)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "项目\t环境数\t就绪\t异常\t可创建环境")
			for _, p := range overview.Projects {
				ready, issues := 0, 0
				for _, e := range p.Environments {
					switch envEffectiveStatus(e) {
					case "ready":
						ready++
					case "failed", "delete_failed", "unknown":
						issues++
					}
				}
				fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%s\n", p.Name, len(p.Environments), ready, issues, yesNo(p.CanCreateEnvironment))
			}
			return w.Flush()
		},
	}
	workspaceFlag(projectList)
	addJSONFlag(projectList)
	project.AddCommand(projectList)

	projectDelete := &cobra.Command{
		Use:   "delete <项目>",
		Short: "删除空项目（项目内无未删除环境时允许）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := splitProjectTarget(args[0])
			if err != nil {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认删除项目 %s（空间 %s）？输入 y 确认: ", name, space.name)); err != nil {
				return err
			}
			if _, err := client.request(cmd.Context(), http.MethodDelete, projectsPath(space.name)+"/"+url.PathEscape(name), nil, nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{"workspace": space.name, "project": name, "deleted": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已删除项目 %s（空间 %s）\n", name, space.name)
			return err
		},
	}
	workspaceFlag(projectDelete)
	projectDelete.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(projectDelete)
	project.AddCommand(projectDelete)

	// 集群命令：展示可供租户选择的集群、容量与入口区域。
	clusterCmd := &cobra.Command{Use: "cluster", Short: "查看可供租户使用的集群"}
	root.AddCommand(clusterCmd)
	clusterList := &cobra.Command{
		Use:   "list",
		Short: "列出可用集群、状态、入口区域与容量余量（按平台优先级排序）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var overview cloudOverview
			raw, err := client.request(cmd.Context(), http.MethodGet, projectsPath(space.name), nil, nil, &overview)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			return printClusters(cmd, overview)
		},
	}
	workspaceFlag(clusterList)
	addJSONFlag(clusterList)
	clusterCmd.AddCommand(clusterList)

	// 环境命令
	envList := &cobra.Command{
		Use:   "list",
		Short: "查看环境、默认标记、目标集群和开通状态",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var overview cloudOverview
			raw, err := client.request(cmd.Context(), http.MethodGet, projectsPath(space.name), nil, nil, &overview)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			return printEnvs(cmd, overview.Projects)
		},
	}
	workspaceFlag(envList)
	addJSONFlag(envList)
	env.AddCommand(envList)

	envShow := &cobra.Command{
		Use:   "show <项目>/<环境>",
		Short: "查看环境详情、诊断与当前账号能力",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, environment, err := splitEnvTarget(args[0])
			if err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var out cloudEnv
			raw, err := client.request(cmd.Context(), http.MethodGet, envPath(space.name, project, environment), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			var overview cloudOverview
			_, _ = client.request(cmd.Context(), http.MethodGet, projectsPath(space.name), nil, nil, &overview)
			return printEnvDetail(cmd, space.name, project, out, overview.Capacity)
		},
	}
	workspaceFlag(envShow)
	addJSONFlag(envShow)
	env.AddCommand(envShow)

	envCreate := &cobra.Command{
		Use:   "create <项目>/<环境>",
		Short: "登记环境，名称创建后不可修改",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, environment, err := splitEnvTarget(args[0])
			if err != nil {
				return err
			}
			cluster, _ := cmd.Flags().GetString("cluster")
			cluster = strings.TrimSpace(cluster)
			if cluster != "" && !validCloudName(cluster) {
				return usagef("目标集群名称不合法")
			}
			spec, _ := cmd.Flags().GetString("spec")
			spec = strings.TrimSpace(spec)
			if spec != "" && (!validCloudName(spec) || len(spec) > 63) {
				return usagef("环境规格套餐名称不合法")
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			if len(space.name)+len(project)+len(environment)+4 > 63 {
				return usagef("组合后的 Namespace 不得超过 63 位")
			}
			body := map[string]any{"name": environment}
			if spec != "" {
				body["spec"] = spec
			}
			autoCluster := cluster == ""
			if !autoCluster {
				body["cluster"] = cluster
			}
			var out cloudEnv
			raw, err := client.request(cmd.Context(), http.MethodPost, envsPath(space.name, project), nil, body, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			if autoCluster {
				fmt.Fprintf(cmd.OutOrStdout(), "未指定 --cluster，已由平台自动选址（%s）\n", out.Cluster)
			}
			return printEnvs(cmd, []cloudProject{{Name: project, Environments: []cloudEnv{out}}})
		},
	}
	workspaceFlag(envCreate)
	envCreate.Flags().String("cluster", "", "目标集群；省略时由平台按优先级、在线状态与空间容量自动选择")
	envCreate.Flags().String("spec", "", "环境规格套餐名称（含 CPU、内存、临时磁盘与持久存储总量），省略使用最小档套餐")
	addJSONFlag(envCreate)
	env.AddCommand(envCreate)

	provisionLike := func(use, short string, retry bool) *cobra.Command {
		cmd := &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				project, environment, err := splitEnvTarget(args[0])
				if err != nil {
					return err
				}
				client, err := newCloudClient(cmd, defaultBase)
				if err != nil {
					return err
				}
				space, err := resolveWorkspace(cmd, client)
				if err != nil {
					return err
				}
				var current cloudEnv
				if _, err := client.request(cmd.Context(), http.MethodGet, envPath(space.name, project, environment), nil, nil, &current); err != nil {
					return err
				}
				if current.Source == "existing" {
					return errors.New("已有 Namespace 绑定的环境不能制备")
				}
				if retry {
					if current.Status != "failed" {
						return errors.New("仅开通失败的环境可以重试")
					}
				} else if current.Status == "failed" {
					return errors.New("请使用 `soulink environment retry` 重试失败的环境")
				}
				var out cloudEnv
				raw, err := client.request(cmd.Context(), http.MethodPost, envPath(space.name, project, environment)+"/provision", nil, nil, &out)
				if err != nil {
					return err
				}
				if wantJSON(cmd) {
					return writeRawJSON(cmd, raw)
				}
				return printEnvs(cmd, []cloudProject{{Name: project, Environments: []cloudEnv{out}}})
			},
		}
		workspaceFlag(cmd)
		addJSONFlag(cmd)
		return cmd
	}
	env.AddCommand(provisionLike("provision <项目>/<环境>", "申请开通，个人默认环境首次开通时自动选择集群", false))
	env.AddCommand(provisionLike("retry <项目>/<环境>", "在原集群重试失败的环境", true))

	envDelete := &cobra.Command{
		Use:   "delete <项目>/<环境>",
		Short: "异步删除环境（生产环境需 --confirm 等于环境名；含 PVC 时需 --purge 确认清除数据）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, environment, err := splitEnvTarget(args[0])
			if err != nil {
				return err
			}
			confirm, _ := cmd.Flags().GetString("confirm")
			yes, _ := cmd.Flags().GetBool("yes")
			wait, _ := cmd.Flags().GetBool("wait")
			purge, _ := cmd.Flags().GetBool("purge")
			if environment == "prod" || environment == "production" {
				if confirm != environment {
					return usagef("生产环境删除需要通过 `--confirm %s` 确认", environment)
				}
			} else {
				promptText := fmt.Sprintf("确认删除环境 %s/%s？输入 y 确认: ", project, environment)
				if purge {
					promptText = fmt.Sprintf("确认删除环境 %s/%s 并永久删除其持久卷声明（PVC）及数据？输入 y 确认: ", project, environment)
				}
				if err := confirmAction(cmd, yes, promptText); err != nil {
					return err
				}
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			q := url.Values{}
			if confirm != "" {
				q.Set("confirm", confirm)
			}
			if purge {
				q.Set("purge", "true")
			}
			var current cloudEnv
			raw, err := client.request(cmd.Context(), http.MethodDelete, envPath(space.name, project, environment), q, nil, &current)
			if err != nil {
				return err
			}
			if wait {
				deadline := time.Now().Add(cloudWaitTimeout)
				for {
					status := envEffectiveStatus(current)
					if status == "deleted" {
						break
					}
					if status == "delete_failed" {
						reason := current.Reason
						if reason == "" {
							reason = "未返回原因"
						}
						if reason == "pvc_present" {
							return fmt.Errorf("环境删除失败：pvc_present（环境内仍有 PVC；确认清除数据请使用 `soulink environment delete %s/%s --purge` 重试）", project, environment)
						}
						return fmt.Errorf("环境删除失败：%s", reason)
					}
					if time.Now().After(deadline) {
						return fmt.Errorf("等待环境删除超时（当前状态：%s）", envStatusLabel(status))
					}
					select {
					case <-cmd.Context().Done():
						return cmd.Context().Err()
					case <-time.After(cloudPollInterval):
					}
					raw, err = client.request(cmd.Context(), http.MethodGet, envPath(space.name, project, environment), nil, nil, &current)
					if err != nil {
						return err
					}
				}
				if wantJSON(cmd) {
					return writeRawJSON(cmd, raw)
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "环境 %s/%s 已删除\n", project, environment)
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			status := envEffectiveStatus(current)
			if status == "deleted" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "环境 %s/%s 已删除\n", project, environment)
				return err
			}
			if _, err = fmt.Fprintf(cmd.OutOrStdout(), "环境 %s/%s 删除已受理（当前状态：%s）\n", project, environment, envStatusLabel(status)); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "可使用 `soulink environment show` 查看进度，或加 --wait 等待完成。")
			return err
		},
	}
	workspaceFlag(envDelete)
	envDelete.Flags().String("confirm", "", "生产环境（prod / production）删除时需等于环境名")
	envDelete.Flags().Bool("purge", false, "显式确认连带删除环境内的持久卷声明（PVC）及其数据")
	envDelete.Flags().Bool("yes", false, "非生产环境跳过交互确认")
	envDelete.Flags().Bool("wait", false, "轮询直到删除完成或失败")
	addJSONFlag(envDelete)
	env.AddCommand(envDelete)
	addDomainCommands(env, defaultBase)
}
