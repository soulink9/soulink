# Soulink CLI

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Soulink 命令行客户端（原 Local）：一条命令把本地 Web 服务（含 WebSocket）分享出去。
单二进制、无依赖，支持 linux / darwin / windows（amd64、arm64）。

支持浏览器 **OIDC 登录**（推荐，固定域名与更高配额，令牌自动续期），也支持**免登录 guest** 临时分享。
登录后的服务入口与控制台：<https://tunnel.soulink.cam>。

官网：<https://www.soulink.cam>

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
- 凭据保存在 `~/.soulink/auth.yaml`（权限 `0600`），access token 临期自动用 refresh token 刷新，无需手工管理令牌；`soulink environment` 等 Cloud 命令也直接复用该登录会话。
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

## 固定子域名与临时子域名

```bash
soulink tunnel domain list [--json]                  # 固定子域名状态、配额、可用临时后缀与在线临时子域名
soulink tunnel domain lock jason [--json]            # 锁定固定子域名（持久保留，占用固定子域名配额）
soulink tunnel domain release jason --yes [--json]   # 释放固定子域名（在线隧道及相关临时域名断开）
soulink tunnel http 3000 --subdomain jason           # 使用固定子域名 → https://jason.tunnel.soulink.cam
soulink tunnel http 3000 --subdomain demo-jason      # 使用临时子域名 → https://demo-jason.tunnel.soulink.cam
```

- **固定子域名**：执行 `lock` 或首次用 `--subdomain <名称>` 启动时自动锁定，长期归本人所有，非交互释放需 `--yes`。配额取决于当前等级，`domain list` 会显示 `已用/上限`；平台保留名与已被他人锁定的名称不可用。
- **临时子域名**：格式为 `<前缀>-<后缀>`，后缀必须与**本人已锁定的固定子域名**一致（例如已锁定 `jason`，可用 `demo-jason`）。临时子域名无需预先锁定、不占用固定子域名配额，隧道断开即释放；若以他人锁定的名称作后缀会被拒绝。
- 释放固定子域名后，使用该名称及其作为后缀的在线临时子域名会一并断开。
- 固定子域名与临时子域名均需登录账号；guest 只能使用随机子域名。

## 参数与凭据优先级

Tunnel 与 Cloud 使用对称的命令行参数、环境变量和配置文件键（见下表）。

| 项目 | Tunnel（规范名） | Tunnel 兼容别名 | Cloud |
|---|---|---|---|
| 命令行地址 | `--tunnel-server` | `--server` | `--cloud-server` |
| 命令行令牌 | `--tunnel-token` | `--token` | `--cloud-token` |
| 环境变量地址 | `SOULINK_TUNNEL_SERVER` | `SOULINK_SERVER` | `SOULINK_CLOUD_SERVER` |
| 环境变量令牌 | `SOULINK_TUNNEL_TOKEN` | `SOULINK_TOKEN` | `SOULINK_CLOUD_TOKEN` |
| 配置文件地址 | `tunnel_server` | `server` | `cloud_server` |
| 配置文件令牌 | `tunnel_token` | `token` | `cloud_token` |

任一层同时出现规范名与旧别名时采用规范名；`config set` 接受别名但统一写入规范键。

Tunnel 地址优先级：`--tunnel-server` > `SOULINK_TUNNEL_SERVER` > `SOULINK_SERVER` > 配置文件
`tunnel_server`（或旧 `server`）> 登录会话 `server_tunnel` > 内置 `https://tunnel.soulink.cam`。
Tunnel 凭据优先级：

1. `--tunnel-token` / `--token`（命令行）
2. `SOULINK_TUNNEL_TOKEN` / `SOULINK_TOKEN`（环境变量）
3. 与目标主机匹配的配置文件令牌（`tunnel_token` 需配置 `tunnel_server`；未配地址时只匹配内置默认主机）
4. OIDC 登录会话（`soulink auth login`，目标地址须与会话记录一致）
5. 旧版无地址的配置文件 `token` 兼容兜底
6. guest 通道（未登录且无任何令牌时；仅回环目标）

