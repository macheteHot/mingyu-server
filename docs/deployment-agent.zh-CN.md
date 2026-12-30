# Agent 部署手册（中文摘要）

面向 AI Agent 的确定性部署步骤。完整英文版见 [deployment-agent.md](deployment-agent.md)，
人工指南见 [deployment-human.zh-CN.md](deployment-human.zh-CN.md)。

## 目标

部署 Mingyu Server **后端**核心二进制（或通过附带的 `docker-compose.yml` 运行），并单独
托管静态 Web SPA：

- 后端运行包：`mingyu-server-linux-amd64.tar.gz` 或 `mingyu-server-linux-arm64.tar.gz`
  （来自 GitHub Release；解压后包含 `mingyu-server`、`docker-compose.yml`、
  `deploy/entrypoint.sh`、`config.example.toml`、`LICENSE`），或源码执行 `make server-linux`
- 前端资源：`web/dist/`（来自 Release 的 `mingyu-web.tar.gz` 或 `make web`）
- 校验文件：Release 中的 `SHA256SUMS`；Release tag（如 `v1.0.0`）必须与
  `ServerVersion` 一致
- Compose 从 `deploy/Dockerfile` 构建固定的 `mingyu-runtime:3.22` 镜像（预装
  ffmpeg/curl 和中文字体）后挂载 `./mingyu-server`；不发布预构建 Mingyu 应用镜像
- 只把后端发布到 `127.0.0.1:4533`，由 Caddy/nginx 托管 `web/dist/` 并反代
  `/api/*`、`/healthz`、`/logout`、`/.well-known/*`
- SQLite 放在本地持久化存储
- `config.toml` 可以为空：`DataFolder=/data`、`Auth.Mode=builtin`，首次启动自动生成
  `session.key` / `token.key`

最小部署需要 Release 后端运行包（或等价源码构建产物）与静态 `web/dist/`，以及部署目录中的
`config.toml`。音源/歌词/元数据由自有 `mingyu-plugin` 服务提供（强制 `/v1/manifest` 与
`/v1/health`，插件基础地址可带路径前缀，但不包含 `/v1`）。

## 规则

1. 不提交、不打印密钥：`config.toml`、`data/`、数据库、恢复码、API key 与令牌
2. 只把 `4533` 绑定到 loopback 或私网，不要直接暴露后端到公网
3. 共享主机使用 `Auth.Mode = "builtin"`；`dev` 仅本地开发，`demo` 仅用于明确的公开演示
4. 没有备份和明确同意，不删除或覆盖已有 `data/`、`config.toml`、数据库或曲库文件
5. 每个 SQLite 文件只运行一个服务进程，且放在本地存储（不要 SMB/NFS）
6. 执行 `-auth-bootstrap`、`-auth-reset`、`-restore` 或替换数据库前先停服
7. 部署前确认已有音乐目录与相对路径；不要臆造凭据或域名
8. 安装本地 LRCLIB dump 前必须先询问用户；用户拒绝则跳过
9. 不构建或发布 Mingyu Docker 镜像；使用 GitHub Release 的架构运行包与 Compose 文件
10. 发布 tag 必须与 `ServerVersion` 匹配（`v1.0.0` ↔ `1.0.0`），下载后校验 `SHA256SUMS`

## 部署与验证

确认架构后（`uname -m`：x86_64 → amd64，aarch64/arm64 → arm64），从 GitHub Release
下载对应运行包、`mingyu-web.tar.gz` 与 `SHA256SUMS`，校验后解压运行包到部署目录：

```bash
VERSION=v1.0.0
ARCH=amd64   # 按 uname -m 选择 amd64 或 arm64
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-${ARCH}.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-web.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf "mingyu-server-linux-${ARCH}.tar.gz" -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
```

