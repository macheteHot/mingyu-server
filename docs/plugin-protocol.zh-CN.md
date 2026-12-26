# 插件协议 v1

核心是一个中立的媒体服务端，只通过 HTTP 与 JSON 和插件通信。插件负责音源、歌词与
元数据集成（搜索、解析、歌词、元数据）；核心负责曲库管理、播放、缓存、限流、冷却、代理、下载落盘与调度。
核心不关心插件使用什么语言、如何获取数据。

AI 不属于插件协议：它是核心内置能力，由部署者配置 OpenAI 兼容接口。

## 1. 能力

能力在 manifest 的 `capabilities` 数组中声明，核心按能力路由，不按插件名称路由。

### 1.1 音源 `source.*`

| 能力 | 端点 | 是否必需 | 说明 |
|---|---|---|---|
| `source.search` | `GET /v1/source/search` | 可搜索音源必需 | 关键词搜索 |
| `source.meta` | `GET /v1/source/meta` | 可选 | 按 id 获取元数据 |
| `source.resolve` | `GET /v1/source/resolve` | 可播放音源必需 | 返回可播放 URL、请求头和过期时间 |
| `source.stream` | `GET /v1/source/stream` | 可选 | 音频字节流兜底，必须支持 Range |
| `source.lyrics` | `GET /v1/source/lyrics` | 可选 | 音源自带歌词 |
| `source.thumbnail` | `GET /v1/source/thumbnail` | 可选 | 封面图片字节 |
| `source.stored` | `POST /v1/source/stored` | 可选 | 通知下载的歌曲已存入曲库 |

未声明 `source.search` 的插件是仅链接音源：核心只会在粘贴 URL 或显式 `前缀:id` 引用时
调用它。

### 1.2 歌词 `lyrics.*`

| 能力 | 端点 | 是否必需 | 说明 |
|---|---|---|---|
| `lyrics.search` | `GET /v1/lyrics/search` | 歌词插件必需 | 返回候选歌词 |
| `lyrics.generate` | `POST /v1/lyrics/generate` | 可选 | 根据上传的音频生成歌词 |

### 1.3 元数据 `metadata.search`

| 能力 | 端点 | 说明 |
|---|---|---|
| `metadata.search` | `GET /v1/metadata/search` | 用于刮削入库的元数据与封面查询 |

## 2. 通用约定

- **传输**：HTTP/1.1 或 HTTP/2，UTF-8 JSON；`/v1` 路径前缀即协议版本。
- **地址**：管理员填写插件基础地址（协议、主机、端口，可带路径前缀；不要包含 `/v1`）。
  核心自动拼接 `/v1/...` 路径，因此 `https://example.com/mingyu` 会调用
  `https://example.com/mingyu/v1/manifest`。
- **鉴权**：每个插件有 `base_url` 与可选 `token`；所有 `/v1/*` 请求携带
  `Authorization: Bearer <token>`。探活请求可不带 token 调用 `/v1/health`。
- **ID**：`id` 是不透明字符串。核心存储 `前缀:id`；查询参数会做 URL 编码，因此 id 可以
  是 URL 或任意字符串。
- **错误响应**：非 2xx 响应使用：

```json
{"error": {"code": "rate_limited", "message": "try again later", "retry_after": 90}}
```

| code | 建议 HTTP 状态码 | 含义 |
|---|---|---|
| `invalid_request` | 400 | 参数无效 |
| `auth_required` | 401 / 403 | 需要授权或 token 无效 |
| `not_found` | 404 | 资源不存在 |
| `rate_limited` | 429 | 限流；可选 `retry_after` 秒数 |
| `unavailable` | 503 | 源暂时不可用 |
| `unsupported` | 501 | 不支持的操作 |
| `internal` | 500 | 其他错误 |

- **超时与取消**：核心按能力设置超时（search/resolve 约 15 秒，meta/lyrics 约 15 秒，
  metadata 约 10 秒，generate 最长 10 分钟）。插件必须响应请求取消。
- **缓存、限流、冷却、代理、下载**：由核心统一负责；插件无需实现。
- **字段兼容**：客户端忽略未知字段；新增字段不属于破坏性变更。

## 3. 发现与生命周期

### 3.1 Manifest

```http
GET /v1/manifest
```

```json
{
  "api_version": 1,
  "id": "example",
  "label": "Example",
  "prefix": "ex",
  "aliases": ["exa"],
  "url_patterns": ["example.com", "*.example.net", "*"],
  "capabilities": [
    "source.search",
    "source.meta",
    "source.resolve",
    "source.stream",
    "source.lyrics",
    "source.stored",
    "lyrics.search"
  ],
  "settings_url": "/ui"
}
```

- `api_version` 必须为 `1`。
- `id`、`prefix` 以及每个别名在核心中必须全局唯一；`prefix` 为小写字母或数字。
- `url_patterns`（可选）声明插件支持的 URL：
  - 主机模式（`example.com`、`*.example.net`）匹配该域名及其子域名。
  - `"*"` 是通用兜底，优先级低于任何具体主机模式。
  - 多个插件匹配时，更具体的主机模式优先；相同时按已配置的音源顺序（默认音源优先，
    然后按定义顺序）。
  - 匹配到的 URL 会作为原始 URL 通过 `id` 传给 `GET /v1/source/meta?id=<URL编码后的URL>`。
    插件返回规范化的 `Track`，其中 `id` 可以是规范 ID 或 URL；后续 resolve/stream/download
    使用返回的 `id`。
  - 声明 `url_patterns` 的插件必须实现 `source.meta`；未声明 `url_patterns` 的插件不会
    收到 URL 路由。
