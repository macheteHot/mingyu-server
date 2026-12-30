# Mingyu Server · 鸣玉服务端

[English](README.md) · [简体中文](README.zh-CN.md)

Mingyu Server（鸣玉服务端）是一个插件优先的自托管音乐服务端：本地曲库是核心资产，插件是一等公民——音源、歌词、元数据和歌手头像均由独立插件服务通过统一协议接入。核心负责曲库、播放、缓存、转码、账号与 API，为 Mingyu 客户端和内置 Web 应用提供完整能力。

**Mingyu 客户端与反馈：** <https://github.com/macheteHot/mingyu-client>

## 特性

- **本地曲库**：增量扫描、自动整理、封面与歌词 sidecar、元数据编辑与锁定
- **播放**：本地直出、ffmpeg 共享转码缓存，以及核心统一管理的音源临时播放缓存（按需探测、faststart 重封装/转码）；HTTP Range/ETag、签名媒体 URL、队列与播放历史
- **插件是一等公民**：音源、歌词、元数据与歌手头像均为独立部署的插件服务，通过统一协议接入并在管理后台配置管理
- **下载落盘**：收藏或加入歌单的音源曲目（以及管理员显式下载）才会下载并入库，普通播放仅使用核心临时播放缓存，不入库
- **歌词**：插件歌词来源 + 可选的用户自备本地数据库，支持匹配、双语翻译、逐字时间轴与高精度生成
- **AI 辅助**：兼容 OpenAI 接口的元数据清洗、搜索排序、私人 FM 推荐与歌词翻译（在管理后台配置）
- **账号与 API**：Passkey、TOTP、恢复码、邀请注册、客户端令牌与 `/api/v1` JSON API
- **内置 Web 应用**：React 19 + TypeScript + Vite + Ant Design，支持中文 / English
- **存储**：SQLite（`AppDataPath/mingyu.db`），WAL 模式，无 CGO

## 插件是一等公民

Mingyu Server 从架构上就是插件优先：插件不是外挂或补丁，而是核心能力的一部分。

- **核心负责基础能力**：曲库索引、播放与缓存、转码、账号、搜索编排、下载和 API 由 Go 核心统一提供
- **插件负责外部能力**：音源与音频流、歌词、元数据查询和歌手头像由独立部署的插件服务通过统一 HTTP 插件协议提供
- **全链路同等对待**：插件歌曲使用稳定的 `so-p-…` ID，与本地歌曲一起进入搜索、播放、收藏、歌单、下载、电台 / FM、处理进度和曲库索引流程
- **由核心统一管理**：插件通过 `/v1/manifest` 声明能力，核心负责健康检查、URL 匹配规则、设置页反代和按插件配置；单个插件异常不会阻止核心启动
- **扩展无需改动核心**：`source.search`、`source.stream`、`source.resolve`、`lyrics.search`、`metadata.search`、`artist.avatar` 等能力通过插件协议声明，新增插件不需要修改服务端或客户端

## ID 约定（客户端契约）

实体的 ID 都是稳定、不透明、URL 安全的字符串。客户端可以依赖以下固定前缀，但必须把其余部分视为不透明：不要解析、拼接、改变大小写或从中推断元数据；放进 URL 路径或查询参数时始终做 URL 编码。

| 实体 | 固定前缀 | 当前格式 | 说明 |
|---|---|---|---|
| 本地扫描歌曲 | `so-` | `so-` + 16 位小写十六进制 | 稳定的曲库歌曲 ID |
| 插件临时歌曲 | `so-p-` | `so-p-` + 32 位小写十六进制 | 试听、下载、入库全程保持稳定；下载后的曲库歌曲继续复用同一个 ID |
| 歌手 | `ar-` | `ar-` + 16 位小写十六进制 | |
| 专辑 | `al-` | `al-` + 16 位小写十六进制 | `coverArt` 可能带 `~<hash>` 后缀 |
| 歌单 | — | 32 位小写十六进制 | 歌单封面 ID 使用 `pl-<playlistId>` |

