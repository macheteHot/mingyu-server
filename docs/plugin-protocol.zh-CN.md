# 插件协议 v1

核心是一个中立的媒体服务端，只通过 HTTP 与 JSON 和插件通信。插件负责音源、歌词与
元数据集成（搜索、音频流回传、歌词、元数据）；核心负责曲库管理、播放、缓存、限流、冷却、代理、下载落盘与调度。
核心不关心插件使用什么语言、如何获取数据。

AI 不属于插件协议：它是核心内置能力，由部署者配置 OpenAI 兼容接口。

## 1. 能力

能力在 manifest 的 `capabilities` 数组中声明，核心按能力路由，不按插件名称路由。

### 1.1 音源 `source.*`

| 能力 | 端点 | 是否必需 | 说明 |
|---|---|---|---|
| `source.search` | `GET /v1/source/search` | 可搜索音源必需 | 关键词搜索 |
| `source.meta` | `GET /v1/source/meta` | 可选 | 按 id 获取元数据 |
| `source.resolve` | `GET /v1/source/resolve` | 可选（URL 路由推荐） | 将外部 URL 解析为稳定唯一 ID，不获取元数据 |
| `source.stream` | `GET /v1/source/stream` | 可播放音源必需 | 回传完整原始音频字节 |
| `source.lyrics` | `GET /v1/source/lyrics` | 可选 | 按本音源的规范 `id` 返回权威歌词。正文必须匹配该录音；`synced: true` 承诺时间戳与该 ID 对应音频的播放时间轴对齐。核心将规范化后的内容视为精确匹配，可直接缓存，无需重新匹配。无法可靠确认时返回 `404 not_found`，禁止猜测。 |
| `source.thumbnail` | `GET /v1/source/thumbnail` | 可选 | 封面图片字节 |

未声明 `source.search` 的插件是仅链接音源：核心只会在粘贴 URL 或显式 `前缀:id` 引用时
调用它。

### 1.2 歌词 `lyrics.*`

| 能力 | 端点 | 是否必需 | 说明 |
|---|---|---|---|
| `lyrics.search` | `GET /v1/lyrics/search` | 歌词插件必需 | 按标题跨音源查询，按相关性从高到低返回候选。歌手和专辑可辅助筛选，`duration` 仅为时长提示（秒）。第三方通用歌词库及模糊匹配使用此能力。匹配、去重、冷却与持久化由核心负责。 |
| `lyrics.generate` | `POST /v1/lyrics/generate` | 可选 | 根据上传的音频生成歌词 |

### 1.3 元数据 `metadata.search`

| 能力 | 端点 | 说明 |
|---|---|---|
| `metadata.search` | `GET /v1/metadata/search` | 用于刮削入库的元数据与封面查询 |

### 1.4 歌手头像 `artist.avatar`

| 能力 | 端点 | 是否必需 | 说明 |
|---|---|---|---|
| `artist.avatar` | `GET /v1/artist/avatar` | 可选 | 按歌手名查询头像图片字节 |

## 2. 通用约定

- **传输**：HTTP/1.1 或 HTTP/2，UTF-8 JSON；`/v1` 路径前缀即协议版本。
- **地址**：管理员填写插件基础地址（协议、主机、端口，可带路径前缀；不要包含 `/v1`）。
  核心自动拼接 `/v1/...` 路径，因此 `https://example.com/mingyu` 会调用
  `https://example.com/mingyu/v1/manifest`。
- **鉴权**：每个插件有 `base_url` 与可选 `token`；所有 `/v1/*` 请求携带
  `Authorization: Bearer <token>`。探活请求可不带 token 调用 `/v1/health`。
- **ID**：`prefix:id` 按第一个冒号切分，曲目 ID 可含冒号，也可为 URL。查询参数须做 URL 编码。
  曲目 ID 去除首尾空白后须为 1–4096 个 UTF-8 字节，不含 ASCII 控制字符或 DEL。
  Manifest 的 `id` 不能为空或全为空白，`prefix` 匹配 `[a-z0-9]+`。别名去首尾空白并转小写后检查冲突。
  核心未单独限制别名字符集，也未对插件 ID、前缀或别名设置显式长度上限。
