# Soulink CLI 协作约定

始终使用简体中文回复。先执行 `git status -sb`，保留用户已有改动。需要定位或理解代码时，若本仓库根目录存在 `.codegraph/`，先用 `codegraph_explore` 或 `codegraph explore "<文件、符号或问题>"`，再按需检索和阅读。没有索引时跳过，不主动建索引。

## 命令和协议

- 原仓库名 soulink-local。命令名为 soulink。Cobra 入口在 cmd/soulink，连接逻辑在 client，转发和配置在 internal，公共协议在 proto。修改 Go 文件后对改动文件运行 gofmt。
- 保留 `soulink 3000`、`soulink http 3000`、`soulink tunnel http 3000` 的兼容行为。新增子命令时测试旧参数、帮助、错误退出和命令补全。保持命令行参数、环境变量、配置文件、内置默认值的优先顺序。
- Go 模块 github.com/soulink9/soulink 也被 Tunnel 服务端引用。调整 client 或 proto 时检查下游兼容性。涉及协议时联合验证旧客户端和新服务端，不能只跑本仓库测试。
- 保持公开命令、npm 包 @soulink9/soulink、安装脚本和默认服务地址兼容。未发布功能须与已发版客户端区分。

## 验证

从仓库根目录运行：

```bash
export GOWORK=off
go vet ./...
make test build
node --test
bin/soulink http --help
bin/soulink tunnel http --help
```

- 改动安装或发行流程时，在隔离目录检查 `make dist` 的六个平台归档与 checksums.txt。该目标会先清理 dist。bin/soulink.js 是受版本控制的启动器，不要删除整个 bin 目录。
- 测试使用临时配置，避免覆盖真实用户的登录状态或建立公网隧道。

## 双远端与公开发布

- `origin` 指向 Gitea 私有仓库，`github` 指向公开的 soulink9/soulink。操作前用 `git remote -v` 和 `git branch -vv` 核对。日常推送只用 origin。
- 公开同步前审查所有新增可达提交及标签，不能只检查最终文件。不要把私有历史直接镜像至 GitHub。
- 检查 .github/workflows 下的实际触发条件。向 GitHub 推送 v* 标签可触发 Release 和 npm 发布，main 上的站点或安装脚本变化可触发 Pages。不要把 scripts/publish-npm.sh 当作测试命令。

## 提交与交付

- 提交前检查 `git diff --check`、暂存区及新增文件。只提交本次相关改动，沿用仓库署名和提交风格。新建分支默认使用 `codex/` 前缀。
- 本地提交、远端推送、打标签与上线是独立操作，按用户授权范围执行。日常 Gitea 操作使用个人开发身份。在 Soulink 工作机上用 `tea` 时显式指定 `--login soulink-jason`，避免同域管理员登录被自动选中。
- 不在日志、文档、提交或聊天中展示真实凭据。交付时说明改动、实际验证结果和未验证项。
