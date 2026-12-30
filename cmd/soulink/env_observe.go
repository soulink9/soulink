package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// resolveEnvContext 解析环境命令的公共上下文：目标格式、Cloud 客户端与空间。
func resolveEnvContext(cmd *cobra.Command, defaultBase, target string) (*cloudClient, string, string, string, error) {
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

func envResourcePath(workspace, project, environment, suffix string) string {
	return envPath(workspace, project, environment) + "/" + suffix
}

type cloudPodContainer struct {
	Name         string `json:"name"`
	Image        string `json:"image"`
	Ready        bool   `json:"ready"`
	RestartCount int    `json:"restart_count"`
	State        string `json:"state"`
	Reason       string `json:"reason"`
}

type cloudPodSummary struct {
	Name       string              `json:"name"`
	Phase      string              `json:"phase"`
	CreatedAt  *time.Time          `json:"created_at"`
	Containers []cloudPodContainer `json:"containers"`
}

type cloudPodList struct {
	Items      []cloudPodSummary `json:"items"`
	ObservedAt *time.Time        `json:"observed_at"`
	Truncated  bool              `json:"truncated"`
}

type cloudEventSummary struct {
	Type       string     `json:"type"`
	Reason     string     `json:"reason"`
	Message    string     `json:"message"`
	ObjectKind string     `json:"object_kind"`
	ObjectName string     `json:"object_name"`
	Count      int        `json:"count"`
	FirstAt    *time.Time `json:"first_at"`
	LastAt     *time.Time `json:"last_at"`
}

type cloudEventList struct {
	Items      []cloudEventSummary `json:"items"`
	ObservedAt *time.Time          `json:"observed_at"`
	Truncated  bool                `json:"truncated"`
}

type cloudPVCSummary struct {
	Name             string     `json:"name"`
	Phase            string     `json:"phase"`
	StorageClassName string     `json:"storage_class_name"`
	RequestedBytes   int64      `json:"requested_bytes"`
	CapacityBytes    *int64     `json:"capacity_bytes"`
	AccessModes      []string   `json:"access_modes"`
	VolumeName       string     `json:"volume_name"`
	CreatedAt        *time.Time `json:"created_at"`
}

type cloudPVCList struct {
	Items               []cloudPVCSummary `json:"items"`
	ObservedAt          *time.Time        `json:"observed_at"`
	Truncated           bool              `json:"truncated"`
	TotalRequestedBytes int64             `json:"total_requested_bytes"`
}

type cloudLogSnapshot struct {
	Container  string     `json:"container"`
	Previous   bool       `json:"previous"`
	Lines      []string   `json:"lines"`
	Truncated  bool       `json:"truncated"`
	ObservedAt *time.Time `json:"observed_at"`
}

type cloudDeploymentSummary struct {
	Name              string     `json:"name"`
	DesiredReplicas   int        `json:"desired_replicas"`
	ReadyReplicas     int        `json:"ready_replicas"`
	UpdatedReplicas   int        `json:"updated_replicas"`
	AvailableReplicas int        `json:"available_replicas"`
	Images            []string   `json:"images"`
	CreatedAt         *time.Time `json:"created_at"`
}

type cloudDeploymentList struct {
	Items      []cloudDeploymentSummary `json:"items"`
	ObservedAt *time.Time               `json:"observed_at"`
	Truncated  bool                     `json:"truncated"`
}

type cloudStatefulSetSummary struct {
	Name            string     `json:"name"`
	DesiredReplicas int        `json:"desired_replicas"`
	ReadyReplicas   int        `json:"ready_replicas"`
	UpdatedReplicas int        `json:"updated_replicas"`
	CurrentReplicas int        `json:"current_replicas"`
	Images          []string   `json:"images"`
	CreatedAt       *time.Time `json:"created_at"`
}

type cloudStatefulSetList struct {
	Items      []cloudStatefulSetSummary `json:"items"`
	ObservedAt *time.Time                `json:"observed_at"`
	Truncated  bool                      `json:"truncated"`
}

type cloudServicePort struct {
	Name       string `json:"name"`
	Port       int    `json:"port"`
	TargetPort string `json:"target_port"`
	Protocol   string `json:"protocol"`
}

type cloudServiceSummary struct {
	Name      string             `json:"name"`
	Type      string             `json:"type"`
	Ports     []cloudServicePort `json:"ports"`
	CreatedAt *time.Time         `json:"created_at"`
}

type cloudServiceList struct {
	Items      []cloudServiceSummary `json:"items"`
	ObservedAt *time.Time            `json:"observed_at"`
	Truncated  bool                  `json:"truncated"`
}

func printPods(cmd *cobra.Command, items []cloudPodSummary) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有 Pod。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "Pod\t阶段\t就绪\t重启\t容器状态\t创建时间")
	for _, p := range items {
		ready, restarts := 0, 0
		parts := make([]string, 0, len(p.Containers))
		for _, c := range p.Containers {
			if c.Ready {
				ready++
			}
			restarts += c.RestartCount
			text := c.Name + ":" + c.State
			if c.Reason != "" {
				text += "(" + c.Reason + ")"
			}
			parts = append(parts, text)
		}
		status := strings.Join(parts, "，")
		if status == "" {
			status = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%d/%d\t%d\t%s\t%s\n",
			p.Name, p.Phase, ready, len(p.Containers), restarts, status, formatCloudTimePtr(p.CreatedAt))
	}
	return w.Flush()
}

