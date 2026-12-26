# 客户端与 API

Mingyu 客户端仓库与反馈：<https://github.com/macheteHot/mingyu-client>。

Mingyu Server 对外提供以下 HTTP API：

| 接口面 | 状态 | 面向对象 |
|---|---|---|
| `/api/v1/*` | **当前使用** | 第一方 iOS、Android、Web 客户端及脚本，包括 `GET /api/v1/stats` 外部看板接口。纯 JSON、标准 HTTP 状态码、签名媒体 URL。完整契约见 [api-v1.md](api-v1.md)，内置 API 文档 `/api/docs/`，规范文件 [openapi.yaml](openapi.yaml) |
| `/api/admin/*` | Web 管理后台 API | 内置 Web 管理页使用：管理概览、AI/刮削、歌词管理、音源与插件、用户与令牌、曲库扫描/维护/封面、下载面板等。面向用户的页面使用 `/api/v1` |


## 第一方 API v1（`/api/v1`）

完整契约、端点索引、数据模型与错误表见 [api-v1.md](api-v1.md)。该文档、
`docs/openapi.yaml` 与 `internal/apidocs/openapi.json` 由路由元数据生成（`make docs` 生成，
`make docs-check` 校验），不要手工编辑。要点：

- **客户端接入**：在「个人信息」创建令牌（明文只显示一次，丢失后撤销重建）。调用 `/api/v1/*`
  时使用 `Authorization: Bearer <token>` 或 `X-API-Key: <token>`；同源 Web 会话使用
  `oms_session` cookie。服务器地址加 `/api/v1` 即 API 根路径
- **Web SPA**：Web 页面全部使用 `/api/v1`，包括登录启动、开发登录/登出、头像、令牌、
  播放流、封面、播放事件、歌词、首页/收听统计、曲库浏览、播放器队列、搜索、私人 FM、
  歌单、智能歌单与收藏
- **认证**：Bearer/API Key 用于原生客户端与脚本；同源 `oms_session` 用于 Web。
  内置模式为零密码：`/api/v1/server/info` 返回认证模式与 Passkey/TOTP/恢复码/邀请能力；
  注册为邀请制，登录支持 Passkey、TOTP 与恢复码。安全设置位于 `/api/v1/me/*`
- **Web → App 登录**：Web 首页展示二维码与打开按钮（`mingyu://login?...`），通过
  `POST /api/v1/auth/app-handoff` 创建一次性码，App 使用
  `POST /api/v1/auth/app-handoff/exchange` 换取长期客户端令牌（120 秒有效，仅可使用一次）
- **媒体**：`GET /api/v1/songs/{id}/playback?quality=...` 返回实际播放决策；
  stream/download 支持签名媒体 URL
- **搜索与来源**：`GET /api/v1/search/sources` 返回启用的插件音源及能力/状态；
  `GET /api/v1/search?source=...` 支持 `auto`、`local`、`all` 或已配置的插件来源名/前缀/别名。
  来源、歌词与元数据由自有插件提供，协议见 [plugin-protocol.zh-CN.md](plugin-protocol.zh-CN.md)

## 管理员补充接口

Web 管理后台使用 `/api/admin/*`，包含额外的管理操作（曲库扫描与维护、AI 模型配置、歌词管理、
插件管理、用户与客户端令牌管理等）。这些接口随内置 Web 应用演进而非独立公开契约；脚本与
第三方客户端应使用 `/api/v1/*`。
