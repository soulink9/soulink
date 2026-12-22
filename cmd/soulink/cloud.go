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
	Server    string    `json:"server"`
	Namespace string    `json:"namespace"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func cloudSession(ctx context.Context, endpoint, target string) (kubeAccess, error) {
	var out kubeAccess
	token := os.Getenv("SOULINK_CLOUD_TOKEN")
	if !strings.HasPrefix(token, "slc_") {
		return out, errors.New("请设置 SOULINK_CLOUD_TOKEN，使用独立的 Cloud API 令牌")
	}
	payload, _ := json.Marshal(map[string]string{"environment": target})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return out, errors.New("无法连接 Soulink Cloud")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return out, fmt.Errorf("Cloud 拒绝签发环境凭据 (HTTP %d)，请核对登录令牌、环境及访问权限", res.StatusCode)
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(&out); err != nil {
		return out, errors.New("无法解析 Cloud 响应")
	}
	id, ok := strings.CutPrefix(out.Server, kubeBase)
	if !ok || !environmentID.MatchString(id) || environmentID.MatchString(target) && target != id || out.Namespace != "sl-"+strings.ReplaceAll(id, "-", "") || !strings.HasPrefix(out.Token, "slck_") || !out.ExpiresAt.After(time.Now()) {
		return kubeAccess{}, errors.New("Cloud 环境凭据无效")
	}
	return out, nil
}
func addCloudCommands(root, auth *cobra.Command, endpoint string) {
	env := &cobra.Command{Use: "env", Short: "Manage Soulink Cloud environments", Hidden: true}
	if auth == nil {
		auth = &cobra.Command{Use: "auth", Short: "Log in to Soulink Tunnel"}
		root.AddCommand(auth)
	}
	env.AddCommand(&cobra.Command{Use: "kubeconfig <项目>/<环境>", Short: "输出原生 kubectl 配置，不改写本机文件", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if i := strings.LastIndexByte(args[0], '/'); i <= 0 || i == len(args[0])-1 {
			return errors.New("请指定 项目/环境")
		}
		access, err := cloudSession(cmd.Context(), endpoint, args[0])
		if err != nil {
			return err
		}
		id := strings.TrimPrefix(access.Server, kubeBase)
		name := "soulink-" + id
		type obj = map[string]any
		plugin := obj{"apiVersion": "client.authentication.k8s.io/v1", "command": "soulink", "args": []string{"auth", "kube-token", "--environment", id}, "interactiveMode": "Never"}
		config := obj{"apiVersion": "v1", "kind": "Config", "current-context": name, "clusters": []obj{{"name": name, "cluster": obj{"server": access.Server}}}, "contexts": []obj{{"name": name, "context": obj{"namespace": access.Namespace, "cluster": name, "user": name}}}, "users": []obj{{"name": name, "user": obj{"exec": plugin}}}}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(config)
	}})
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
