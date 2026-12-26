package lyric

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RateLimitError means a provider refused the request because we are sending
// too many. RetryAfter is how long the provider asked us to wait.
type RateLimitError struct {
	Provider   string
	RetryAfter time.Duration
	Err        error
}

func (e *RateLimitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Provider != "" {
		return e.Provider + " 请求被限流"
	}
	return "请求被限流"
}

func (e *RateLimitError) Unwrap() error { return e.Err }

// CoolingError means every enabled provider is cooling down, so the caller
// must wait instead of marking a track as "no lyrics found".
type CoolingError struct {
	Until time.Time
}

func (e *CoolingError) Error() string {
	if e.Until.IsZero() {
		return "歌词源限流中,请稍后再试"
	}
	return "歌词源限流中," + e.Until.Local().Format("15:04") + " 后自动恢复"
}

func absorbRateLimit(err error) (*RateLimitError, bool) {
	var limit *RateLimitError
	if errors.As(err, &limit) {
		return limit, true
	}
	return nil, false
}

func asCooling(err error) (*CoolingError, bool) {
	var cooling *CoolingError
	if errors.As(err, &cooling) {
		return cooling, true
	}
	return nil, false
}

// retryAfter reads the Retry-After header, clamped to a sane range. Providers
// often omit it; fallback is used then.
func retryAfter(resp *http.Response, fallback time.Duration) time.Duration {
	clamp := func(d time.Duration) time.Duration {
		if d < time.Minute {
			return time.Minute
		}
		if d > time.Hour {
			return time.Hour
		}
		return d
	}
	value := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if value != "" {
		if seconds, err := strconv.Atoi(value); err == nil {
			return clamp(time.Duration(seconds) * time.Second)
		}
		if when, err := http.ParseTime(value); err == nil {
			return clamp(time.Until(when))
		}
	}
	if fallback <= 0 {
		fallback = 10 * time.Minute
	}
	return clamp(fallback)
}

// noteCooldown starts (or extends) a provider cooldown.
func (s *Service) noteCooldown(provider string, wait time.Duration) {
	if wait <= 0 {
		wait = 10 * time.Minute
	}
	until := time.Now().Add(wait)
	s.cooldownMu.Lock()
	if existing, ok := s.cooldowns[provider]; ok && existing.After(until) {
		until = existing
	}
	s.cooldowns[provider] = until
	s.cooldownMu.Unlock()
	s.log.Warn("lyrics provider rate limited, cooling down", "provider", provider,
		"for", wait.Round(time.Second).String(), "until", until.Format(time.RFC3339))
}

// coolingUntil reports the remaining cooldown of a provider, if any.
func (s *Service) coolingUntil(provider string) (time.Time, bool) {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	until, ok := s.cooldowns[provider]
	if !ok {
		return time.Time{}, false
	}
	if !until.After(time.Now()) {
		delete(s.cooldowns, provider)
		return time.Time{}, false
	}
	return until, true
}

// cooldownSnapshot returns the active cooldowns for the admin status.
func (s *Service) cooldownSnapshot() map[string]string {
	now := time.Now()
	out := map[string]string{}
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	for provider, until := range s.cooldowns {
		if until.After(now) {
			out[provider] = until.UTC().Format(time.RFC3339)
		} else {
			delete(s.cooldowns, provider)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