- 核心在添加插件和启动时拉取并缓存 manifest。未知能力名称会被忽略。

### 3.2 健康检查（强制）

每个插件必须实现 `GET /v1/health`，没有自定义健康检查 URL：

```http
GET /v1/health
```

```json
{"ok": true, "version": "1.2.0"}
```

检查失败、返回 `ok=false` 或非 200 状态码时，核心会将插件标记为不可用，不注册其能力。

### 3.3 插件设置页

- `settings_url` 可选，相对于插件 `base_url`。
- 核心在管理员鉴权后通过 `/plugins/<id>/...` 反代，并注入
  `Authorization: Bearer <token>`。
- 设置页对自身 API 使用相对路径，不能访问核心会话 cookie，配置保存在插件自己的目录中。

## 4. 数据结构

### Track

```json
{
  "id": "track-123",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "duration": 226,
  "cover_url": "https://...",
  "page_url": "https://...",
  "description": ""
}
```

- `id` 与 `title` 必填；`duration` 单位为秒；其他字段可省略。
- 没有正数时长的结果会被核心过滤。

### LyricsResult

```json
{
  "id": "123",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "duration": 226,
  "synced": true,
  "format": "lrc",
  "content": "[00:01.00]..."
}
```

- `format` 为 `lrc` 或 `text`；`synced` 表示是否带时间轴。
- 匹配、去重、冷却与持久化由核心处理。

### MetadataResult

```json
{
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "year": 2005,
  "cover_url": "https://..."
}
```

## 5. 端点

### 5.1 source.search

```http
GET /v1/source/search?q=keywords&limit=10
```

```json
{"tracks": [Track, ...]}
```

### 5.2 source.meta

```http
GET /v1/source/meta?id=track-123
```

返回单个 `Track`。当由 `url_patterns` 路由时，`id` 可能为原始 URL。

### 5.3 source.resolve

```http
GET /v1/source/resolve?id=track-123
```

```json
{
  "url": "https://cdn.example/audio.m4a",
  "headers": {"X-Audio-Token": "..."},
  "expires_at": "2026-12-26T12:00:00Z"
}
```

`headers` 与 `expires_at` 可选；未提供过期时间时使用默认 TTL。

### 5.4 source.stream

```http
GET /v1/source/stream?id=track-123
Range: bytes=0-1048575
```

返回音频字节，必须支持 Range（`200` / `206` / `416`），并返回
`Content-Type`、`Content-Length` 与 `Accept-Ranges`。

### 5.5 source.lyrics

```http
GET /v1/source/lyrics?id=track-123
```

```json
{"content": "[00:01.00]...", "format": "lrc", "synced": true}
```

### 5.6 source.thumbnail

```http
GET /v1/source/thumbnail?id=track-123
```

返回图片字节（`image/jpeg`、`image/png` 或 `image/webp`）。

### 5.7 source.stored

可选通知。核心在下载的歌曲写入曲库并完成索引后调用：

```http
POST /v1/source/stored
Content-Type: application/json
Authorization: Bearer <token>

{"id":"track-123"}
```

只有当插件 manifest 声明 `source.stored`，且该音源的一首新下载歌曲成功存入曲库时，
核心才会调用此端点。插件可以据此释放与 `id` 关联的临时文件、缓存或状态。该调用是
尽力通知：非 2xx、超时或网络错误只记录日志，不会回滚或导致入库失败。失败的待通知
状态只在核心内存中保留，下次请求同一插件时会重试一次；成功后不再重复通知。核心
重启后未成功的待通知状态不会保留。下载前曲库中已存在的歌曲不会重复通知。

### 5.8 lyrics.search

```http
GET /v1/lyrics/search?title=Song&artist=Artist&album=Album&duration=226&limit=6
```

```json
{"results": [LyricsResult, ...]}
```

### 5.9 lyrics.generate

```http
POST /v1/lyrics/generate
Content-Type: multipart/form-data

audio=<file>
title=<string>
artist=<string>
reference=<optional reference lyrics>
```

```json
{"content": "[00:01.00]...", "format": "lrc", "synced": true}
```

v1 中为同步调用，使用较长超时；后续可在不破坏兼容性的前提下增加异步任务路径。

### 5.10 metadata.search

```http
GET /v1/metadata/search?title=Song&artist=Artist&album=Album&duration=226&limit=5
```

```json
{"results": [MetadataResult, ...]}
```

## 6. 核心行为

- `capabilities` 决定路由与管理后台展示；运行时核心仍会优雅处理 `unsupported` /
  `not_found`。
- 插件错误、限流和离线状态会转换为提示与冷却，不会返回 500。
- 多后端回退由核心负责；插件之间互不感知。
- 播放优先使用 `source.resolve` 返回的 URL；仅当解析出的 URL 无法直接播放时才使用
  `source.stream`。
- 下载的歌曲成功存入曲库后，若插件声明了 `source.stored`，核心会发送可选入库通知。
