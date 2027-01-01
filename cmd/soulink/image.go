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

	"github.com/spf13/cobra"
)

const registryImageHost = "registry.soulink.cam"

type cloudRegistryRepository struct {
	Name      string     `json:"name"`
	Workspace string     `json:"workspace"`
	Address   string     `json:"address"`
	TagsCount *int       `json:"tags_count,omitempty"`
	SizeBytes *int64     `json:"size_bytes,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

type cloudRegistryRepositoryList struct {
	Items      []cloudRegistryRepository `json:"items"`
	NextCursor *string                   `json:"next_cursor,omitempty"`
}

type cloudRegistryTag struct {
	Tag       string     `json:"tag"`
	Digest    string     `json:"digest"`
	SizeBytes *int64     `json:"size_bytes,omitempty"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

type cloudRegistryRepositoryDetail struct {
	Name       string             `json:"name"`
	Workspace  string             `json:"workspace"`
	Address    string             `json:"address"`
	Tags       []cloudRegistryTag `json:"tags"`
	NextCursor *string            `json:"next_cursor,omitempty"`
}

func registryRepositoriesPath(workspace string) string {
	return "/v1/workspaces/" + url.PathEscape(workspace) + "/registry/repositories"
}

func registryRepositoryPath(workspace string) string {
	return "/v1/workspaces/" + url.PathEscape(workspace) + "/registry/repository"
}

func addImageCommands(root *cobra.Command, defaultBase string) {
	image := &cobra.Command{
		Use:   "image",
		Short: "管理镜像仓库（registry.soulink.cam）中的仓库、标签与访问凭据",
	}
	addImageCredentialCommands(image, defaultBase)

	image.AddCommand(newImageListCommand(defaultBase))
	image.AddCommand(newImageSearchCommand(defaultBase))
	image.AddCommand(newImageShowCommand(defaultBase))
	image.AddCommand(newImageDeleteCommand(defaultBase))
	root.AddCommand(image)
}

// imageListWorkspaces resolves the workspaces to query: --all lists every
// accessible workspace, otherwise --workspace or the personal workspace.
func imageListWorkspaces(cmd *cobra.Command, client *cloudClient) ([]string, error) {
	all, _ := cmd.Flags().GetBool("all")
	if all {
		if cmd.Flags().Changed("workspace") {
			return nil, usagef("--all 与 --workspace 不能同时使用")
		}
		raws, err := client.listAll(cmd.Context(), "/v1/workspaces")
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(raws))
		for _, raw := range raws {
			var w cloudWorkspace
			if err := json.Unmarshal(raw, &w); err != nil {
				return nil, errors.New("无法解析 Cloud 响应")
			}
			if w.Name != "" {
				names = append(names, w.Name)
			}
		}
		return names, nil
	}
	space, err := resolveWorkspace(cmd, client)
	if err != nil {
		return nil, err
	}
	return []string{space.name}, nil
}

func imageLimitFlag(cmd *cobra.Command) {
	cmd.Flags().Int("limit", 0, "最多显示的仓库数量（0 表示不限）")
}

func imageLimit(cmd *cobra.Command) (int, error) {
	limit, _ := cmd.Flags().GetInt("limit")
	if limit < 0 {
		return 0, usagef("--limit 必须是非负整数")
	}
	return limit, nil
}

// listRegistryRepositories pages through a workspace's repositories, honoring
// the total --limit cap across pages (0 means all pages).
func (c *cloudClient) listRegistryRepositories(ctx context.Context, workspace, query string, limit int) ([]cloudRegistryRepository, error) {
	items := []cloudRegistryRepository{}
	cursor := ""
	for {
		remaining := 100
		if limit > 0 {
			remaining = limit - len(items)
			if remaining <= 0 {
				return items, nil
			}
		}
		q := url.Values{}
		q.Set("limit", fmt.Sprintf("%d", remaining))
		if query != "" {
			q.Set("q", query)
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page cloudRegistryRepositoryList
		if _, err := c.request(ctx, http.MethodGet, registryRepositoriesPath(workspace), q, nil, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			if item.Workspace == "" {
				item.Workspace = workspace
			}
			items = append(items, item)
		}
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			return items, nil
		}
		if *page.NextCursor <= cursor {
			return nil, errors.New("无效的分页游标")
		}
		cursor = *page.NextCursor
	}
}

func formatImageSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	value := float64(n)
	idx := -1
	for value >= 1024 && idx < len(units)-1 {
		value /= 1024
		idx++
	}
	return fmt.Sprintf("%.1f %s", value, units[idx])
}

func formatImageSizePtr(n *int64) string {
	if n == nil {
		return "-"
	}
	return formatImageSize(*n)
}

func relativeImageName(workspace, full string) string {
	if workspace != "" && strings.HasPrefix(full, workspace+"/") {
		return strings.TrimPrefix(full, workspace+"/")
	}
	return full
}

func printImageRepositories(cmd *cobra.Command, workspace string, repos []cloudRegistryRepository) error {
	host := registryImageHost
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "仓库\t大小\t最近更新\t拉取地址")
	for _, repo := range repos {
		address := repo.Address
		if address == "" {
			address = host + "/" + repo.Name
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", relativeImageName(workspace, repo.Name), formatImageSizePtr(repo.SizeBytes), formatCloudTimePtr(repo.UpdatedAt), address)
	}
	return w.Flush()
}

// imageWorkspaceError reports whether a workspace failure should be skipped
// when iterating --all (reserved platform namespaces have no registry).
func imageSkipWorkspace(err error) bool {
	var ce *cloudError
	if errors.As(err, &ce) {
		return ce.Code == "registry_namespace_reserved" || ce.Code == "not_found" || ce.Code == "forbidden" || ce.Code == "access_denied"
	}
	return false
}

func runImageList(cmd *cobra.Command, defaultBase, query string) error {
	limit, err := imageLimit(cmd)
	if err != nil {
		return err
	}
	client, err := newCloudClient(cmd, defaultBase)
	if err != nil {
		return err
	}
	workspaces, err := imageListWorkspaces(cmd, client)
	if err != nil {
		return err
	}
	all, _ := cmd.Flags().GetBool("all")
	type group struct {
		Workspace string                    `json:"workspace"`
		Items     []cloudRegistryRepository `json:"items"`
	}
	groups := make([]group, 0, len(workspaces))
	remaining := limit
	for _, ws := range workspaces {
		queryLimit := 0
		if remaining > 0 {
			queryLimit = remaining
		}
		repos, err := client.listRegistryRepositories(cmd.Context(), ws, query, queryLimit)
		if err != nil {
			if all && imageSkipWorkspace(err) {
				continue
			}
			return err
		}
		groups = append(groups, group{Workspace: ws, Items: repos})
		if remaining > 0 {
			remaining -= len(repos)
			if remaining <= 0 {
				break
			}
		}
	}
	if wantJSON(cmd) {
		if all {
			merged := []cloudRegistryRepository{}
			for _, g := range groups {
				merged = append(merged, g.Items...)
			}
			return writeJSONValue(cmd, map[string]any{"items": merged})
		}
		items := []cloudRegistryRepository{}
		if len(groups) > 0 {
			items = groups[0].Items
		}
		return writeJSONValue(cmd, struct {
			Items []cloudRegistryRepository `json:"items"`
		}{items})
	}
	out := cmd.OutOrStdout()
	total := 0
	for _, g := range groups {
		total += len(g.Items)
	}
	if all {
		if total == 0 {
			_, err := fmt.Fprintln(out, "没有镜像仓库")
			return err
		}
		for i, g := range groups {
			if len(g.Items) == 0 {
				continue
			}
			if i > 0 {
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "空间 %s（%d 个仓库）\n", g.Workspace, len(g.Items))
			if err := printImageRepositories(cmd, g.Workspace, g.Items); err != nil {
				return err
			}
		}
		return nil
	}
	if total == 0 {
		if query != "" {
			_, err := fmt.Fprintf(out, "空间 %s 中没有匹配“%s”的镜像仓库\n", workspaces[0], query)
			return err
		}
		_, err := fmt.Fprintf(out, "空间 %s 中还没有镜像仓库\n", workspaces[0])
		return err
	}
	return printImageRepositories(cmd, workspaces[0], groups[0].Items)
}

