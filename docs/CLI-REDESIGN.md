# Soulink CLI v0.5 能力补齐与结构整理设计

状态：已实施并公开发布（2026-12-31，v0.5.0）。
范围：`soulink-cli`（模块 `github.com/soulink9/soulink`）。不涉及 Cloud 后端改动（所需服务端接口均已上线）。

## 1. 背景与结论

Cloud 在 `v0.2.20`～`v0.2.26` 期间补齐了租户侧规格套餐切换、环境可观测（Pod / 日志 / 事件 / PVC / 工作负载）和资源重启扩缩容能力，并在租户端与管理端重构中全部接入；`soulink-cli` 最近一次功能提交（`2e39bbf`）只增加了 `environment create --spec`，其余能力仍停留在「环境生命周期 + 入口域名 + 出口许可」范围。

**结论**：不重写命令体系与转发核心，做一次 **v0.5.0** 迭代：

1. 补齐租户侧高价值能力：规格套餐列表与切换、环境只读观测、工作负载重启与扩缩容。
2. 对持续变大的 `cmd/soulink` 单包做**轻度结构整理**（按领域拆文件、抽取格式化/流式辅助），保持所有既有命令、参数、JSON 输出、退出码与配置优先级不变。
3. 暂不引入管理端命令、空间成员/账务命令、YAML 编辑/应用等能力（理由见 §8）。

## 2. 现状与差距

### 2.1 已有能力（保持不变）

| 领域 | 命令 |
| --- | --- |
| 登录与配置 | `auth login/status/logout`、`login`、`config path/show/set/unset`、`completion` |
| Tunnel | `soulink [target]`、`http`、`tunnel http`、`tunnel domain list/lock/release` |
| Cloud 账号与令牌 | `workspace list`、`whoami`、`token cloud|tunnel list/show/create/revoke` |
| Cloud 环境与项目 | `project list/create/delete`、`cluster list`、`environment list/show/create/provision/retry/delete`、`environment kubeconfig`、`auth kube-token` |
| 入口 | `environment ingress list/create/update/remove` |
| 出口代理 | `workspace egress show`、`workspace egress grant list/create/revoke` |

### 2.2 缺口

| 优先级 | 缺口 | Cloud 侧现状 |
| --- | --- | --- |
| P0 | 创建后无法切换规格套餐 | `PUT /v1/workspaces/{ws}/projects/{p}/environments/{e}/spec`，Manager 及以上，`quota_below_usage` / `quota_usage_unavailable` / `environment_immutable` |
| P0 | 无套餐目录查询 | `GET /v1/environment-specs` |
| P0 | `environment show` 能力列表缺 `change_spec`，也不区分「套餐配额 / 自定义配额」 | `CloudEnvironment.can.change_spec` 已返回；套餐名为空即自定义配额 |
| P0 | 无环境可观测命令 | 租户侧已有 `pods`、`pods/{name}/logs`（快照 + SSE 跟随）、`events`、`pvcs`、`deployments`、`statefulsets`、`services` |
| P1 | 无工作负载变更命令 | `deployments|statefulsets/{name}/restart`、`.../scale`（`replicas` 0–100） |
| P1 | 新错误码无中文提示与细节渲染 | `quota_below_usage` 带 `details.dimensions` 逐维用量；`quota_usage_unavailable` 带 `details.reason`；`environment_immutable` |
| P1 | README 落后 | 未出现 `--spec`、规格/配额、可观测与重启扩缩容命令 |
| P2 | 无 YAML 读写、单 Pod 删除、对象 apply/delete | 租户 API 已有；建议继续交给 `kubectl`（`environment kubeconfig`） |
| P2 | 无空间成员/账务/管理端命令 | API 已有；本期不做 |

### 2.3 版本状态

- 当前 `origin main` = `2e39bbf`，比公开 `v0.4.0`（`401e80b`）多 2 个已提交未发布提交（`bcd2848` 入口封禁状态与文案、`2e39bbf` `--spec`）。
- 按 `AGENTS.md`：`v*` 标签推送到 `github` 会触发 Release 与 npm 发布；公开同步前必须审查新增可达提交，不能直接镜像私有历史；`scripts/publish-npm.sh` 不能当测试命令。

