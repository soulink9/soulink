package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const kubeBase = "https://kube.soulink.cam/e/"

var namespacePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

func validCloudNamespace(s string) bool {
	return len(s) > 0 && len(s) <= 63 && namespacePattern.MatchString(s)
}

type kubeAccess struct {
	Workspace       string    `json:"workspace"`
	Project         string    `json:"project"`
	Environment     string    `json:"environment"`
	PersonalDefault *bool     `json:"personal_default"`
	Server          string    `json:"server"`
	Namespace       string    `json:"namespace"`
	Token           string    `json:"token"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

func (c *cloudClient) kubeSession(ctx context.Context, workspace, project, environment string) (kubeAccess, error) {
	if !validCloudName(workspace) || !validCloudName(project) || !validCloudName(environment) {
		return kubeAccess{}, usagef("空间、项目与环境名称不合法")
	}
	var out kubeAccess
	if _, err := c.request(ctx, http.MethodPost, "/v1/kube-sessions", nil, map[string]string{
		"workspace":   workspace,
		"project":     project,
		"environment": environment,
	}, &out); err != nil {
		return kubeAccess{}, err
	}
	if out.Workspace != workspace || out.Project != project || out.Environment != environment {
		return kubeAccess{}, errors.New("Cloud 环境凭据与目标环境不匹配")
	}
	if strings.TrimRight(out.Server, "/") != kubeBase+workspace+"/"+project+"/"+environment {
		return kubeAccess{}, errors.New("Cloud 环境凭据无效")
	}
	if !validCloudNamespace(out.Namespace) || !strings.HasPrefix(out.Token, "slck_") || !out.ExpiresAt.After(time.Now()) {
		return kubeAccess{}, errors.New("Cloud 环境凭据无效")
	}
	return out, nil
}

func addCloudCommands(root, authCmd *cobra.Command, defaultBase string) {
	if root.PersistentFlags().Lookup("cloud-server") == nil {
		root.PersistentFlags().String("cloud-server", "", "Soulink Cloud 地址（优先级：本参数 > SOULINK_CLOUD_SERVER > 配置文件 cloud_server > 登录会话推导）")
	}
	if root.PersistentFlags().Lookup("cloud-token") == nil {
		root.PersistentFlags().String("cloud-token", "", "Cloud API 令牌 slc_（优先级：本参数 > SOULINK_CLOUD_TOKEN > 配置文件 cloud_token > 登录会话）")
	}
	if root.PersistentFlags().Lookup("tunnel-server") == nil {
		root.PersistentFlags().String("tunnel-server", "", "Tunnel 地址（优先级：本参数 > SOULINK_TUNNEL_SERVER > SOULINK_SERVER > 配置文件 tunnel_server > 登录会话）")
	}
	if root.PersistentFlags().Lookup("tunnel-token") == nil {
		root.PersistentFlags().String("tunnel-token", "", "Tunnel API 令牌（优先级：本参数 > SOULINK_TUNNEL_TOKEN > SOULINK_TOKEN > 配置文件 tunnel_token > 登录会话 > guest）")
	}
	if authCmd == nil {
		authCmd = &cobra.Command{Use: "auth", Short: "Log in to Soulink Tunnel"}
		root.AddCommand(authCmd)
	}
	envCmd := &cobra.Command{Use: "environment", Short: "管理 Soulink Cloud 环境（环境即 dev/test/prod 等部署阶段）"}
	addEnvironmentCommands(root, envCmd, defaultBase)
	kube := &cobra.Command{
		Use:   "kubeconfig <项目>/<环境>",
		Short: "输出原生 kubectl 配置，不改写本机文件",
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
			access, err := client.kubeSession(cmd.Context(), space.name, project, environment)
			if err != nil {
				return err
			}
			name := "soulink-" + space.name + "-" + project + "-" + environment
			pluginArgs := []string{"auth", "kube-token", "--workspace", space.name, "--project", project, "--environment", environment}
			if client.base != "" {
				pluginArgs = append(pluginArgs, "--cloud-server", client.base)
			}
			type obj = map[string]any
			plugin := obj{
				"apiVersion":      "client.authentication.k8s.io/v1",
				"command":         "soulink",
				"args":            pluginArgs,
				"interactiveMode": "Never",
			}
			config := obj{
				"apiVersion":      "v1",
				"kind":            "Config",
				"current-context": name,
				"clusters":        []obj{{"name": name, "cluster": obj{"server": access.Server}}},
				"contexts":        []obj{{"name": name, "context": obj{"namespace": access.Namespace, "cluster": name, "user": name}}},
				"users":           []obj{{"name": name, "user": obj{"exec": plugin}}},
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(config)
		},
	}
	workspaceFlag(kube)
	envCmd.AddCommand(kube)

	var workspace, project, environment string
	plugin := &cobra.Command{
		Use:    "kube-token --workspace <空间> --project <项目> --environment <环境>",
		Short:  "为 kubectl 输出短期 ExecCredential，勿保存或分享输出",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !validCloudName(workspace) || !validCloudName(project) || !validCloudName(environment) {
				return usagef("请指定有效的空间、项目、环境名称")
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			access, err := client.kubeSession(cmd.Context(), workspace, project, environment)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
				"apiVersion": "client.authentication.k8s.io/v1",
				"kind":       "ExecCredential",
				"status": map[string]any{
					"token":               access.Token,
					"expirationTimestamp": access.ExpiresAt.UTC().Format(time.RFC3339),
				},
			})
		},
	}
	plugin.Flags().StringVar(&workspace, "workspace", "", "空间名称")
	plugin.Flags().StringVar(&project, "project", "", "项目名称")
	plugin.Flags().StringVar(&environment, "environment", "", "环境名称")
	_ = plugin.MarkFlagRequired("workspace")
	_ = plugin.MarkFlagRequired("project")
	_ = plugin.MarkFlagRequired("environment")
	authCmd.AddCommand(plugin)
	addAccountCommands(root, defaultBase)
	addImageCommands(root, defaultBase)
}
