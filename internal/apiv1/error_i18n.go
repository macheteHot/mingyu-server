package apiv1

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Error message localization for /api/v1.
//
// Canonical messages in handler code are English. Each additional UI language
// is a map from the canonical English message to that language. The request
// language comes from the Accept-Language header (the Web SPA sends the
// language recorded in its UI preference; native clients send the language
// stored in their settings). Unsupported or missing headers fall back to
// English. To add a language later:
//  1. add its base language code to matchErrorLanguage and splitSupportedLanguages
//  2. register its message catalog in errorMessageCatalogs.

// errorLanguage is the base language code used for API error messages.
const defaultErrorLanguage = "en"

// errorMessageCatalogs maps a base language code to its canonical->localized
// message table. English needs no table because handler messages are canonical.
var errorMessageCatalogs = map[string]map[string]string{
	"zh": errorMessagesZH,
}

// errorMessageAliases normalizes legacy/internal message strings that do not
// originate from a literal handler writeError call (for example errors returned
// by lower-level packages).
var errorMessageAliases = map[string]string{
	"没有歌词":                      "Lyrics not found",
	"歌词没有时间轴":                   "Lyrics have no timestamps",
	"偏移超出范围":                    "Offset out of range",
	"Failed to encode response": "Failed to encode response",
}

// errorMessagePrefixes localizes dynamic messages with a fixed prefix.
var errorMessagePrefixes = []struct {
	canonical string
	zh        string
}{
	{"Unknown search source: ", "未知的搜索源: "},
	{"Unknown search type: ", "未知的搜索类型: "},
}

// errorLanguageWriter carries the negotiated error language through the
// request so writeError can localize messages without changing every handler
// signature. Unwrap keeps http.ResponseController features working.
type errorLanguageWriter struct {
	http.ResponseWriter
	language string
}

func (w *errorLanguageWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *errorLanguageWriter) errorLanguage() string { return w.language }

func withErrorLanguage(w http.ResponseWriter, r *http.Request) http.ResponseWriter {
	return &errorLanguageWriter{ResponseWriter: w, language: negotiateErrorLanguage(r.Header.Get("Accept-Language"))}
}

func errorLanguageOf(w http.ResponseWriter) string {
	if w == nil {
		return defaultErrorLanguage
	}
	if lw, ok := w.(interface{ errorLanguage() string }); ok {
		if lang := lw.errorLanguage(); lang != "" {
			return lang
		}
	}
	return defaultErrorLanguage
}

type languagePreference struct {
	lang  string
	q     float64
	order int
}

// negotiateErrorLanguage picks the highest-weighted supported base language
// from an Accept-Language header. Unsupported tags are skipped; no header or no
// supported tag falls back to English.
func negotiateErrorLanguage(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return defaultErrorLanguage
	}
	var prefs []languagePreference
	for i, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tag, params, _ := strings.Cut(part, ";")
		q := 1.0
		if strings.TrimSpace(params) != "" {
			for _, param := range strings.Split(params, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
				if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
					continue
				}
				if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		lang := matchErrorLanguage(tag)
		if lang == "" {
			continue
		}
		prefs = append(prefs, languagePreference{lang: lang, q: q, order: i})
	}
	if len(prefs) == 0 {
		return defaultErrorLanguage
	}
	sort.SliceStable(prefs, func(i, j int) bool {
		if prefs[i].q != prefs[j].q {
			return prefs[i].q > prefs[j].q
		}
		return prefs[i].order < prefs[j].order
	})
	return prefs[0].lang
}

// matchErrorLanguage maps an Accept-Language tag to a supported base language.
// Region/script subtags are ignored (zh-CN, zh-Hans and zh-TW all map to zh).
func matchErrorLanguage(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(tag, "_", "-")))
	if tag == "" || tag == "*" {
		return ""
	}
	base, _, _ := strings.Cut(tag, "-")
	switch base {
	case "zh":
		return "zh"
	case "en":
		return "en"
	default:
		return ""
	}
}

