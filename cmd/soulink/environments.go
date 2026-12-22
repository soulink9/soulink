package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var cloudName = regexp.MustCompile("^[a-z0-9]([a-z0-9-]*[a-z0-9])?$")

func validCloudName(s string) bool { return len(s) <= 57 && cloudName.MatchString(s) }

type cloudEnv struct {
	ID, Name, Cluster, Namespace, Status, Reason string
	Default                                      bool `json:"personal_default"`
	External                                     bool
	Suggested                                    string `json:"suggested_cluster"`
}
type cloudProject struct {
	ID, Name     string
	Environments []cloudEnv
}
type cloudSpace struct{ projectsURL, name string }

func workspaceFlag(cmd *cobra.Command) {
	cmd.Flags().String("workspace", "", "空间名称，默认使用个人空间")
}
func resolveWorkspace(cmd *cobra.Command, base string) (cloudSpace, error) {
	wanted, _ := cmd.Flags().GetString("workspace")
	if cmd.Flags().Changed("workspace") && !validCloudName(wanted) {
		return cloudSpace{}, errors.New("请指定有效的空间名称")
	}
	cursor := ""
	for {
		var page struct {
			Items []struct{ ID, Name, Kind string }
			Next  string `json:"next_cursor"`
		}
		path := base + "/workspaces"
		if cursor != "" {
			path += "?cursor=" + url.QueryEscape(cursor)
		}
		if err := cloudRequest(cmd.Context(), "GET", path, nil, &page); err != nil {
			return cloudSpace{}, err
		}
		for _, w := range page.Items {
			if (wanted == "" && w.Kind == "personal") || (wanted != "" && wanted == w.Name) {
				if !environmentID.MatchString(w.ID) {
					return cloudSpace{}, errors.New("无效的空间 ID")
				}
				return cloudSpace{base + "/workspaces/" + w.ID + "/projects", w.Name}, nil
			}
		}
		if page.Next == "" {
			return cloudSpace{}, errors.New("未找到可访问的空间")
		}
		if !environmentID.MatchString(page.Next) || page.Next <= cursor {
			return cloudSpace{}, errors.New("无效的分页游标")
		}
		cursor = page.Next
	}
}

func (c cloudSpace) list(ctx context.Context) ([]cloudProject, error) {
	var o struct{ Projects []cloudProject }
	err := cloudRequest(ctx, "GET", c.projectsURL, nil, &o)
	return o.Projects, err
}
func (c cloudSpace) lookup(ctx context.Context, target string) (cloudProject, cloudEnv, error) {
	project, name, _ := strings.Cut(target, "/")
	projects, err := c.list(ctx)
	if err == nil {
		for _, p := range projects {
			if p.Name != project || !environmentID.MatchString(p.ID) {
				continue
			}
			if name == "" {
				return p, cloudEnv{}, nil
			}
			for _, e := range p.Environments {
				if e.Name == name && environmentID.MatchString(e.ID) {
					return p, e, nil
				}
			}
		}
		err = errors.New("未找到可访问的项目或环境")
	}
	return cloudProject{}, cloudEnv{}, err
}

func printEnvs(cmd *cobra.Command, projects []cloudProject) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROJECT/ENV\tCLUSTER\tNAMESPACE\tSTATUS")
	for _, p := range projects {
		for _, e := range p.Environments {
			target := p.Name + "/" + e.Name
			if e.Default {
				target += " (默认)"
			}
			cluster := e.Cluster
			if cluster == "" {
				cluster = "待分配"
				if e.Suggested != "" {
					cluster += " (候选 " + e.Suggested + ")"
				}
			}
			ns := e.Namespace
			if ns == "" {
				ns = "-"
			}
			state := e.Status
			if e.External {
				state = "外部维护"
			} else if e.Reason != "" {
				state += " (" + e.Reason + ")"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", target, cluster, ns, state)
		}
	}
	return w.Flush()
}

func addEnvironmentCommands(root, env *cobra.Command, base string) {
	project := &cobra.Command{Use: "project", Short: "管理 Soulink Cloud 项目"}
	root.AddCommand(project)
	add := func(parent *cobra.Command, use, short string, n int) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
			return runCloudCommand(cmd, args, base)
		}}
		workspaceFlag(cmd)
		parent.AddCommand(cmd)
		return cmd
	}
	add(project, "create <项目>", "创建项目，名称创建后不可修改", 1)
	add(env, "list", "查看环境、默认标记、目标集群和开通状态", 0)
	create := add(env, "create <项目>/<环境>", "登记环境，名称创建后不可修改", 1)
	create.Flags().String("cluster", "", "目标集群")
	_ = create.MarkFlagRequired("cluster")
	add(env, "provision <项目>/<环境>", "申请开通，个人默认环境首次开通时自动选择集群", 1)
	add(env, "retry <项目>/<环境>", "在原集群重试失败的环境", 1)
}

func runCloudCommand(cmd *cobra.Command, args []string, base string) error {
	ctx := cmd.Context()
	op := cmd.Name()
	projectOnly := cmd.Parent().Name() == "project"
	var project, name string
	if len(args) > 0 {
		var has bool
		project, name, has = strings.Cut(args[0], "/")
		if !validCloudName(project) || projectOnly && has || !projectOnly && (!has || !validCloudName(name)) {
			return errors.New("名称须为 1–57 位小写字母、数字或内部短横线，环境格式为 项目/环境")
		}
	}
	c, err := resolveWorkspace(cmd, base)
	if err != nil {
		return err
	}
	if op == "list" {
		projects, err := c.list(ctx)
		if err != nil {
			return err
		}
		return printEnvs(cmd, projects)
	}
	if projectOnly {
		var p cloudProject
		if err = cloudRequest(ctx, "POST", c.projectsURL, map[string]string{"name": project}, &p); err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), p.Name, p.ID)
		return err
	}
	target := args[0]
	if op == "create" {
		target = project
	}
	p, e, err := c.lookup(ctx, target)
	if err != nil {
		return err
	}
	endpoint := c.projectsURL + "/" + p.ID + "/environments"
	var body any
	if op == "create" {
		cluster, _ := cmd.Flags().GetString("cluster")
		if cluster == "" || len(c.name)+len(project)+len(name)+4 > 63 {
			return errors.New("需要有效集群，组合后的 Namespace 不得超过 63 位")
		}
		body = map[string]string{"name": name, "cluster": cluster}
	} else {
		if e.External {
			return errors.New("外部维护的环境不能制备")
		}
		if op == "retry" && e.Status != "failed" {
			return errors.New("仅开通失败的环境可以重试")
		}
		if op == "provision" && e.Status == "failed" {
			return errors.New("请使用 soulink env retry 重试失败的环境")
		}
		endpoint += "/" + e.ID + "/provision"
	}
	var out cloudEnv
	if err = cloudRequest(ctx, "POST", endpoint, body, &out); err != nil {
		return err
	}
	p.Environments = []cloudEnv{out}
	return printEnvs(cmd, []cloudProject{p})
}
