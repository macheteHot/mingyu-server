package store

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppHandoffCodeSingleUseAndExpiry(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	hash := "hash-one"
	if err := st.CreateAppHandoffCode(ctx, hash, user.ID, "Mingyu iOS", time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	row, err := st.ConsumeAppHandoffCode(ctx, hash, time.Now().UnixMilli())
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if row.UserID != user.ID || row.Name != "Mingyu iOS" {
		t.Fatalf("row = %+v", row)
	}
	if _, err := st.ConsumeAppHandoffCode(ctx, hash, time.Now().UnixMilli()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second consume err = %v, want ErrNotFound", err)
	}

	expired := "hash-expired"
	if err := st.CreateAppHandoffCode(ctx, expired, user.ID, "old", time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ConsumeAppHandoffCode(ctx, expired, time.Now().Add(2*time.Minute).UnixMilli()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired consume err = %v, want ErrNotFound", err)
	}
}

func TestAppHandoffCodeConcurrentConsumeOnce(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	user, err := st.EnsureDevUser(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	hash := "hash-concurrent"
	if err := st.CreateAppHandoffCode(ctx, hash, user.ID, "Mingyu iOS", time.Now().Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.ConsumeAppHandoffCode(ctx, hash, time.Now().UnixMilli()); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, ErrNotFound) {
				t.Errorf("consume err = %v", err)
			}
		}()
	}
	wg.Wait()
	if got := successes.Load(); got != 1 {
		t.Fatalf("successful consumes = %d, want 1", got)
	}
}
