package store

import (
	"slices"
	"testing"
)

func TestDeleteTrackCompactsAffectedQueues(t *testing.T) {
	testDeleteTrackQueues(t, newTestStore(t))
}

func testDeleteTrackQueues(t *testing.T, s *Store) {
	ctx := t.Context()
	var lib int
	if err := s.DB().QueryRow(`insert into library (name,root_path) values ('test','/music') returning id`).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	seedAlbum(t, s, "al-a", "Artist A", "A")
	seedTrack(t, s, Track{ID: "x", LibraryID: int(lib), ArtistID: "ar-Artist A", AlbumID: "al-a", Title: "X", FilePath: "x.mp3", DownloadState: "done"})
	cases := []struct {
		user      string
		ids       []string
		index     int
		want      []string
		wantIndex int
		wantMs    int64
	}{
		{"before", []string{"x", "a", "x", "b", "a", "x"}, 4, []string{"a", "b", "a"}, 2, 123},
		{"current", []string{"x", "a", "x", "b"}, 2, []string{"a", "b"}, -1, 0},
		{"after", []string{"a", "x", "b"}, 0, []string{"a", "b"}, 0, 123},
		{"empty", []string{"x", "x"}, 0, nil, -1, 0},
		{"idle", []string{"x", "a"}, -1, []string{"a"}, -1, 123},
		{"unaffected", []string{"a", "a"}, 1, []string{"a", "a"}, 1, 123},
	}
	const prev = "2099-01-01T00:00:00Z"
	for _, tc := range cases {
		seedUser(t, s, tc.user, tc.user)
		if err := s.SaveQueueByIndex(ctx, tc.user, tc.ids, tc.index, 123, "web"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB().Exec(`update play_queue_state set changed_at = ?`, prev); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTrack(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.user, func(t *testing.T) {
			q, err := s.Queue(ctx, tc.user)
			if err != nil {
				t.Fatal(err)
			}
			current := ""
			if tc.wantIndex >= 0 {
				current = tc.want[tc.wantIndex]
			}
			if !slices.Equal(q.IDs, tc.want) || q.Current != current || q.CurrentIndex != tc.wantIndex || q.PositionMs != tc.wantMs || q.ChangedBy != "web" {
				t.Fatalf("queue = %+v, want %+v", q, tc)
			}
			affected := slices.Contains(tc.ids, "x")
			if (affected && q.ChangedAt <= prev) || (!affected && q.ChangedAt != prev) {
				t.Errorf("changed_at = %q, previous = %q", q.ChangedAt, prev)
			}
			var outside int
			if err := s.DB().QueryRow(`select count(*) from play_queue where user_id = ? and (position < 0 or position >= ?)`, tc.user, len(tc.want)).Scan(&outside); err != nil {
				t.Fatal(err)
			}
			if outside != 0 {
				t.Errorf("%d positions outside compact range", outside)
			}
		})
	}
}
