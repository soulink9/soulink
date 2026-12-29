package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

type tunnelSubdomain struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Online    bool      `json:"online"`
	URL       string    `json:"url"`
}

type tunnelTemporarySubdomain struct {
	Name     string    `json:"name"`
	Suffix   string    `json:"suffix"`
	OpenedAt time.Time `json:"opened_at"`
	URL      string    `json:"url"`
}

type tunnelSubdomainList struct {
	Subdomains []tunnelSubdomain          `json:"subdomains"`
	Max        int                        `json:"max"`
	Temporary  []tunnelTemporarySubdomain `json:"temporary"`
}

// newTunnelDomainCmd 构建 Tunnel 域名命令组：domain {list|lock|release}。
// 固定子域名是持久所有权（占用 max_named_tunnels）；临时子域名以本人已锁定的
// 固定子域名作后缀（<前缀>-<后缀>），不写预留表、不占配额，断开即释放。
func newTunnelDomainCmd() *cobra.Command {
	domain := &cobra.Command{
		Use:   "domain",
		Short: "管理固定子域名与临时子域名后缀",
		Long: `管理 Tunnel 固定子域名与临时子域名。

固定子域名需要锁定，长期归本人所有，占用固定子域名配额。
临时子域名以本人已锁定的固定子域名为后缀：例如已锁定 jason，则

  soulink tunnel http 3000 --subdomain demo-jason

可直接上线，无需预先锁定 demo-jason；临时子域名不占用固定子域名配额，断开即释放。
后缀必须与本人已锁定的固定子域名一致，不能使用他人锁定的名称作后缀。`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	list := &cobra.Command{
		Use:   "list",
		Short: "列出固定子域名及其在线状态、配额与可用临时后缀",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			var res tunnelSubdomainList
			raw, err := client.do(cmd.Context(), http.MethodGet, "/me/subdomains", nil, &res)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			switch {
			case res.Max < 0:
				fmt.Fprintf(out, "固定子域名（%d，不限）\n", len(res.Subdomains))
			case res.Max == 0:
				fmt.Fprintf(out, "固定子域名（%d，当前等级不可锁定）\n", len(res.Subdomains))
			default:
				fmt.Fprintf(out, "固定子域名（%d/%d）\n", len(res.Subdomains), res.Max)
			}
			if len(res.Subdomains) == 0 {
				fmt.Fprintln(out, "  暂无已锁定子域名。")
			} else {
				w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
				fmt.Fprintln(w, "  名称\t状态\t访问地址\t锁定时间")
				for _, s := range res.Subdomains {
					state := "离线"
					if s.Online {
						state = "在线"
					}
					fmt.Fprintf(w, "  %s\t%s\t%s\t%s\n", s.Name, state, s.URL, formatCloudTime(s.CreatedAt))
				}
				if err := w.Flush(); err != nil {
					return err
				}
			}

			if len(res.Subdomains) > 0 {
				suffixes := make([]string, 0, len(res.Subdomains))
				for _, s := range res.Subdomains {
					suffixes = append(suffixes, "-"+s.Name)
				}
				fmt.Fprintf(out, "\n可用临时后缀：%s\n", strings.Join(suffixes, "、"))
				fmt.Fprintf(out, "  临时域名格式：<前缀>-<后缀>（例如 demo-%s），无需锁定、不占固定子域名配额，断开即释放。\n", res.Subdomains[0].Name)
			} else {
				fmt.Fprintln(out, "\n尚无可用临时后缀：先执行 `soulink tunnel domain lock <名称>` 锁定固定子域名，之后可使用 <前缀>-<已锁定名> 作为临时域名。")
			}

			if len(res.Temporary) > 0 {
				fmt.Fprintf(out, "\n在线临时子域名（%d）\n", len(res.Temporary))
				w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
				fmt.Fprintln(w, "  名称\t后缀\t访问地址\t启动时间")
				for _, s := range res.Temporary {
					fmt.Fprintf(w, "  %s\t-%s\t%s\t%s\n", s.Name, s.Suffix, s.URL, formatCloudTime(s.OpenedAt))
				}
				if err := w.Flush(); err != nil {
					return err
				}
			}
			return nil
		},
	}
	addJSONFlag(list)

	lock := &cobra.Command{
		Use:   "lock <名称>",
		Short: "锁定固定子域名（持久保留，占用固定子域名配额）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.ToLower(strings.TrimSpace(args[0]))
			if name == "" {
				return usagef("请指定要锁定的子域名名称")
			}
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			var res tunnelSubdomain
			raw, err := client.do(cmd.Context(), http.MethodPost, "/me/subdomains", map[string]string{"name": name}, &res)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "已锁定固定子域名：%s\n", res.Name)
			fmt.Fprintf(out, "  访问地址  %s\n", res.URL)
			fmt.Fprintf(out, "  临时后缀  -%s（例如 demo-%s 可直接临时上线，无需锁定）\n", res.Name, res.Name)
			return nil
		},
	}
	addJSONFlag(lock)

	release := &cobra.Command{
		Use:   "release <名称>",
		Short: "释放固定子域名（在线隧道与使用该后缀的临时域名将断开）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.ToLower(strings.TrimSpace(args[0]))
			if name == "" {
				return usagef("请指定要释放的子域名名称")
			}
			yes, _ := cmd.Flags().GetBool("yes")
			client, err := newTunnelClient(cmd)
			if err != nil {
				return err
			}
			prompt := fmt.Sprintf("确认释放固定子域名 %s？释放后该名称及使用它作后缀的临时域名将断开，他人可占用。输入 y 确认: ", name)
			if err := confirmAction(cmd, yes, prompt); err != nil {
				return err
			}
			raw, err := client.do(cmd.Context(), http.MethodDelete, "/me/subdomains/"+url.PathEscape(name), nil, nil)
			if err != nil {
				return err
			}
			if wantJSON(cmd) {
				return writeRawJSON(cmd, raw)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已释放固定子域名：%s\n", name)
			return nil
		},
	}
	release.Flags().Bool("yes", false, "跳过交互确认")
	addJSONFlag(release)

	domain.AddCommand(list, lock, release)
	return domain
}
