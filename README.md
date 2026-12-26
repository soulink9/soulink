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
- 登录默认使用并记录 Tunnel 入口 `https://tunnel.soulink.cam` 与 Cloud 入口 `https://cloud.soulink.cam`；后续未显式指定 `--server` / `--cloud-server` 时自动沿用。
- 凭据保存在 `~/.soulink/auth.yaml`（权限 `0600`），access token 临期自动用 refresh token 刷新，无需手工管理令牌；`soulink env` 等 Cloud 命令也直接复用该登录会话。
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
soulink auth status       # 查看当前账号、sub、Tunnel / Cloud 入口与令牌状态
soulink auth logout       # 吊销 refresh token 并在本地清除凭据
```

`auth login` / `auth status` 会展示：

- 用户名 `name`（如 `jason`，来自 JWT 的 `preferred_username` / `name`）
- 邮箱与 `sub`（Casdoor 用户唯一 ID）
- Tunnel 与 Cloud 入口（`auth.yaml` 中的 `server_tunnel`、`server_cloud`）
- access token 有效期，以及 refresh token 的有效期与更新时间

会话文件 `~/.soulink/auth.yaml` 记录 `sub`、`name`、`email`、`server_tunnel`、`server_cloud`、
access/refresh token 及其过期与更新时间；最后一次 `logout` 后会删除该文件。

- 请求前若 access token 临近过期会自动刷新；服务端返回 401 时会强制刷新并重试一次。
- refresh token 刷新后在文件锁内轮换保存，避免多进程并发刷新互相覆盖。
- 无浏览器环境：`soulink auth login --no-browser` 打印授权链接自行完成；远程机器上需把 `53682` 端口转发到本机。
- 多部署实例：使用 `soulink auth login <issuer>` 搭配 `--server <tunnel入口>`、`--cloud-server <cloud入口>`（Tunnel 也可用环境变量 `SOULINK_AUTH_SERVER`），或使用 `https://auth.<域名>` 形式的 issuer 自动推导 `https://tunnel.<域名>` 与 `https://cloud.<域名>`。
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

## Cloud 环境管理

Cloud 命令默认复用 `soulink auth login` 的登录会话（自动续期），无需再手工配置令牌；CI/脚本可设置 `SOULINK_CLOUD_TOKEN`（以 `slc_` 开头的独立 Cloud API 令牌）。设置该变量时只使用它，令牌失效直接报错、不回退登录会话。

Cloud 地址优先级：`--cloud-server` > `SOULINK_CLOUD_SERVER` > 登录会话记录的 `server_cloud`（`https://auth.<域名>` 自动推导 `https://cloud.<域名>`）> 内置 `https://cloud.soulink.cam`。使用登录会话时，目标 Cloud 地址必须与登录会话记录一致，避免把登录令牌发往其他地址。默认访问个人空间，`--workspace` 接受团队空间名称；项目、环境、空间名称限 1–57 位小写字母、数字或内部短横线，创建后不可修改。

### 环境与项目

```bash
soulink env list [--json]
soulink env show proj1/test --workspace wk1 [--json]
soulink project list --workspace wk1 [--json]
soulink project create proj1 --workspace wk1 [--json]
soulink env create proj1/test --workspace wk1 --cluster local [--json]
soulink env provision proj1/test --workspace wk1 [--json]
soulink env retry proj1/test --workspace wk1 [--json]
soulink env delete proj1/test --workspace wk1 --yes [--wait] [--json]
soulink env delete proj1/prod --workspace wk1 --confirm prod --wait
soulink project delete empty --workspace wk1 --yes
```

- 个人默认环境首次申请时由服务端自动选择集群；候选不表示已预留。
- 普通环境 `create` 只登记目标集群；`provision` 申请占用环境名额，返回“开通中”表示已受理。
- 仅失败状态可使用 `soulink env retry` 在原集群重试。
- `env delete` 为异步删除，默认只返回“待删除/删除中”；`--wait` 轮询至“已删除”或“删除失败”（默认最长 5 分钟）。非生产环境需交互确认或 `--yes`；`prod` / `production` 必须使用 `--confirm <环境名>`。个人默认环境与受保护环境会被服务端拒绝。
- `project delete` 仅在项目内无未删除环境时允许，不会级联删除环境；非交互需 `--yes`。

### 账号、空间与令牌

```bash
soulink workspace list [--json]
soulink whoami [--json]
soulink token list [--json]
soulink token create laptop [--json]
soulink token revoke <令牌ID> --yes [--json]
```

- `workspace list` 列出可访问的个人与团队空间；`whoami` 展示当前登录账号。
- API 令牌有效期 180 天，明文仅在 `token create` 响应中显示一次；空间与令牌列表通过光标自动翻页，`--json` 输出 `{"items":[...]}`。`token revoke` 立即生效，非交互需 `--yes`。

### kubeconfig

```bash
soulink env kubeconfig personal/default > soulink-personal.yaml
soulink env kubeconfig proj1/test --workspace wk1 > soulink-wk1.yaml
```

命令只向标准输出写原生 kubeconfig，不修改本机默认配置；其中内嵌 Cloud 地址、空间/项目/环境名称，kubectl 通过 `soulink auth kube-token` 获取短期凭据。推荐先执行 `soulink auth login`，此后 kubectl 无需额外提供令牌；若使用 `SOULINK_CLOUD_TOKEN`，该变量需同时存在于 kubectl 进程环境中。Cloud 按名称定位环境，旧版基于 UUID 的 kubeconfig 请重新生成。

### 输出与退出码

默认输出人类可读表格或键值；加 `--json` 时 stdout 仅输出 JSON（单对象为原始响应，列表/分页命令为 `{"items":[...]}`）。错误统一输出中文提示。退出码：`0` 成功、`1` 请求或服务失败、`2` 用法/确认错误、`3` 未认证或无权限、`4` 不存在或冲突。
