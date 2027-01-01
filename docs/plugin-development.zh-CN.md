# 插件开发指南

本文说明如何为 Mingyu Server 开发插件。完整的接口契约见
[plugin-protocol.zh-CN.md](plugin-protocol.zh-CN.md)。

## 1. 插件是什么

插件是一个独立的 HTTP 服务，可以用任意语言编写、独立部署。核心负责：

- 请求 `GET /v1/manifest` 获取身份、能力、URL 规则和 `config_schema`
- 声明 `config_schema` 时由核心渲染管理配置表单，并通过 `POST /v1/init` 注入保存的值
- 强制要求 `GET /v1/health` 健康后才会启用插件
- 只调用 manifest 声明的能力端点
- 统一负责缓存（链接元数据、临时播放、转码、封面）、限流、冷却、下载落盘、入库索引、
  Range/Seek 播放、代理、删除和管理后台页面

曲库下载落盘、播放与转码缓存及其清理由核心负责，插件不得重复维护这些存储。
插件可以在自己的目录中写入日志、部署配置和运行所需的工作文件。日志须隐去凭据、Cookie、
注入的配置值和签名地址。解析后的地址可短暂缓存在内存中。

## 2. 最小检查清单

1. 监听 HTTP(S)，例如 `:9100`
2. 实现 `GET /v1/manifest`，`api_version` 为 `1`
3. 实现 `GET /v1/health` 返回 `{"ok": true}`（**必须**）
4. 配置 token 时，`/v1/*` 校验 `Authorization: Bearer <token>`；探活可能不带 token 调 `/v1/health`，所以 health 可不鉴权
5. 实现所声明能力的端点
6. 需要接收用户粘贴的链接时，在 manifest 声明 `url_patterns`，建议同时声明 `source.resolve`，轻量解析规范 ID。
7. 使用协议约定的 JSON 错误格式和 HTTP 状态码
8. 若声明 `config_schema`：实现 `POST /v1/init`，未初始化时能力端点返回 HTTP 428 + `not_initialized`，`/v1/health` 返回 `{"ok": false, "reason": "uninitialized"}`；注入配置不得持久化（临时文件见 §6）。
9. 可选：提供自己的设置页并声明 `settings_url`（使用 `config_schema` 时不需要）

## 3. Manifest

```json
{
  "api_version": 1,
  "id": "my_source",
  "label": "My Source",
  "prefix": "ms",
  "aliases": ["mysrc"],
  "capabilities": ["source.search", "source.meta", "source.resolve", "source.stream", "source.thumbnail"],
  "url_patterns": ["example.com", "*.example.net"],
  "settings_url": "/ui",
  "config_schema": [
    {"key": "cookie", "label": "Cookie", "type": "password", "required": true},
    {"key": "region", "label": "地区", "type": "select", "default": "cn",
     "options": [{"value": "cn", "label": "中国"}, {"value": "overseas", "label": "海外"}]}
  ]
}
```

规则：

- `config_schema` 为扁平数组，支持 `key`、`label`、`type`（`text`、`textarea`、`password`、`number`、`select`、`boolean`）、`required`、`default`、`options`、`min`/`max`、`placeholder`、`help`。不声明时插件通过部署配置文件、环境变量或 `settings_url` 自行配置

- `id`、`prefix`、所有 alias 在已安装插件中全局唯一
- `prefix` 只能是小写字母数字
- `api_version` 固定为 `1`
- 核心忽略不认识的 capability
- 管理后台填写的插件地址是 `http://主机:端口`，可带路径前缀（如 `https://example.com/mingyu`），**不要包含 `/v1`**；`/v1/...` 路径由核心拼接

## 4. 能力与端点

| 能力 | 请求 | 必需性 | 说明 |
|---|---|---|---|
| `source.search` | `GET /v1/source/search?q=&limit=` | 可搜索源必需 | 返回 `{"tracks":[...]}` |
| `source.meta` | `GET /v1/source/meta?id=` | 可选 | 返回单个 `Track` |
| `source.resolve` | `GET /v1/source/resolve?url=` | 链接路由推荐 | 轻量返回 `{"id":"track-123"}`，不获取元数据 |
| `source.stream` | `GET /v1/source/stream?id=` | 可播放源必需 | 回传完整原始音频字节 |
| `source.thumbnail` | `GET /v1/source/thumbnail?id=` | 可选 | 图片字节 |
| `source.lyrics` | `GET /v1/source/lyrics?id=` | 可选 | `{content, format, synced}` |
| `lyrics.search` | `GET /v1/lyrics/search?title=&artist=&album=&duration=&limit=` | 歌词插件必需 | 返回 `{"results":[LyricsResult]}` |
| `lyrics.generate` | `POST /v1/lyrics/generate` | 可选 | multipart：`audio`、`title`、`artist`、`reference?`，返回 `{content, format, synced}` |
| `metadata.search` | `GET /v1/metadata/search?title=&artist=&album=&duration=&limit=` | 元数据插件必需 | 返回 `{"results":[MetadataResult]}` |
| `artist.avatar` | `GET /v1/artist/avatar?name=&aliases=` | 可选 | 返回歌手头像图片字节 |

