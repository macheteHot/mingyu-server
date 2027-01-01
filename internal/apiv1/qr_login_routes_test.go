package apiv1

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func qrTicketFromURL(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse qrUrl %q: %v", raw, err)
	}
	if u.Path != "/qr-login" {
		t.Fatalf("qrUrl path = %q want /qr-login", u.Path)
	}
	ticket := u.Query().Get("ticket")
	if len(ticket) < 32 {
		t.Fatalf("qrUrl ticket = %q", ticket)
	}
	return ticket
}

func TestQRLoginRouteRegistry(t *testing.T) {
	routes := qrLoginRoutes()
	if len(routes) != 5 {
		t.Fatalf("qr login routes = %d want 5", len(routes))
	}
	byKey := map[string]RouteSpec{}
	for _, spec := range routes {
		if spec.Tag != TagAuth || spec.Handler == nil || spec.Summary == "" || spec.Description == "" {
			t.Fatalf("incomplete route: %+v", spec)
		}
		if len(spec.ResponseTypes) == 0 {
			t.Fatalf("route %s %s missing responses", spec.Method, spec.Pattern)
		}
		byKey[spec.Method+" "+spec.Pattern] = spec
	}
	for _, key := range []string{
		"POST /api/v1/auth/qr/start",
		"POST /api/v1/auth/qr/scan",
		"POST /api/v1/auth/qr/confirm",
		"GET /api/v1/auth/qr/{id}/events",
		"POST /api/v1/auth/qr/claim",
	} {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing route %s", key)
		}
	}
	if byKey["POST /api/v1/auth/qr/confirm"].Auth != AuthUser {
		t.Fatalf("confirm auth = %q", byKey["POST /api/v1/auth/qr/confirm"].Auth)
	}
	if byKey["POST /api/v1/auth/qr/claim"].Auth != AuthPublic {
		t.Fatalf("claim auth = %q", byKey["POST /api/v1/auth/qr/claim"].Auth)
	}
	all := map[string]bool{}
	for _, spec := range AllRoutes() {
		all[spec.Method+" "+spec.Pattern] = true
	}
	for key := range byKey {
		if !all[key] {
			t.Fatalf("AllRoutes missing %s", key)
		}
	}
}