选中的凭据认证失败会直接报错，不会回退到更低优先级来源。已登录 OIDC 且未显式指定地址时，
默认使用登录时记录的 `server_tunnel`。`--insecure` 可跳过 TLS 证书校验（仅自签场景）。

配置文件写入与查看示例：

```bash
soulink config set tunnel-server https://tunnel.soulink.cam
soulink config set tunnel-token sk_xxx
soulink config set cloud-server https://cloud.soulink.cam
soulink config set cloud-token slc_xxx
soulink config show      # 查看生效配置（令牌打码并标注来源；旧 server/token 标为 legacy）
soulink config unset cloud-token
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

Cloud 命令默认复用 `soulink auth login` 的登录会话（自动续期），无需再手工配置令牌。CI/脚本可使用独立 Cloud API 令牌（`slc_` 开头，长期有效）：`--cloud-token` > `SOULINK_CLOUD_TOKEN` > 与目标主机匹配的配置文件 `cloud_token` > 登录会话；显式令牌失效直接报错，不回退登录会话。未配置 `cloud_server` 的 `cloud_token` 只匹配内置默认 Cloud 主机，不随 `--cloud-server` 临时覆盖发送。

Cloud 地址优先级：`--cloud-server` > `SOULINK_CLOUD_SERVER` > 配置文件 `cloud_server` > 登录会话记录的 `server_cloud`（`https://auth.<域名>` 自动推导 `https://cloud.<域名>`）> 内置 `https://cloud.soulink.cam`。使用登录会话时，目标 Cloud 地址必须与登录会话记录一致，避免把登录令牌发往其他地址。默认访问个人空间，`--workspace` 接受团队空间名称；项目、环境、空间名称限 1–57 位小写字母、数字或内部短横线，创建后不可修改。

### 环境与项目

```bash
soulink cluster list [--workspace wk1] [--json]
soulink environment list [--json]
soulink environment show proj1/test --workspace wk1 [--json]
soulink project list --workspace wk1 [--json]
soulink project create proj1 --workspace wk1 [--json]
soulink environment create proj1/test --workspace wk1 [--cluster local] [--spec medium] [--json]
soulink environment provision proj1/test --workspace wk1 [--json]
soulink environment retry proj1/test --workspace wk1 [--json]
soulink environment delete proj1/test --workspace wk1 --yes [--wait] [--json]
soulink environment delete proj1/prod --workspace wk1 --confirm prod --wait
soulink project delete empty --workspace wk1 --yes
```

- `soulink cluster list` 显示可用集群的名称、区域、状态、是否接纳、入口区域（zone）与空间剩余容量，并标出推荐集群（按平台优先级、在线状态与空间容量，默认 small 规格）。
- `environment create` 省略 `--cluster` 时由服务端按优先级、在线状态与空间容量自动选址并预留容量；显式指定集群时须为可选集群之一。个人默认环境首次申请时由服务端自动选择集群；候选不表示已预留。
- 普通环境 `create` 只登记目标集群；`provision` 申请占用环境名额，返回“开通中”表示已受理。
- 仅失败状态可使用 `soulink environment retry` 在原集群重试。
- `environment delete` 为异步删除，默认只返回“待删除/删除中”；`--wait` 轮询至“已删除”或“删除失败”（默认最长 5 分钟）。非生产环境需交互确认或 `--yes`；`prod` / `production` 必须使用 `--confirm <环境名>`。个人默认环境与受保护环境会被服务端拒绝。
- `project delete` 仅在项目内无未删除环境时允许，不会级联删除环境；非交互需 `--yes`。
- `environment show` 展示 `can` 能力（含 `change_spec` 是否可切换规格套餐）；`spec` 为空但配额存在时显示「自定义配额」（仅平台管理员可设置）。

### 规格套餐与配额

