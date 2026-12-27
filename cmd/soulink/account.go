package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

type cloudWorkspace struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	OwnerID   string    `json:"owner_id"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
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
	addWorkspaceEgressCommands(workspace, defaultBase)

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

	addTokenCommands(root, defaultBase)
}