func TestQRLoginStartScanConfirmStreamAndClaim(t *testing.T) {
	env := newBuiltinTestEnv(t)
	env.srv.cfg.BaseURL = "https://music.example.com/"

	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/start", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}
	var start QRLoginStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	if start.ID == "" || len(start.Secret) < 32 {
		t.Fatalf("start = %+v", start)
	}
	if !strings.HasPrefix(start.QRURL, "https://music.example.com/qr-login?ticket=") {
		t.Fatalf("qrUrl = %q", start.QRURL)
	}
	if strings.Contains(start.QRURL, start.Secret) || strings.Contains(start.QRURL, start.ID) {
		t.Fatalf("qrUrl leaks waiting-device credentials: %q", start.QRURL)
	}
	ticket := qrTicketFromURL(t, start.QRURL)
	expires, err := time.Parse(time.RFC3339, start.ExpiresAt)
	if err != nil {
		t.Fatalf("expiresAt %q: %v", start.ExpiresAt, err)
	}
	if ttl := time.Until(expires); ttl < 110*time.Second || ttl > 125*time.Second {
		t.Fatalf("expiresAt TTL = %s", ttl)
	}

	// Claiming before confirmation is rejected.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/claim",
		QRLoginClaimRequest{ID: start.ID, Secret: start.Secret}, nil)
	if rec.Code != http.StatusConflict || env.decodeError(t, rec).Code != CodeConflict {
		t.Fatalf("early claim = %d %s", rec.Code, rec.Body.String())
	}

	// Invalid tickets and secrets are rejected without leaking details.
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/scan",
		QRLoginScanRequest{Ticket: "not-a-real-ticket"}, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bad ticket scan = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodGet, "/api/v1/auth/qr/"+start.ID+"/events?secret=wrong", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bad secret events = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/confirm",
		QRLoginConfirmRequest{Ticket: ticket}, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth confirm = %d %s", rec.Code, rec.Body.String())
	}

	// Open the SSE stream before scanning so pending -> scanned -> confirmed can
	// be observed in order.
	srv := httptest.NewServer(env.srv.Handler())
	defer srv.Close()
	eventURL := srv.URL + "/api/v1/auth/qr/" + url.PathEscape(start.ID) + "/events?secret=" + url.QueryEscape(start.Secret)
	sseReq, err := http.NewRequest(http.MethodGet, eventURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("events request: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("events status = %d", sseResp.StatusCode)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("events content-type = %q", ct)
	}
	events := make(chan QRLoginStatusResponse, 16)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data: ") {
				var ev QRLoginStatusResponse
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
					events <- ev
				}
			}
		}
		close(events)
	}()
	nextEvent := func() QRLoginStatusResponse {
		t.Helper()
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("SSE stream closed early")
			}
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for SSE event")
		}
		return QRLoginStatusResponse{}
	}
	if ev := nextEvent(); ev.Status != "pending" {
		t.Fatalf("initial SSE status = %+v", ev)
	}

	// Phone scans: ticket becomes scanned and SSE emits it.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/scan",
		QRLoginScanRequest{Ticket: ticket}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan = %d %s", rec.Code, rec.Body.String())
	}
	var scanned QRLoginStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &scanned); err != nil {
		t.Fatal(err)
	}
	if scanned.Status != "scanned" {
		t.Fatalf("scan status = %+v", scanned)
	}
	if ev := nextEvent(); ev.Status != "scanned" {
		t.Fatalf("scanned SSE status = %+v", ev)
	}

	// Phone confirms as the existing user (bearer token here). The session is
	// marked confirmed and SSE emits it.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/confirm",
		QRLoginConfirmRequest{Ticket: ticket}, http.Header{"Authorization": {"Bearer " + env.token}})
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	if ev := nextEvent(); ev.Status != "confirmed" {
		t.Fatalf("confirmed SSE status = %+v", ev)
	}

	// Waiting device claims a new Web session for the confirmed user.
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/claim",
		QRLoginClaimRequest{ID: start.ID, Secret: start.Secret}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	var login LoginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	if login.User.ID != env.user.ID || login.User.Username != "alice" || login.NeedsRebind {
		t.Fatalf("claim profile = %+v", login.User)
	}
	cookie := cookieHeader(rec)
	if cookie == "" {
		t.Fatal("claim did not set a session cookie")
	}
	me := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, http.Header{"Cookie": {cookie}})
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"username":"alice"`) {
		t.Fatalf("me with claimed cookie = %d %s", me.Code, me.Body.String())
	}

	// One-time semantics: claim and confirm both fail after consumption.
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/claim",
		QRLoginClaimRequest{ID: start.ID, Secret: start.Secret}, nil); rec.Code != http.StatusConflict {
		t.Fatalf("reuse claim = %d %s", rec.Code, rec.Body.String())
	}
	if rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/confirm",
		QRLoginConfirmRequest{Ticket: ticket}, http.Header{"Authorization": {"Bearer " + env.token}}); rec.Code != http.StatusConflict {
		t.Fatalf("reuse confirm = %d %s", rec.Code, rec.Body.String())
	}
}

func TestQRLoginWorksInDevMode(t *testing.T) {
	env := newTestEnv(t)

	rec := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/start", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}
	var start QRLoginStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	ticket := qrTicketFromURL(t, start.QRURL)

	// Phone signs in with the existing dev account and confirms.
	login := env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/dev-login",
		DevLoginRequest{Username: "alice"}, nil)
	if login.Code != http.StatusOK {
		t.Fatalf("dev login = %d %s", login.Code, login.Body.String())
	}
	phoneCookie := cookieHeader(login)
	if phoneCookie == "" {
		t.Fatal("dev login did not set cookie")
	}
	phoneHeaders := http.Header{"Cookie": {phoneCookie}}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/scan",
		QRLoginScanRequest{Ticket: ticket}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/confirm",
		QRLoginConfirmRequest{Ticket: ticket}, phoneHeaders)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.requestNoAuth(t, http.MethodPost, "/api/v1/auth/qr/claim",
		QRLoginClaimRequest{ID: start.ID, Secret: start.Secret}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d %s", rec.Code, rec.Body.String())
	}
	desktopCookie := cookieHeader(rec)
	if desktopCookie == "" {
		t.Fatal("claim did not set cookie")
	}
	me := env.requestNoAuth(t, http.MethodGet, "/api/v1/me", nil, http.Header{"Cookie": {desktopCookie}})
	if me.Code != http.StatusOK || !strings.Contains(me.Body.String(), `"username":"alice"`) {
		t.Fatalf("me = %d %s", me.Code, me.Body.String())
	}
}