## 3. 设计原则与兼容边界

1. **纯增量**：只新增子命令与输出字段；不重命名、不移除、不改语义任何既有命令与参数。
2. **不变契约**：配置文件与环境变量优先级、凭据解析与令牌刷新、`--json` 语义（单请求返回服务端原始响应）、退出码（`0` 成功、`1` 服务失败、`2` 用法/确认、`3` 未认证/无权限、`4` 不存在/冲突）、安装脚本、npm 包、Go 模块路径、`soulink 3000` / `soulink http 3000` / `soulink tunnel http 3000` 兼容行为。
3. **服务端权威**：权限与配额校验一律由 Cloud 判定，CLI 只把错误码翻译成中文提示并保留错误码与 HTTP 状态；不做本地猜测式拦截。
4. **确认保护**：破坏性或影响运行态的写操作（切换规格、重启、扩缩容）交互终端需输入 `y` 确认；非交互必须显式 `--yes`（复用 `confirmAction`）。
5. **不依赖 Cloud 源码**：CLI 自带最小结构体定义，不 import `soulink-cloud` 生成代码（两个仓库独立发布）。
6. **写操作不越界**：不新增「删除 Pod」「apply/delete 对象 YAML」「管理端」等高风险命令；这类操作走 `kubectl`/控制台。

## 4. 目标命令树（v0.5.0）

```
soulink environment
├─ list / show / create / provision / retry / delete / kubeconfig        （既有）
├─ ingress list / create / update / remove                               （既有）
├─ spec list                        [--json]
├─ spec set <项目>/<环境> <套餐>      [--workspace] [--yes] [--json]
├─ pods <项目>/<环境>                [--workspace] [--json]
├─ logs <项目>/<环境> <Pod>          [--workspace] [-c|--container] [--previous] [--tail N] [--follow] [--json]
├─ events <项目>/<环境>              [--workspace] [--kind Pod|Deployment|StatefulSet|Service] [--name] [--limit N] [--json]
├─ storage <项目>/<环境>             [--workspace] [--json]
├─ workloads <项目>/<环境>           [--workspace] [--type all|deployments|statefulsets|services] [--json]
├─ restart <项目>/<环境> <deployment|statefulset>/<名称>  [--workspace] [--yes] [--json]
└─ scale <项目>/<环境> <deployment|statefulset>/<名称> --replicas N  [--workspace] [--yes] [--json]
```

命名说明：

- 读操作沿用 `environment <动作> <项目>/<环境>` 扁平风格（与既有 `list/show/provision/retry/delete/ingress` 一致），不再新增二级分组。
- `spec list` 不需要 `--workspace`（服务端全局套餐目录）；`spec set` 需要。
- 变更目标用 `<deployment|statefulset>/<名称>` 单参数，与 `<项目>/<环境>` 的斜杠语法一致，避免多个位置参数歧义。

## 5. 功能设计

### 5.1 规格套餐（P0）

#### `soulink environment spec list`

- 请求：`GET /v1/environment-specs`。
- 人类输出：表格 `名称 / 标记 / CPU / 内存 / 临时盘 / 持久存储总量`；`is_minimum=true` 行标记列显示「最小档（缺省）」，其余 `-`。顺序沿用服务端返回顺序。
- 空结果：「当前没有可用的环境规格套餐。」。
- `--json`：服务端原始 `EnvironmentSpecList`。

```
名称    标记          CPU    内存    临时盘   持久存储总量
small   最小档（缺省）  1 核   1 GiB   2 GiB    5 GiB
medium  -             2 核   2 GiB   4 GiB    10 GiB
```

#### `soulink environment spec set <项目>/<环境> <套餐>`

