# 人工部署指南

Mingyu Server 采用**前后端分离部署**：

- **后端**：单个静态 Go 二进制，Release 中以按架构打包的运行时压缩包
  `mingyu-server-linux-<arch>.tar.gz` 发布（内含 `mingyu-server`、`docker-compose.yml`、
  `deploy/entrypoint.sh`、`config.example.toml`、`LICENSE`）。不发布预构建 Docker 镜像；
  Compose 使用 Alpine 基础镜像挂载该二进制，在容器启动时安装 ffmpeg，只提供 HTTP API，端口 `4533`
- **前端**：`web/` 构建出的静态文件（`npm run build` → `web/dist/`），或 Release
  中的独立 `mingyu-web.tar.gz`；交给 Caddy/nginx 或其他静态服务器托管，并把
  `/api/*`、`/healthz`、`/logout`、`/.well-known/*` 反代到后端
- **插件**：由自有 `mingyu-plugin` 服务接入音源、歌词与元数据，在
  管理后台 → 系统 → 插件 中配置。每个插件必须提供 `/v1/manifest`、`/v1/health`
  及对应能力端点

后端运行包与前端静态资源分开提供，Compose 文件只用于运行后端。Release 同时提供
`SHA256SUMS` 校验文件，tag（例如 `v1.0.0`）必须与二进制中的 `ServerVersion` 一致。

自动化部署清单见 [deployment-agent.zh-CN.md](deployment-agent.zh-CN.md)。

## 环境要求

- Linux 主机（二进制：`linux/amd64` 或 `linux/arm64`），并为数据准备持久化**本地**
  磁盘（不要把 SQLite 放在 SMB/NFS）
- 后端可用的 `ffmpeg` 与 `ffprobe`：附带 Compose 会在容器启动时安装；裸机运行需在宿主机安装
- 可选：Docker + Compose（容器部署方式）
- 域名与 HTTPS 反向代理/静态托管（Caddy/nginx），托管 `web/dist/` 并把 API 路径转发到
  `127.0.0.1:4533`
- 插件服务可访问外网 HTTPS
- Passkey/TOTP 登录需要 HTTPS；Passkey 还需要匹配的 `Auth.RPID` / `Auth.Origins`

## 部署后端

从 GitHub Release 下载或本地构建。Release 资产：

- `mingyu-server-linux-amd64.tar.gz` / `mingyu-server-linux-arm64.tar.gz`：后端运行包，解压后包含
  `mingyu-server`、`docker-compose.yml`、`deploy/entrypoint.sh`、`config.example.toml`、`LICENSE`
- `mingyu-web.tar.gz`：前端 `web/dist/` 静态资源
- `SHA256SUMS`：以上压缩包的 SHA-256 校验值

```bash
VERSION=v1.0.0
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-server-linux-amd64.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/mingyu-web.tar.gz"
curl -fsSLO "https://github.com/macheteHot/mingyu-server/releases/download/${VERSION}/SHA256SUMS"
sha256sum -c SHA256SUMS
mkdir -p mingyu-server && tar -xzf mingyu-server-linux-amd64.tar.gz -C mingyu-server
cd mingyu-server
cp config.example.toml config.toml
```

`config.example.toml` 全部是注释：空的 `config.toml` 使用默认值即可；需要时可取消注释
`BaseURL`、`Auth.RPID` / `Auth.Origins` 等字段。运行包已包含 Compose 所需全部文件，无需
额外下载 `docker-compose.yml` 或入口脚本。

本地源码构建时等价地准备部署目录：

```bash
cp config.example.toml config.toml
make server-linux
chmod +x mingyu-server deploy/entrypoint.sh
```

空 `config.toml` 的默认值：

- `DataFolder = "/data"`（挂载 `./data:/data`）
- `Address = "0.0.0.0"`，`Port = 4533`
- `Auth.Mode = "builtin"`；首次启动自动在 `AppDataPath` 生成 `session.key` 与 `token.key`
- `External.DownloadDir = "Online"`，`External.DataDir = ""`（应用数据直接位于 `/data`，除非设置 `DataDir`）

准备权限（Compose 入口脚本以 uid/gid `10001` 运行服务）并启动：

```bash
mkdir -p data
sudo chown -R 10001:10001 data
sudo chown 10001:10001 config.toml && sudo chmod 600 config.toml
docker compose up -d
curl -fsS http://127.0.0.1:4533/healthz   # {"status":"ok"}
curl -fsS http://127.0.0.1:4533/api/v1/server/info   # 查看 version / update
```

`docker-compose.yml` 从 `deploy/Dockerfile` 构建固定的 `mingyu-runtime:3.22` 镜像，
已预装 `ffmpeg`、`curl`、`su-exec` 和中文字体，不需要拉取 Mingyu 应用镜像，重建容器也很快。
容器挂载 `./mingyu-server`、`./data` 和 `./config.toml`；升级时用新 Release 运行包中的文件替换
二进制、Compose、Dockerfile 与入口脚本后重新执行 `docker compose up -d --force-recreate` 即可。

