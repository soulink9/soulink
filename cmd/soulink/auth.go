package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/auth"
)

const (
	envAuthIssuer   = "SOULINK_AUTH_ISSUER"
	envAuthClientID = "SOULINK_AUTH_CLIENT_ID"
)

// newAuthCmd 构建 auth 命令族：login / status / logout。
// 登录对象是平台 Casdoor issuer；一次登录的 access token 可供所有第一方服务使用。
func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Log in to Soulink services with OIDC",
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
	cmd := &cobra.Command{
		Use:   "login [issuer]",
		Short: "Log in once to Soulink (browser authorization + PKCE)",
		Long: `通过浏览器登录平台身份服务（默认 ` + auth.DefaultIssuer + `），一次登录后可访问所有
第一方服务（Tunnel / Cloud / Mesh）。令牌保存在 ~/.soulink/auth.yaml（0600），
后续自动用 refresh token 续期，无需重复登录。

可用环境变量：SOULINK_AUTH_ISSUER、SOULINK_AUTH_CLIENT_ID。`,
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
			sess, err := auth.Login(cmd.Context(), issuer, clientID, noBrowser, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			p, _ := auth.Path()
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "\n已登录 %s\n", sess.Issuer)
			fmt.Fprintf(out, "  账号  %s\n", sess.Account())
			fmt.Fprintf(out, "  凭据  %s（access 有效至 %s）\n", p, sess.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
			if sess.RefreshToken != "" {
				fmt.Fprintln(out, "  续期  已保存 refresh token，过期前自动刷新")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "print the login URL without opening the browser")
	cmd.Flags().StringVar(&clientID, "client-id", "", "OIDC client id (default: env/config, else soulink-cli)")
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
			fmt.Fprintf(out, "  账号  %s\n", s.Account())
			fmt.Fprintf(out, "  凭据  %s\n", p)
			fmt.Fprintf(out, "  access  %s（%s）\n", state, s.ExpiresAt.Local().Format("2006-01-02 15:04:05"))
			if s.RefreshToken != "" {
				fmt.Fprintln(out, "  续期  已保存 refresh token")
			} else {
				fmt.Fprintln(out, "  续期  无 refresh token（过期后需重新登录）")
			}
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