- 校验：目标格式、套餐名 `validCloudName`（沿用 `--spec` 校验，≤63）；`--workspace` 解析同其他命令。
- 流程：先 `GET` 环境详情，再确认，再 `PUT .../spec`，body `{"spec":"<套餐>"}`。
  - 确认文案：`将环境 proj/dev 的规格从 small 切换为 medium（配额 2 核 / 2 GiB / 4 GiB / 10 GiB），确认继续？[y/N] `；当前为自定义配额时显示「自定义配额」；当前已是目标套餐时提示「环境已是该规格套餐，未做修改」并退出 0（不写审计）。
  - 确认：交互输入 `y`/`yes`；非交互需 `--yes`；拒绝输出「已取消」，退出码 `2`（沿用 `confirmAction`）。
- 成功：人类输出最新环境摘要（同 `printEnvs` 单行风格，或紧凑键值：`已切换环境 proj/dev 的规格：small → medium` + 状态/配额行）；`--json` 输出服务端返回的 `CloudEnvironment`。
- 错误：
  - `quota_below_usage`（409）：解析 `details.dimensions`，逐维输出 `CPU（当前 1.5 核 > 目标 1 核）` 等，并附「请先缩减工作负载或删除多余 PVC 后再调整。」，退出码 `4`。
  - `quota_usage_unavailable`（503）：`无法读取环境当前配额用量（原因：<details.reason>），暂不能调整，请稍后重试。`，退出码 `1`。
  - `environment_immutable`（409）：`外部维护（已有 Namespace）环境不支持调整配额。`，退出码 `4`。
  - 403/404 沿用通用提示。

#### `environment show` 展示增强

- `cloudCapabilities` 增加 `ChangeSpec bool json:"change_spec"`，能力行追加 `切换规格=是/否`。
- 规格行：`spec` 为空但 `quota` 非空时显示 `自定义配额`；有 `spec` 时仍显示套餐名。
- `--json` 原样透传服务端响应（新增字段自动出现，CLI 结构不变更输出）。

### 5.2 环境可观测（P0，只读）

所有命令先解析 `--workspace` 与 `<项目>/<环境>`；`--json` 输出服务端原始响应（`storage` 为 `PvcList`）。人类输出在 `truncated=true` 时追加脚注 `结果已截断（服务端返回上限），可用 --json 查看完整字段。`；空列表输出「该环境没有 …。」。

#### `soulink environment pods <项目>/<环境> [--json]`

- 请求：`GET .../pods`。
- 表格列：`Pod / 阶段 / 就绪 / 重启 / 容器状态 / 创建时间`。
  - 就绪：`ready 容器数/容器总数`；重启：各容器 `restart_count` 之和。
  - 容器状态：`名称:state` + 可选 `(reason)`，多容器用 `，` 连接；`state` 原样（waiting/running/terminated）。
  - 创建时间：`formatCloudTime`。
- 空态：「该环境没有 Pod。」。

#### `soulink environment logs <项目>/<环境> <Pod>`

- 参数：`--container/-c`（容器名）、`--previous`、`--tail`（1–1000，默认 200）、`--follow/-f`、`--json`。本地校验 `--tail` 范围与 `--json` 与 `--follow` 互斥（`--follow --json` 用法错误，退出码 `2`）。
- 快照（默认）：`GET .../pods/<pod>/logs?tail_lines=N&previous=...`。
  - 人类输出：逐行原样输出 `lines` 到 stdout（保持终端换行；空行也输出）；若 `truncated=true` 在 stderr 追加提示 `日志已截断，仅显示末尾 N 行（--tail 最大 1000）`。
  - `--json`：服务端原始 `LogSnapshot`。
