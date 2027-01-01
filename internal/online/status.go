package online

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/sourcecfg"
)

// Only these codes and their localised descriptions can reach a player.
// Upstream diagnostics may contain private URLs, file names or credentials.
const (
	loginRequired  = "login"
	limited        = "limited"
	timeout        = "timeout"
	unavailable    = "unavailable"
	metadataFailed = "metadata"
)

var limitCode = regexp.MustCompile(`\b(412|429)\b`)

func failureCode(msg string) string {
	msg = strings.ToLower(msg)
	has := func(markers ...string) bool {
		for _, m := range markers {
			if strings.Contains(msg, m) {
				return true
			}
		}
		return false
	}
	switch {
	case has("invalid_token"):
		return unavailable
	case limitCode.MatchString(msg) || has("rate_limited", "rate limit", "too many requests", "请求过于频繁"):
		return limited
	case has("auth_required", "login_required", "credential_expired", "unauthorized", "forbidden", "authentication required", "http 401", "http 403"):
		return loginRequired
	case has("timed out", "timeout", "deadline exceeded", "超时"):
		return timeout
	case has(errNoMetadata.Error()):
		return metadataFailed
	default:
		return unavailable
	}
}

var errNoMetadata = errors.New("no usable search metadata")

func notice(def sourcecfg.Definition, code string) Track {
	var reason string
	switch code {
	case loginRequired:
		reason = "需要授权，请在插件设置中检查凭据"
	case limited:
		reason = "触发限流，约 90 秒后再试"
	case timeout:
		reason = "连接超时，请检查网络"
	case metadataFailed:
		reason = "未能获取歌曲详情，请稍后重试"
	default:
		code, reason = unavailable, "暂时不可用，请稍后重试"
	}
	t := transientHintTrack(def, reason)
	t.NoticeCode = code
	return t
}

func (s *Service) failureHint(def sourcecfg.Definition, err error) Track {
	code := failureCode(err.Error())
	if code == limited {
		s.setCooldown(def.Name, 90*time.Second)
	}
	return notice(def, code)
}

func (s *Service) withLoginHints(tracks []Track, sources []*Chain) []Track {
	return tracks
}

func (s *Service) SourceStatus(def sourcecfg.Definition, enabled bool) string {
	if !s.Enabled() || !enabled {
		return "已停用"
	}
	if s.cooledDown(def.Name) {
		return "限流冷却中"
	}
	return "正常"
}

func (s *Service) AIEnabled(ctx context.Context) bool { return s.ai != nil && s.ai.Enabled(ctx) }

var _ = time.Second