func newImageListCommand(defaultBase string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "列出镜像仓库（默认个人空间）",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			query, _ := cmd.Flags().GetString("query")
			return runImageList(cmd, defaultBase, strings.TrimSpace(query))
		},
	}
	workspaceFlag(cmd)
	cmd.Flags().Bool("all", false, "合并展示全部可访问空间的镜像仓库（按空间分组）")
	cmd.Flags().String("query", "", "按仓库名关键词过滤")
	imageLimitFlag(cmd)
	addJSONFlag(cmd)
	return cmd
}

func newImageSearchCommand(defaultBase string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "search <关键词>",
		Short: "按关键词搜索镜像仓库（默认个人空间）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			keyword := strings.TrimSpace(args[0])
			if keyword == "" {
				return usagef("请提供搜索关键词")
			}
			return runImageList(cmd, defaultBase, keyword)
		},
	}
	workspaceFlag(cmd)
	cmd.Flags().Bool("all", false, "搜索全部可访问空间")
	imageLimitFlag(cmd)
	addJSONFlag(cmd)
	return cmd
}

// splitImageTarget splits "<workspace>/<repo>[:<tag>]" or
// "<workspace>/<repo>@sha256:<digest>" into its parts. tag and digest are
// mutually exclusive and may both be empty for show.
func splitImageTarget(raw string, allowBare bool) (workspace, repository, tag, digest string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", "", usagef("镜像地址不能为空")
	}
	if strings.ContainsAny(raw, " \t\r\n?#") {
		return "", "", "", "", usagef("镜像地址不合法")
	}
	if idx := strings.Index(raw, "@"); idx >= 0 {
		raw, digest = raw[:idx], raw[idx+1:]
		if !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
			return "", "", "", "", usagef("digest 须为 sha256:<64 位十六进制>")
		}
	} else if slash := strings.LastIndex(raw, "/"); slash >= 0 {
		rest := raw[slash+1:]
		if colon := strings.LastIndex(rest, ":"); colon >= 0 {
			tag = rest[colon+1:]
			raw = raw[:slash+1] + rest[:colon]
			if tag == "" {
				return "", "", "", "", usagef("标签不能为空")
			}
		}
	}
	ws, repo, has := strings.Cut(raw, "/")
	if !has || !validCloudName(ws) || repo == "" || strings.HasPrefix(repo, "/") || strings.HasSuffix(repo, "/") || strings.Contains(repo, "//") {
		return "", "", "", "", usagef("镜像地址格式为 <空间>/<仓库>[:<标签>] 或 <空间>/<仓库>@sha256:<digest>")
	}
	if !allowBare && tag == "" && digest == "" {
		return "", "", "", "", usagef("请指定标签（<空间>/<仓库>:<标签>）或 digest（<空间>/<仓库>@sha256:<digest>）")
	}
	if tag != "" && digest != "" {
		return "", "", "", "", usagef("标签与 digest 不能同时指定")
	}
	return ws, repo, tag, digest, nil
}