```bash
soulink environment spec list [--json]
soulink environment spec set proj1/test medium --workspace wk1 [--yes] [--json]
```

- `spec list` 列出平台可用的环境规格套餐（名称、是否最小档/缺省、CPU、内存、临时盘、持久存储总量），无需 `--workspace`。
- `spec set` 将环境切换为指定套餐（按套餐重置四维配额），受空间在集群的剩余容量许可约束；交互终端需输入 `y` 确认，非交互必须加 `--yes`，取消退出码为 `2`。当前已是目标套餐时不提交修改。
- 目标套餐任一维低于环境当前 Namespace 已用量时服务端返回 409 `quota_below_usage`，CLI 按 `details.dimensions` 逐维提示当前用量与目标值；无法读取当前用量返回 503 `quota_usage_unavailable`；外部维护（已有 Namespace）环境返回 409 `environment_immutable`。
- 切换成功后环境进入 `provisioning`，由 Agent 同步更新 Namespace 的 ResourceQuota 与 LimitRange；已有环境配额不会随套餐定义变更而自动变化。

### 环境观测（只读）

```bash
soulink environment pods proj1/test --workspace wk1 [--json]
soulink environment logs proj1/test web-1 --workspace wk1 [-c app] [--previous] [--tail 200] [--follow] [--json]
soulink environment events proj1/test --workspace wk1 [--kind Pod|Deployment|StatefulSet|Service] [--name web-1] [--limit 100] [--json]
soulink environment storage proj1/test --workspace wk1 [--json]
soulink environment workloads proj1/test --workspace wk1 [--type all|deployments|statefulsets|services] [--json]
```

- `pods` 显示阶段、就绪容器数/总数、重启次数、容器状态（`名称:状态` 及原因）与创建时间。
- `logs` 默认返回末尾快照（`--tail` 1–1000，默认 200）；`--follow` 使用 SSE 实时跟随，单次连接最长 15 分钟，到期提示后正常退出，不自动重连，`Ctrl+C` 可随时中断。`--follow` 与 `--json` 互斥；多容器 Pod 需用 `-c/--container` 指定容器；`--previous` 读取上一次终止日志。
- `events` 按最近发生时间倒序，`--kind` 仅接受 `Pod`、`Deployment`、`StatefulSet`、`Service`。
- `storage` 列出 PVC 并显示申请合计与环境持久存储配额（超出时提醒）；`--json` 仅输出服务端 `PvcList` 原始响应。
- `workloads` 默认聚合 Deployment、StatefulSet、Service 三节；`--json` 在 `--type all` 时返回组合对象 `{"deployments":…,"statefulsets":…,"services":…}`，指定 `--type` 时返回对应端点的原始响应。
- 列表结果被服务端截断（`truncated=true`）时人类输出会追加脚注提示，可用 `--json` 查看完整字段。

### 工作负载变更

```bash
soulink environment restart proj1/test deployment/web --workspace wk1 [--yes] [--json]
soulink environment restart proj1/test statefulset/db --workspace wk1 [--yes] [--json]
soulink environment scale proj1/test deployment/web --replicas 3 --workspace wk1 [--yes] [--json]
```

- 目标格式为 `deployment/<名称>` 或 `statefulset/<名称>`；`--replicas` 必填且为 0–100 的整数（0 可缩容至零，`--replicas` 恢复）。
- 交互终端需输入 `y` 确认，非交互必须加 `--yes`；需要 Editor 及以上角色，权限不足时提示会补充角色要求。
- 服务端返回 204 无响应体；`--json` 输出可解析的结果对象（`ok`、`action`、`kind`、`name`、`target`，`scale` 含 `replicas`）。

### 环境入口（Ingress）

```bash
soulink environment ingress list proj1/test --workspace wk1 [--json]
soulink environment ingress create proj1/test web --service web --port 80 [--dry-run] [--json]
soulink environment ingress create proj1/test docs --platform --service web --port 80 [--dry-run] [--json]
soulink environment ingress update proj1/test web --service api --port 8080 [--json]
soulink environment ingress remove proj1/test web --yes [--json]
```

