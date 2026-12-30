package main

import (
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

type cloudEnvSpec struct {
	Name                  string `json:"name"`
	CPUMillicores         int64  `json:"cpu_millicores"`
	MemoryBytes           int64  `json:"memory_bytes"`
	EphemeralStorageBytes int64  `json:"ephemeral_storage_bytes"`
	StorageBytes          int64  `json:"storage_bytes"`
	IsMinimum             bool   `json:"is_minimum"`
}

type cloudEnvSpecList struct {
	Items []cloudEnvSpec `json:"items"`
}

func printEnvSpecs(cmd *cobra.Command, items []cloudEnvSpec) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "当前没有可用的环境规格套餐。")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "名称\t标记\tCPU\t内存\t临时盘\t持久存储总量")
	for _, s := range items {
		mark := "-"
		if s.IsMinimum {
			mark = "最小档（缺省）"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			s.Name, mark, formatCPU(s.CPUMillicores), formatBytes(s.MemoryBytes),
			formatBytes(s.EphemeralStorageBytes), formatBytes(s.StorageBytes))
	}
	return w.Flush()
}

func addEnvSpecCommands(env *cobra.Command, defaultBase string) {
	specCmd := &cobra.Command{Use: "spec", Short: "查看或切换环境规格套餐（四维资源总量）"}

	specList := &cobra.Command{
		Use:   "list",
		Short: "列出可用的环境规格套餐（最小档为缺省套餐）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			var out cloudEnvSpecList
			raw, err := client.request(cmd.Context(), http.MethodGet, "/v1/environment-specs", nil, nil, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			return printEnvSpecs(cmd, out.Items)
		},
	}
	addJSONFlag(specList)
	specCmd.AddCommand(specList)

	specSet := &cobra.Command{
		Use:   "set <项目>/<环境> <套餐>",
		Short: "切换环境规格套餐（按套餐重置四维配额，交互确认或 --yes）",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			project, environment, err := splitEnvTarget(args[0])
			if err != nil {
				return err
			}
			specName := strings.TrimSpace(args[1])
			if !validCloudName(specName) || len(specName) > 63 {
				return usagef("环境规格套餐名称不合法")
			}
			client, err := newCloudClient(cmd, defaultBase)
			if err != nil {
				return err
			}
			space, err := resolveWorkspace(cmd, client)
			if err != nil {
				return err
			}
			var current cloudEnv
			currentRaw, err := client.request(cmd.Context(), http.MethodGet, envPath(space.name, project, environment), nil, nil, &current)
			if err != nil {
				return err
			}
			var specs cloudEnvSpecList
			if _, err := client.request(cmd.Context(), http.MethodGet, "/v1/environment-specs", nil, nil, &specs); err != nil {
				return err
			}
			var target *cloudEnvSpec
			for i := range specs.Items {
				if specs.Items[i].Name == specName {
					target = &specs.Items[i]
					break
				}
			}
			if target == nil {
				return usagef("未找到规格套餐 %s，请用 `soulink environment spec list` 查看可用套餐", specName)
			}
			if current.Spec == specName {
				if wantJSON(cmd) {
					return writeRawJSON(cmd, currentRaw)
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "环境已是该规格套餐，未做修改")
				return err
			}
			currentLabel := current.Spec
			if currentLabel == "" {
				currentLabel = "自定义配额"
			}
			yes, _ := cmd.Flags().GetBool("yes")
			prompt := fmt.Sprintf("将环境 %s/%s 的规格从 %s 切换为 %s（配额 %s / %s / %s / %s），确认继续？[y/N] ",
				project, environment, currentLabel, target.Name,
				formatCPU(target.CPUMillicores), formatBytes(target.MemoryBytes),
				formatBytes(target.EphemeralStorageBytes), formatBytes(target.StorageBytes))
			if err := confirmAction(cmd, yes, prompt); err != nil {
				return err
			}
			var out cloudEnv
			raw, err := client.request(cmd.Context(), http.MethodPut, envPath(space.name, project, environment)+"/spec", nil, map[string]string{"spec": specName}, &out)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "已切换环境 %s/%s 的规格：%s → %s\n", project, environment, currentLabel, specName); err != nil {
				return err
			}
			status := envStatusLabel(envEffectiveStatus(out))
			if out.Status != "" {
				status += "（" + out.Status + "）"
			}
			if out.Quota != nil {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "状态：%s；配额：%s CPU / %s 内存 / %s 临时存储 / %s 持久存储\n",
					status, formatCPU(out.Quota.CPUMillicores), formatBytes(out.Quota.MemoryBytes),
					formatBytes(out.Quota.EphemeralStorageBytes), formatBytes(out.Quota.StorageBytes))
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "状态：%s\n", status)
			return err
		},
	}
	workspaceFlag(specSet)
	specSet.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(specSet)
	specCmd.AddCommand(specSet)

	env.AddCommand(specCmd)
}