func newImageShowCommand(defaultBase string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "show <空间>/<仓库>[:<标签>]",
		Short: "查看镜像仓库详情与标签列表",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspace, repo, tag, _, err := splitImageTarget(args[0], true)
			if err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			full := workspace + "/" + repo
			detail, raw, err := fetchImageRepository(cmd.Context(), client, workspace, full)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			address := detail.Address
			if address == "" {
				address = registryImageHost + "/" + detail.Name
			}
			if tag != "" {
				for _, t := range detail.Tags {
					if t.Tag == tag {
						fmt.Fprintf(out, "仓库: %s\n", detail.Name)
						fmt.Fprintf(out, "标签: %s\n", t.Tag)
						fmt.Fprintf(out, "Digest: %s\n", t.Digest)
						fmt.Fprintf(out, "大小: %s\n", formatImageSizePtr(t.SizeBytes))
						fmt.Fprintf(out, "推送时间: %s\n", formatCloudTimePtr(t.CreatedAt))
						fmt.Fprintf(out, "拉取地址: %s:%s\n", address, t.Tag)
						return nil
					}
				}
				return conflictError(fmt.Errorf("仓库 %s 中不存在标签 %s", detail.Name, tag))
			}
			fmt.Fprintf(out, "仓库: %s\n", detail.Name)
			fmt.Fprintf(out, "拉取地址: %s\n", address)
			if len(detail.Tags) == 0 {
				fmt.Fprintln(out, "标签: 无")
				return nil
			}
			fmt.Fprintf(out, "标签（%d 个）:\n", len(detail.Tags))
			w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "标签\tDigest\t大小\t推送时间")
			for _, t := range detail.Tags {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Tag, t.Digest, formatImageSizePtr(t.SizeBytes), formatCloudTimePtr(t.CreatedAt))
			}
			return w.Flush()
		},
	}
	addJSONFlag(cmd)
	return cmd
}

// fetchImageRepository retrieves every tag page of a repository plus the raw
// response body for --json.
func fetchImageRepository(ctx context.Context, client *cloudClient, workspace, name string) (cloudRegistryRepositoryDetail, []byte, error) {
	detail := cloudRegistryRepositoryDetail{Name: name, Workspace: workspace}
	cursor := ""
	var firstRaw []byte
	for {
		q := url.Values{}
		q.Set("name", name)
		q.Set("limit", "100")
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page cloudRegistryRepositoryDetail
		raw, err := client.request(ctx, http.MethodGet, registryRepositoryPath(workspace), q, nil, &page)
		if err != nil {
			return detail, nil, err
		}
		if firstRaw == nil {
			firstRaw = raw
		}
		if page.Name != "" {
			detail.Name = page.Name
		}
		if page.Address != "" {
			detail.Address = page.Address
		}
		detail.Tags = append(detail.Tags, page.Tags...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Tags) == 0 {
			break
		}
		if *page.NextCursor <= cursor {
			return detail, nil, errors.New("无效的分页游标")
		}
		cursor = *page.NextCursor
	}
	if firstRaw != nil && cursor == "" {
		// Single page: expose the exact Cloud response.
		return detail, firstRaw, nil
	}
	merged, err := json.Marshal(detail)
	if err != nil {
		return detail, nil, err
	}
	return detail, merged, nil
}

func newImageDeleteCommand(defaultBase string) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete <空间>/<仓库>:<标签> | <空间>/<仓库>@sha256:<digest>",
		Aliases: []string{"rm"},
		Short:   "删除镜像标签或清单（需要空间 Manager 及以上权限）",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspace, repo, tag, digest, err := splitImageTarget(args[0], false)
			if err != nil {
				return err
			}
			yes, _ := cmd.Flags().GetBool("yes")
			full := workspace + "/" + repo
			prompt := fmt.Sprintf("确认删除 tag %s:%s？仅删除该标签，不影响其他标签。输入 y 确认: ", full, tag)
			if digest != "" {
				prompt = fmt.Sprintf("确认删除清单 %s@%s？将同时移除引用该清单的所有标签。输入 y 确认: ", full, digest)
			}
			if err := confirmAction(cmd, yes, prompt); err != nil {
				return err
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			q := url.Values{}
			q.Set("name", full)
			if tag != "" {
				q.Set("tag", tag)
			} else {
				q.Set("digest", digest)
			}
			if _, err := client.request(cmd.Context(), http.MethodDelete, registryRepositoryPath(workspace), q, nil, nil); err != nil {
				return err
			}
			if wantJSON(cmd) {
				payload := map[string]string{"workspace": workspace, "repository": full}
				if tag != "" {
					payload["tag"] = tag
				} else {
					payload["digest"] = digest
				}
				return writeJSONValue(cmd, payload)
			}
			if tag != "" {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "已删除 tag %s:%s\n", full, tag)
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "已删除清单 %s@%s\n", full, digest)
			return err
		},
	}
	cmd.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(cmd)
	return cmd
}