裸机运行时直接执行：

```bash
./mingyu-server -config /etc/mingyu/config.toml
```

## 托管前端

解压前端 Release 资源或从源码构建：

```bash
# 使用 Release 中的 mingyu-web.tar.gz（内容即 web/dist/ 下的文件）
tar -xzf mingyu-web.tar.gz -C /data/wwwroot/music.example.com

# 或从源码构建并复制到静态目录
cd web
npm install
npm run build
# 将 web/dist/ 复制到静态目录，例如 /srv/mingyu 或 /data/wwwroot/music.example.com
```

宿主机 Caddy 示例（同时托管 SPA 并反代 API）：

```caddyfile
music.example.com {
    root * /data/wwwroot/music.example.com
    encode zstd gzip

    @api path /api/* /healthz /logout /.well-known/*
    handle @api {
        reverse_proxy 127.0.0.1:4533 {
            flush_interval -1
        }
    }

    @assets path /assets/*
    handle @assets {
        header Cache-Control "public, max-age=31536000, immutable"
        file_server
    }

    handle {
        header Cache-Control "no-cache"
        try_files {path} /index.html
        file_server
    }
}
```

启用 Passkey 登录时，`Auth.RPID` 与 `Auth.Origins` 必须与公网 HTTPS 域名匹配。
`BaseURL` 可选；留空时绝对 URL 根据请求推导。

注意：升级时必须**同时**更新后端二进制和静态前端目录（`web/dist/`），否则公网页面仍使用旧前端。

## 创建首个管理员

全新数据库上，停服后离线执行：

```bash
docker compose stop mingyu-server
docker compose run --rm --no-deps mingyu-server -auth-bootstrap admin
docker compose start mingyu-server
```

Compose 入口脚本会自动加上 `-config /config/config.toml`，服务名后只传额外参数。
妥善保存输出的一次性恢复码。使用 `-auth-reset <username>` 可重新签发恢复码并撤销会话。

## 已有音乐目录与数据布局

把音乐目录挂载到 `/data` 下，并把 `External.DownloadDir` 指向所选的相对目录：

```yaml
volumes:
  - ./data:/data
  - ./config.toml:/config/config.toml:ro
  - /path/to/your/music:/data/music
```

```toml
[External]
DownloadDir = "music"
DataDir = ""    # 可选的应用数据子目录，保持与曲库分离
```

`/data` 下所有内容必须对 uid `10001` 可写。

## 插件

音源、歌词和元数据通过自有 `mingyu-plugin` 服务接入。部署对应服务后，在
管理后台 → 系统 → 插件 中添加：

- 插件基础地址（`http://host:port`，可带路径前缀如 `https://example.com/mingyu`；不要包含 `/v1`）
- 可选 Bearer Token

核心固定调用 `/v1/manifest`、`/v1/health`（强制）以及 `/v1/...` 下的能力端点；
没有自定义健康检查 URL 字段。

可选本地歌词数据库：自行下载 LRCLIB dump 并放到 `AppDataPath/lrclib.sqlite3`
（例如 `External.DataDir` 为空时的 `./data/lrclib.sqlite3`）。服务端只读这个
用户自行提供的文件，数据由部署者自行获取和保存。

## 备份与升级

- 备份 `config.toml`、`data/`（`mingyu.db`、`session.key`、`token.key`）与曲库。服务每天
  02:00 在 `AppDataPath/backups` 生成 SQLite 快照（`BackupKeep` 默认 3）
- 停服时手动快照：`./mingyu-server -config config.toml -backup /safe/dir` 与 `-restore`
- 升级：先备份，下载新 Release 运行包并校验 `SHA256SUMS`，替换 `./mingyu-server`、
  `docker-compose.yml` 与 `deploy/entrypoint.sh`，执行 `docker compose up -d --force-recreate`；
  再解压新 `mingyu-web.tar.gz` 或重新构建并同步 `web/dist/` 到静态服务器
- 版本检查：`GET /api/v1/server/info` 返回当前 `version` 和基于 GitHub Releases 缓存的
  `update`（`latestVersion`、`updateAvailable`、`releaseUrl` 等）；检查失败时省略该字段

## 裸机 / systemd（可选）

Docker 不是必需。裸机安装时先 `make build`，在宿主机安装 `ffmpeg`，运行
`./mingyu-server -config /etc/mingyu/config.toml`（按需设置 `DataFolder`），用
Caddy/nginx 托管 `web/dist` 并把 API 路径反代到 `127.0.0.1:4533`。可参考 systemd 示例
[deploy/mingyu-server.service](../deploy/mingyu-server.service)。
