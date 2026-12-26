package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUsersAdminAndDelete(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)

	alice, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatalf("alice: %v", err)
	}
	bob, err := st.EnsureDevUser(ctx, "bob")
	if err != nil {
		t.Fatalf("bob: %v", err)
	}
	if !alice.IsAdmin || bob.IsAdmin {
		t.Fatalf("first user should be the only admin: %+v %+v", alice, bob)
	}
	users, err := st.Users(ctx)
	if err != nil || len(users) != 2 || users[0].ID != alice.ID {
		t.Fatalf("users = %+v, %v", users, err)
	}
	if n, _ := st.CountAdmins(ctx); n != 1 {
		t.Fatalf("admins = %d", n)
	}

	if err := st.SetUserAdmin(ctx, bob.ID, true); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if n, _ := st.CountAdmins(ctx); n != 2 {
		t.Fatalf("admins after promote = %d", n)
	}
	if err := st.SetUserAdmin(ctx, bob.ID, false); err != nil {
		t.Fatalf("demote: %v", err)
	}
	if n, _ := st.CountAdmins(ctx); n != 1 {
		t.Fatalf("admins after demote = %d", n)
	}

	for _, uid := range []string{alice.ID, bob.ID} {
		if _, err := st.RecordPlaybackEvent(ctx, uid, "event", "song", false, time.Now(), 100); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteUser(ctx, bob.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for uid, want := range map[string]int{alice.ID: 1, bob.ID: 0} {
		if got, err := st.CountPlaybackEvents(ctx, uid); err != nil || got != want {
			t.Fatalf("events after delete for %s = %d, %v; want %d", uid, got, err, want)
		}
	}
	if _, err := st.UserByID(ctx, bob.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted user = %v", err)
	}
	if err := st.DeleteUser(ctx, bob.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
}