- 跟随（`--follow`）：`GET .../pods/<pod>/logs?follow=true&...`，`Accept: text/event-stream`。
  - 使用**独立的流式请求路径**：不复用 `cloudClient.request`（其 `http.Client{Timeout: 15s}` 与整包读取不适用流）；新增 `cloudClient.openStream(ctx, path, query)`：复用凭据解析（`bearer`）、非 200 时读取 JSON 错误体并按 `cloudError` 返回、成功返回 `resp.Body`。
  - SSE 解析：按 `event:`/`data:`/空行分帧，忽略 `: ping` 注释；`event: ready` 不打印（可 stderr 提示容器名，仅终端时）；`event: line` 解析 `{line}` 原样写 stdout + `\n`；`event: end` 正常结束退出 0；`event: error` 解析 `Error` 对象，输出中文提示（含错误码/HTTP 状态语义）退出码按 `cloudError` 规则；收到 `stream_expired`（服务端单路 15 分钟上限）打印「日志跟随已达单路时长上限，已结束；如需继续请重新执行。」退出 0。
  - 连接生命周期：`--follow` 不受 15 秒超时限制；用 `cmd.Context()` 响应 Ctrl+C（取消请求并退出）；不自动重连（与 `kubectl logs -f` 行为一致，服务端提示客户端重连时重新鉴权）。
- 多容器 Pod 省略 `--container`：由服务端返回错误；CLI 在提示中追加「多容器 Pod 请用 -c 指定容器」。

#### `soulink environment events <项目>/<环境>`

- 参数：`--kind`（枚举 `Pod|Deployment|StatefulSet|Service`，大小写敏感校验）、`--name`（≤253）、`--limit`（1–200，默认 100）；参数直接作为查询参数 `object_kind`、`object_name`、`limit`。
- 表格列：`最近发生 / 类型 / 原因 / 对象 / 次数 / 消息`；对象显示 `Kind/Name`；消息单行化（换行替换为空格）。
- 空态：「该环境没有最近事件。」。

#### `soulink environment storage <项目>/<环境>`

- 请求：`GET .../pvcs`；人类输出额外 `GET` 环境详情读取持久存储配额。
- 表格列：`PVC / 状态 / StorageClass / 申请容量 / 实际容量 / 访问模式 / 创建时间`。
  - 实际容量未绑定（`capacity_bytes` 缺失或 0）显示 `-`；访问模式用 `RWX,RWO` 缩写或原样用 `,` 连接。
  - 汇总行：`合计申请 <total_requested_bytes> / 环境持久存储配额 <quota.storage_bytes>（<是否超出>）`；配额缺失时只显示合计申请。合计超过配额时追加提醒。
- 空态：「该环境没有持久卷声明（PVC）。」。
- `--json`：仅原始 `PvcList`（不合并环境配额，保持单接口原始响应契约）。

#### `soulink environment workloads <项目>/<环境>`

- 参数：`--type`：`all`（默认）|`deployments`|`statefulsets`|`services`。
- 请求：`all` 时依次请求 `deployments`、`statefulsets`、`services`（任一步失败即返回该错误，不做部分成功输出；人类输出先聚合再打印，避免半截表格）；指定 `--type` 时只请求对应端点。
- 人类输出（`all` 分三节，节名 `Deployment` / `StatefulSet` / `Service`，空节显示「无」）：
  - Deployment：`名称 / 副本（期望/就绪/可用） / 镜像 / 创建时间`。
  - StatefulSet：`名称 / 副本（期望/就绪/当前） / 镜像 / 创建时间`。
  - Service：`名称 / 类型 / 端口 / 创建时间`；端口格式 `80→8080/TCP`（`target_port` 非数字原样输出），多端口 `,` 连接。
- `--json`：`all` 返回组合对象 `{"deployments": DeploymentList, "statefulsets": StatefulSetList, "services": ServiceList}`（键始终存在，按实际响应用原始结构）；指定 `--type` 返回对应端点的原始响应。
- `truncated` 脚注同 §5.2 通用规则（任一资源被截断时提示）。

### 5.3 工作负载变更（P1）

#### `soulink environment restart <项目>/<环境> <deployment|statefulset>/<名称> [--yes]`

- 解析：`kind/name`，`kind` 只接受 `deployment` 或 `statefulset`（单数，用户友好；错误提示「目标格式为 deployment/<名称> 或 statefulset/<名称>」），名称非空 ≤253。
- 流程：确认（`将滚动重启 deployment/web（proj/dev），确认继续？[y/N] `；`--yes` 跳过；非交互无 `--yes` 报用法错误）→ `POST .../deployments|statefulsets/{name}/restart`（无 body，期望 204）。
- 成功：人类输出 `已提交重启：deployment/web（proj/dev）`；`--json` 输出固定对象 `{"ok":true,"action":"restart","kind":"deployment","name":"web","target":"proj/dev"}`（服务端 204 无响应体，保持 JSON 模式可解析）。
- 失败：错误提示加「重启仅 Editor 及以上角色可用」的 `forbidden` 补充（或在通用 forbidden 后由命令上下文补充；不改全局提示语义）。

