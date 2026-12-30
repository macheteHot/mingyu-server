package web

import (
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestWebSongDTOsCarryArtists(t *testing.T) {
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
	if got := s.browseSong(multi).Artists; len(got) != 2 || got[1].Name != "Bob" {
		t.Fatalf("browseSong artists = %+v", got)
	}
	if got := s.localPlayerSong(multi).Artists; len(got) != 2 || got[0].ID != "ar-1" {
		t.Fatalf("localPlayerSong artists = %+v", got)
	}

	fallback := store.Track{ID: "so-2", ArtistID: "ar-9", ArtistName: "Solo"}
	if got := s.browseSong(fallback).Artists; len(got) != 1 || got[0] != (store.ArtistRef{ID: "ar-9", Name: "Solo", Role: "primary"}) {
		t.Fatalf("browseSong fallback artists = %+v", got)
	}
	if got := s.localPlayerSong(fallback).Artists; len(got) != 1 || got[0].Role != "primary" {
		t.Fatalf("localPlayerSong fallback artists = %+v", got)
	}
}