客户端约定：

- 所有歌曲 ID 固定以 `so-` 开头；`so-p-` 表示该歌曲最初来自插件临时歌曲。
- `so-p-…` 歌曲下载入库后 ID 不变。客户端必须原地更新同一个队列项 / 列表项 / 歌单项，不要当成新歌，并通过 `temporary`、`downloadState`、`metadataPending` 和 `GET /api/v1/songs/{id}/processing` 跟踪状态变化。
- 旧版 `<音源前缀>:<远程ID>` 来源引用仍被多个接口兼容接受，但新客户端应使用接口返回的稳定 `so-…` 歌曲 ID。
- 以上固定前缀属于客户端契约；未来如调整 ID 格式，会保留这些前缀或引入新的显式前缀。

## 架构

```
                 HTTPS
  浏览器  ──►  Caddy/nginx（托管 web/dist/ 静态前端）
                   │
                   │ /api/*、/healthz、/logout、/.well-known/*
                   ▼
            mingyu-server（Go HTTP API，默认端口 4533）
                   │
                   │ HTTP 插件协议
                   ▼
            mingyu-plugin 服务（音源 / 歌词 / 元数据）
```

- **后端**：单个静态编译的 Go 二进制；附带的 Compose 文件会从 `deploy/Dockerfile` 构建固定的 `mingyu-runtime:3.22` 镜像（预装 ffmpeg 和中文字体）并运行挂载的二进制，只提供 JSON API
- **前端**：`web/` 构建出的静态文件，由 Caddy/nginx 托管并反代 API
- **插件**：实现 [插件协议](docs/plugin-protocol.zh-CN.md) 的独立服务，作为一等公民提供音源、歌词、元数据与歌手头像能力

## 快速开始

### 1. 构建并运行后端

```bash
cp config.example.toml config.dev.toml
# config.dev.toml 可以保持为空；本地运行建议设置 DataFolder = "./data"
go run . -config config.dev.toml   # 后端 API：http://127.0.0.1:4533/api/docs/
```

也可以使用 GitHub Release 提供的后端运行包和 Compose 文件运行后端容器。Release 不发布预构建 Docker 镜像，资产包括：

- `mingyu-server-linux-amd64.tar.gz` / `mingyu-server-linux-arm64.tar.gz`：内含 `mingyu-server`、`docker-compose.yml`、`deploy/entrypoint.sh`、`deploy/Dockerfile`、`config.example.toml`、`LICENSE`
- `mingyu-web.tar.gz`：前端 `web/dist/` 静态资源
- `SHA256SUMS`：压缩包校验值

```bash
VERSION=v1.0.0
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf mingyu-server-linux-amd64.tar.gz -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
mkdir -p data && sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
docker compose up -d --build
```

本地源码构建时执行 `cp config.example.toml config.toml && make server-linux && docker compose up -d --build` 即可。

`docker-compose.yml` 会从 `deploy/Dockerfile` 构建固定的 `mingyu-runtime:3.22` 镜像（已预装 ffmpeg、curl、su-exec 和中文字体），挂载 `./mingyu-server`、`./data:/data` 和 `./config.toml:/config/config.toml`，只发布后端 `127.0.0.1:4533`。空的 `config.toml` 即可使用：`DataFolder=/data`、`Auth.Mode=builtin`，首次启动自动生成 `/data` 下的 `session.key` 和 `token.key`。前端不包含在容器内，请单独解压 `mingyu-web.tar.gz` 并托管 `web/dist/`。`GET /api/v1/server/info` 会返回服务端 `version` 以及基于 GitHub Releases 缓存的 `update` 更新信息。

### 2. 构建并托管前端

```bash
cd web
npm install
npm run build
# 将 web/dist/ 交给静态服务器托管
```

本地开发：

```bash
cd web
npm run dev   # Web：http://127.0.0.1:5173/
```