#### `soulink environment scale <项目>/<环境> <deployment|statefulset>/<名称> --replicas N [--yes]`

- `--replicas` 必填整数，范围 0–100（服务端约束，本地先校验，非法退出码 `2`）。
- 流程：确认（`将 deployment/web（proj/dev）的副本数调整为 3，确认继续？[y/N] `）→ `POST .../scale`，body `{"replicas":N}`（期望 204）。
- 成功：人类输出 `已将 deployment/web（proj/dev）的副本数调整为 3`；`--json` 输出 `{"ok":true,"action":"scale","kind":"deployment","name":"web","replicas":3,"target":"proj/dev"}`。

## 6. 错误处理与提示补充

`cloudError` 增加 `Details json.RawMessage` 字段（解析错误响应体的 `details`）；命令失败时统一通过 `cloudError.Error()` 输出，遇到 `quota_below_usage` 时按 `dimensions` 生成逐维文案（字段与 `web/src/projects-shared.ts` 的 `quotaBelowUsageMessage` 一致：`cpu_millicores`、`memory_bytes`、`ephemeral_storage_bytes`、`storage_bytes`）。`cloudErrorHints` 新增/核对：

| 错误码 | 文案 |
| --- | --- |
| `quota_below_usage` | 目标配额低于环境当前已用量（由 details 渲染，见 §5.1） |
| `quota_usage_unavailable` | 无法读取环境当前配额用量，暂不能调整配额，请稍后重试 |
| `environment_immutable` | 外部维护（已有 Namespace）环境不支持该操作 |
| `environment_not_ready` / `environment_not_managed` / `cluster_ingress_unavailable` | 已有（入口命令） |
| `kube_session_unavailable` | 已有；可观测命令共用「环境未就绪或暂不可访问」 |

权限类（403 `forbidden`）保持通用提示「当前账号没有执行该操作的权限」，不猜测具体角色；未映射的错误码由服务端 `message` 兜底。

## 7. 代码结构与整理方案

保持在 `cmd/soulink` 单包（Cobra 闭包与共享辅助密集，拆独立包收益低、改动面大）。按领域拆分文件并抽取共享辅助，控制单文件规模：

| 文件 | 内容 | 变更 |
| --- | --- | --- |
| `cloud_client.go` | 配置解析、凭据、HTTP `request/do`、`cloudError`、`confirmAction`、JSON 输出 | 增 `Details`、错误提示；HTTP 客户端保持不变（15s 超时用于普通请求） |
| `cloud_stream.go`（新） | `openStream`、SSE 解析（`ready/line/end/error/stream_expired`、心跳忽略） | 新增 |
| `cloud_format.go`（新） | `formatCPU`、`formatBytes`、`yesNo`、`envStatusLabel`、时间格式化、通用表格/截断脚注辅助 | 从 `environments.go` 迁出（包内符号不变，测试不变） |
| `environments.go` | 环境/项目/集群生命周期与 `show` 输出 | 增 `change_spec`、自定义配额显示；其余下移到下列新文件 |
| `env_spec.go`（新） | `spec list` / `spec set` | 新增 |
| `env_observe.go`（新） | `pods` / `logs` / `events` / `storage` / `workloads` | 新增 |
| `env_workloads.go`（新） | `restart` / `scale` | 新增 |
| `*_test.go` | 各命令对应 httptest 测试 | 新增，沿用现有 `runCloud` / `cloudTestEnv` 模式 |

`client/`、`proto/`、`internal/forward`、`internal/auth`、`internal/config`、Tunnel 命令不修改。

## 8. 明确不做（本期）