### 如何选择 `source.lyrics` 和 `lyrics.search`

一个插件可以同时提供音源和通用歌词。只有规范 ID 能唯一确定录音时才使用 `source.lyrics`。
视频 ID 关联到某个歌名不足以证明录音一致。若依据标题、歌手或时长从外部库推测匹配，
该查询只声明 `lyrics.search`。

- `source.lyrics`：正文必须匹配该录音；`synced: true` 承诺时间戳与该 ID 对应音频的播放时间轴对齐。
  核心将规范化后的内容视为精确匹配，可直接缓存，无需重新匹配。无法可靠确认时返回 `404 not_found`，禁止猜测。
- `lyrics.search`：按标题跨音源查询，按相关性从高到低返回候选。歌手和专辑可辅助筛选，
  `duration` 仅为时长提示（秒）。匹配、去重、冷却与持久化由核心负责。

`song_id` 是可选的核心曲库 ID，与音源 `id` 分开处理，缺省时仍须支持查询或生成。
`source.lyrics`、`lyrics.search` 和 `metadata.search` 通过查询参数传入，`lyrics.generate` 通过 multipart 表单字段传入。

### Track

```json
{
  "id": "track-123",
  "title": "歌名",
  "artist": "艺人",
  "album": "",
  "duration": 240,
  "cover_url": "",
  "page_url": "https://example.com/watch/track-123",
  "description": ""
}
```

- `id`、`title` 必填；`duration` 单位秒，真正未知才省略或填 0
  （核心会过滤时长为 0 的结果）
- `id` 是不透明字符串，应使用稳定的规范 ID，后续 `meta` / `stream` / `lyrics` / `thumbnail` 都用它
- 仅链接的源不声明 `source.search`，只声明 `source.meta` + `source.stream`
  （可选 `source.thumbnail`）

### source.search

```http
GET /v1/source/search?q=关键词&limit=10
```

返回不超过 `limit` 条，自行过滤无效或重复项。

### source.meta / source.stream

```http
GET /v1/source/meta?id=track-123
```

返回单个 `Track`。建议同时声明 `source.resolve`，让核心先把粘贴的 URL 解析为稳定的
规范 `id`，再直接匹配本地曲库；该接口应轻量、不获取元数据。未声明 `source.resolve` 时，
核心通过 `url_patterns` 路由粘贴链接会把原始 URL 作为 `id` 传给 `source.meta`：插件应在
`source.meta` 内跟随重定向并完成二次解析，返回稳定的规范 `id` 与元数据。后续 `stream` /
`lyrics` / `thumbnail` 都使用规范 `id`。

```http
GET /v1/source/stream?id=track-123
```

不带 `Range` 时以流式 `200` 返回完整原始音频字节，并带合适的 `Content-Type`
（`audio/mp4`、`audio/mpeg`、`audio/webm`、`audio/flac`、`audio/ogg` 等）。
**强烈建议支持 `Range` / `Accept-Ranges`**：核心会先发 `Range: bytes=0-0` 探测，支持时
会直接代理流、边下边缓存或作为转码输入，显著降低首声延迟；不支持时核心回退为完整下载，
首声明显变慢。实现要点：

- GET 单段范围（`bytes=start-end`、`bytes=start-`、`bytes=-count`）可满足时返回 `206`、
  `Accept-Ranges: bytes`、`Content-Range` 和实际 `Content-Length`。结束位置越界时截到最后一字节。
- 语法非法或多段范围忽略 Range，返回完整 `200`。HEAD 按 RFC 9110 §14.2 忽略 Range，返回完整 GET 的头，无响应体。
- 范围无法满足（如起点超过最后一字节或 `bytes=-0`）时返回 `416`、`Content-Range: bytes */<total>`
  和统一的 `invalid_request` JSON 错误信封。