func printEvents(cmd *cobra.Command, items []cloudEventSummary) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有最近事件。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "最近发生\t类型\t原因\t对象\t次数\t消息")
	for _, e := range items {
		object := e.ObjectKind + "/" + e.ObjectName
		if e.ObjectKind == "" {
			object = e.ObjectName
		}
		if object == "" {
			object = "-"
		}
		message := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(e.Message)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n",
			formatCloudTimePtr(e.LastAt), e.Type, e.Reason, object, e.Count, message)
	}
	return w.Flush()
}

func accessModeAbbrev(mode string) string {
	switch mode {
	case "ReadWriteOnce":
		return "RWO"
	case "ReadOnlyMany":
		return "ROX"
	case "ReadWriteMany":
		return "RWX"
	case "ReadWriteOncePod":
		return "RWOP"
	default:
		return mode
	}
}

func formatPVCCapacity(capacity *int64) string {
	if capacity == nil || *capacity == 0 {
		return "-"
	}
	return formatBytes(*capacity)
}

func printPVCs(cmd *cobra.Command, list cloudPVCList, quota *int64) error {
	if len(list.Items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有持久卷声明（PVC）。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PVC\t状态\tStorageClass\t申请容量\t实际容量\t访问模式\t创建时间")
	for _, p := range list.Items {
		class := p.StorageClassName
		if class == "" {
			class = "-"
		}
		modes := make([]string, 0, len(p.AccessModes))
		for _, m := range p.AccessModes {
			modes = append(modes, accessModeAbbrev(m))
		}
		modeText := strings.Join(modes, ",")
		if modeText == "" {
			modeText = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Name, p.Phase, class, formatBytes(p.RequestedBytes), formatPVCCapacity(p.CapacityBytes),
			modeText, formatCloudTimePtr(p.CreatedAt))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	total := list.TotalRequestedBytes
	if quota == nil {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "合计申请 %s\n", formatBytes(total))
		return err
	}
	over := total > *quota
	state := "未超出"
	if over {
		state = "已超出"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "合计申请 %s / 环境持久存储配额 %s（%s）\n",
		formatBytes(total), formatBytes(*quota), state); err != nil {
		return err
	}
	if over {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "提醒：PVC 申请合计已超过环境持久存储配额，请清理多余 PVC 或调整规格。")
		return err
	}
	return nil
}

func printDeployments(cmd *cobra.Command, items []cloudDeploymentSummary) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有 Deployment。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "名称\t副本（期望/就绪/可用）\t镜像\t创建时间")
	for _, d := range items {
		images := strings.Join(d.Images, ", ")
		if images == "" {
			images = "-"
		}
		fmt.Fprintf(w, "%s\t%d/%d/%d\t%s\t%s\n",
			d.Name, d.DesiredReplicas, d.ReadyReplicas, d.AvailableReplicas, images, formatCloudTimePtr(d.CreatedAt))
	}
	return w.Flush()
}

