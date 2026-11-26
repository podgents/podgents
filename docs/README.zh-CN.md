# 文档

PodGents 的工程与运维文档。每份文档都有英文原文与简体中文译本（`*.zh-CN.md`）。

## 从这里开始

| 文档 | 读者 | 内容 |
| --- | --- | --- |
| [SELF-HOSTING.zh-CN.md](SELF-HOSTING.zh-CN.md) | 运维 | Docker Compose 安装、反向代理、秘密、升级、备份，以及不用容器的发行包 |
| [CONFIGURATION.zh-CN.md](CONFIGURATION.zh-CN.md) | 运维、集成方 | 控制端、Daemon、CLI 与 Compose 的全部键，以及优先级与秘密处理 |
| [ARCHITECTURE.zh-CN.md](ARCHITECTURE.zh-CN.md) | 贡献者 | 模块边界、持久化、契约、状态机、授权与测试 |
| [BUILD.zh-CN.md](BUILD.zh-CN.md) | 贡献者、维护者 | 前置条件、构建目标、版本、产物、打包、签名、发布与回滚 |
| [AGENT-RUNTIMES.zh-CN.md](AGENT-RUNTIMES.zh-CN.md) | 贡献者 | 已接入的 Agent CLI、已核验的上游版本、协议接口面与准入标准 |

产品文档（如何在界面里使用话题、Agent、应用、权限与交付）在
[podgents.com/docs](https://podgents.com/docs)，并随 Web 客户端提供中英双语页面。
这里的文件说明软件如何构建、运行与扩展。

## 语言约定

- 本索引、`ARCHITECTURE.md`、`SELF-HOSTING.md`、`CONFIGURATION.md`、`BUILD.md` 与
  `AGENT-RUNTIMES.md` 以英文为原文，各自旁边有 `*.zh-CN.md` 译本。
- 仓库根目录使用同一约定：`README.md` / `README.zh-CN.md`、`CONTRIBUTING.md` /
  `CONTRIBUTING.zh-CN.md`、`GLOSSARY.md` / `GLOSSARY.zh-CN.md`。
- `LICENSE`、`CLA.md` 与 `CHANGELOG.md` 只有单一语言：法律条款与发布记录保留一份权威版本。

## 仓库结构

| 路径 | 内容 |
| --- | --- |
| `contracts/` | 跨端契约、OpenAPI、生成的 schema 与 TypeScript 类型 |
| `server/` | Go 控制端，包含内嵌的 SQL 迁移 |
| `daemon/` | 机器级 Daemon（工具、运行、终端会话） |
| `cli/` | `podgents` CLI 入口 |
| `web/` | React + TypeScript + Tailwind + shadcn/ui 客户端 |
| `desktop/` | Electron 外壳与打包 |
| `deploy/` | 自部署 Compose、开发用 PostgreSQL、systemd/launchd 样例 |
| `scripts/` | 版本、构建、打包、安装与发布脚本 |
| `docs/` | 本文档与根 README 使用的图片 |
