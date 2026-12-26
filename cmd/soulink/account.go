package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

type cloudWorkspace struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	OwnerID   string    `json:"owner_id"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type cloudToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type cloudUser struct {
	ID          string    `json:"id"`
	DisplayName string    `json:"display_name"`
	Email       *string   `json:"email"`
	CreatedAt   time.Time `json:"created_at"`
}

func (c *cloudClient) listAll(ctx context.Context, path string) ([]json.RawMessage, error) {
	items := []json.RawMessage{}
	cursor := ""
	for {
		q := url.Values{}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}
		if _, err := c.request(ctx, http.MethodGet, path, q, nil, &page); err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			return items, nil
		}
		if *page.NextCursor <= cursor {
			return nil, errors.New("无效的分页游标")
		}
		cursor = *page.NextCursor
	}
}

func addAccountCommands(root *cobra.Command, defaultBase string) {
	workspace := &cobra.Command{Use: "workspace", Short: "查看 Soulink Cloud 空间"}
	workspaceList := &cobra.Command{
		Use:   "list",
		Short: "列出可访问的个人与团队空间",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			items, err := client.listAll(cmd.Context(), "/v1/workspaces")
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []json.RawMessage `json:"items"`
				}{items})
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "类型\t空间\t所有者\t状态\t创建时间")
			for _, raw := range items {
				var item cloudWorkspace
				if err := json.Unmarshal(raw, &item); err != nil {
					return errors.New("无法解析 Cloud 响应")
				}
				kind := item.Kind
				switch kind {
				case "personal":
					kind = "个人"
				case "team":
					kind = "团队"
				}
				owner := item.OwnerID
				if owner == "" {
					owner = "-"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", kind, item.Name, owner, item.State, formatCloudTime(item.CreatedAt))
			}
			return w.Flush()
		},
	}
	addJSONFlag(workspaceList)
	workspace.AddCommand(workspaceList)
	root.AddCommand(workspace)

	whoami := &cobra.Command{
		Use:   "whoami",
		Short: "查看当前 Cloud 账号",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			var user cloudUser
			raw, err := client.request(cmd.Context(), http.MethodGet, "/v1/me", nil, nil, &user)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			name := user.DisplayName
			if name == "" {
				name = "-"
			}
			fmt.Fprintf(out, "用户  %s\n", name)
			if user.Email != nil && *user.Email != "" {
				fmt.Fprintf(out, "邮箱  %s\n", *user.Email)
			}
			fmt.Fprintf(out, "ID    %s\n", user.ID)
			fmt.Fprintf(out, "创建时间  %s\n", formatCloudTime(user.CreatedAt))
			return nil
		},
	}
	addJSONFlag(whoami)
	root.AddCommand(whoami)

	tokenCmd := &cobra.Command{Use: "token", Short: "管理个人 Cloud API 令牌"}
	root.AddCommand(tokenCmd)

	tokenList := &cobra.Command{
		Use:   "list",
		Short: "列出当前用户的 API 令牌（不含明文）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			items, err := client.listAll(cmd.Context(), "/v1/me/tokens")
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, struct {
					Items []json.RawMessage `json:"items"`
				}{items})
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "ID\t名称\t前缀\t创建时间\t过期时间\t最近使用")
			for _, raw := range items {
				var item cloudToken
				if err := json.Unmarshal(raw, &item); err != nil {
					return errors.New("无法解析 Cloud 响应")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", item.ID, item.Name, item.Prefix, formatCloudTime(item.CreatedAt), formatCloudTime(item.ExpiresAt), formatCloudTimePtr(item.LastUsedAt))
			}
			return w.Flush()
		},
	}
	addJSONFlag(tokenList)
	tokenCmd.AddCommand(tokenList)

	tokenCreate := &cobra.Command{
		Use:   "create <名称>",
		Short: "创建 API 令牌（有效期 180 天，明文仅显示一次）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if utf8.RuneCountInString(name) == 0 || utf8.RuneCountInString(name) > 64 {
				return usagef("令牌名称需为 1–64 个字符")
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			var issued struct {
				Token string     `json:"token"`
				Info  cloudToken `json:"info"`
			}
			raw, err := client.request(cmd.Context(), http.MethodPost, "/v1/me/tokens", nil, map[string]string{"name": name}, &issued)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "已创建 API 令牌：%s\n", issued.Info.Name)
			fmt.Fprintf(out, "  令牌      %s\n", issued.Token)
			fmt.Fprintf(out, "  前缀      %s\n", issued.Info.Prefix)
			fmt.Fprintf(out, "  ID        %s\n", issued.Info.ID)
			fmt.Fprintf(out, "  有效期至  %s\n", formatCloudTime(issued.Info.ExpiresAt))
			fmt.Fprintln(out, "请立即保存，明文仅显示这一次。")
			return nil
		},
	}
	addJSONFlag(tokenCreate)
	tokenCmd.AddCommand(tokenCreate)

	tokenRevoke := &cobra.Command{
		Use:   "revoke <令牌ID>",
		Short: "撤销 API 令牌（立即生效）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return usagef("请指定要撤销的令牌 ID")
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			if err := confirmAction(cmd, yes, fmt.Sprintf("确认撤销令牌 %s？输入 y 确认: ", id)); err != nil {
				return err
			}
			if _, err := client.request(cmd.Context(), http.MethodDelete, "/v1/me/tokens/"+url.PathEscape(id), nil, nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeJSONValue(cmd, map[string]any{"id": id, "revoked": true})
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已撤销令牌 %s\n", id)
			return err
		},
	}
	tokenRevoke.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(tokenRevoke)
	tokenCmd.AddCommand(tokenRevoke)
}