- 默认申请**租户域名** `<前缀>-<空间>.<zone>`，提交后由集群异步生效；加 `--platform` 申请**平台短域名** `<前缀>.<zone>`（全局唯一，需平台管理员审批，批准后才会下发集群，期间状态为 `待平台审批`，驳回后为 `已驳回`）。
- `create` 会先读取环境入口配置与集群 `zone`，在提交前打印完整主机名预览；`--dry-run` 只打印预览、可用性与目标而不提交。
- 列表显示类型（租户域名 / 平台短域名）、访问地址、目标 Service 端口、状态与原因；前缀不可复用（含已撤销记录）。
- 平台管理员可在控制台「管理后台 → 入口域名」页签临时封禁/解封任意未撤销的入口域名（记录与前缀保留，不写撤销墓碑，解封后恢复）；封禁期间状态为 `封禁中`/`已封禁`，列表「原因」列显示封禁原因，改绑返回 `domain_blocked`，仍可 `remove` 撤销（前缀退役）。

### 账号、空间与令牌

```bash
soulink workspace list [--json]
soulink whoami [--json]

soulink token cloud list [--json]
soulink token cloud show <ID|名称> [--json]     # 显示完整明文，便于复制
soulink token cloud create laptop [--json]
soulink token cloud revoke <令牌ID> --yes [--json]

soulink token tunnel list [--json]
soulink token tunnel show <ID|名称> [--json]
soulink token tunnel create macbook [--json]
soulink token tunnel revoke <令牌ID> --yes [--json]
```

- `workspace list` 列出可访问的个人与团队空间；`whoami` 展示当前登录 Cloud 账号。
- `soulink token` 统一管理两个服务的个人 API 令牌：Cloud 为 `slc_`，Tunnel 为 `sk_`，互不通用，均为长期有效（无固定过期时间），支持命名、查看复制、立即吊销；`list` 只展示前缀不展示明文，`show` 才输出完整明文。`revoke` 非交互需 `--yes`。
- 管理接口复用当前服务凭据：OIDC 登录会话或该服务自己的 API 令牌（Cloud 收 `slc_`，Tunnel 收 `sk_`）；不使用 guest。
- 空间与令牌列表自动翻页，`--json` 输出 `{"items":[...]}`（列表不含明文，`show`/`create` 的 JSON 含明文）。

### 出口代理与外部域名许可

```bash
soulink workspace egress show [--json]
soulink workspace egress grant list [--json]
soulink workspace egress grant create --domains api.example.com [--environment proj1/dev ...] [--note "..."] [--json]
soulink workspace egress grant create --domains '*.example.com' [--environment proj1/dev] [--json]
soulink workspace egress grant create --all [--environment proj1/dev ...] [--note "..."] [--json]
soulink workspace egress grant revoke <许可ID> --yes [--json]
```

- 租户环境默认阻断外部出站；应用 Pod 需设置 `HTTP_PROXY`/`HTTPS_PROXY=http://cloud-egress.soulink-cloud-agent.svc.cluster.local:3128` 与排除集群内部域名的 `NO_PROXY`，流量才会经平台出口代理访问外部。
- 许可按空间归属，`--environment 项目/环境` 可重复限定作用环境（不指定则整个空间；旧参数 `--env` 仍兼容但已弃用）；平台公开服务目录对所有租户生效，无需申请。
- 普通域名在平台自动生效模式下提交即生效；泛域名（`*.example.com`，仅单级）与人工审批模式需平台管理员审核。代理仅支持 HTTP/HTTPS 的 80/443 端口，拒绝内网与非公网目标。
- `--all` 申请全域名许可（不限域名，不能与 `--domains` 同时使用）：仍经由出口代理、仅 80/443、保留 SSRF 防护与审计，但访问任意合法公网域名不再受白名单限制；即使平台为自动生效模式也必须人工审核，每个空间同时只能有 1 条未撤销的全域名许可，可用 `--environment` 限定作用环境。

