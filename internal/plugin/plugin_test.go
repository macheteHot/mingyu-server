package plugin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProtocolErrorFallback(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{403, "", CodeInvalidToken},
		{401, "", CodeAuthRequired},
		{403, `{"error":{"code":"auth_required"}}`, CodeAuthRequired},
		{401, `{"error":{"code":"invalid_token"}}`, CodeInvalidToken},
		{416, "", CodeInvalidRequest},
	} {
		err := decodeError(&http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))})
		if pe, ok := AsError(err); !ok || pe.Code != tc.want {
			t.Errorf("HTTP %d %s: got %v, want %s", tc.status, tc.body, err, tc.want)
		}
	}
}

func TestArtistAvatarRequest(t *testing.T) {
	var gotName, gotAliases, gotAuth, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mingyu/v1/artist/avatar" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotName = r.URL.Query().Get("name")
		gotAliases = r.URL.Query().Get("aliases")
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/mingyu", Token: "secret"}, "")
	resp, err := c.ArtistAvatar(context.Background(), "周杰伦", []string{"Jay Chou", "周董"})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 3 || data[0] != 0xff {
		t.Fatalf("body = %x", data)
	}
	if gotName != "周杰伦" || gotAliases != "Jay Chou,周董" {
		t.Fatalf("query name=%q aliases=%q", gotName, gotAliases)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotAccept != "" {
		t.Fatalf("accept = %q, want empty for image response", gotAccept)
	}
}

func TestArtistAvatarError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{"code": "not_found", "message": "no confident match"},
		})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL}, "")
	_, err := c.ArtistAvatar(context.Background(), "Nobody", nil)
	pe, ok := AsError(err)
	if !ok || pe.Code != "not_found" || pe.StatusCode != http.StatusNotFound {
		t.Fatalf("err = %#v, ok=%v", err, ok)
	}
}
