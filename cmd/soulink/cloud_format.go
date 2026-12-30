package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

var envStatusLabels = map[string]string{
	"planned":          "待开通",
	"provisioning":     "开通中",
	"ready":            "就绪",
	"failed":           "失败",
	"deletion_pending": "待删除",
	"deleting":         "删除中",
	"deleted":          "已删除",
	"delete_failed":    "删除失败",
	"unknown":          "未知",
}

var clusterStateLabels = map[string]string{
	"disabled":     "已禁用",
	"paused":       "已暂停",
	"waiting":      "等待中",
	"offline":      "离线",
	"incompatible": "不兼容",
	"online":       "在线",
}

func envStatusLabel(code string) string {
	if label, ok := envStatusLabels[code]; ok {
		return label
	}
	if code == "" {
		return "-"
	}
	return code
}

func envEffectiveStatus(e cloudEnv) string {
	if e.ObservedStatus != "" {
		return e.ObservedStatus
	}
	return e.Status
}

func yesNo(v bool) string {
	if v {
		return "是"
	}
	return "否"
}

func formatCPU(millicores int64) string {
	if millicores%1000 == 0 {
		return fmt.Sprintf("%d 核", millicores/1000)
	}
	return fmt.Sprintf("%d 毫核", millicores)
}

func formatBytes(n int64) string {
	const gib = int64(1 << 30)
	const mib = int64(1 << 20)
	switch {
	case n >= gib && n%gib == 0:
		return fmt.Sprintf("%d GiB", n/gib)
	case n >= mib && n%mib == 0:
		return fmt.Sprintf("%d MiB", n/mib)
	default:
		return fmt.Sprintf("%d 字节", n)
	}
}

func formatCloudTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func formatCloudTimePtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return formatCloudTime(*t)
}

// printTruncatedNote 在服务端截断列表时追加统一脚注（人类输出）。
func printTruncatedNote(cmd *cobra.Command, truncated bool) error {
	if !truncated {
		return nil
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), "结果已截断（服务端返回上限），可用 --json 查看完整字段。")
	return err
}