func printStatefulSets(cmd *cobra.Command, items []cloudStatefulSetSummary) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有 StatefulSet。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "名称\t副本（期望/就绪/当前）\t镜像\t创建时间")
	for _, s := range items {
		images := strings.Join(s.Images, ", ")
		if images == "" {
			images = "-"
		}
		fmt.Fprintf(w, "%s\t%d/%d/%d\t%s\t%s\n",
			s.Name, s.DesiredReplicas, s.ReadyReplicas, s.CurrentReplicas, images, formatCloudTimePtr(s.CreatedAt))
	}
	return w.Flush()
}

func formatServicePorts(ports []cloudServicePort) string {
	if len(ports) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		target := p.TargetPort
		if target == "" {
			target = strconv.Itoa(p.Port)
		}
		protocol := p.Protocol
		if protocol == "" {
			protocol = "TCP"
		}
		parts = append(parts, fmt.Sprintf("%d→%s/%s", p.Port, target, protocol))
	}
	return strings.Join(parts, ",")
}

func printServices(cmd *cobra.Command, items []cloudServiceSummary) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "该环境没有 Service。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "名称\t类型\t端口\t创建时间")
	for _, s := range items {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Name, s.Type, formatServicePorts(s.Ports), formatCloudTimePtr(s.CreatedAt))
	}
	return w.Flush()
}

var errStopStream = errors.New("stop stream")

func followPodLogs(cmd *cobra.Command, client *cloudClient, path string, query url.Values) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	body, err := client.openStream(ctx, path, query)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer body.Close()
	var finalErr error
	err = readSSE(body, func(event, data string) error {
		switch event {
		case "ready":
			return nil
		case "line":
			var payload struct {
				Line string `json:"line"`
			}
			if err := json.Unmarshal([]byte(data), &payload); err != nil {
				finalErr = errors.New("无法解析日志流数据")
				return errStopStream
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), payload.Line); err != nil {
				finalErr = err
				return errStopStream
			}
			return nil
		case "end":
			return errStopStream
		case "error":
			ce := cloudErrorFromEvent(data)
			if ce.Code == "stream_expired" {
				fmt.Fprintln(cmd.ErrOrStderr(), "日志跟随已达单路时长上限，已结束；如需继续请重新执行。")
				return errStopStream
			}
			finalErr = ce
			return errStopStream
		}
		return nil
	})
	if errors.Is(err, errStopStream) {
		return finalErr
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	return finalErr
}