### 镜像仓库（soulink image）

```bash
soulink image list [--workspace <空间>] [--all] [--query <关键词>] [--limit N] [--json]
soulink image search <关键词> [--workspace <空间>] [--all] [--json]
soulink image show <空间>/<仓库>[:<标签>] [--json]
soulink image delete <空间>/<仓库>:<标签> 或 <空间>/<仓库>@sha256:<digest> [--yes] [--json]

soulink image credential create [--label <用途>] [--ttl <时长>] [--write-docker-config] [--json]
soulink image credential list [--json]
soulink image credential revoke <ID> [--yes] [--json]
```

- 镜像按空间归属：仓库地址为 `registry.soulink.cam/<空间>/<仓库>:<标签>`；权限跟随空间成员角色，Owner/Manager 可删除，Editor 可推送不可删除，Viewer 只读，非成员不可访问。
- 推送与拉取使用标准 OCI 客户端（`docker`、`crane`、`buildctl` 等）：

  ```bash
  soulink image credential create --label dev-laptop --ttl 12h --write-docker-config
  docker build -t registry.soulink.cam/shop/web:v1 .
  docker push registry.soulink.cam/shop/web:v1
  ```

- `credential create` 签发代表本人的镜像凭据（Zot API Key，默认有效期 12 小时，范围 5 分钟–7 天，每个账号最多保留 20 个有效凭据），明文只在生成时显示一次；`--write-docker-config` 会合并写入 `~/.docker/config.json`（保留其他配置）；也可以按提示手动执行 `docker login`。`credential list` 只显示状态与时间，不显示密钥；`credential revoke` 立即吊销。
- 每个环境的 `default` ServiceAccount 会自动带上本空间的只读拉取密钥 `soulink-registry`，环境内 Pod 无需手工配置 `imagePullSecrets` 即可拉取本空间私有镜像；跨空间拉取会被拒绝。
- `image delete` 支持两种语义：`:标签` 只删除该标签引用；`@sha256:<digest>` 删除整个清单并连带移除引用它的全部标签，不可恢复。删除后磁盘空间由仓库定期 GC 回收（最长约 25 小时）。
- 仓库列表默认查看个人空间；`--workspace` 指定空间，`--all` 合并全部可访问空间（按空间分组）；`--query` 关键词过滤。`delete` 与 `revoke` 非交互需 `--yes`，取消确认返回退出码 2。

### kubeconfig

```bash
soulink environment kubeconfig personal/default > soulink-personal.yaml
soulink environment kubeconfig proj1/test --workspace wk1 > soulink-wk1.yaml
```

命令只向标准输出写原生 kubeconfig，不修改本机默认配置；其中内嵌 Cloud 地址、空间/项目/环境名称，kubectl 通过 `soulink auth kube-token` 获取短期凭据。推荐先执行 `soulink auth login`，此后 kubectl 无需额外提供令牌；也可用 `--cloud-token`/`SOULINK_CLOUD_TOKEN` 或配置文件 `cloud_token`（kubectl 进程可读 `~/.soulink/config.yaml`，无需额外环境变量）。Cloud 按名称定位环境，旧版基于 UUID 的 kubeconfig 请重新生成。

### 输出与退出码

默认输出人类可读表格或键值；加 `--json` 时 stdout 仅输出 JSON（单对象/单端点列表为服务端原始响应，分页命令为 `{"items":[...]}`；`environment workloads --type all --json` 为组合对象 `{"deployments":…,"statefulsets":…,"services":…}`）。错误统一输出中文提示，并保留错误码与 HTTP 状态。退出码：`0` 成功、`1` 请求或服务失败、`2` 用法/确认错误（含取消确认）、`3` 未认证或无权限、`4` 不存在或冲突。
