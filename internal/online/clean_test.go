package online

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func TestNoteField(t *testing.T) {
	note := "原始标题: 超好聽｜《採紅菱》\n原始艺人: 金曲再現GoldenSong\n原始简介: 首唱: 夏丹、江宏｜翻唱: 金曲再現\n来源: https://www.example.com/watch?v=lhZLArjWd4c"

	cases := map[string]string{
		"原始标题": "超好聽｜《採紅菱》",
		"原始艺人": "金曲再現GoldenSong",
		"原始简介": "首唱: 夏丹、江宏｜翻唱: 金曲再現",
		"来源":   "https://www.example.com/watch?v=lhZLArjWd4c",
		"不存在":  "",
	}
	for label, want := range cases {
		if got := noteField(note, label); got != want {
			t.Errorf("noteField(%q) = %q, want %q", label, got, want)
		}
	}
	if got := noteField("", "原始艺人"); got != "" {
		t.Errorf("noteField on empty note = %q", got)
	}
}

func TestCleanDoneCallbackRunsOnlyAfterWork(t *testing.T) {
	called := make(chan int, 1)
	s := &Service{}
	s.SetCleanDone(func() { called <- 1 })
	if !s.startCleanJob(func(context.Context) (int, error) { return 0, nil }) {
		t.Fatal("job did not start")
	}
	select {
	case <-called:
		t.Fatal("callback ran for a job that cleaned nothing")
	case <-time.After(50 * time.Millisecond):
	}

	if !s.startCleanJob(func(context.Context) (int, error) { return 1, nil }) {
		t.Fatal("job did not start")
	}
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatal("callback did not run after a cleaned track")
	}
}

func TestCleanSettingsAndBaselinePersist(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := &Service{store: st, cleanNotify: make(chan struct{}, 1)}
	ctx := context.Background()

	settings, err := svc.CleanSettings(ctx)
	if err != nil || !settings.AutoNew || settings.BatchSize != 20 {
		t.Fatalf("default settings = %+v, %v", settings, err)
	}
	if err := svc.SaveCleanSettings(ctx, CleanSettings{AutoNew: false}); err != nil {
		t.Fatal(err)
	}
	settings, err = svc.CleanSettings(ctx)
	if err != nil || settings.AutoNew || settings.BatchSize != 20 {
		t.Fatalf("saved settings = %+v, %v", settings, err)
	}
	if err := svc.SaveCleanSettings(ctx, CleanSettings{AutoNew: true, BatchSize: 35}); err != nil {
		t.Fatal(err)
	}
	settings, err = svc.CleanSettings(ctx)
	if err != nil || !settings.AutoNew || settings.BatchSize != 35 {
		t.Fatalf("batch settings = %+v, %v", settings, err)
	}
	if err := svc.SaveCleanSettings(ctx, CleanSettings{AutoNew: true, BatchSize: 999}); err != nil {
		t.Fatal(err)
	}
	settings, err = svc.CleanSettings(ctx)
	if err != nil || settings.BatchSize != 100 {
		t.Fatalf("clamped batch settings = %+v, %v", settings, err)
	}
	if err := svc.SaveCleanSettings(ctx, CleanSettings{AutoNew: true, BatchSize: 3}); err != nil {
		t.Fatal(err)
	}
	settings, err = svc.CleanSettings(ctx)
	if err != nil || settings.BatchSize != 8 {
		t.Fatalf("minimum batch settings = %+v, %v", settings, err)
	}
}
