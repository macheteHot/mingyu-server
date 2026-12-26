package lyric

import (
	"net/http"
	"testing"
	"time"
)

func TestRetryAfterHeader(t *testing.T) {
	resp := &http.Response{Header: http.Header{"Retry-After": []string{"120"}}}
	if got := retryAfter(resp, time.Minute); got != 2*time.Minute {
		t.Fatalf("seconds form = %v", got)
	}

	resp.Header.Set("Retry-After", "5")
	if got := retryAfter(resp, time.Minute); got != time.Minute {
		t.Fatalf("clamp low = %v", got)
	}

	resp.Header.Set("Retry-After", "7200")
	if got := retryAfter(resp, time.Minute); got != time.Hour {
		t.Fatalf("clamp high = %v", got)
	}

	resp.Header.Set("Retry-After", time.Now().Add(10*time.Minute).UTC().Format(http.TimeFormat))
	if got := retryAfter(resp, time.Minute); got < 9*time.Minute || got > 11*time.Minute {
		t.Fatalf("date form = %v", got)
	}

	resp.Header.Del("Retry-After")
	if got := retryAfter(resp, 5*time.Minute); got != 5*time.Minute {
		t.Fatalf("fallback = %v", got)
	}
}