- **错误响应**：非 2xx 响应使用：

```json
{"error": {"code": "rate_limited", "message": "try again later", "retry_after": 90}}
```

| code | 建议 HTTP 状态码 | 含义 |
|---|---|---|
| `invalid_request` | 400 / 416 | 参数无效或字节范围无法满足 |
| `invalid_token` | 403 | 插件 Bearer Token 缺失或不匹配，请检查连接设置 |
| `auth_required` | 401 | 上游需要登录或更新凭据 |
| `not_found` | 404 | 资源不存在 |
| `not_initialized` | 428 | 尚未通过 `/v1/init` 注入配置 |
| `rate_limited` | 429 | 限流；可选 `retry_after` 秒数 |
| `unavailable` | 503 | 源暂时不可用 |
| `unsupported` | 501 | 不支持的操作 |
| `internal` | 500 | 其他错误 |

- **兼容性**：以响应体中的错误码为准。缺少错误码时核心将 403 解释为 `invalid_token`，401 解释为 `auth_required`。
- **超时**：运行时超时取决于调用路径，例如音源搜索、元数据及精确歌词为 15 秒，链接解析为 10 秒，
  通用歌词搜索客户端为 20 秒。完整流下载受核心下载超时控制。请求取消或连接断开时须停止上游工作。
- **存储**：曲库下载落盘、播放与转码缓存及其清理由核心负责，插件不得重复维护这些存储。
  插件可以在自己的目录中写入日志、部署配置和运行所需的工作文件。日志须隐去凭据、Cookie、
  注入的配置值和签名地址。解析后的地址可短暂缓存在内存中。
- **字段兼容**：客户端忽略未知字段；新增字段不属于破坏性变更。

## 3. 发现与生命周期

### 3.1 Manifest

核心在启动、重载插件及添加或编辑连接时拉取 Manifest。升级后重载插件或重启核心以发现新增能力。
手动健康检查沿用已缓存的 Manifest。健康检查在发现、配置和手动检查时触发，无固定轮询周期保证。
HTTPS 校验证书和主机名。私有 CA 的根证书须加入核心运行环境的信任库，不支持按插件单独设置 CA。

