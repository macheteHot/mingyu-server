# Agent 部署手册（中文摘要）

面向 AI Agent 的确定性部署步骤。完整英文版见 [deployment-agent.md](deployment-agent.md)，
人工指南见 [deployment-human.zh-CN.md](deployment-human.zh-CN.md)。

## 目标

部署 Mingyu Server **后端**核心二进制（或通过附带的 `docker-compose.yml` 运行），并单独
托管静态 Web SPA：

- 核心二进制：`mingyu-server`（`linux/amd64` 或 `linux/arm64`，来自 Release 或
  `make server-linux`）
- 前端资源：`web/dist/`（来自 `mingyu-web.tar.gz` 或 `make web`）
- 可选 Compose 文件：使用 Alpine 基础镜像，挂载 `./mingyu-server`，启动时在容器内安装
  ffmpeg/curl；不发布预构建 Mingyu 镜像
- 只把后端发布到 `127.0.0.1:4533`，由 Caddy/nginx 托管 `web/dist/` 并反代
  `/api/*`、`/healthz`、`/logout`、`/.well-known/*`
- SQLite 放在本地持久化存储
- `config.toml` 可以为空：`DataFolder=/data`、`Auth.Mode=builtin`，首次启动自动生成
  `session.key` / `token.key`

最小部署需要核心二进制、静态 `web/dist/`，以及可选的 `docker-compose.yml`、
`deploy/entrypoint.sh` 与 `config.toml`。音源/歌词/元数据由自有 `mingyu-plugin`
服务提供（强制 `/v1/manifest` 与 `/v1/health`，插件基础地址可带路径前缀，但不包含 `/v1`）。

## 规则

1. 不提交、不打印密钥：`config.toml`、`data/`、数据库、恢复码、API key 与令牌
2. 只把 `4533` 绑定到 loopback 或私网，不要直接暴露后端到公网
3. 共享主机使用 `Auth.Mode = "builtin"`；`dev` 仅本地开发，`demo` 仅用于明确的公开演示
4. 没有备份和明确同意，不删除或覆盖已有 `data/`、`config.toml`、数据库或曲库文件
5. 每个 SQLite 文件只运行一个服务进程，且放在本地存储（不要 SMB/NFS）
6. 执行 `-auth-bootstrap`、`-auth-reset`、`-restore` 或替换数据库前先停服
7. 部署前确认已有音乐目录与相对路径；不要臆造凭据或域名
8. 安装本地 LRCLIB dump 前必须先询问用户；用户拒绝则跳过

## 部署与验证

使用 Compose 时，部署目录需包含 `docker-compose.yml`、`deploy/entrypoint.sh`、
`config.toml` 与可执行的 `./mingyu-server`（从 Release 下载或 `make server-linux`）：

```bash
mkdir -p data
sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
chmod +x mingyu-server deploy/entrypoint.sh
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
- 启用 Passkey 时 `Auth.RPID`/`Auth.Origins` 与公网域名匹配
- 扫描可调用 `ffprobe`；`AppDataPath/mingyu.db` 位于本地且属主为 `10001`
- 升级时同时更新后端二进制与静态 `web/dist/`

## 备份、升级与回滚

- 升级前备份 `mingyu.db`（停服时含 `-wal`/`-shm`）、`config.toml`、`session.key`、
  `token.key` 与封面/歌词 sidecar
- 升级：替换 `./mingyu-server`（或重新 `make server-linux`）后执行 `docker compose up -d --force-recreate`，
  再重新生成/解压并同步 `web/dist/`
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
