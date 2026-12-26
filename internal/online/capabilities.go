package online

import "time"

// CooldownUntil returns when a source's rate-limit cooldown ends, or the zero
// time when it is not cooling down.
func (s *Service) CooldownUntil(name string) time.Time {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()
	until, ok := s.cooldown[name]
	if !ok || !time.Now().Before(until) {
		return time.Time{}
	}
	return until
}