插件客户端不会自动重试 503 或 429。冷却策略取决于调用方，例如通用歌词搜索使用正数 `retry_after`
（秒），缺省为 10 分钟。遇到 `428 not_initialized` 且配置完整时，客户端重新初始化并重试一次。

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
    "lyrics.search"
  ],
  "settings_url": "/ui",
  "config_schema": [
    {"key": "cookie", "label": "Cookie", "type": "password", "required": true},
    {"key": "region", "label": "地区", "type": "select", "default": "cn",
     "options": [{"value": "cn", "label": "中国"}, {"value": "overseas", "label": "海外"}]},
    {"key": "concurrency", "label": "并发数", "type": "number", "default": 2, "min": 1, "max": 8}
  ]
}
```

- `api_version` 必须为 `1`。
- `id`、`prefix` 以及每个别名在核心中必须全局唯一；`prefix` 为小写字母或数字。
- `config_schema`（可选）是扁平配置字段数组。声明后由核心渲染管理表单、保存配置值
  （`password` 字段静态加密）并通过 `POST /v1/init` 注入。支持的字段属性：`key`
  （`[a-z0-9_]+`）、`label`、`type`（`text`、`textarea`、`password`、`number`、`select`、
  `boolean`）、`required`、`default`、`options`（仅 `select`，
  `[{value, label}]`）、`min`/`max`（仅 `number`）、`placeholder`、`help`。
  不支持嵌套对象、数组、条件字段和自定义控件；复杂插件不声明 `config_schema`，
  通过部署配置文件、环境变量或 `settings_url` 自行配置。
- `url_patterns`（可选）声明插件支持的 URL：
  - 主机模式（`example.com`、`*.example.net`）匹配该域名及其子域名。
  - `"*"` 是通用兜底，优先级低于任何具体主机模式。
  - 多个插件匹配时，更具体的主机模式优先；相同时按已配置的音源顺序（默认音源优先，
    然后按定义顺序）。
  - 匹配到的 URL 会先交给 `GET /v1/source/resolve?url=<URL编码后的URL>` 解析为插件的
    稳定唯一 ID；该 ID 可直接用于 `meta`、`stream`、`lyrics`、`thumbnail`，并且各种 URL
    参数、短链和域名变体都应归一到同一个 ID。核心会先用它在本地曲库匹配已入库歌曲，
    命中时不调用 `source.meta`。
  - 未声明 `source.resolve` 或其解析失败时，核心保留兼容回退：把原始 URL 通过 `id`
    传给 `GET /v1/source/meta?id=<URL编码后的URL>`，插件返回规范化 `Track`（`id` 应
    为稳定规范 ID），后续调用使用返回的 `id`。
  - 声明 `url_patterns` 的插件必须实现 `source.meta`；未声明 `url_patterns` 的插件不会
    收到 URL 路由。
- 核心在添加插件和启动时拉取并缓存 manifest。未知能力名称会被忽略。

### 3.2 健康检查（强制）

`HealthResult.message` 是可选的诊断字符串，检查工具会在健康检查失败时展示，请勿包含敏感信息。

每个插件必须实现 `GET /v1/health`，没有自定义健康检查 URL：

```http
GET /v1/health
```

```json
{"ok": true, "version": "1.2.0"}
```

```json
{"ok": false, "reason": "uninitialized"}
```

- 非 200、网络失败或不带 `reason: "uninitialized"` 的 `ok=false` 会让核心把插件标记为
  不可用并排除其能力。
- `{"ok": false, "reason": "uninitialized"}` 表示插件进程正常但内存中还没有配置。
  核心若存有完整配置会调用 `/v1/init` 并重新健康检查；否则管理后台显示「待配置」提醒，
  不调用 init。

### 3.3 配置注入（`/v1/init`）

核心发送 `EffectiveConfig`：仅包含声明的字段，值已规范化并应用默认值。空的可选字段可能缺席，
插件须容忍缺键，不得持久化注入配置。子进程确需文件时，可在插件私有临时目录（`0700`）创建
`0600` 临时文件。使用完毕、替换配置或退出时清理，启动时清除异常退出的残留，不得依赖文件跨重启存在。

声明 `config_schema` 时的请求示例：

```http
POST /v1/init
Authorization: Bearer <token>
Content-Type: application/json

{"config": {"cookie": "abc", "region": "cn", "concurrency": 2}}
```

```json
{"ok": true}
```

- 核心在添加插件或保存配置时、启动/重载时，以及能力请求返回 428 且核心存有完整配置时
  调用 `/v1/init`。`init` 必须幂等，并原子替换内存中的配置。
- 校验失败返回 `400` + `invalid_request`（可带 `fields` 字段错误映射），核心不会保存新配置。
- 插件进程重启后内存配置丢失：`/v1/health` 返回 `uninitialized`，能力端点在配置注入前
  返回 HTTP `428` + `not_initialized`；核心会重新 init 并重试原请求一次。若核心存储的
  必填项不完整，则不调用 init，而在管理后台显示提醒。
- `password` 字段由核心静态加密保存，管理接口不回传明文；提交空值表示保留原值。

配置校验失败示例（HTTP 400）：

```json
{"error":{"code":"invalid_request","message":"Invalid configuration","fields":{"region":"Unsupported region","cookie":"Required"}}}
```

### 3.4 插件设置页

- `settings_url` 可选，相对于插件 `base_url`；保留给未声明 `config_schema` 的复杂插件。
- 核心在管理员鉴权后通过 `/plugins/<id>/...` 反代，并注入
  `Authorization: Bearer <token>`。
- 设置页对自身 API 使用相对路径，不能访问核心会话 cookie，配置保存在插件自己的目录中。

## 4. 数据结构

[JSON Schema](schema/plugin-v1.schema.json) 默认校验 `Manifest`。其他结构可引用 `#/$defs/Track`、`#/$defs/ErrorEnvelope` 等。枚举列出 v1 已知值，核心会忽略未知能力。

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
- 对于 `source.lyrics`，`synced: true` 承诺时间戳与该规范 ID 对应音频的播放时间轴对齐。