- 后缀范围的总长未知时，先通过上游 HEAD 或 `bytes=0-0` 探测总长；仍无法确定时允许返回完整 `200`。
- 如上游需要额外解析，可在进程内短暂缓存解析出的上游媒体 URL（可选，非协议要求；
  丢失或过期时必须能重新解析，不得持久化到磁盘），避免每个 Range/探测请求都重新解析或
  启动完整下载；
- 上游忽略 Range 返回 `200` 时，可按总长度切片返回 `206`。

核心仍负责内容探测、只在需要时重封装/转码、临时缓存以及面向客户端的 `Range`/`Seek`/`ETag`。
插件不需要实现 faststart、转码、缓存过期清理或入库。插件可以维护自己的上游授权状态，
但不能依赖核心回调或缓存通知。

### source.thumbnail

返回图片字节（`image/jpeg`、`image/png` 或 `image/webp`）。

请求缩略图时，核心优先调用已声明的 `source.thumbnail`，失败后不会在同一插件上再尝试 `cover_url`。
未声明该能力时，核心可从缓存或 `source.meta` 获取 `Track.cover_url` 并下载。入库下载则先尝试
`cover_url`，仍缺封面时才请求缩略图。普通在线曲目结果不透传原始封面地址，请勿在地址中嵌入密钥。

### artist.avatar

```http
GET /v1/artist/avatar?name=歌手名&aliases=别名1,别名2
```

- `name` 必填；`aliases` 可选，逗号分隔的别名
- 成功时返回图片字节（`image/jpeg`、`image/png` 或 `image/webp`），建议正方形、边长 64~2048 像素
- 由插件自己请求上游图片，不要返回图片 URL
- 找不到高置信度匹配时返回 `404` + `not_found`
- 核心负责并发查询所有声明该能力的插件、候选预览、JPEG 转换与写入

## 5. 鉴权、错误与超时

### 鉴权

```http
Authorization: Bearer <token>
```

管理后台配置的 token 会随所有 `/v1/*` 请求以及设置页反代请求发送。`/v1/health` 可能被容器探活无 token 访问，建议 health 不要求鉴权。

### 错误格式

非 2xx 返回：

```json
{"error": {"code": "rate_limited", "message": "请稍后再试", "retry_after": 60}}
```

| code | 建议 HTTP 状态 | 核心行为 |
|---|---|---|
| `invalid_request` | 400 / 416 | 参数无效或范围无法满足 |
| `invalid_token` | 403 | 插件 Bearer Token 缺失或不匹配，请检查连接设置 |
| `auth_required` | 401 | 上游需要登录或更新凭据 |
| `not_found` | 404 | 提示或回退 |
| `not_initialized` | 428 | 核心在配置完整时调用 `/v1/init` 并重试一次 |
| `rate_limited` | 429 | 进入冷却，可带 `retry_after` 秒 |
| `unavailable` | 503 | 临时不可用提示 |
| `unsupported` | 501 | 不支持该能力 |
| `internal` | 500 | 通用失败 |

错误消息里不要泄露凭据、私有地址或完整源响应（核心会把消息展示给用户/管理员）。详细信息只写插件日志。

### 超时与取消

运行时超时取决于调用路径，例如音源搜索、元数据及精确歌词为 15 秒，链接解析为 10 秒，
通用歌词搜索客户端为 20 秒。完整流下载受核心下载超时控制。请求取消或连接断开时须停止上游工作。

## 6. 配置与健康检查

### 配置注入（`/v1/init`）

声明 `config_schema` 时，核心在配置完整后调用 `POST /v1/init`，body 为 `{"config": {...}}`。成功返回 `200 {"ok": true}`，配置无效返回 `400` + `invalid_request`（可带 `fields`）。接口必须幂等并原子替换内存配置，插件不要把配置持久化到磁盘。未 init 前，能力端点返回 HTTP 428 + `{"error": {"code": "not_initialized", "message": "..."}}`。

核心发送 `EffectiveConfig`：仅包含声明的字段，值已规范化并应用默认值。空的可选字段可能缺席，
插件须容忍缺键，不得持久化注入配置。子进程确需文件时，可在插件私有临时目录（`0700`）创建
`0600` 临时文件。使用完毕、替换配置或退出时清理，启动时清除异常退出的残留，不得依赖文件跨重启存在。

HTTP 400 响应示例：

```json
{"error":{"code":"invalid_request","message":"Invalid configuration","fields":{"region":"Unsupported region","cookie":"Required"}}}
```

### 健康检查

`GET /v1/health` 必须返回 `200` + `{"ok": true}`（可带 `version`）。尚未收到 `/v1/init` 配置时返回 `{"ok": false, "reason": "uninitialized"}`。失败、非 200 或其他 `{"ok": false}` 会让核心把插件标记为不可用并排除其能力，**不支持自定义健康检查地址**。

