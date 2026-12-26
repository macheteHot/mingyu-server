package apiv1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const testReleaseFeed = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Release notes from mingyu-server</title>
  <entry>
    <title>v1.2.0</title>
    <link rel="alternate" type="text/html" href="https://github.com/macheteHot/mingyu-server/releases/tag/v1.2.0"/>
    <updated>2026-12-27T00:00:00Z</updated>
    <content type="html">&lt;p&gt;New things&lt;/p&gt;</content>
  </entry>
</feed>`

func TestServerInfoUpdateFromGitHubFeed(t *testing.T) {
	env := newTestEnv(t)
	var hits atomic.Int32
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !strings.Contains(r.Header.Get("User-Agent"), "mingyu-server/") {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(testReleaseFeed))
	}))
	defer feed.Close()
	env.srv.update = newUpdateChecker(feed.URL)

	fetch := func() ServerInfo {
		t.Helper()
		rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("server info = %d %s", rec.Code, rec.Body.String())
		}
		var info ServerInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}

	info := fetch()
	if info.Update == nil {
		t.Fatal("update metadata missing")
	}
	if info.Update.LatestVersion != "v1.2.0" || !info.Update.UpdateAvailable ||
		info.Update.ReleaseURL != "https://github.com/macheteHot/mingyu-server/releases/tag/v1.2.0" ||
		info.Update.ReleaseNotes != "<p>New things</p>" || info.Update.PublishedAt != "2026-12-27T00:00:00Z" {
		t.Fatalf("update = %+v", info.Update)
	}
	// The second request uses the cache instead of refetching the feed.
	_ = fetch()
	if hits.Load() != 1 {
		t.Fatalf("feed hits = %d want 1", hits.Load())
	}
}

func TestServerInfoUpdateNoReleasesAndFailure(t *testing.T) {
	env := newTestEnv(t)
	emptyFeed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"></feed>`))
	}))
	env.srv.update = newUpdateChecker(emptyFeed.URL)
	rec := env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info = %d %s", rec.Code, rec.Body.String())
	}
	var info ServerInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Update == nil || info.Update.LatestVersion != "" || info.Update.UpdateAvailable {
		t.Fatalf("empty-feed update = %+v", info.Update)
	}
	emptyFeed.Close()

	env = newTestEnv(t)
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusInternalServerError)
	}))
	defer broken.Close()
	env.srv.update = newUpdateChecker(broken.URL)
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/server/info", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("server info on feed failure = %d %s", rec.Code, rec.Body.String())
	}
	info = ServerInfo{}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Update != nil {
		t.Fatalf("update on feed failure = %+v", info.Update)
	}
}

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v1.0.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"v0.9.9", "1.0.0", false},
		{"v1.2", "1.1.9", true},
		{"1.1.0-beta.1", "1.1.0", false},
		{"V2.0.0", "1.9.9", true},
		{"not-a-version", "1.0.0", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Fatalf("isNewerVersion(%q, %q) = %v want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}