### MetadataResult

```json
{
  "id": "123456789",
  "title": "Song title",
  "artist": "Artist",
  "album": "Album",
  "album_artist": "Album Artist",
  "year": 2005,
  "track_number": 3,
  "disc_number": 1,
  "duration": 226,
  "genre": "Pop",
  "label": "Label",
  "isrc": "US-ABC-24-00001",
  "upc": "123456789012",
  "language": "en",
  "page_url": "https://...",
  "cover_url": "https://...",
  "lyrics": "..."
}
```

- `title`、`artist` 为必需字段；其余字段均可省略，缺失字段不会覆盖本地已有信息。
- `id` 是元数据来源的曲目 ID，仅作参考；核心始终保留本地歌曲 ID。
- `duration` 单位为秒。查询时核心会带上本地歌曲的时长作为搜索提示；返回的时长仅作参考，
  不会覆盖本地探测到的时长、编码、码率等文件信息，始终以本地歌曲与音频文件为准。
- `year` 为四位年份；`track_number`、`disc_number` 为正整数。
- `genre`、`label`、`isrc`、`upc`、`language`、`album_artist`、`page_url`、`cover_url`、
  `lyrics`（可选纯文本）均为可选字段；核心会忽略未知字段。

## 5. 端点

`song_id` 是可选的核心曲库 ID，与音源 `id` 分开处理，缺省时仍须支持查询或生成。
`source.lyrics`、`lyrics.search` 和 `metadata.search` 通过查询参数传入，`lyrics.generate` 通过 multipart 表单字段传入。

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
对于 `source.lyrics`，`synced: true` 承诺时间戳与该规范 ID 对应音频的播放时间轴对齐。

### 5.3 source.resolve

```http
GET /v1/source/resolve?url=https%3A%2F%2F...
```

```json
{"id": "track-123"}
```

将一个外部 URL（允许带额外查询参数、移动端域名、短链等变体）解析为该插件内稳定且
唯一的定位符 `id`。该接口应轻量快速，不获取标题、封面等元数据；需要跟随短链跳转时
应设置超时。返回的 `id` 必须与搜索/元数据返回的规范 ID 一致，并能直接用于
`source.meta`、`source.stream`、`source.lyrics`、`source.thumbnail`。无法解析时返回
`400` + `invalid_request` 或 `404` + `not_found`。

### 5.4 source.stream

```http
GET /v1/source/stream?id=track-123
```

不带 `Range` 时，以 `200` 流式响应返回完整的原始音频字节，并带合适的 `Content-Type`
（例如 `audio/mp4`、`audio/mpeg`、`audio/webm`、`audio/flac`、`audio/ogg`）。

**强烈建议支持 `Range` / `Accept-Ranges`**（核心会先发 `Range: bytes=0-0` 探测）：

```http
GET /v1/source/stream?id=track-123
Range: bytes=0-0
```

```http
206 Partial Content
Accept-Ranges: bytes
Content-Range: bytes 0-0/1234567
Content-Length: 1
Content-Type: audio/mp4
```

要求：

- GET 单段范围（`bytes=start-end`、`bytes=start-`、`bytes=-count`）可满足时返回 `206`、
  `Accept-Ranges: bytes`、`Content-Range` 和实际 `Content-Length`。结束位置越界时截到最后一字节。
- 语法非法或多段范围忽略 Range，返回完整 `200`。HEAD 按 RFC 9110 §14.2 忽略 Range，返回完整 GET 的头，无响应体。
- 范围无法满足（如起点超过最后一字节或 `bytes=-0`）时返回 `416`、`Content-Range: bytes */<total>`
  和统一的 `invalid_request` JSON 错误信封。
- 后缀范围的总长未知时，先通过上游 HEAD 或 `bytes=0-0` 探测总长；仍无法确定时允许返回完整 `200`。
- 能透传上游 Range 时优先透传；上游忽略 Range 返回 `200` 时，插件可根据总长度切片返回
  `206`；
- 若上游需要额外解析才能支持 Range，可在进程内做短暂、可丢弃的上游地址缓存（可选，
  非协议要求），避免每个探测/Range 请求都重复解析或启动完整下载；缓存丢失或
  过期时必须能自动重新解析，不得持久化到磁盘或作为正确性前提；