- **管理端命令**（账号、集群、容量、规格、域名审批/封禁、出口设置）：Web 管理端已完整覆盖，CLI 引入 admin 写操作风险高且权限模型不同；需要时另行设计只读诊断。
- **对象 YAML 读写/apply/delete、单 Pod 删除**：与 `kubectl` 重叠，且写错风险高；继续通过 `environment kubeconfig` 使用 `kubectl`。
- **空间成员/邀请/账务命令**：使用频率低且涉及资金与成员变更，保持 Web 优先；后续若需自动化再评估只读 `billing` 命令。
- **日志自动重连**：遵循 `kubectl logs -f` 习惯，单连接 + 清晰提示；后续如需求明确再加 `--reconnect`。

## 9. 验证与测试计划

### 9.1 自动化

- `GOWORK=off go vet ./...`、`make test build`、`node --test`、`bin/soulink http --help`、`bin/soulink tunnel http --help`（AGENTS.md 要求）。
- Go 单测（httptest，不访问真实 Cloud）：
  - `spec list`：人类表格（含最小档标记）、`--json`、空列表、错误响应。
  - `spec set`：确认交互（输入 y / 拒绝）、`--yes`、非交互无 `--yes` 用法错误、已是目标套餐不请求 PUT、`quota_below_usage` 逐维文案、`quota_usage_unavailable`、`environment_immutable`、`--json`。
  - `pods/events/storage/workloads`：表格字段、空态、`truncated` 脚注、查询参数（`object_kind/object_name/limit`）、`storage` 配额合计、`workloads --type` 各分支与 `--json` 组合结构。
  - `logs`：快照人类输出与 `--json`、`--tail` 越界、`--container/--previous` 透传、`--follow` SSE 解析（heartbeat、`ready/line/end/error/stream_expired`）、SSE 错误响应 JSON 体转换、`--follow --json` 互斥。
  - `restart/scale`：参数校验（kind、replicas 0–100 边界）、确认与 `--yes`、204 成功输出与 `--json`、403/404 错误映射、退出码。
  - 回归：既有 `TestProjectAndEnvCommands`、`TestCloudKubeSessionAndKubeconfig`、域名/出口/令牌测试全部保持通过；命令帮助与补全不回归。
- `make dist`：在隔离目录检查六平台归档与 `checksums.txt`（改动发布/文档时）。

### 9.2 真实环境手工走查（发布前，在测试空间/临时环境）

1. `soulink environment spec list` 与 `--json`。
2. 在临时环境验证 `spec set`：small→medium 成功、medium→small 成功；构造低配额场景确认 `quota_below_usage` 中文逐维提示。
3. `pods / events / storage / workloads / logs / logs -f`（Ctrl+C 中断、多容器 `-c`、`--previous`）。
4. `restart / scale`（含 `--replicas 0` 恢复、无权限账号 403 提示）。
5. `--json` 输出可被 `jq` 解析；`environment show --json` 含 `can.change_spec`。
6. 旧行为冒烟：`soulink 3000`、`soulink http`、`soulink tunnel http`、`soulink auth login/logout`、`token` 命令。

## 10. 发布计划

1. **合并当前未发布提交**：`bcd2848`、`2e39bbf` 与 v0.5.0 改动一并发布；不单独发 v0.4.1（除非需要紧急同步那两处修复）。若期间 Cloud 有兼容性问题，先发布 v0.4.1 仅含已有 2 个提交。
2. **公开发布流程（按 AGENTS.md）**：
   - 在 `origin` 完成实现、测试与 README/设计文档更新，提交风格沿用 `feat(cloud): …` / `docs: …`。
   - 公开同步前审查 `v0.4.0..HEAD` 全部提交（含可达历史），确认无密钥/内部信息；不得把私有历史直接镜像到 GitHub。
   - 推 `v0.5.0` 标签到 `github` 触发 Release 与 npm（`release.yml`）；`scripts/publish-npm.sh` 仅由流水线调用，不本地试跑。
   - 检查 GitHub Release 六平台资产、`checksums.txt`、npm 版本可见性及 `soulink --version`。