`HealthResult.message` 是可选的诊断字符串，检查工具会在健康检查失败时展示，请勿包含敏感信息。

## 7. 设置页（可选）

需要自己的管理页时声明 `settings_url`（例如 `"/ui"`）；主要给未声明 `config_schema` 的复杂插件（例如通过部署配置文件配置的插件）使用：

- 核心管理员鉴权后通过 `/plugins/<id>/...` 反代到 `<base_url><settings_url>/...`，并注入插件 Bearer token
- 页面必须使用**相对路径**（例如 `api/cookies`），才能在 `/plugins/<id>/` 前缀下工作
- 核心不会转发自己的会话 cookie，插件页面拿不到核心 API 权限
- 插件自己的设置/凭据存在插件自己的数据目录或服务里，不要写进核心数据库

## 8. 参考实现（TypeScript）

下面的最小实现使用 Node.js 22+ 与 `tsx`；任何语言只要实现相同的 HTTP 协议都可以。保存为 `server.ts`，用 `PLUGIN_TOKEN=test-token PORT=9100 npx tsx server.ts` 启动。

```ts
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http'

type Track = {
  id: string
  title: string
  artist: string
  album?: string
  duration: number
  cover_url?: string
  page_url?: string
  description?: string
}

const token = process.env.PLUGIN_TOKEN ?? ''
const port = Number(process.env.PORT ?? 9100)

function json(res: ServerResponse, status: number, body: unknown) {
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' })
  res.end(JSON.stringify(body))
}

function fail(res: ServerResponse, status: number, code: string, message: string) {
  json(res, status, { error: { code, message } })
}

function authorized(req: IncomingMessage) {
  return !token || req.headers.authorization === `Bearer ${token}`
}

function requestURL(req: IncomingMessage) {
  return new URL(req.url ?? '/', `http://${req.headers.host ?? 'localhost'}`)
}

const manifest = {
  api_version: 1,
  id: 'example',
  label: 'Example',
  prefix: 'ex',
  capabilities: ['source.search', 'source.meta', 'source.stream'],
  url_patterns: ['example.com'],
}

const server = createServer(async (req, res) => {
  const method = req.method ?? 'GET'
  const { pathname, searchParams } = requestURL(req)

  if (method === 'GET' && pathname === '/v1/health') {
    return json(res, 200, { ok: true })
  }
  if (!authorized(req)) {
    return fail(res, 403, 'invalid_token', 'invalid token')
  }
  if (method === 'GET' && pathname === '/v1/manifest') {
    return json(res, 200, manifest)
  }
  if (method === 'GET' && pathname === '/v1/source/search') {
    const q = searchParams.get('q')?.trim() ?? ''
    const limit = Math.min(Math.max(Number(searchParams.get('limit') ?? 10), 1), 50)
    const tracks: Track[] = q
      ? [{ id: 'track-123', title: `Result for ${q}`, artist: 'Artist', duration: 240 }]
      : []
    return json(res, 200, { tracks: tracks.slice(0, limit) })
  }
  if (method === 'GET' && pathname === '/v1/source/meta') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    const track: Track = { id, title: 'Song title', artist: 'Artist', duration: 240 }
    return json(res, 200, track)
  }
  if (method === 'GET' && pathname === '/v1/source/stream') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    const upstream = await fetch(`https://cdn.example.net/audio/${encodeURIComponent(id)}`)
    if (!upstream.ok || !upstream.body) {
      return fail(res, 502, 'unavailable', 'upstream audio unavailable')
    }
    res.writeHead(200, {
      'Content-Type': upstream.headers.get('content-type') ?? 'application/octet-stream',
    })
    for await (const chunk of upstream.body as AsyncIterable<Uint8Array>) {
      res.write(chunk)
    }
    res.end()
    return
  }

  // Register /v1/source/thumbnail, lyrics and metadata handlers here when the
  // manifest declares those capabilities.
  return fail(res, 404, 'not_found', 'not found')
})

server.listen(port, '127.0.0.1', () => {
  console.log(`plugin listening on http://127.0.0.1:${port}`)
})
```

`source.stream` 要流式写出；强烈建议实现 `Range`/`HEAD` 支持并缓存解析后的上游地址（例如 `Range: bytes=0-0` 返回 `206`），便于核心快速探测和边转码/边缓存输出；不需要实现 faststart 或转码。通过 `url_patterns` 路由时 `?id=` 可能是完整的 URL，注意正确编码和解码。

## 9. 本地测试

```bash
export PLUGIN_TOKEN=test-token
PLUGIN_TOKEN=test-token PORT=9100 npx tsx server.ts

