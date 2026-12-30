package apiv1

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestSongDTOCarriesArtists(t *testing.T) {
	s := &Server{}

	multi := store.Track{
		ID:         "so-1",
		Title:      "Duet",
		ArtistID:   "ar-1",
		ArtistName: "Alice & Bob",
		Artists: []store.ArtistRef{
			{ID: "ar-1", Name: "Alice", Role: "primary"},
			{ID: "ar-2", Name: "Bob", Role: "featured"},
		},
	}
	dto := s.SongDTO(multi, "")
	if len(dto.Artists) != 2 || dto.Artists[0].ID != "ar-1" || dto.Artists[1].Role != "featured" {
		t.Fatalf("SongDTO artists = %+v", dto.Artists)
	}
	if dto.ArtistID != "ar-1" || dto.DisplayArtist != "Alice & Bob" {
		t.Fatalf("legacy fields changed: artistId=%q displayArtist=%q", dto.ArtistID, dto.DisplayArtist)
	}

	fallback := s.SongDTO(store.Track{ID: "so-2", ArtistID: "ar-9", ArtistName: "Solo"}, "")
	if len(fallback.Artists) != 1 || fallback.Artists[0] != (ArtistRef{ID: "ar-9", Name: "Solo", Role: "primary"}) {
		t.Fatalf("fallback artists = %+v", fallback.Artists)
	}

	raw, err := json.Marshal(fallback)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"artists":[{"id":"ar-9","name":"Solo","role":"primary"}]`) {
		t.Fatalf("song JSON missing artists: %s", raw)
	}
}
