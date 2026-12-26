# 插件开发指南

本文说明如何为 Mingyu Server 开发插件。完整的接口契约见
[plugin-protocol.zh-CN.md](plugin-protocol.zh-CN.md)。

## 1. 插件是什么

插件是一个独立的 HTTP 服务，可以用任意语言编写、独立部署。核心负责：

- 请求 `GET /v1/manifest` 获取身份、能力、URL 规则
- 强制要求 `GET /v1/health` 健康后才会启用插件
- 只调用 manifest 声明的能力端点
- 统一负责缓存、限流、冷却、下载落盘、入库索引、代理、删除和管理后台页面

插件只负责音源 IO 和把数据映射成协议结构，不与核心共享数据库或文件系统。

## 2. 最小检查清单

1. 监听 HTTP(S)，例如 `:9100`
2. 实现 `GET /v1/manifest`，`api_version` 为 `1`
3. 实现 `GET /v1/health` 返回 `{"ok": true}`（**必须**）
4. 配置 token 时，`/v1/*` 校验 `Authorization: Bearer <token>`；探活可能不带 token 调 `/v1/health`，所以 health 可不鉴权
5. 实现所声明能力的端点
6. 需要接收用户粘贴的链接时，在 manifest 声明 `url_patterns`
7. 使用协议约定的 JSON 错误格式和 HTTP 状态码
8. 可选：提供自己的设置页并声明 `settings_url`

## 3. Manifest

```json
{
  "api_version": 1,
  "id": "my_source",
  "label": "My Source",
  "prefix": "ms",
  "aliases": ["mysrc"],
  "capabilities": ["source.search", "source.meta", "source.resolve", "source.stream", "source.thumbnail", "source.stored"],
  "url_patterns": ["example.com", "*.example.net"],
  "settings_url": "/ui"
}
```

规则：

- `id`、`prefix`、所有 alias 在已安装插件中全局唯一
- `prefix` 只能是小写字母数字
- `api_version` 固定为 `1`
- 核心忽略不认识的 capability
- 管理后台填写的插件地址是 `http://主机:端口`，可带路径前缀（如 `https://example.com/mingyu`），**不要包含 `/v1`**；`/v1/...` 路径由核心拼接

## 4. 能力与端点

| 能力 | 请求 | 必需性 | 说明 |
|---|---|---|---|
| `source.search` | `GET /v1/source/search?q=&limit=` | 可搜索源必需 | 返回 `{"tracks":[...]}` |
| `source.meta` | `GET /v1/source/meta?id=` | 播放/链接解析必需 | 返回单个 `Track` |
| `source.resolve` | `GET /v1/source/resolve?id=` | 可播放源必需 | 返回 `{url, headers?, expires_at?}` |
| `source.stream` | `GET /v1/source/stream?id=` | 可选兜底 | 音频字节流，必须支持 `Range` |
| `source.thumbnail` | `GET /v1/source/thumbnail?id=` | 可选 | 图片字节 |
| `source.stored` | `POST /v1/source/stored` | 可选 | 歌曲存入曲库后核心通知；JSON body `{"id":"..."}` |
| `source.lyrics` | `GET /v1/source/lyrics?id=` | 可选 | `{content, format, synced}` |
| `lyrics.search` | `GET /v1/lyrics/search?title=&artist=&album=&duration=&limit=` | 歌词插件必需 | 返回 `{"results":[LyricsResult]}` |
| `lyrics.generate` | `POST /v1/lyrics/generate` | 可选 | multipart：`audio`、`title`、`artist`、`reference?`，返回 `{content, format, synced}` |
| `metadata.search` | `GET /v1/metadata/search?title=&artist=&album=&duration=&limit=` | 元数据插件必需 | 返回 `{"results":[MetadataResult]}` |

一个服务可以同时声明多个能力（例如音源同时提供自带歌词）。核心根据能力和插件列表展示可选来源。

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
- `id` 是不透明字符串，后续 `meta` / `resolve` / `stream` / `thumbnail` 都用它
- 仅链接的源不声明 `source.search`，只声明 `source.meta` + `source.resolve`
  （可选 `source.stream` / `source.thumbnail`）

### source.search

```http
GET /v1/source/search?q=关键词&limit=10
```

返回不超过 `limit` 条，自行过滤无效或重复项。

### source.meta / source.resolve

```http
GET /v1/source/meta?id=track-123
GET /v1/source/resolve?id=track-123
```

resolve 返回：

```json
{
  "url": "https://cdn.example.net/audio.m4a",
  "headers": {"X-Audio-Token": "..."},
  "expires_at": "2026-12-26T12:00:00Z"
}
```

`headers` 会由核心在请求媒体地址时带上；`expires_at`（RFC 3339）用于控制核心缓存时长，省略则用默认短 TTL。

### source.stream

必须支持 `Range` 请求，返回 `200`/`206`/`416`，并带 `Content-Type`、`Content-Length`、`Accept-Ranges`。核心只在 resolve 地址不可直接播放时使用它。

### source.thumbnail

返回图片字节（`image/jpeg`、`image/png` 或 `image/webp`）。

### source.stored

