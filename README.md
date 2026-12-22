# Soulink CLI

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Soulink 命令行客户端（原 Local）：一条命令把本地 Web 服务（含 WebSocket）分享出去。
单二进制、无依赖，支持 linux / darwin / windows（amd64、arm64）。

支持浏览器 **OIDC 登录**（推荐，固定域名与更高配额，令牌自动续期），也支持**免登录 guest** 临时分享。
登录后的服务入口与控制台：<https://tunnel.soulink.cam>。

官网：<https://www.soulink.cam>（[English](https://www.soulink.cam/en/)）

支持 `soulink tunnel http 3000`，原有 `soulink 3000` 和 `soulink http 3000` 保持兼容。命令名、公开 Go 模块和 npm 安装包名保持不变。

## 安装

macOS / Linux：

```bash
curl -fsSL https://www.soulink.cam/install.sh | sh
```

国内网络无需手动处理：脚本直连失败会自动回落内置镜像（gh-proxy.com、ghproxy.net），
下载全程 sha256 强校验；也可用 `SOULINK_GITHUB_MIRROR=<镜像域名>` 显式指定。

Windows（PowerShell 5.1+）：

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

## 快速开始

### 方式 A：OIDC 登录（推荐）

```bash
soulink auth login        # 浏览器完成授权；等价于 `soulink login`
soulink auth status       # 查看用户名、邮箱、sub、access/refresh 有效期与更新时间
soulink http 3000 --subdomain myapp
# → https://myapp.tunnel.soulink.cam
```

- 默认登录身份服务：`https://auth.soulink.cam`，走 OAuth2 授权码 + PKCE，本机回环回调 `127.0.0.1:53682`。
- 登录默认使用并记录 Tunnel 入口 `https://tunnel.soulink.cam`；后续未显式指定 `--server` 时自动沿用。
- 凭据保存在 `~/.soulink/auth.yaml`（权限 `0600`），access token 临期自动用 refresh token 刷新，无需手工管理令牌。
- 控制台 UI：<https://tunnel.soulink.cam>，可查看隧道、实时用量与当前配额。

### 方式 B：免登录 guest（临时分享）

```bash
soulink http 3000
# → https://<随机名>.tunnel.soulink.cam
```

- 无需注册或登录，自动使用 guest 通道。
- 随机域名、有时效限制，共享并发/带宽与配额；默认 4 小时回收、200 MB/日。
- 仅允许指向 `127.0.0.1` / `localhost`；需要固定域名、更高配额或转发局域网其他机器时，请先执行 `soulink auth login`。
- 配额与实时用量以控制台 <https://tunnel.soulink.cam> 为准。

## OIDC 登录与账号管理

```bash
soulink auth login        # 登录；可传 issuer，或用 --server 指定本次记录的 Tunnel 入口
soulink login             # 与 auth login 等价的快捷命令
soulink auth status       # 查看当前账号、sub、Tunnel 入口与令牌状态
soulink auth logout       # 吊销 refresh token 并在本地清除凭据
```

`auth login` / `auth status` 会展示：

- 用户名 `name`（如 `jason`，来自 JWT 的 `preferred_username` / `name`）
- 邮箱与 `sub`（Casdoor 用户唯一 ID）
- Tunnel 入口（`auth.yaml` 中的 `server_tunnel`）
- access token 有效期，以及 refresh token 的有效期与更新时间

会话文件 `~/.soulink/auth.yaml` 记录 `sub`、`name`、`email`、`server_tunnel`、
access/refresh token 及其过期与更新时间；最后一次 `logout` 后会删除该文件。

- 请求前若 access token 临近过期会自动刷新；服务端返回 401 时会强制刷新并重试一次。
- refresh token 刷新后在文件锁内轮换保存，避免多进程并发刷新互相覆盖。
- 无浏览器环境：`soulink auth login --no-browser` 打印授权链接自行完成；远程机器上需把 `53682` 端口转发到本机。
- 多部署实例：使用 `soulink auth login <issuer>` 搭配 `--server <tunnel入口>`（或环境变量 `SOULINK_AUTH_SERVER`），或使用 `https://auth.<域名>` 形式的 issuer 自动推导 `https://tunnel.<域名>`。
- 如登录过期或凭据被吊销，重新执行 `soulink auth login` 即可。

