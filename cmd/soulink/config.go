package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/internal/config"
)

// newConfigCmd 构建 config 子命令族：path / show / set / unset。
// 这是配置的唯一写入入口（login 命令已被 config set 取代）。
func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage local configuration (~/.soulink/config.yaml)",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print the config file path",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := config.Path()
			if err != nil {
				return err
			}
			fmt.Println(p)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Show effective config (tokens masked, with value sources)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return showConfig()
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a config key (" + strings.Join(config.ValidKeys, " | ") + ")",
		Long: `Set a config key in ~/.soulink/config.yaml.

规范键（按服务成对命名）：
  tunnel_server  Tunnel 地址（默认 ` + defaultServer + `）
  tunnel_token   Tunnel 访问令牌（在控制台 https://tunnel.soulink.cam 创建）
  cloud_server   Cloud 地址（默认 https://cloud.soulink.cam）
  cloud_token    Cloud 个人 API 令牌（soulink token cloud create 创建）

旧键 server / token 仍作为别名接受，统一写入 tunnel_server / tunnel_token。
token 值打码回显；文件权限恒为 0600。`,
		Example: `  soulink config set tunnel-server https://tunnel.soulink.cam
  soulink config set tunnel-token sk_xxx
  soulink config set cloud-server https://cloud.soulink.cam
  soulink config set cloud-token slc_xxx`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			canon, ok := config.CanonicalKey(args[0])
			if !ok {
				return fmt.Errorf("未知配置键 %q（可用：%s）", args[0], strings.Join(config.ValidKeys, ", "))
			}
			value := args[1]
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("value 不能为空")
			}
			if err := config.Set(args[0], value); err != nil {
				return err
			}
			p, _ := config.Path()
			shown := value
			if strings.HasSuffix(canon, "_token") {
				shown = maskToken(value)
			}
			fmt.Printf("已保存 %s: %s → %s\n", canon, shown, p)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "unset <key>",
		Short: "Remove a config key (" + strings.Join(config.ValidKeys, " | ") + ")",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			canon, ok := config.CanonicalKey(args[0])
			if !ok {
				return fmt.Errorf("未知配置键 %q（可用：%s）", args[0], strings.Join(config.ValidKeys, ", "))
			}
			if err := config.Unset(args[0]); err != nil {
				return err
			}
			fmt.Printf("已移除 %s\n", canon)
			return nil
		},
	})

	return cmd
}

// showConfig 打印配置文件路径与各项的生效值及来源（flag 不参与：show 自身无 --server/--token）。
func showConfig() error {
	p, err := config.Path()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	fmt.Printf("配置文件：%s\n", p)

	// Tunnel 地址：环境变量（规范名优先）> 配置文件（规范键优先）> 内置默认
	cfgTunnelServer, cfgTunnelServerSrc := cfg.EffectiveTunnelServer()
	server, serverSrc := defaultServer, "default"
	if v := firstNonEmpty(os.Getenv(envTunnelServer), os.Getenv(envServer)); v != "" {
		server, serverSrc = v, "env"
	} else if cfgTunnelServer != "" {
		server, serverSrc = cfgTunnelServer, cfgTunnelServerSrc
	}
	fmt.Printf("  tunnel_server: %s  (%s)\n", server, serverSrc)

	// Tunnel 令牌
	cfgTunnelToken, cfgTunnelTokenSrc := cfg.EffectiveTunnelToken()
	tunnelToken, tunnelTokenSrc := "", ""
	if v := firstNonEmpty(os.Getenv(envTunnelToken), os.Getenv(envToken)); v != "" {
		tunnelToken, tunnelTokenSrc = v, "env"
	} else if cfgTunnelToken != "" {
		tunnelToken, tunnelTokenSrc = cfgTunnelToken, cfgTunnelTokenSrc
	}
	if tunnelToken == "" {
		fmt.Println("  tunnel_token:  (未设置；运行时依次使用登录会话，否则走 guest 通道)")
	} else {
		fmt.Printf("  tunnel_token:  %s  (%s)\n", maskToken(tunnelToken), tunnelTokenSrc)
	}

	// Cloud 地址：环境变量 > 配置文件 > 内置默认（登录会话的地址在 auth status 中展示）
	cfgCloudServer, _ := cfg.EffectiveCloudServer()
	cloudServer, cloudServerSrc := cfgCloudServer, "file"
	if v := os.Getenv(envCloudServer); v != "" {
		cloudServer, cloudServerSrc = v, "env"
	} else if cfgCloudServer == "" {
		cloudServer, cloudServerSrc = defaultCloudBase, "default"
	}
	fmt.Printf("  cloud_server:  %s  (%s)\n", cloudServer, cloudServerSrc)

	// Cloud 令牌
	cfgCloudToken, _ := cfg.EffectiveCloudToken()
	cloudToken, cloudTokenSrc := cfgCloudToken, "file"
	if v := os.Getenv(envCloudToken); v != "" {
		cloudToken, cloudTokenSrc = v, "env"
	}
	if cloudToken == "" {
		fmt.Println("  cloud_token:   (未设置；运行时使用 OIDC 登录会话)")
	} else {
		fmt.Printf("  cloud_token:   %s  (%s)\n", maskToken(cloudToken), cloudTokenSrc)
	}
	return nil
}

// maskToken 打码 token：保留前 4 后 4，过短则整体打码。
func maskToken(s string) string {
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "…" + s[len(s)-4:]
}