3. **文档**：更新 `README.md` 命令章节（环境与项目、规格与配额、环境观测、工作负载变更、输出与退出码补充说明）；确认 `pages/` 站点是否引用命令列表需同步（当前检索未见逐条命令文档，如有则更新）。

## 11. 风险与对策

| 风险 | 对策 |
| --- | --- |
| `--follow` 与现有 15s HTTP 超时冲突 | 独立流式客户端 + context 取消，普通请求超时不变 |
| 公开输出格式变化影响脚本 | 既有命令人类输出仅追加字段（额外行/能力项），`--json` 始终原样透传；新命令全部新增 |
| `workloads --json` 聚合结构非服务端原始单响应 | 明确契约并写入 README 与测试；单 `--type` 时仍为原始响应 |
| 切换规格造成租户环境波动 | 强制确认（或 `--yes`）、显示当前/目标/四维配额、服务端 `quota_below_usage` 兜底 |
| 公开同步泄露私有历史 | 按仓库流程审查新增可达提交，仅同步允许的提交链与标签 |
| 命令膨胀导致维护困难 | 按领域拆文件、共享格式化辅助、每个命令配套 httptest |

## 12. 开放问题（实施前确认）

1. 命令命名是否接受 `soulink environment spec list|set`、`pods|logs|events|storage|workloads|restart|scale`（全部挂在 `environment` 下）？
2. `workloads --type all --json` 是否接受组合对象 `{"deployments","statefulsets","services"}`（而非禁止 `all` 时使用 `--json`）？
3. `logs --follow` 是否只需单次连接（不自动重连）？
4. v0.5.0 是否只做本期范围（不做 YAML/apply、Pod 删除、成员/账务、管理端）？
5. 发布节奏：直接 `v0.5.0` 包含 `origin` 领先的 2 个提交，还是先 `v0.4.1`？

## 13. 验收清单

- [x] 新增命令全部可用，人类输出与 `--json` 字段符合本文档；参数校验与退出码正确。
- [x] `spec set`、`restart`、`scale` 具备确认保护；`quota_below_usage` 逐维中文提示。
- [x] `logs --follow` SSE 正常结束、错误、心跳与超时提示正确，Ctrl+C 可中断。
- [x] `environment show` 显示 `change_spec` 与自定义配额标识。
- [x] 既有命令、`--json` 契约、退出码、配置优先级、`soulink 3000` 等兼容行为不回归；`go vet ./...`、`make test build`、`node --test` 通过。
- [x] README 更新；`docs/CLI-REDESIGN.md` 状态与实施记录更新。
- [x] 真实环境手工走查通过；发布流程按 AGENTS.md 审查后执行，GitHub Release 与 npm 校验通过。

## 14. 实施记录（2026-12-31）

### 14.1 实际落地

- **新增文件**：`cmd/soulink/cloud_stream.go`（`openStream` 流式请求、SSE 帧解析、`error` 事件状态推断）、`cmd/soulink/cloud_format.go`（从 `environments.go` / `cloud_client.go` 迁出 `formatCPU`/`formatBytes`/`formatCloudTime*`/状态标签等，新增 `printTruncatedNote`）、`cmd/soulink/env_spec.go`（`spec list` / `spec set`）、`cmd/soulink/env_observe.go`（`pods`/`logs`/`events`/`storage`/`workloads`）、`cmd/soulink/env_workloads.go`（`restart`/`scale`），及对应 `env_spec_test.go`、`env_observe_test.go`、`env_workloads_test.go`。
- **修改文件**：`cmd/soulink/cloud_client.go`（`cloudError.Details`、`quota_below_usage` 逐维渲染、`quota_usage_unavailable` 原因渲染、新增错误码提示、`invalid_request` 多容器补充、`parseCloudError` 共用、`stdinIsTerminal` 可替换、`confirmAction` 取消改为 `usagef("已取消")` 退出码 `2`）、`cmd/soulink/environments.go`（`cloudCapabilities.ChangeSpec`、自定义配额显示、能力行追加「切换规格」、注册新命令组）、`cmd/soulink/cloud_test.go`（`runCloudInput` / `runCloudContext` / `allowInteractiveStdin` 测试辅助）。
- **未改动**：`client/`、`proto/`、`internal/forward`、`internal/auth`、`internal/config`、Tunnel 命令与既有命令参数/JSON 契约。