可用环境变量：`SOULINK_AUTH_ISSUER`、`SOULINK_AUTH_CLIENT_ID`、`SOULINK_AUTH_SERVER`。

## 分享本地服务

```bash
soulink http 3000                         # 本机 3000 端口
soulink http 3000 --subdomain demo        # 登录后指定子域名 → https://demo.tunnel.soulink.cam
soulink http 192.168.1.10:8080            # 登录后可分享局域网内其他机器
soulink http 3000 --rewrite-host          # 本地服务校验 Host/Origin 白名单时改写 Host 并删除 Origin/Referer
```

- 支持 HTTP 与 WebSocket；隧道传输原始字节流，WebSocket 升级天然透传。
- 断线自动重连（指数退避）；随机域名在保留窗口内会被自动认领回来，固定域名重连后可拿回。
- `--subdomain` 与局域网目标需要登录账号；guest 仅允许回环目标。

## 参数与凭据优先级

参数优先级：`--server` / `--token` 命令行 > `SOULINK_SERVER` / `SOULINK_TOKEN` 环境变量
（适合 CI/容器）> 与当前 server 匹配的 `~/.soulink/config.yaml` 中的 token > 已保存的
OIDC 登录会话（`soulink auth login`，存于 `~/.soulink/auth.yaml`）> 配置文件 token > 内置默认
（未登录且无任何 token 时走 guest 通道，默认连接 `https://tunnel.soulink.cam`）。

已登录 OIDC 且未通过 `--server` / `SOULINK_SERVER` / 配置文件显式指定 server 时，默认使用
登录时记录的 Tunnel 入口（`auth.yaml` 中的 `server_tunnel`）。`--insecure` 可跳过 TLS 证书校验（仅自签场景）。

旧式显式配置仍可用于自托管/脚本：

```bash
soulink config set server https://tunnel.soulink.cam
soulink config set token <api-token>
soulink config show      # 查看生效配置（token 打码并标注来源）
soulink config unset token
```

## shell 补全

`soulink completion bash|zsh|fish|powershell`（按命令输出的说明安装）。

## 自托管与构建说明

内置默认地址是「官方部署」身份的一部分，与内置 guest token 成对。变更部署时需同时调整两者：

- 源码内置值：`cmd/soulink/main.go` 中的 `defaultServer` 与 `defaultGuestToken`。
- 手工构建可用 `-ldflags "-X main.defaultServer=https://your-tunnel"` 覆盖（置空即恢复「每次必须显式指定 `--server`」）。
- 经 Makefile 出包时设置环境变量 `SOULINK_DEFAULT_SERVER=https://your-tunnel`；不设则沿用源码内置值。

## proto/

`proto/` 是客户端与服务端共享的协议契约包（握手 DTO + wsconn 适配器），
服务端以 Go module 方式引用本仓库。

## Cloud 环境管理（开发版，尚未发布）

通过安全方式将独立 Cloud API 令牌注入 `SOULINK_CLOUD_TOKEN`。这些命令不使用 Tunnel 的登录令牌。默认访问个人空间，`--workspace` 接受团队空间的固定名称。项目和环境名只能包含小写字母、数字、内部短横线，创建后不可修改。

```bash
soulink env list
soulink env provision personal/default
soulink project create proj1 --workspace wk1
soulink env create proj1/test --workspace wk1 --cluster local
soulink env provision proj1/test --workspace wk1
soulink env list --workspace wk1
```

个人默认环境首次申请时由服务端分配集群。候选不表示已预留。普通环境的 create 只登记目标。provision 会申请占用一个环境名额，返回 provisioning 表示已受理。只有 failed 状态可使用 `soulink env retry proj1/test --workspace wk1` 在原集群重试。

环境 ready 后可执行 `soulink env kubeconfig personal/default` 或 `soulink env kubeconfig proj1/test --workspace wk1`，将标准输出保存到独立文件。该命令不会修改本机默认配置。kubectl 调用 soulink 获取短期凭据时仍需 Cloud 令牌。原有 sl- 环境配置继续可用，u- 和 e- 环境需配套支持命名校验的 Cloud 服务端。
