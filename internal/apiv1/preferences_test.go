package apiv1

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestUserPreferencesAndFMRecommendationPermission(t *testing.T) {
	env := newTestEnv(t)
	ctx := t.Context()

	// New accounts start without AI recommendation permission or song caching.
	rec := env.request(t, http.MethodGet, "/api/v1/fm", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("FM GET = %d %s", rec.Code, rec.Body.String())
	}
	var mix FMMixResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &mix); err != nil {
		t.Fatal(err)
	}
	if mix.Discover || mix.AIRecommendationEnabled || mix.CacheSongs {
		t.Fatalf("default mix flags = %+v", mix)
	}

	rec = env.request(t, http.MethodPost, "/api/v1/fm", map[string]any{"discover": true}, nil)
	if rec.Code != http.StatusForbidden || env.decodeError(t, rec).Code != CodeForbidden {
		t.Fatalf("discover without permission = %d %s", rec.Code, rec.Body.String())
	}
	stored, err := env.store.FMMix(ctx, env.user.ID)
	if err != nil || stored.Discover {
		t.Fatalf("discover persisted without permission: %+v %v", stored, err)
	}

	// Admin enables AI recommendations for the account, then the user can turn
	// AI discovery on.
	if err := env.store.SetUserAIRecommendation(ctx, env.user.ID, true); err != nil {
		t.Fatal(err)
	}
	rec = env.request(t, http.MethodPost, "/api/v1/fm", map[string]any{"discover": true}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("discover with permission = %d %s", rec.Code, rec.Body.String())
	}
	waitFMRefreshDone(t, env, env.user.ID)
	stored, err = env.store.FMMix(ctx, env.user.ID)
	if err != nil || !stored.Discover {
		t.Fatalf("discover not persisted: %+v %v", stored, err)
	}

	// The preference endpoint toggles song caching and returns the profile.
	rec = env.request(t, http.MethodPatch, "/api/v1/me/preferences", UpdatePreferencesRequest{}, nil)
	if rec.Code != http.StatusBadRequest || env.decodeError(t, rec).Code != CodeBadRequest {
		t.Fatalf("missing preference = %d %s", rec.Code, rec.Body.String())
	}
	rec = env.request(t, http.MethodPatch, "/api/v1/me/preferences", map[string]any{"cacheSongs": true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("enable cache = %d %s", rec.Code, rec.Body.String())
	}
	var profile UserProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil {
		t.Fatal(err)
	}
	if !profile.CacheSongs || !profile.AIRecommendationEnabled {
		t.Fatalf("profile preferences = %+v", profile)
	}
	updated, err := env.store.UserByID(ctx, env.user.ID)
	if err != nil || !updated.CacheSongs {
		t.Fatalf("stored cache preference = %+v %v", updated, err)
	}
	rec = env.request(t, http.MethodGet, "/api/v1/me", nil, nil)
	if rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("GET me = %d %s", rec.Code, rec.Body.String())
	}
	profile = UserProfile{}
	if err := json.Unmarshal(rec.Body.Bytes(), &profile); err != nil || !profile.CacheSongs {
		t.Fatalf("GET me preferences = %+v %v", profile, err)
	}
}
