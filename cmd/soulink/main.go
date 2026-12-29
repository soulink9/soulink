package main

import (
	"fmt"
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soulink9/soulink/client"
	"github.com/soulink9/soulink/internal/auth"
	"github.com/soulink9/soulink/internal/config"
)

const defaultGuestToken = "soulink-guest" // 官方部署的公开 guest token

// defaultServer 与 defaultGuestToken 共同描述「官方部署」的身份：Tunnel 地址与 guest 公开 token
// 必须成对匹配（服务端 guest_token 不一致时 guest 通道回 401），换部署时两者一起改。
// 用 var 而非 const，以便经 -ldflags "-X main.defaultServer=..." 覆盖；置空即恢复「必须显式指定地址」。
// 必须带 scheme：client 对裸 host 补的是 ws://（明文），只有 https:// 才走 wss。
var defaultServer = "https://tunnel.soulink.cam"

// 版本信息由发布流程经 -ldflags 注入（make build/dist，三件套见 Makefile）。
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// go install pkg@vX.Y.Z 安装的二进制没有 ldflags 注入，但 Go 会把模块版本
// 打进 BuildInfo；用它兜底，让 go install 的产物也能显示真实版本号。
// 本地 go build 的 Main.Version 是 "(devel)"，跳过。
func init() {
	if version != "dev" {
		return
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		version = bi.Main.Version
	}
}

// 环境变量覆盖层：优先级 flag > env > 配置文件 > 内置默认（见 resolveOne）。
// SOULINK_TUNNEL_SERVER / SOULINK_TUNNEL_TOKEN 为规范名；SOULINK_SERVER / SOULINK_TOKEN 兼容保留。
const (
	envTunnelServer = "SOULINK_TUNNEL_SERVER"
	envTunnelToken  = "SOULINK_TUNNEL_TOKEN"
	envServer       = "SOULINK_SERVER"
	envToken        = "SOULINK_TOKEN"
)

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:     "soulink [target]",
		Short:   "Share local web services through Soulink Tunnel",
		Version: version,
		// 运行期错误（如 Ctrl+C、认证失败）不属于用法错误，不打印 Usage；
		// 错误信息由 main 统一输出一次
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate(fmt.Sprintf("soulink %s (commit %s) %s/%s\nbuilt at: %s\nhttps://github.com/soulink9/soulink\n",
		version, commit, runtime.GOOS, runtime.GOARCH, date))

	httpCmd, runHTTP := newHTTPCmd(root)
	// 裸目标等价 http 子命令：soulink 3000 ≡ soulink http 3000；无参数时打印帮助
	root.Args = cobra.MaximumNArgs(1)
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return cmd.Help()
		}
		return runHTTP(cmd, args)
	}

	authCmd := newAuthCmd()
	root.AddCommand(httpCmd, newConfigCmd(), authCmd, newLoginAliasCmd(), newCompletionCmd())
	// 新命令使用独立的 flag 变量，保留 soulink <target> 和 soulink http。
	tunnel := &cobra.Command{Use: "tunnel", Short: "Manage tunnels"}
	tunnelHTTP, _ := newHTTPCmd(tunnel)
	tunnel.AddCommand(tunnelHTTP, newTunnelDomainCmd())
	root.AddCommand(tunnel)
	addCloudCommands(root, authCmd, defaultCloudBase)
	return root
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitCodeOf(err))
	}
}

// resolveOne 按 flag > env > 配置文件 > 默认值 解析单个配置项，返回生效值与来源标注。
func resolveOne(flagVal, envName, fileVal, defVal string) (value, source string) {
	if flagVal != "" {
		return flagVal, "flag"
	}
	if v := os.Getenv(envName); v != "" {
		return v, "env " + envName
	}
	if fileVal != "" {
		return fileVal, "file"
	}
	return defVal, "default"
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// resolveDefaults 补齐运行参数（flag > env > 配置文件 > 内置默认）；
// 未显式指定 server 时：已登录 OIDC 使用会话记录的 Tunnel 入口（server_tunnel，默认 auth.X → tunnel.X），
// 未登录沿用内置 defaultServer（guest 通道）。
// 凭据优先级：--tunnel-token/--token > SOULINK_TUNNEL_TOKEN/SOULINK_TOKEN >
// 与当前 server 匹配的配置文件令牌 > 已保存的 OIDC 登录会话 > 旧版无地址令牌兜底 > guest 公开 token。
// 配置文件损坏属显式错误，不得静默回落。
func resolveDefaults(opts *client.Options) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cfgServer, _ := cfg.EffectiveTunnelServer()
	cfgToken, _ := cfg.EffectiveTunnelToken()
	envSrv := firstNonEmpty(os.Getenv(envTunnelServer), os.Getenv(envServer))
	envTok := firstNonEmpty(os.Getenv(envTunnelToken), os.Getenv(envToken))

	var sess *auth.Session
	loadedSession := false
	defServer := defaultServer
	if opts.Server == "" && envSrv == "" && cfgServer == "" {
		sess, err = auth.LoadCurrent()
		if err != nil {
			return err
		}
		loadedSession = true
		if sess != nil {
			if srv := sess.TunnelServer(); srv != "" {
				defServer = srv
			} else if srv := auth.DeriveTunnelServer(auth.DefaultIssuer); srv != "" {
				defServer = srv
			}
		}
	}
	opts.Server = firstNonEmpty(opts.Server, envSrv, cfgServer, defServer)
	if opts.Token != "" {
		return nil
	}
	if envTok != "" {
		opts.Token = envTok
		return nil
	}
	// 配置了地址的令牌只用于对应主机；规范键未配地址时只匹配内置默认主机。
	// 旧版无地址 token 保留兼容兜底，排在 OIDC 会话之后。
	if cfgToken != "" && cfgServer != "" {
		if sameServerHost(cfgServer, opts.Server) {
			opts.Token = cfgToken
			return nil
		}
	} else if cfg.TunnelToken != "" && cfgServer == "" && sameServerHost(defaultServer, opts.Server) {
		opts.Token = cfgToken
		return nil
	}
	if !loadedSession {
		sess, err = auth.LoadCurrent()
		if err != nil {
			return err
		}
	}
	if sess != nil {
		opts.TokenSource = auth.TokenSource
		return nil
	}
	if cfg.Token != "" && cfg.TunnelToken == "" && cfgServer == "" {
		opts.Token = cfg.Token
		return nil
	}
	opts.Token = defaultGuestToken
	fmt.Println("未登录且未配置 token，使用 guest 通道（随机域名，有时效限制）。执行 `soulink auth login` 可登录账号。")
	return nil
}

// sameServerHost 判断两个 server 地址是否指向同一主机（缺省按内置默认地址比较）。
func sameServerHost(a, b string) bool {
	host := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" {
			s = defaultServer
		}
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return strings.ToLower(s)
		}
		return strings.ToLower(u.Host)
	}
	return host(a) == host(b)
}