func addEnvObserveCommands(env *cobra.Command, defaultBase string) {
	envPods := &cobra.Command{
		Use:   "pods <项目>/<环境>",
		Short: "只读查看环境内的 Pod 与容器状态",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			var out cloudPodList
			raw, err := client.request(cmd.Context(), http.MethodGet, envResourcePath(workspace, project, environment, "pods"), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			if err := printPods(cmd, out.Items); err != nil {
				return err
			}
			return printTruncatedNote(cmd, out.Truncated)
		},
	}
	workspaceFlag(envPods)
	addJSONFlag(envPods)
	env.AddCommand(envPods)

	envLogs := &cobra.Command{
		Use:   "logs <项目>/<环境> <Pod>",
		Short: "读取 Pod 容器日志（默认末尾快照，--follow 实时跟随）",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			pod := args[1]
			if pod == "" || len(pod) > 253 || strings.ContainsAny(pod, "/ \t\r\n") {
				return usagef("Pod 名称不合法")
			}
			container, _ := cmd.Flags().GetString("container")
			container = strings.TrimSpace(container)
			previous, _ := cmd.Flags().GetBool("previous")
			follow, _ := cmd.Flags().GetBool("follow")
			tail, _ := cmd.Flags().GetInt("tail")
			if tail < 1 || tail > 1000 {
				return usagef("--tail 必须在 1 到 1000 之间")
			}
			if follow && wantJSON(cmd) {
				return usagef("--follow 与 --json 不能同时使用")
			}
			if previous && follow {
				return usagef("--previous 不能与 --follow 同时使用")
			}
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			q := url.Values{}
			q.Set("tail_lines", strconv.Itoa(tail))
			if container != "" {
				q.Set("container", container)
			}
			if previous {
				q.Set("previous", "true")
			}
			path := envResourcePath(workspace, project, environment, "pods/"+url.PathEscape(pod)+"/logs")
			if follow {
				q.Set("follow", "true")
				return followPodLogs(cmd, client, path, q)
			}
			var snap cloudLogSnapshot
			raw, err := client.request(cmd.Context(), http.MethodGet, path, q, nil, &snap)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			for _, line := range snap.Lines {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
					return err
				}
			}
			if snap.Truncated {
				fmt.Fprintf(cmd.ErrOrStderr(), "日志已截断，仅显示末尾 %d 行（--tail 最大 1000）\n", len(snap.Lines))
			}
			return nil
		},
	}
	workspaceFlag(envLogs)
	envLogs.Flags().StringP("container", "c", "", "容器名（多容器 Pod 必填）")
	envLogs.Flags().Bool("previous", false, "读取上一次终止容器的日志")
	envLogs.Flags().Int("tail", 200, "读取末尾行数（1–1000）")
	envLogs.Flags().BoolP("follow", "f", false, "实时跟随日志（SSE，Ctrl+C 结束）")
	addJSONFlag(envLogs)
	env.AddCommand(envLogs)

	envEvents := &cobra.Command{
		Use:   "events <项目>/<环境>",
		Short: "只读查看环境内的最近事件",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, _ := cmd.Flags().GetString("kind")
			kind = strings.TrimSpace(kind)
			if kind != "" && kind != "Pod" && kind != "Deployment" && kind != "StatefulSet" && kind != "Service" {
				return usagef("--kind 仅接受 Pod、Deployment、StatefulSet 或 Service")
			}
			name, _ := cmd.Flags().GetString("name")
			name = strings.TrimSpace(name)
			if len(name) > 253 {
				return usagef("--name 长度不能超过 253 个字符")
			}
			limit, _ := cmd.Flags().GetInt("limit")
			if limit < 1 || limit > 200 {
				return usagef("--limit 必须在 1 到 200 之间")
			}
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			q := url.Values{}
			q.Set("limit", strconv.Itoa(limit))
			if kind != "" {
				q.Set("object_kind", kind)
			}
			if name != "" {
				q.Set("object_name", name)
			}
			var out cloudEventList
			raw, err := client.request(cmd.Context(), http.MethodGet, envResourcePath(workspace, project, environment, "events"), q, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			if err := printEvents(cmd, out.Items); err != nil {
				return err
			}
			return printTruncatedNote(cmd, out.Truncated)
		},
	}
	workspaceFlag(envEvents)
	envEvents.Flags().String("kind", "", "按对象类型过滤：Pod|Deployment|StatefulSet|Service")
	envEvents.Flags().String("name", "", "按对象名称过滤（≤253）")
	envEvents.Flags().Int("limit", 100, "返回条数（1–200）")
	addJSONFlag(envEvents)
	env.AddCommand(envEvents)

	envStorage := &cobra.Command{
		Use:   "storage <项目>/<环境>",
		Short: "只读查看环境内的持久卷声明（PVC）与配额合计",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			var out cloudPVCList
			raw, err := client.request(cmd.Context(), http.MethodGet, envResourcePath(workspace, project, environment, "pvcs"), nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			var quota *int64
			var detail cloudEnv
			if _, err := client.request(cmd.Context(), http.MethodGet, envPath(workspace, project, environment), nil, nil, &detail); err == nil && detail.Quota != nil {
				v := detail.Quota.StorageBytes
				quota = &v
			}
			if err := printPVCs(cmd, out, quota); err != nil {
				return err
			}
			return printTruncatedNote(cmd, out.Truncated)
		},
	}
	workspaceFlag(envStorage)
	addJSONFlag(envStorage)
	env.AddCommand(envStorage)

	envWorkloads := &cobra.Command{
		Use:   "workloads <项目>/<环境>",
		Short: "只读查看环境内的 Deployment、StatefulSet 与 Service",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			typeFilter, _ := cmd.Flags().GetString("type")
			typeFilter = strings.TrimSpace(typeFilter)
			if typeFilter == "" {
				typeFilter = "all"
			}
			if typeFilter != "all" && typeFilter != "deployments" && typeFilter != "statefulsets" && typeFilter != "services" {
				return usagef("--type 仅接受 all、deployments、statefulsets 或 services")
			}
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			fetch := func(kind string) (cloudDeploymentList, cloudStatefulSetList, cloudServiceList, []byte, error) {
				path := envResourcePath(workspace, project, environment, kind)
				switch kind {
				case "deployments":
					var out cloudDeploymentList
					raw, err := client.request(cmd.Context(), http.MethodGet, path, nil, nil, &out)
					return out, cloudStatefulSetList{}, cloudServiceList{}, raw, err
				case "statefulsets":
					var out cloudStatefulSetList
					raw, err := client.request(cmd.Context(), http.MethodGet, path, nil, nil, &out)
					return cloudDeploymentList{}, out, cloudServiceList{}, raw, err
				default:
					var out cloudServiceList
					raw, err := client.request(cmd.Context(), http.MethodGet, path, nil, nil, &out)
					return cloudDeploymentList{}, cloudStatefulSetList{}, out, raw, err
				}
			}
			switch typeFilter {
			case "deployments", "statefulsets", "services":
				deps, sts, svcs, raw, err := fetch(typeFilter)
				if err != nil {
					return err
				}
				if wantJSON(cmd) {
					return writeRawJSON(cmd, raw)
				}
				var truncated bool
				switch typeFilter {
				case "deployments":
					err = printDeployments(cmd, deps.Items)
					truncated = deps.Truncated
				case "statefulsets":
					err = printStatefulSets(cmd, sts.Items)
					truncated = sts.Truncated
				default:
					err = printServices(cmd, svcs.Items)
					truncated = svcs.Truncated
				}
				if err != nil {
					return err
				}
				return printTruncatedNote(cmd, truncated)
			}
			deps, _, _, depRaw, err := fetch("deployments")
			if err != nil {
				return err
			}
			_, sts, _, stsRaw, err := fetch("statefulsets")
			if err != nil {
				return err
			}
			_, _, svcs, svcRaw, err := fetch("services")
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				ensureJSON := func(raw []byte) json.RawMessage {
					if len(strings.TrimSpace(string(raw))) == 0 {
						return json.RawMessage("{}")
					}
					return json.RawMessage(raw)
				}
				return writeJSONValue(cmd, struct {
					Deployments  json.RawMessage `json:"deployments"`
					StatefulSets json.RawMessage `json:"statefulsets"`
					Services     json.RawMessage `json:"services"`
				}{
					Deployments:  ensureJSON(depRaw),
					StatefulSets: ensureJSON(stsRaw),
					Services:     ensureJSON(svcRaw),
				})
			}
			printSection := func(title string, empty bool, print func() error) error {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), title); err != nil {
					return err
				}
				if empty {
					_, err := fmt.Fprintln(cmd.OutOrStdout(), "无")
					return err
				}
				return print()
			}
			if err := printSection("Deployment", len(deps.Items) == 0, func() error { return printDeployments(cmd, deps.Items) }); err != nil {
				return err
			}
			if err := printSection("StatefulSet", len(sts.Items) == 0, func() error { return printStatefulSets(cmd, sts.Items) }); err != nil {
				return err
			}
			if err := printSection("Service", len(svcs.Items) == 0, func() error { return printServices(cmd, svcs.Items) }); err != nil {
				return err
			}
			return printTruncatedNote(cmd, deps.Truncated || sts.Truncated || svcs.Truncated)
		},
	}
	workspaceFlag(envWorkloads)
	envWorkloads.Flags().String("type", "all", "查看类型：all|deployments|statefulsets|services")
	addJSONFlag(envWorkloads)
	env.AddCommand(envWorkloads)
}