curl -s http://127.0.0.1:9100/v1/health
curl -s -H "Authorization: Bearer test-token" http://127.0.0.1:9100/v1/manifest
curl -s -H "Authorization: Bearer test-token" \
  "http://127.0.0.1:9100/v1/source/search?q=test&limit=5"
curl -s -H "Authorization: Bearer test-token" \
  "http://127.0.0.1:9100/v1/source/meta?id=track-123"
curl -s -H "Authorization: Bearer test-token" \
  -o /tmp/plugin-stream.bin \
  "http://127.0.0.1:9100/v1/source/stream?id=track-123"
```

### 一致性检查 CLI

把插件接入核心前，先跑一遍协议一致性检查工具。它会校验 manifest、带/不带
token 的鉴权与健康检查、`config_schema` 和 `/v1/init` 的幂等性，并用样例参数检查能力响应及流的 Range 支持。

首次健康检查报告 `uninitialized` 时，工具先探测能力端点能否返回 `428 not_initialized`，再执行 init，
即使配置全部有默认值也会探测。插件须先检查初始化状态，再解析参数（生成探测不上传音频）。
已初始化时跳过该检查，可启动新实例验证。初始化成功后继续常规能力测试。检查工具默认超时：

| 请求 | 超时 |
|---|---|
| health | 5s |
| manifest, init, 428 probes | 10s |
| source.search, source.resolve, source.meta, source.lyrics, source.thumbnail, lyrics.search | 15s |
| metadata.search, artist.avatar | 10s |
| source.stream (Range) | 20s |
| lyrics.generate | 10min |

`-timeout` 只覆盖常规能力测试。完整下载受核心下载超时控制。
配置 Token 后，未携带 Token 访问 Manifest 若未返回 `403 invalid_token`，检查工具会告警，`-strict` 会将其视为失败。

```bash
# 基础检查（token 默认读取 PLUGIN_TOKEN）
go run ./cmd/plugin-check -token test-token http://127.0.0.1:9100
# 或使用包装脚本
./scripts/plugin-check.sh -token test-token http://127.0.0.1:9100

# 声明了 config_schema 的插件
go run ./cmd/plugin-check -token test-token \
  -config '{"cookie":"...","region":"cn"}' http://127.0.0.1:9100
go run ./cmd/plugin-check -token test-token \
  -set cookie=... -set concurrency=2 http://127.0.0.1:9100
go run ./cmd/plugin-check -token test-token -config @config.json http://127.0.0.1:9100

# 指定能力检查所需的样例参数
go run ./cmd/plugin-check -token test-token \
  -query '夜曲' -link 'https://example.com/watch?v=123' \
  -title '夜曲' -artist '周杰伦' -audio ./sample.wav \
  http://127.0.0.1:9100
```

常用参数：`-track-id`、`-album`、`-duration`、`-aliases`、`-limit`、`-timeout`、
`-json`（输出机器可读报告）、`-strict`（把 warning 也视为失败）。无失败时退出码为
`0`，否则为 `1`。

然后打开管理后台 → 系统 → 插件，填写 `http://127.0.0.1:9100` 和 token，确认插件卡片显示正常并展示预期能力标签。如果是音源插件，到「音源」页启用并调整顺序。

## 10. 部署建议

一个进程对应一个 manifest（一个 `id`/`prefix`）；多个插件请拆成多个进程或端口。

核心在启动、重载插件及添加或编辑连接时拉取 Manifest。升级后重载插件或重启核心以发现新增能力。
手动健康检查沿用已缓存的 Manifest。健康检查在发现、配置和手动检查时触发，无固定轮询周期保证。
HTTPS 校验证书和主机名。私有 CA 的根证书须加入核心运行环境的信任库，不支持按插件单独设置 CA。

插件客户端不会自动重试 503 或 429。冷却策略取决于调用方，例如通用歌词搜索使用正数 `retry_after`
（秒），缺省为 10 分钟。遇到 `428 not_initialized` 且配置完整时，客户端重新初始化并重试一次。

- 只监听 loopback/内网，不要公网暴露；使用随机长 token 与后台共享
- 日志记录足够排查上下文，但不要记录 token 或用户 cookie
- 健康检查必须实现：所需凭据或授权缺失时可以保持 `/v1/health` 健康，在具体能力端点返回 `auth_required`，核心会显示提示而不是隐藏插件
- 版本兼容：保持 `/v1` 路径不变，新增字段而不是重命名/删除