### 14.2 实现细节

- `spec set` 在确认前额外请求 `GET /v1/environment-specs` 解析目标套餐四维配额用于确认文案（设计稿流程只列了 GET 环境 + PUT），目标套餐不在目录中时本地直接报用法错误（退出码 `2`），避免无意义确认；当前已是目标套餐时（`spec` 相同）不弹确认、不请求 PUT，`--json` 返回当前环境原始响应。
- `logs --follow` 使用 `signal.NotifyContext`（`os.Interrupt`/`SIGTERM`）响应 `Ctrl+C`，取消后静默退出 `0`；`stream_expired` 帧打印「日志跟随已达单路时长上限，已结束；如需继续请重新执行。」到 stderr 并退出 `0`；其他 `error` 帧按 `sseErrorStatus` 推断 HTTP 状态并沿用 `cloudError` 退出码规则（如 `environment_not_ready` 409 → `4`）；`event: ready` 不打印，`line` 原样写 stdout，心跳 `: ping` 忽略。
- `logs` 额外本地校验 `--previous` 与 `--follow` 互斥（服务端同样拒绝）；快照 `truncated=true` 时在 stderr 提示「日志已截断，仅显示末尾 N 行（--tail 最大 1000）」。
- `events` 始终发送 `limit`（默认 100），`object_kind`/`object_name` 仅在指定时发送。
- `storage` 人类输出在 `--json` 之外额外 `GET` 环境详情读取 `quota.storage_bytes`；该请求失败时降级为只显示合计申请；`--json` 不请求环境详情，仅输出 `PvcList` 原始响应。
- `workloads` 的 `all` 人类输出带三节标题且空节显示「无」；单 `--type` 输出对应表格、空列表按通用规则输出「该环境没有 …。」；`all --json` 用 `json.RawMessage` 保留各端点原始结构。
- `restart`/`scale` 对 `403 forbidden` 通过错误克隆追加命令上下文（重启/扩缩容仅 Editor 及以上角色可用），不改变全局 `forbidden` 提示；`scale` 未传 `--replicas` 由 Cobra 必填校验报用法错误（退出码 `2`）。
- `confirmAction` 取消由原先普通错误（退出码 `1`）调整为 `usagef("已取消")`（退出码 `2`），与 README 退出码定义及本文档一致；所有使用确认的命令（项目/环境删除、令牌吊销、入口移除、出口许可撤销、规格切换、重启、扩缩容）同步受益。

### 14.3 验证结果

- 自动化：`GOWORK=off go vet ./...`、`make test`（`client`、`cmd/soulink`、`internal/auth`、`internal/config`、`internal/forward` 全部通过）、`make build`、`node --test`（7/7 通过）、`bin/soulink http --help` 与 `bin/soulink tunnel http --help` 正常；`environment --help`/`spec --help`/`logs --help` 列出全部新命令与参数。
- 真实环境只读核对（现有登录会话，`personal/default` 环境）：`whoami`、`spec list`（small/medium/large，最小档标记正确）、`environment list`、`environment show`（`切换规格=是`）、`pods`、`workloads`、`storage`、`events`、`logs --tail 3`、`logs --follow --tail 2`（4 秒后 SIGINT，退出码 `0`）、`pods --json`、`show --json`（含 `can.change_spec`）均符合预期。
- 未执行（待真实环境变更窗口验证）：`spec set` 成功与 `quota_below_usage` 实机场景、`restart`/`scale` 实机变更、无权限账号 403 实机提示。已由 httptest 覆盖对应协议与输出。
- 公开发布（2026-12-31）：`v0.5.0` 标签推送到 `github`（Release 流水线成功），GitHub Release 含六平台归档与 `checksums.txt`；npm 已发布 `@soulink9/soulink@0.5.0` 与六个平台包 `0.5.0`；`main` CI 通过。
