package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

// parseWorkloadTarget 解析 <deployment|statefulset>/<名称>，返回单数 kind、名称与 API 路径段。
func parseWorkloadTarget(target string) (kind, name, segment string, err error) {
	rawKind, rawName, ok := strings.Cut(target, "/")
	if !ok {
		return "", "", "", usagef("目标格式为 deployment/<名称> 或 statefulset/<名称>")
	}
	switch rawKind {
	case "deployment":
		segment = "deployments"
	case "statefulset":
		segment = "statefulsets"
	default:
		return "", "", "", usagef("目标格式为 deployment/<名称> 或 statefulset/<名称>")
	}
	if rawName == "" || len(rawName) > 253 || strings.ContainsAny(rawName, " \t\r\n/#") {
		return "", "", "", usagef("目标格式为 deployment/<名称> 或 statefulset/<名称>")
	}
	return rawKind, rawName, segment, nil
}

func addEnvWorkloadCommands(env *cobra.Command, defaultBase string) {
	envRestart := &cobra.Command{
		Use:   "restart <项目>/<环境> <deployment|statefulset>/<名称>",
		Short: "滚动重启 Deployment 或 StatefulSet（交互确认或 --yes）",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name, segment, err := parseWorkloadTarget(args[1])
			if err != nil {
				return err
			}
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			prompt := fmt.Sprintf("将滚动重启 %s/%s（%s/%s），确认继续？[y/N] ", kind, name, project, environment)
			if err := confirmAction(cmd, yes, prompt); err != nil {
				return err
			}
			path := envResourcePath(workspace, project, environment, segment+"/"+url.PathEscape(name)+"/restart")
			if _, err := client.request(cmd.Context(), http.MethodPost, path, nil, nil, nil); err != nil {
				return withErrorSuffix(err, "forbidden", "重启仅 Editor 及以上角色可用")
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					OK     bool   `json:"ok"`
					Action string `json:"action"`
					Kind   string `json:"kind"`
					Name   string `json:"name"`
					Target string `json:"target"`
				}{OK: true, Action: "restart", Kind: kind, Name: name, Target: project + "/" + environment})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已提交重启：%s/%s（%s/%s）\n", kind, name, project, environment)
			return err
		},
	}
	workspaceFlag(envRestart)
	envRestart.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(envRestart)
	env.AddCommand(envRestart)

	envScale := &cobra.Command{
		Use:   "scale <项目>/<环境> <deployment|statefulset>/<名称> --replicas <N>",
		Short: "调整 Deployment 或 StatefulSet 副本数（0–100，交互确认或 --yes）",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name, segment, err := parseWorkloadTarget(args[1])
			if err != nil {
				return err
			}
			replicas, _ := cmd.Flags().GetInt("replicas")
			if replicas < 0 || replicas > 100 {
				return usagef("--replicas 必须在 0 到 100 之间")
			}
			client, workspace, project, environment, err := resolveEnvContext(cmd, defaultBase, args[0])
			if err != nil {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			prompt := fmt.Sprintf("将 %s/%s（%s/%s）的副本数调整为 %d，确认继续？[y/N] ", kind, name, project, environment, replicas)
			if err := confirmAction(cmd, yes, prompt); err != nil {
				return err
			}
			path := envResourcePath(workspace, project, environment, segment+"/"+url.PathEscape(name)+"/scale")
			if _, err := client.request(cmd.Context(), http.MethodPost, path, nil, map[string]int{"replicas": replicas}, nil); err != nil {
				return withErrorSuffix(err, "forbidden", "扩缩容仅 Editor 及以上角色可用")
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					OK       bool   `json:"ok"`
					Action   string `json:"action"`
					Kind     string `json:"kind"`
					Name     string `json:"name"`
					Replicas int    `json:"replicas"`
					Target   string `json:"target"`
				}{OK: true, Action: "scale", Kind: kind, Name: name, Replicas: replicas, Target: project + "/" + environment})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已将 %s/%s（%s/%s）的副本数调整为 %d\n", kind, name, project, environment, replicas)
			return err
		},
	}
	workspaceFlag(envScale)
	envScale.Flags().Int("replicas", 0, "目标副本数（0–100，必填）")
	_ = envScale.MarkFlagRequired("replicas")
	envScale.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(envScale)
	env.AddCommand(envScale)
}