func localizeErrorMessage(language, message string) string {
	if canonical, ok := errorMessageAliases[message]; ok {
		message = canonical
	}
	if language == "" || language == defaultErrorLanguage {
		return message
	}
	catalog := errorMessageCatalogs[language]
	if catalog == nil {
		return message
	}
	if translated, ok := catalog[message]; ok {
		return translated
	}
	if language == "zh" {
		for _, prefix := range errorMessagePrefixes {
			if strings.HasPrefix(message, prefix.canonical) {
				return prefix.zh + strings.TrimPrefix(message, prefix.canonical)
			}
		}
	}
	return message
}

// errorMessagesZH is the Simplified Chinese catalog keyed by canonical English
// handler messages.
var errorMessagesZH = map[string]string{
	"A Web login session is required to manage credentials": "需要 Web 登录会话才能管理登录凭证",
	"A smart playlist with this name already exists":        "已存在同名智能歌单",
	"Administrator login is disabled in demo mode":          "演示模式下禁止管理员登录",
	"Album not found":                                           "专辑不存在",
	"Artist not found":                                          "歌手不存在",
	"Auth service unavailable":                                  "认证服务不可用",
	"Avatar must be a JPEG image up to 8 MiB":                   "头像必须是最大 8 MiB 的 JPEG 图片",
	"Avatar not found":                                          "头像不存在",
	"Bind a new Passkey or TOTP first":                          "请先绑定新的 Passkey 或 TOTP",
	"Built-in auth is disabled":                                 "内置认证未启用",
	"Cannot load live listeners":                                "无法读取正在收听的用户",
	"Cannot load statistics":                                    "无法加载统计数据",
	"Cannot play track":                                         "无法播放歌曲",
	"Could not complete rebind":                                 "完成重新绑定失败",
	"Could not complete QR login":                               "无法完成扫码登录",
	"Could not confirm QR login":                                "确认扫码登录失败",
	"Could not create handoff code":                             "无法生成 App 登录交接码",
	"Could not start QR login":                                  "无法生成扫码登录二维码",
	"Could not create lyric request":                            "无法创建高精度歌词请求",
	"Could not create playlist":                                 "无法创建歌单",
	"Could not create session":                                  "无法创建会话",
	"Could not create smart playlist":                           "无法创建智能歌单",
	"Could not create token":                                    "无法创建令牌",
	"Could not delete Passkey":                                  "删除 Passkey 失败",
	"Could not delete smart playlist":                           "无法删除智能歌单",
	"Could not delete token":                                    "无法删除令牌",
	"Could not disable TOTP":                                    "关闭 TOTP 失败",
	"Could not enable TOTP":                                     "启用 TOTP 失败",
	"Could not exchange handoff code":                           "无法兑换 App 登录交接码",
	"Could not list playlists":                                  "无法读取歌单列表",
	"Could not list smart playlists":                            "无法读取智能歌单列表",
	"Could not list tokens":                                     "无法读取令牌列表",
	"Could not load favorites":                                  "无法读取收藏",
	"Could not load frequent artists":                           "无法读取常听歌手",
	"Could not load listening songs":                            "无法读取收听记录",
	"Could not load listening stats":                            "无法读取收听统计",
	"Could not load lyric request":                              "无法读取歌词请求状态",
	"Could not save song report":                                "无法保存歌曲错误上报",
	"Could not load lyrics":                                     "无法读取歌词",
	"Could not search lyrics":                                   "无法搜索歌词",
	"Lyrics providers are cooling down, please try again later": "歌词源限流中，请稍后再试",
	"Could not load security settings":                          "无法读取安全设置",
	"Could not load sessions":                                   "无法读取会话列表",
	"Could not load starred state":                              "无法读取收藏状态",
	"Could not read FM annotations or library tracks":           "无法读取 FM 标注或曲库歌曲",
	"Could not read FM recommendation log":                      "无法读取 FM 推荐日志",
	"Could not read FM recommendations":                         "无法读取 FM 推荐",
	"Could not read avatar file":                                "无法读取头像文件",
	"Could not read cover file":                                 "无法读取封面文件",
	"Could not read playlist":                                   "无法读取歌单",
	"Could not read radio station tracks":                       "无法读取电台歌曲",
	"Could not read smart playlist":                             "无法读取智能歌单",
	"Could not record play":                                     "无法记录播放",
	"Could not regenerate recovery codes":                       "重新生成恢复码失败",
	"Could not remove avatar":                                   "无法移除头像",
	"Could not remove playlist cover":                           "无法移除歌单封面",
	"Could not resolve shared songs":                            "无法解析分享的歌曲",
	"Could not revoke other sessions":                           "撤销其他会话失败",
	"Could not revoke session":                                  "撤销会话失败",
	"Could not revoke token":                                    "无法撤销令牌",
	"Could not save lyric offset":                               "无法保存歌词偏移",
	"Could not sign in":                                         "无法登录",
	"Could not start Passkey binding":                           "无法开始绑定 Passkey",
	"Could not start Passkey login":                             "无法开始 Passkey 登录",
	"Could not start TOTP binding":                              "无法开始绑定 TOTP",
	"Could not start registration":                              "无法开始注册",
	"Could not store avatar":                                    "无法保存头像",
	"Could not store now-playing state":                         "无法保存正在播放状态",
	"Could not store playlist cover":                            "无法保存歌单封面",
	"Could not update song favorite":                            "无法更新歌曲收藏",
	"Could not update playlist":                                 "无法更新歌单",
	"Cover must be a JPEG up to 8 MiB":                          "封面必须是最大 8 MiB 的 JPEG 图片",
	"Cover not found":                                           "封面不存在",
	"Cover storage unavailable":                                 "封面存储不可用",
	"Cross-site request rejected for session authentication":    "会话认证拒绝跨站请求",
	"Current authentication is not a revocable API token":       "当前认证方式不是可撤销的 API 令牌",
	"Demo login is disabled":                                    "演示登录未启用",
	"Dev login is disabled":                                     "开发模式登录未启用",
	"Duplicate song id":                                         "歌曲重复或已在歌单中",
	"Song is already in the playlist or duplicated":             "歌曲已在歌单中或重复",
	"Endpoint not found":                                        "接口不存在",
	"Failed to count albums":                                    "无法统计专辑数量",
	"Failed to count artists":                                   "无法统计歌手数量",
	"Failed to count songs":                                     "无法统计歌曲数量",
	"Failed to encode response":                                 "响应编码失败",
	"Failed to list album songs":                                "无法读取专辑歌曲",
	"Failed to list albums":                                     "无法读取专辑列表",
	"Failed to list artist albums":                              "无法读取歌手专辑",
	"Failed to list artists":                                    "无法读取歌手列表",
	"Failed to list genres":                                     "无法读取曲风列表",
	"Failed to list radio stations":                             "无法读取电台列表",
	"Failed to list random songs":                               "无法读取随机歌曲",
	"Failed to list similar artists":                            "无法读取相似歌手",
	"Failed to list similar songs":                              "无法读取相似歌曲",
	"Failed to list songs":                                      "无法读取歌曲列表",
	"Failed to list top songs":                                  "无法读取热门歌曲",
	"Failed to load album":                                      "无法加载专辑",
	"Failed to load artist":                                     "无法加载歌手",
	"Failed to load radio station tracks":                       "无法加载电台歌曲",
	"Failed to load song":                                       "无法加载歌曲",
	"Failed to read player queue":                               "无法读取播放队列",
	"Favorite item id is required":                              "缺少收藏项目 ID",
	"Favorite target not found":                                 "收藏目标不存在",
	"FM operation failed; check sources and disk space":         "FM 操作失败，请检查音源和磁盘空间",
	"FM recommendation log not found or expired":                "FM 推荐日志不存在或已过期",
	"FM recommendations are already updating; try again later":  "FM 推荐正在更新，请稍后再试",
	"FM service unavailable":                                    "FM 服务不可用",
	"Incorrect code":                                            "验证码不正确",
	"Incorrect username or code":                                "用户名或验证码错误",
	"Incorrect username or recovery code":                       "用户名或恢复码错误",
	"Invalid FM operation":                                      "无效的 FM 操作",
	"Invalid If-Match header":                                   "If-Match 请求头无效",
	"Invalid JSON body":                                         "请求 JSON 格式错误",
	"Invalid avatar upload (multipart JPEG up to 8 MiB)":        "头像上传格式错误（需为最大 8 MiB 的 multipart JPEG）",
	"Invalid cover id":                                          "封面 ID 无效",
	"Invalid cover upload":                                      "封面上传格式错误",
	"Invalid cursor parameter":                                  "cursor 参数无效",
	"Invalid favorite type; expected songs, albums or artists":  "收藏类型无效，应为 songs、albums 或 artists",
	"Invalid listening kind; expected history, favorites, frequent, radio, unplayed or new": "收听类型无效，应为 history、favorites、frequent、radio、unplayed 或 new",
	"Invalid or expired app handoff code":                                                   "App 登录交接码无效或已过期",
	"Invalid or expired signed media URL":                                                   "签名媒体 URL 无效或已过期",
	"Invalid playlist entry id":                                                             "歌单条目 ID 无效",
	"Invalid playlist ordering":                                                             "歌单排序无效",
	"Invalid quality tier":                                                                  "音质档位无效",
	"Invalid request parameters":                                                            "请求参数不正确",
	"Invalid seed parameter":                                                                "seed 参数无效",
	"Invalid smart playlist rules":                                                          "智能歌单规则无效",
	"Invalid sort parameter":                                                                "排序参数无效",
	"Invalid track path":                                                                    "歌曲路径无效",
	"Invalid username format":                                                               "用户名格式不正确",
	"Invalid username or password":                                                          "用户名或密码错误",
	"Invite code is invalid or expired":                                                     "邀请码无效或已过期",
	"Lyrics have no timestamps":                                                             "歌词没有时间轴",
	"Lyrics not found":                                                                      "歌词不存在",
	"Lyrics service unavailable":                                                            "歌词服务不可用",
	"Manual lyrics are authoritative; no high-precision request is needed":                  "人工歌词为权威版本，无需请求高精度歌词",
	"Missing avatar file":                                                                   "缺少头像文件",
	"Missing cover file":                                                                    "缺少封面文件",
	"Missing or invalid bearer token":                                                       "登录凭证缺失或无效",
	"No playable songs found":                                                               "没有找到可播放的歌曲",
	"No resolvable link found":                                                              "没有找到可解析的链接",
	"Offset out of range":                                                                   "偏移超出范围",
	"Source resolution is disabled":                                                         "音源解析未启用",
	"Sources are disabled":                                                                  "音源未启用",
	"Passkey binding failed":                                                                "绑定 Passkey 失败",
	"Passkey is not enabled":                                                                "Passkey 未启用",
	"Passkey login failed":                                                                  "Passkey 登录失败",
	"Passkey verification failed":                                                           "Passkey 验证失败",
	"Playback event store unavailable":                                                      "播放事件存储不可用",
	"QR code has already been used":                                                         "二维码已被使用",
	"QR code has not been confirmed yet":                                                    "二维码尚未确认",
	"QR code is invalid or expired":                                                         "二维码无效或已过期",
	"QR login service unavailable":                                                          "扫码登录服务不可用",
	"Playlist entry not found":                                                              "歌单条目不存在",
	"Playlist name is required":                                                             "歌单名称不能为空",
	"Playlist not found":                                                                    "歌单不存在",
	"Playlist revision does not match If-Match":                                             "歌单版本与 If-Match 不匹配",
	"Please finish rebinding security credentials first":                                    "请先完成安全凭证重新绑定",
	"Record not found":                                                                      "记录不存在",
	"Recovery code login failed":                                                            "恢复码登录失败",
	"Registration failed":                                                                   "注册失败",
	"Search failed":                                                                         "搜索失败",
	"Share resolution timed out":                                                            "分享链接解析超时",
	"Smart playlist name is required and must be at most 512 characters":                    "智能歌单名称不能为空且不能超过 512 个字符",
	"Smart playlist not found":                                                              "智能歌单不存在",
	"Song id is required":                                                                   "缺少歌曲 ID",
	"Song not found":                                                                        "歌曲不存在",
	"instrumental is required (true/false)":                                                 "缺少 instrumental 参数（true/false）",
	"Could not save instrumental vote":                                                      "无法保存纯音乐投票",
	"Temporary songs cannot request high-precision lyrics; save the song to the library first": "临时歌曲不能请求高精度歌词，请先加入收藏或播放列表",
	"Station not found": "电台不存在",
	"Store unavailable": "存储服务不可用",
	"TOTP login failed": "TOTP 登录失败",
	"This is the last credential; bind another credential or regenerate recovery codes first": "这是最后一个登录凭证，请先绑定其他凭证或重新生成恢复码",
	"This link cannot be resolved":                         "无法解析此链接",
	"This link is not allowed":                             "不允许解析此链接",
	"This verification method is already enabled":          "该验证方式已启用",
	"Token is no longer valid":                             "令牌已失效",
	"Token not found":                                      "令牌不存在",
	"Too many attempts, please try again later":            "尝试过于频繁，请稍后再试",
	"Track file is not available":                          "歌曲文件不可用",
	"Track file not found":                                 "歌曲文件不存在",
	"Transcode failed":                                     "转码失败",
	"Transcoding is unavailable":                           "转码服务不可用",
	"Unknown kind parameter":                               "未知的 kind 参数",
	"Unknown search source: ":                              "未知的搜索源: ",
	"Unknown search type: ":                                "未知的搜索类型: ",
	"Unknown song id":                                      "未知的歌曲 ID",
	"Unsupported media kind":                               "不支持的媒体类型",
	"User not found or has no Passkey bound":               "用户不存在或未绑定 Passkey",
	"Username is already taken":                            "用户名已被占用",
	"Verification expired or is invalid, please try again": "验证已过期或无效，请重试",
	"Verification failed, please try again":                "验证失败，请重试",
	"Web session required":                                 "需要 Web 会话",
	"client must not exceed 120 characters":                "client 不能超过 120 个字符",
	"code is required":                                     "缺少 code",
	"date range must not exceed 366 days":                  "日期范围不能超过 366 天",
	"eventId is required":                                  "缺少 eventId",
	"from must be a YYYY-MM-DD date":                       "from 必须是 YYYY-MM-DD 日期",
	"from must not be after to":                            "from 不能晚于 to",
	"id is required":                                       "缺少 id",
	"kind is required":                                     "缺少 kind",
	"limit must be a positive integer":                     "limit 必须是正整数",
	"listenedSec must be a non-negative number":            "listenedSec 必须是非负数",
	"listenedSec must not exceed 86400":                    "listenedSec 不能超过 86400",
	"name is required and must be at most 120 characters":  "name 不能为空且不能超过 120 个字符",
	"name is required and must be at most %d characters":   "name 不能为空且不能超过 %d 个字符",
	"name must be at most 120 characters":                  "name 不能超过 120 个字符",
	"observedVersion is required":                          "缺少 observedVersion",
	"offsetMs is required":                                 "缺少 offsetMs",
	"offsetMs must be between -60000 and 60000":            "offsetMs 必须在 -60000 到 60000 之间",
	"playedAt must be an ISO 8601/RFC 3339 timestamp":      "playedAt 必须是 ISO 8601/RFC 3339 时间戳",
	"position must be top or bottom":                       "position 必须是 top 或 bottom",
	"positionSec must be a non-negative number":            "positionSec 必须是非负数",
	"sessionId must not exceed 128 characters":             "sessionId 不能超过 128 个字符",
	"size must be positive":                                "size 必须大于 0",
	"songId is required":                                   "缺少 songId",
	"songIds is required":                                  "缺少 songIds",
	"state must be playing, paused or stopped":             "state 必须是 playing、paused 或 stopped",
	"to must be a YYYY-MM-DD date":                         "to 必须是 YYYY-MM-DD 日期",
	"url or text is required":                              "缺少 url 或 text",
	"username and password are required":                   "缺少用户名或密码",
	"username is required":                                 "缺少用户名",
}
