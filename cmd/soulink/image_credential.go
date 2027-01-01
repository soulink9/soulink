package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

type cloudRegistryCredential struct {
	ID        string     `json:"id"`
	Label     string     `json:"label"`
	Username  string     `json:"username"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	Status    string     `json:"status,omitempty"`
}

type cloudRegistryCredentialCreated struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Username  string    `json:"username"`
	APIKey    string    `json:"api_key"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

var registryCredentialStatusLabels = map[string]string{
	"active":  "有效",
	"expired": "已过期",
	"revoked": "已吊销",
}

func registryCredentialStatusLabel(status string) string {
	if label, ok := registryCredentialStatusLabels[status]; ok {
		return label
	}
	if status == "" {
		return "-"
	}
	return status
}

const registryCredentialsPath = "/v1/registry/credentials"

func registryCredentialPath(id string) string {
	return registryCredentialsPath + "/" + url.PathEscape(id)
}

func addImageCredentialCommands(image *cobra.Command, defaultBase string) {
	credential := &cobra.Command{
		Use:   "credential",
		Short: "管理代表本人的镜像仓库访问凭据（Zot API Key）",
	}

	create := &cobra.Command{
		Use:   "create",
		Short: "签发代表本人的镜像仓库凭据（仅显示一次 API Key）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			label, _ := cmd.Flags().GetString("label")
			label = strings.TrimSpace(label)
			if len([]rune(label)) > 64 {
				return usagef("--label 不能超过 64 个字符")
			}
			ttlRaw, _ := cmd.Flags().GetString("ttl")
			ttlSeconds, err := parseImageTTL(ttlRaw)
			if err != nil {
				return err
			}
			writeDocker, _ := cmd.Flags().GetBool("write-docker-config")
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			body := map[string]any{}
			if label != "" {
				body["label"] = label
			}
			if ttlSeconds > 0 {
				body["ttl_seconds"] = ttlSeconds
			}
			var created cloudRegistryCredentialCreated
			raw, err := client.request(cmd.Context(), http.MethodPost, registryCredentialsPath, nil, body, &created)
			if err != nil {
				return err
			}
			if writeDocker {
				path, err := writeDockerConfigAuth(registryImageHost, created.Username, created.APIKey)
				if err != nil {
					return err
				}
				if !wantJSON(cmd) {
					fmt.Fprintf(cmd.OutOrStdout(), "已写入 Docker 凭据到 %s\n", path)
				}
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "已签发镜像仓库凭据（API Key 仅本次显示，请立即保存）")
			fmt.Fprintf(out, "ID: %s\n", created.ID)
			fmt.Fprintf(out, "用户名: %s\n", created.Username)
			fmt.Fprintf(out, "标签: %s\n", created.Label)
			fmt.Fprintf(out, "创建时间: %s\n", formatCloudTime(created.CreatedAt))
			fmt.Fprintf(out, "有效期至: %s\n", formatCloudTime(created.ExpiresAt))
			fmt.Fprintf(out, "API Key: %s\n", created.APIKey)
			fmt.Fprintln(out, "登录命令:")
			fmt.Fprintf(out, "  echo '%s' | docker login %s -u %s --password-stdin\n", created.APIKey, registryImageHost, created.Username)
			if !writeDocker {
				fmt.Fprintln(out, "也可加 --write-docker-config 自动写入 ~/.docker/config.json。")
			}
			return nil
		},
	}
	create.Flags().String("label", "", "凭据用途标签（1–64 个字符，省略为 default）")
	create.Flags().String("ttl", "12h", "有效期（5m–168h，如 12h、7d；默认 12h）")
	create.Flags().Bool("write-docker-config", false, "把凭据合并写入 ~/.docker/config.json")
	addJSONFlag(create)
	credential.AddCommand(create)

	list := &cobra.Command{
		Use:   "list",
		Short: "列出本人的镜像仓库凭据（不显示密钥）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			raws, err := client.listAll(cmd.Context(), registryCredentialsPath)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []json.RawMessage `json:"items"`
				}{raws})
			}
			out := cmd.OutOrStdout()
			if len(raws) == 0 {
				_, err := fmt.Fprintln(out, "还没有镜像仓库凭据，可用 `soulink image credential create` 签发")
				return err
			}
			w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\t标签\t用户名\t状态\t创建时间\t有效期至")
			for _, raw := range raws {
				var item cloudRegistryCredential
				if err := json.Unmarshal(raw, &item); err != nil {
					return errors.New("无法解析 Cloud 响应")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", item.ID, item.Label, item.Username,
					registryCredentialStatusLabel(item.Status), formatCloudTimePtr(item.CreatedAt), formatCloudTimePtr(item.ExpiresAt))
			}
			return w.Flush()
		},
	}
	addJSONFlag(list)
	credential.AddCommand(list)

	revoke := &cobra.Command{
		Use:   "revoke <ID>",
		Short: "吊销镜像仓库凭据（吊销后 API Key 立即失效）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return usagef("请指定凭据 ID")
			}
			yes, _ := cmd.Flags().GetBool("yes")
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认吊销镜像仓库凭据 %s？吊销后使用该凭据的登录立即失效。输入 y 确认: ", id)); err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			if _, err := client.request(cmd.Context(), http.MethodDelete, registryCredentialPath(id), nil, nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{"id": id, "revoked": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已吊销镜像仓库凭据 %s\n", id)
			return err
		},
	}
	revoke.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(revoke)
	credential.AddCommand(revoke)

	image.AddCommand(credential)
}

// parseImageTTL accepts Go durations (5m, 12h) plus whole days (7d) and
// returns the TTL in seconds. An empty string selects the 12h default.
func parseImageTTL(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return int((12 * time.Hour) / time.Second), nil
	}
	var d time.Duration
	if strings.HasSuffix(raw, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
		if err != nil || days <= 0 {
			return 0, usagef("--ttl 格式不合法：示例 30m、12h、7d")
		}
		d = time.Duration(days) * 24 * time.Hour
	} else {
		parsed, err := time.ParseDuration(raw)
		if err != nil {
			return 0, usagef("--ttl 格式不合法：示例 30m、12h、7d")
		}
		d = parsed
	}
	if d < 5*time.Minute || d > 168*time.Hour {
		return 0, usagef("--ttl 需在 5m 到 168h（7d）之间")
	}
	return int(d / time.Second), nil
}

// writeDockerConfigAuth merges a registry auth entry into ~/.docker/config.json
// while preserving every other field and credential already stored there.
func writeDockerConfigAuth(host, username, secret string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法定位用户主目录：%w", err)
	}
	dir := filepath.Join(home, ".docker")
	path := filepath.Join(dir, "config.json")
	cfg := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil && len(bytes.TrimSpace(data)) > 0:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return "", fmt.Errorf("现有 %s 不是合法 JSON，未写入：%w", path, err)
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	auths, _ := cfg["auths"].(map[string]any)
	if auths == nil {
		auths = map[string]any{}
	}
	auths[host] = map[string]any{"auth": base64.StdEncoding.EncodeToString([]byte(username + ":" + secret))}
	cfg["auths"] = auths
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	out = append(out, '\n')
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return "", err
	}
	return path, nil
}
