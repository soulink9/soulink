package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/client"
)

// newHTTPCmd 构建 http 子命令，并返回其 RunE 供 root 的裸目标形式复用
// （root 与 http 共享同一组 flag，底层写入同一份 opts）。
func newHTTPCmd(root *cobra.Command) (*cobra.Command, func(cmd *cobra.Command, args []string) error) {
	var opts client.Options
	run := func(cmd *cobra.Command, args []string) error {
		opts.Target = args[0]
		// 规范参数优先于旧别名 --server / --token。
		if v := flagString(cmd, "tunnel-server"); v != "" {
			opts.Server = v
		}
		if v := flagString(cmd, "tunnel-token"); v != "" {
			opts.Token = v
		}
		if err := resolveDefaults(&opts); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return client.Run(ctx, opts)
	}

	cmd := &cobra.Command{
		Use:   "http <target>",
		Short: "Expose a local HTTP/WebSocket service",
		Long: `Expose a local HTTP/WebSocket service through Soulink Tunnel.

<target> 支持以下形式：
  3000                      本机端口（等价 127.0.0.1:3000）
  localhost:3000            host:port
  http://192.168.1.10:8080  HTTP 目标（缺省端口 80）
  https://www.example.com   HTTPS 目标（缺省端口 443，TLS 拨号）

注意：guest 隧道只能指向 127.0.0.1 / localhost；注册用户可指向任意 IP 或域名。
本地服务若因 Host/Origin 白名单拒绝请求（如「Host 不被允许」「Origin 不被允许」），
加 --rewrite-host 把 Host 头改写为目标地址，并删除 Origin 与 Referer 头。

--subdomain 可指定已锁定的固定子域名，或 <前缀>-<已锁定子域名> 形式的临时子域名：
临时子域名不占用固定子域名配额、断开即释放，详见 soulink tunnel domain --help。

参数优先级：--tunnel-server/--tunnel-token > --server/--token >
SOULINK_TUNNEL_SERVER/SOULINK_TUNNEL_TOKEN > SOULINK_SERVER/SOULINK_TOKEN >
~/.soulink/config.yaml（soulink config set 写入）> 已保存的 OIDC 登录会话 > 内置默认。`,
		Args: cobra.ExactArgs(1),
		RunE: run,
	}
	cmd.Flags().StringVar(&opts.Server, "server", "", "tunnel address（兼容别名，优先用 --tunnel-server）")
	cmd.Flags().StringVar(&opts.Token, "token", "", "access token（兼容别名，优先用 --tunnel-token）")
	cmd.Flags().StringVar(&opts.Subdomain, "subdomain", "", "requested subdomain: a locked name, or <prefix>-<locked-name> for a temporary name")
	cmd.Flags().BoolVar(&opts.Insecure, "insecure", false, "skip TLS verification for wss")
	cmd.Flags().BoolVar(&opts.RewriteHost, "rewrite-host", false, "rewrite Host header to the target address and strip Origin/Referer (for local services rejecting public Host/Origin)")
	root.Flags().AddFlagSet(cmd.Flags())
	return cmd, run
}
