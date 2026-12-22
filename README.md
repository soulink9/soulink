# Soulink CLI

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Soulink 命令行客户端（原 Local）：一条命令把本地 Web 服务（含 WebSocket）分享出去。
单二进制、无依赖，支持 linux / darwin / windows（amd64、arm64）。

官网：<https://www.soulink.cam>（[English](https://www.soulink.cam/en/)）

支持 `soulink tunnel http 3000`，原有 `soulink 3000` 和 `soulink http 3000` 保持兼容。命令名、公开 Go 模块和 npm 安装包名保持不变。

## 安装

macOS / Linux 一条命令（匿名即用，无需注册）：

```bash
curl -fsSL https://www.soulink.cam/install.sh | sh
soulink 3000   # → https://<随机名>.apps.soulink.cam
```

国内网络无需手动处理：脚本直连失败会自动回落内置镜像（gh-proxy.com、ghproxy.net），
下载全程 sha256 强校验；也可用 `SOULINK_GITHUB_MIRROR=<镜像域名>` 显式指定。

Windows（PowerShell 5.1+）一条命令：

```powershell
irm https://www.soulink.cam/install.ps1 | iex
```

也可以从 [Releases](https://github.com/soulink9/soulink/releases) 下载 zip 解压即用。

Node 环境（Node ≥ 14）：

```bash
npm install -g @soulink9/soulink
npx -y @soulink9/soulink 3000   # 或不安装直接试用
```

> 二进制由平台包（`@soulink9/soulink-<平台>`）随主包自动安装。若安装时带了
> `--omit=optional`（或 `--no-optional`），平台包会被跳过，运行时报「未找到 soulink
> 二进制」，去掉该参数重装即可。

其他方式：`go install github.com/soulink9/soulink/cmd/soulink@latest`，或自行构建：

```bash
make build   # 本机平台 → bin/soulink
make dist    # 六平台归档 + checksums → dist/
```

## 用法

```bash
# 1. 登录（推荐）：浏览器一次授权，访问所有第一方服务，令牌自动续期
soulink auth login        # 等价于 `soulink login`；默认 https://auth.soulink.cam
soulink auth status       # 查看用户名、邮箱、sub、access/refresh 有效期与更新时间
soulink auth logout       # 撤销 refresh token 并删除本地凭据文件

# 传统方式（兼容旧 hub / CI）：配置 server 与长期 token
soulink config set server https://hub.soulink.cam   # 官方部署可省略（内置默认）
soulink config set token slk_xxx                    # 自托管 hub 时先 set server

soulink config show    # 查看生效配置（token 打码，标注来源）
soulink config unset token

# 2. 分享本地 3000 端口，指定子域名
soulink http 3000 --subdomain demo
# → https://demo.apps.soulink.cam

# 免配置（guest 通道：随机域名、限时回收）
soulink http 3000

# 分享局域网内其他机器
soulink http 192.168.1.10:8080

# 本地服务校验 Host/Origin 白名单（报「Host 不被允许」「Origin 不被允许」之类 403）时，
# 改写 Host 为目标地址并删除 Origin/Referer（隧道下同源访问不依赖这两个头）
soulink http 3000 --rewrite-host
```

参数优先级：`--server` / `--token` 命令行 > `SOULINK_SERVER` / `SOULINK_TOKEN` 环境变量
（适合 CI/容器）> 与当前 server 匹配的 `~/.soulink/config.yaml` 中的 token > 已保存的
OIDC 登录会话（`soulink auth login`，令牌存于权限 0600 的 `~/.soulink/auth.yaml`）> 配置文件
token > 内置默认（无任何凭据时走 guest 通道，server 沿用内置 `https://hub.soulink.cam`）。
已登录 OIDC 且未通过 `--server` / `SOULINK_SERVER` / 配置文件显式指定 server 时，默认使用
登录时记录的 Tunnel 入口（`auth.yaml` 中的 `server_tunnel`；由 issuer 推导：
`https://auth.soulink.cam` → `https://tunnel.soulink.cam`）。
`--insecure` 可跳过 hub 自签证书校验。

`auth login` 走 OAuth2 授权码 + PKCE（本机回环 `127.0.0.1:53682`），登录对象是平台
Casdoor issuer；同一 access token 可用于 Tunnel、Cloud、Mesh 等第一方服务，不需要按服务
重复登录。登录会话 `auth.yaml` 记录：
- `sub`：Casdoor 用户唯一 ID（UUID，后续服务以 `(issuer, sub)` 识别身份）
- `name`：Casdoor 用户名（如 `jason`，来自 JWT 的 `preferred_username` / `name`）
- `email`、access 与 refresh token 的过期/更新时间
- `server_tunnel`：本次登录对应的 Tunnel 入口（后续可扩展 `server_cloud`、`server_mesh` 等）

`auth login` / `auth status` 会优先显示用户名 `name`，同时列出邮箱与 `sub`。多部署实例
（如海外区）可用 `--server <tunnel入口>`（或 `SOULINK_AUTH_SERVER`）记录该实例的
`server_tunnel`，或使用 `https://auth.<域名>` 命名的 issuer 自动推导 `https://tunnel.<域名>`。
无浏览器环境可用 `soulink auth login --no-browser` 打印授权链接自行完成。
如登录过期或凭据被吊销，重新执行 `soulink auth login` 即可。

shell 自动补全：`soulink completion bash|zsh|fish|powershell`（按命令输出的说明安装）。

> 内置默认地址是「官方部署」身份的一部分，与内置 guest token 成对。覆盖方式：
> 手工构建用 `-ldflags "-X main.defaultServer=https://your-hub"`（**置空**即恢复「每次必须显式指定 `--server`」）；
> 经 Makefile 出包则设环境变量 `SOULINK_DEFAULT_SERVER=https://your-hub`，不设即沿用源码内置值，无需改发布配置。

断线自动重连（指数退避）；随机域名在断线保留窗口内（hub 默认 90s）会被自动认领回来，
超出窗口才重新分配。固定域名由预留保护，重连后总能拿回。

## proto/

`proto/` 是 hub 与 local 共享的协议契约包（握手 DTO + wsconn 适配器），
hub 以 Go module 方式引用本仓库。

### Soulink Cloud 环境访问（研发版）

需要支持 /v1/kube-sessions 的私有 Cloud 服务。通过独立环境变量 SOULINK_CLOUD_TOKEN 提供个人 Cloud API 令牌。不会读取 Tunnel 登录信息。将本版本 soulink 放入 PATH，并在执行 kubectl 的终端保留该环境变量。

```sh
soulink env kubeconfig my-game/dev > my-game-dev.json
kubectl --kubeconfig my-game-dev.json get pods
```

输出为独立配置，不会修改 ~/.kube/config，未包含长期令牌。kubectl 调用 `soulink auth kube-token --environment <UUID>` 获取临时凭据，请勿记录该命令的输出。当前只支持个人空间下已就绪的远程试点环境，未公开发布。