- 不带 Range 的完整 GET 仍可流式代理或走原有完整流实现。

核心优先把 Range 流直接作为 ffmpeg/ffprobe 输入或转发给客户端，从而加速探测、转码、
预热和代理播放。不支持 `Range` 的插件仍兼容，但核心会回退为把完整流下载到临时播放
缓存后再处理，首次播放延迟明显更高。插件不需要实现 faststart、转码或面向客户端的
`ETag`/`Seek` 语义；`Content-Length` 在 200 响应中可选。取消/超时和中断读取由核心控制。

### 5.5 source.lyrics

按本音源的规范 `id` 返回权威歌词。正文必须匹配该录音；`synced: true` 承诺时间戳与该 ID 对应音频的播放时间轴对齐。核心将规范化后的内容视为精确匹配，可直接缓存，无需重新匹配。无法可靠确认时返回 `404 not_found`，禁止猜测。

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

请求缩略图时，核心优先调用已声明的 `source.thumbnail`，失败后不会在同一插件上再尝试 `cover_url`。
未声明该能力时，核心可从缓存或 `source.meta` 获取 `Track.cover_url` 并下载。入库下载则先尝试
`cover_url`，仍缺封面时才请求缩略图。普通在线曲目结果不透传原始封面地址，请勿在地址中嵌入密钥。

### 5.7 lyrics.search

按标题跨音源查询，按相关性从高到低返回候选。歌手和专辑可辅助筛选，`duration` 仅为时长提示（秒）。第三方通用歌词库及模糊匹配使用此能力。匹配、去重、冷却与持久化由核心负责。

```http
GET /v1/lyrics/search?title=Song&artist=Artist&album=Album&duration=226&limit=6
```

```json
{"results": [LyricsResult, ...]}
```

### 5.8 lyrics.generate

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

### 5.9 metadata.search

```http
GET /v1/metadata/search?title=Song&artist=Artist&album=Album&duration=226&limit=5
```

```json
{"results": [MetadataResult, ...]}
```

### 5.10 artist.avatar

```http
GET /v1/artist/avatar?name=Artist%20Name&aliases=Alias1,Alias2
```

- `name` 必填，是核心侧的歌手名称；`aliases` 可选，逗号分隔的别名（核心会 URL 编码）。
- 成功时直接返回图片字节，并带 `Content-Type: image/jpeg`、`image/png` 或 `image/webp`。
- 图片应为正方形，边长至少 64 像素、最大不超过 2048 像素；核心会把非 JPEG 图片转换为 JPEG
  后缓存和提供封面接口。
- 插件需要自行请求上游并回传图片字节，不要返回图片 URL。
- 找不到高置信度匹配时返回 `404` + `not_found`，不要返回不确定的图片。

## 6. 核心行为

- `capabilities` 决定路由与管理后台展示；运行时核心仍会优雅处理 `unsupported` /
  `not_found`。
- 各能力的失败处理不同，重试与冷却规则见 §3.1。
- 多后端回退由核心负责；插件之间互不感知。
- 歌手头像由声明 `artist.avatar` 的插件提供：核心负责并发查询、候选预览、冷却、JPEG 转换与写入，
  自动回填不会覆盖管理员手动上传的头像，也不会对找不到的歌手频繁重试。
- 播放、临时试听与入库下载都只使用 `source.stream`。核心先通过 `Range: bytes=0-0` 探测
  插件能力：对支持 `Range` 的插件，核心可直接代理原始流、边下边缓存，或把流地址作为
  共享转码服务的输入，从而显著降低首次播放延迟；不支持 `Range` 时回退为把原始字节完整
  下载到临时播放缓存。编码/容器探测、faststart 重封装、转码以及面向客户端的
  `Range`/`Seek`/`ETag` 都由核心负责。
- 收藏、加入歌单或管理员显式下载时，若临时缓存中已有原始文件则直接复用，不再请求插件；
  之后将元数据保存到曲库数据库，不修改音频文件。临时缓存过期、容量清理以及入库后的元数据刮削都由核心负责。