运行包已包含 `./mingyu-server`、`docker-compose.yml`、`deploy/entrypoint.sh`、`deploy/Dockerfile` 与
`config.example.toml`；源码构建时执行 `make server-linux` 并确认
`chmod +x mingyu-server deploy/entrypoint.sh`。然后准备权限并启动：

```bash
mkdir -p data
sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
docker compose up -d
curl -fsS http://127.0.0.1:4533/healthz   # {"status":"ok"}
```

前端单独构建或解压 `mingyu-web.tar.gz`，同步到宿主机静态目录：

```bash
cd web && npm ci && npm run build
# 或：tar -xzf mingyu-web.tar.gz -C /data/wwwroot/music.example.com
rsync -az --delete web/dist/ <static-host>:/data/wwwroot/music.example.com/
```

宿主机 Caddy 需要同时提供静态前端并反代 API：

```caddyfile
music.example.com {
    root * /data/wwwroot/music.example.com
    encode zstd gzip
    @api path /api/* /healthz /logout /.well-known/*
    handle @api {
        reverse_proxy 127.0.0.1:4533 { flush_interval -1 }
    }
    handle {
        header Cache-Control "no-cache"
        try_files {path} /index.html
        file_server
    }
}
```

首次创建管理员：

```bash
docker compose stop mingyu-server
docker compose run --rm --no-deps mingyu-server -auth-bootstrap admin
docker compose start mingyu-server
```

入口脚本会自动注入 `-config /config/config.toml`。验收条件：

- 容器/服务运行且 healthy；本机与公网 `https://<domain>/healthz` 返回 `{"status":"ok"}`
- 公网 `/` 返回 SPA `index.html`，`/api/v1/server/info` 返回 JSON 而非 HTML 跳转
- `/api/v1/server/info` 的 `version` 与 Release tag 对应（`v1.0.0` → `1.0.0`），
  存在 `update` 字段时 `latestVersion`/`updateAvailable` 来自 GitHub Releases 缓存
- 启用 Passkey 时 `Auth.RPID`/`Auth.Origins` 与公网域名匹配
- 扫描可调用 `ffprobe`；`AppDataPath/mingyu.db` 位于本地且属主为 `10001`
- 升级时同时更新后端运行包文件与静态 `web/dist/`

## 备份、升级与回滚

- 升级前备份 `mingyu.db`（停服时含 `-wal`/`-shm`）、`config.toml`、`session.key`、
  `token.key` 与封面/歌词 sidecar
- 升级：下载新 Release 运行包并校验 `SHA256SUMS`，替换 `./mingyu-server`、
  `docker-compose.yml`、`deploy/entrypoint.sh` 后执行 `docker compose up -d --force-recreate`，
  再解压新 `mingyu-web.tar.gz` 到静态目录（或重新构建并同步 `web/dist/`）
- 回滚：停服，恢复匹配的二进制与数据库快照/配置；`-restore` 不会覆盖已有数据库

## 常见故障

| 现象 | 处理 |
|---|---|
| 启动失败 | 检查 `docker compose logs mingyu-server`、TOML 语法、二进制架构与权限 |
| `/healthz` 失败 | 检查容器/后端状态、端口（4533）与日志 |
| 启动时 `apk add` 失败 | 确认容器可访问 Alpine 软件源 HTTPS |
| 公网页面仍是旧前端 | 检查是否漏同步 `web/dist/` 到静态目录及 `index.html` 资源 hash |
| 401/403 | 检查 HTTPS、`Auth.RPID`/`Auth.Origins` 与代理路径 |
| SPA 路由 404 | 确认静态服务器配置了 SPA 回退并代理 `/api/*` 到 `127.0.0.1:4533` |
| 扫描失败 | 检查运行环境内 `ffprobe` 与曲库权限 |
| 插件功能失败 | 在管理后台 → 系统 → 插件 检查插件地址、Token 与 `/v1/health` |
| SQLite 锁/损坏 | 确认单进程与本地磁盘，恢复最近有效数据库快照 |
