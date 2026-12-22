package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const cloudAPI = "https://cloud.soulink.cam/v1/kube-sessions"
const kubeBase = "https://kube.soulink.cam/e/"

var environmentID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

type kubeAccess struct {
	Workspace       string
	Project         string
	Environment     string
	PersonalDefault *bool     `json:"personal_default"`
	Server          string    `json:"server"`
	Namespace       string    `json:"namespace"`
	Token           string    `json:"token"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

func cloudRequest(ctx context.Context, method, endpoint string, input, out any) error {
	token := os.Getenv("SOULINK_CLOUD_TOKEN")
	if !strings.HasPrefix(token, "slc_") {
		return errors.New("请设置 SOULINK_CLOUD_TOKEN，使用独立的 Cloud API 令牌")
	}
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("无法连接 Soulink Cloud")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var problem struct{ Code string }
		_ = json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&problem)
		hint := map[string]string{"quota_exhausted": "空间名额或可用余额不足", "cluster_conflict": "集群、名称或归属冲突", "cluster_unavailable": "暂无可用集群", "kube_session_unavailable": "环境未就绪或不可访问"}[problem.Code]
		if hint == "" {
			hint = "请检查令牌、目标及权限"
		}
		return fmt.Errorf("Cloud 请求失败 (HTTP %d)，%s", res.StatusCode, hint)
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out); err != nil {
		return errors.New("无法解析 Cloud 响应")
	}
	return nil
}

func (a kubeAccess) matches(id, target string) bool {
	if a.Namespace == "sl-"+strings.ReplaceAll(id, "-", "") {
		return true
	}
	if a.PersonalDefault == nil || !validCloudName(a.Workspace) || !validCloudName(a.Project) || !validCloudName(a.Environment) || len(a.Namespace) > 63 {
		return false
	}
	if target != id && target != a.Project+"/"+a.Environment {
		return false
	}
	if *a.PersonalDefault {
		return a.Namespace == "u-"+a.Workspace
	}
	return a.Namespace == "e-"+a.Workspace+"-"+a.Project+"-"+a.Environment
}

func cloudSession(ctx context.Context, endpoint, target string) (kubeAccess, error) {
	var out kubeAccess
	if err := cloudRequest(ctx, http.MethodPost, endpoint, map[string]string{"environment": target}, &out); err != nil {
		return kubeAccess{}, err
	}
	id, ok := strings.CutPrefix(out.Server, kubeBase)
	if !ok || !environmentID.MatchString(id) || environmentID.MatchString(target) && target != id || !out.matches(id, target) || !strings.HasPrefix(out.Token, "slck_") || !out.ExpiresAt.After(time.Now()) {
		return kubeAccess{}, errors.New("Cloud 环境凭据无效")
	}
	return out, nil
}
func addCloudCommands(root, auth *cobra.Command, endpoint string) {
	env := &cobra.Command{Use: "env", Short: "管理 Soulink Cloud 环境"}
	if auth == nil {
		auth = &cobra.Command{Use: "auth", Short: "Log in to Soulink Tunnel"}
		root.AddCommand(auth)
	}
	base := strings.TrimSuffix(endpoint, "/kube-sessions")
	addEnvironmentCommands(root, env, base)
	kube := &cobra.Command{Use: "kubeconfig <项目>/<环境>", Short: "输出原生 kubectl 配置，不改写本机文件", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if i := strings.LastIndexByte(args[0], '/'); i <= 0 || i == len(args[0])-1 {
			return errors.New("请指定 项目/环境")
		}
		target := args[0]
		if cmd.Flags().Changed("workspace") {
			c, err := resolveWorkspace(cmd, base)
			if err != nil {
				return err
			}
			_, e, err := c.lookup(cmd.Context(), target)
			if err != nil {
				return err
			}
			target = e.ID
		}
		access, err := cloudSession(cmd.Context(), endpoint, target)
		if err != nil {
			return err
		}
		id := strings.TrimPrefix(access.Server, kubeBase)
		name := "soulink-" + id
		type obj = map[string]any
		plugin := obj{"apiVersion": "client.authentication.k8s.io/v1", "command": "soulink", "args": []string{"auth", "kube-token", "--environment", id}, "interactiveMode": "Never"}
		config := obj{"apiVersion": "v1", "kind": "Config", "current-context": name, "clusters": []obj{{"name": name, "cluster": obj{"server": access.Server}}}, "contexts": []obj{{"name": name, "context": obj{"namespace": access.Namespace, "cluster": name, "user": name}}}, "users": []obj{{"name": name, "user": obj{"exec": plugin}}}}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(config)
	}}
	workspaceFlag(kube)
	env.AddCommand(kube)
	var id string
	plugin := &cobra.Command{Use: "kube-token --environment <ID>", Short: "为 kubectl 输出短期 ExecCredential，勿保存或分享输出", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if !environmentID.MatchString(id) {
			return errors.New("请指定有效的环境 UUID")
		}
		access, err := cloudSession(cmd.Context(), endpoint, id)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"apiVersion": "client.authentication.k8s.io/v1", "kind": "ExecCredential", "status": map[string]any{"token": access.Token, "expirationTimestamp": access.ExpiresAt.UTC().Format(time.RFC3339)}})
	}}
	plugin.Flags().StringVar(&id, "environment", "", "环境 UUID")
	_ = plugin.MarkFlagRequired("environment")
	auth.AddCommand(plugin)
	root.AddCommand(env)
}
