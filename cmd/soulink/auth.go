package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/auth"
)

const (
	envAuthIssuer   = "SOULINK_AUTH_ISSUER"
	envAuthClientID = "SOULINK_AUTH_CLIENT_ID"
	envAuthServer   = "SOULINK_AUTH_SERVER"
)

// newAuthCmd 构建 auth 命令族：login / status / logout。
// 登录对象是平台 Casdoor issuer；登录后用于访问 Soulink Tunnel。
func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Log in to Soulink Tunnel with OIDC",
	}
	cmd.AddCommand(newAuthLoginCmd(), newAuthStatusCmd(), newAuthLogoutCmd())
	return cmd
}

// newLoginAliasCmd 提供 `soulink login` 快捷形式，等价于 `soulink auth login`。
func newLoginAliasCmd() *cobra.Command {
	cmd := newAuthLoginCmd()
	cmd.Use = "login [issuer]"
	return cmd
}

func newAuthLoginCmd() *cobra.Command {
	var noBrowser bool
	var clientID string
	var server string
	cmd := &cobra.Command{
		Use:   "login [issuer]",
		Short: "Log in to Soulink Tunnel (browser authorization + PKCE)",
		Long: `通过浏览器登录平台身份服务（默认 ` + auth.DefaultIssuer + `），登录后即可使用对应
Soulink Tunnel 账号（默认服务入口 https://tunnel.soulink.cam）。令牌保存在
~/.soulink/auth.yaml（0600），后续自动用 refresh token 续期，无需重复登录。

登录成功后记录账号的用户名（name，如 jason）、sub（Casdoor 用户唯一 ID）、refresh token
更新时间/过期时间，以及本次登录对应的 Tunnel / Cloud 入口（server_tunnel、server_cloud）；
后续 soulink http 未显式指定 --server 时优先使用 Tunnel 入口，soulink environment 等 Cloud 命令
未显式指定 --cloud-server 时优先使用 Cloud 入口，并复用该登录会话访问 Cloud。

可用环境变量：SOULINK_AUTH_ISSUER、SOULINK_AUTH_CLIENT_ID、SOULINK_AUTH_SERVER。`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			issuer := auth.DefaultIssuer
			if v := os.Getenv(envAuthIssuer); v != "" {
				issuer = v
			}
			if len(args) == 1 {
				issuer = args[0]
			}
			if clientID == "" {
				clientID = os.Getenv(envAuthClientID)
			}
			if clientID == "" {
				clientID = auth.DefaultClientID
			}
			if server == "" {
				server = os.Getenv(envAuthServer)
			}
			sess, err := auth.Login(cmd.Context(), issuer, clientID, server, cloudServerOverride(cmd), noBrowser, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			p, _ := auth.Path()
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "\n已登录 %s\n", sess.Issuer)
			writeAccountLines(out, sess)
			if srv := sess.TunnelServer(); srv != "" {
				fmt.Fprintf(out, "  tunnel  %s\n", srv)
			}
			if srv := sess.CloudServer(); srv != "" {
				fmt.Fprintf(out, "  cloud   %s\n", srv)
			}
			fmt.Fprintf(out, "  凭据  %s\n", p)
			fmt.Fprintf(out, "  access  有效至 %s\n", formatAuthTime(sess.ExpiresAt))
			fmt.Fprintf(out, "  refresh %s\n", refreshSummary(sess))
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the login URL without opening the browser")
	cmd.Flags().StringVar(&clientID, "client-id", "", "OIDC client id (default: env/config, else soulink-cli)")
	cmd.Flags().StringVar(&server, "server", "", "tunnel base URL to record as server_tunnel (default: env SOULINK_AUTH_SERVER, else derived from issuer)")
	return cmd
}

func newAuthStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show current CLI login status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := auth.LoadCurrent()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if s == nil {
				fmt.Fprintln(out, "未登录（执行 `soulink auth login` 登录）")
				return nil
			}
			p, _ := auth.Path()
			state := "有效"
			if !time.Now().Before(s.ExpiresAt) {
				state = "已过期，下次使用时自动刷新"
			}
			fmt.Fprintf(out, "已登录 %s\n", s.Issuer)
			writeAccountLines(out, s)
			if srv := s.TunnelServer(); srv != "" {
				fmt.Fprintf(out, "  tunnel  %s\n", srv)
			}
			if srv := s.CloudServer(); srv != "" {
				fmt.Fprintf(out, "  cloud   %s\n", srv)
			}
			fmt.Fprintf(out, "  凭据  %s\n", p)
			fmt.Fprintf(out, "  access  %s（%s）\n", state, formatAuthTime(s.ExpiresAt))
			fmt.Fprintf(out, "  refresh %s\n", refreshSummary(s))
			return nil
		},
	}
}

func newAuthLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Log out and remove local credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := auth.LoadCurrent()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if s == nil {
				// 清理旧版本遗留的空 {} 文件；无会话时 ClearSession 会直接删除 auth.yaml
				if err := auth.ClearSession(auth.DefaultIssuer); err != nil {
					return err
				}
				fmt.Fprintln(out, "当前未登录")
				return nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := auth.Revoke(ctx, s); err != nil {
				fmt.Fprintf(cmd.ErrOrStderr(), "警告：服务端撤销失败（%v），仍将清除本地凭据\n", err)
			}
			if err := auth.ClearSession(s.Issuer); err != nil {
				return err
			}
			fmt.Fprintf(out, "已退出登录：%s\n", s.Issuer)
			return nil
		},
	}
}

// writeAccountLines 展示账号用户名（name）、邮箱与 Casdoor sub（UUID）。
func writeAccountLines(out io.Writer, s *auth.Session) {
	fmt.Fprintf(out, "  账号  %s\n", s.Account())
	if s.Email != "" && s.Email != s.Account() {
		fmt.Fprintf(out, "  邮箱  %s\n", s.Email)
	}
	if s.Subject != "" {
		fmt.Fprintf(out, "  sub   %s\n", s.Subject)
	}
}

func formatAuthTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05")
}

// refreshSummary 描述 refresh token 的过期/更新时间，供 login 与 status 共用。
func refreshSummary(s *auth.Session) string {
	if s.RefreshToken == "" {
		return "未保存（过期后需重新登录）"
	}
	var expiry string
	switch {
	case s.RefreshExpiresAt.IsZero():
		expiry = "已保存（过期时间未知）"
	case !time.Now().Before(s.RefreshExpiresAt):
		expiry = "已过期（" + formatAuthTime(s.RefreshExpiresAt) + "，需重新 soulink auth login）"
	default:
		expiry = "有效至 " + formatAuthTime(s.RefreshExpiresAt)
	}
	if !s.RefreshUpdatedAt.IsZero() {
		expiry += "，更新于 " + formatAuthTime(s.RefreshUpdatedAt)
	}
	return expiry
}