反向代理需托管 `web/dist/`，并把 `/api/*`、`/healthz`、`/logout`、`/.well-known/*` 反代到 `127.0.0.1:4533`。完整 Caddy 示例见[人工部署指南](docs/deployment-human.md)。

### 3. 安装插件

音源、歌词、元数据和歌手头像均由独立插件服务接入。部署插件服务后，在 **管理后台 → 系统 → 插件** 中填写：

- 插件地址（`http://主机:端口`，也可以带路径前缀，如 `https://example.com/mingyu`；不要包含 `/v1`）
- Token（可选）

所有插件必须提供 `GET /v1/manifest` 和 `GET /v1/health`（强制）。协议细节见 [docs/plugin-protocol.md](docs/plugin-protocol.zh-CN.md)，插件开发指导见下方文档。

## 配置说明

`config.example.toml` 是完整注释掉的字段说明文件。空的 `config.toml` 即为合法配置，使用默认值；需要定制时再取消注释：

- 监听地址/端口、`DataFolder`（容器默认 `/data`）
- Passkey 登录可选的 `Auth.RPID` / `Auth.Origins`
- 曲库布局（`External.DownloadDir`、`External.DataDir`）、下载并发与磁盘下限
- API 开关、媒体 URL 与首页缓存 TTL

密钥字段均为可选：留空 `SessionSecret` / `TokenEncryptionKey` 时，会首次自动生成到 `AppDataPath/session.key` 和 `AppDataPath/token.key`。

## 可选：本地 LRCLIB dump 数据库

歌词由歌词插件提供。管理员也可以自行从 <https://lrclib.net/db-dumps> 下载公开的 LRCLIB SQLite dump，解压后放到 `AppDataPath/lrclib.sqlite3`。服务端只以只读方式读取这个用户自行提供的本地文件，不内置、不镜像、不自动下载数据；存在时本地匹配优先于歌词插件，不存在时正常使用插件。使用 dump 前请遵守 LRCLIB 条款及当地版权规定。

其中 `AppDataPath` 由 `DataFolder` 与 `External.DataDir` 推导：`External.DataDir` 非空时为 `DataFolder/External.DataDir`，为空时就是 `DataFolder` 本身。例如 Compose 默认挂载 `./data:/data`、`DataFolder=/data`，未设置 `External.DataDir` 时文件放在宿主机 `./data/lrclib.sqlite3`；若配置 `External.DataDir = "system"`，则放在 `./data/system/lrclib.sqlite3`。该目录必须挂载进容器，且文件需对容器进程可读（容器内以 uid `10001` 运行）；文件只在服务启动时检测，放入后需重启容器生效。

## 文档

| 文档 | 内容 |
|---|---|
| [docs/plugin-protocol.zh-CN.md](docs/plugin-protocol.zh-CN.md) | 插件协议 v1（接口契约） |
| [docs/plugin-development.zh-CN.md](docs/plugin-development.zh-CN.md) | 插件开发指南 |
| [docs/deployment-human.zh-CN.md](docs/deployment-human.zh-CN.md) | 人工部署指南 |
| [docs/deployment-agent.zh-CN.md](docs/deployment-agent.zh-CN.md) | Agent 部署手册 |
| [docs/features.zh-CN.md](docs/features.zh-CN.md) | 功能与用户可见行为 |
| [docs/clients.zh-CN.md](docs/clients.zh-CN.md) | 客户端与媒体 API 说明 |
| [docs/api-v1.md](docs/api-v1.md) | `/api/v1` API 契约（生成，英文） |
| [docs/openapi.yaml](docs/openapi.yaml) | OpenAPI 3.1 规范 |

## 内容与音源说明

核心只提供曲库管理、播放、账号与插件接入能力。音源、媒体内容、歌词和元数据由部署者
单独部署的插件提供。部署者与用户应自行确认所配置的插件、音源、下载的媒体、歌词及
元数据符合适用法律、版权许可及所使用服务的条款。

## 许可证

本项目基于 [MIT License](LICENSE) 开源。第三方组件保留各自许可证。