如果插件需要在核心把下载歌曲存入曲库后释放临时资源，可以声明 `source.stored` 并实现：

```http
POST /v1/source/stored
Content-Type: application/json

{"id":"track-123"}
```

核心只在新下载歌曲完成入库索引后尽力调用；非 2xx 或超时不会回滚已入库歌曲，失败后下次请求同一插件时会重试一次，直到成功。

## 5. URL 路由（`url_patterns`）

如果插件支持用户粘贴的链接，在 manifest 中声明 `url_patterns`：

- **主机模式**：`example.com` 匹配 `example.com` 及其所有子域名（`www.example.com`、`m.example.com`）；`*.example.net` 匹配其子域名
- **通用模式**：`*` 匹配任意 `http(s)` URL，优先级低于所有具体主机模式
- 多个插件匹配时，先按具体程度排序，再按音源配置顺序（默认源优先，其余按定义顺序）
- 命中后核心调用 `GET /v1/source/meta?id=<url 编码后的原始 URL>`，返回规范化的 `Track`：
  - 返回的 `id` 可以是规范化后的真实 id（推荐）或原 URL
  - 后续 `resolve` / `stream` / `thumbnail` / 下载都使用返回的 `id`
  - 需要跟随短链重定向或从 URL 提取 ID 的，在插件的 `meta` 内部完成
- 声明 `url_patterns` 的插件必须实现 `source.meta`
- 没有 `url_patterns` 的插件不会收到 URL 路由

核心行为：

- 搜索框粘贴的 URL 会按上述规则优先分发给最具体的插件，找不到时再回退 link-only 插件
- 直链音频（`.mp3`、`.m4a`、`.flac` 等）仍然优先按直链音频处理，不走通用 URL 兜底

## 6. 鉴权、错误与限制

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
| `invalid_request` | 400 | 直接报错 |
| `auth_required` | 401/403 | 提示需要授权/凭据 |
| `not_found` | 404 | 提示或回退 |
| `rate_limited` | 429 | 进入冷却，可带 `retry_after` 秒 |
| `unavailable` | 503 | 临时不可用提示 |
| `unsupported` | 501 | 不支持该能力 |
| `internal` | 500 | 通用失败 |

错误消息里不要泄露凭据、私有地址或完整源响应（核心会把消息展示给用户/管理员）。详细信息只写插件日志。

### 超时与取消

核心会传请求上下文并设能力超时（search/meta/resolve 约 15s，metadata 约 10s，lyrics.generate 最长 10 分钟）。插件要响应请求取消，客户端断开后停止源请求。

### 健康检查

`GET /v1/health` 必须返回 `200` + `{"ok": true}`（可带 `version`）。失败、非 200 或 `{"ok": false}` 会让核心把插件标记为不可用并排除其能力，**不支持自定义健康检查地址**。

## 7. 设置页（可选）

需要自己的管理页时声明 `settings_url`（例如 `"/ui"`）：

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
  capabilities: ['source.search', 'source.meta', 'source.resolve'],
  url_patterns: ['example.com'],
}

const server = createServer(async (req, res) => {
  const method = req.method ?? 'GET'
  const { pathname, searchParams } = requestURL(req)

  if (method === 'GET' && pathname === '/v1/health') {
    return json(res, 200, { ok: true })
  }
  if (!authorized(req)) {
    return fail(res, 401, 'auth_required', 'invalid token')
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
  if (method === 'GET' && pathname === '/v1/source/resolve') {
    const id = searchParams.get('id') ?? ''
    if (!id) return fail(res, 400, 'invalid_request', 'missing id')
    return json(res, 200, {
      url: `https://cdn.example.net/audio/${encodeURIComponent(id)}.m4a`,
      expires_at: new Date(Date.now() + 300_000).toISOString(),
    })
  }

  // Register /v1/source/stream, /v1/source/thumbnail, lyrics and metadata
  // handlers here when the manifest declares those capabilities.
  return fail(res, 404, 'not_found', 'not found')
})

server.listen(port, '127.0.0.1', () => {
  console.log(`plugin listening on http://127.0.0.1:${port}`)
})
```

`source.stream` 要支持流式写出；通过 `url_patterns` 路由时 `?id=` 可能是完整的 URL，注意正确编码和解码。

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
  "http://127.0.0.1:9100/v1/source/resolve?id=track-123"
```

然后打开管理后台 → 系统 → 插件，填写 `http://127.0.0.1:9100` 和 token，确认插件卡片显示正常并展示预期能力标签。如果是音源插件，到「音源」页启用并调整顺序。

## 10. 部署建议

- 一个进程对应一个 manifest（一个 `id`/`prefix`）；多个插件请拆成多个进程或端口
- 插件尽量保持无状态（或只用自己本地数据目录）；核心负责重试和缓存
- 只监听 loopback/内网，不要公网暴露；使用随机长 token 与后台共享
- 日志记录足够排查上下文，但不要记录 token 或用户 cookie
- 健康检查必须实现：所需凭据或授权缺失时可以保持 `/v1/health` 健康，在具体能力端点返回 `auth_required`，核心会显示提示而不是隐藏插件
- 版本兼容：保持 `/v1` 路径不变，新增字段而不是重命名/删除
