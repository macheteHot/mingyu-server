package scanner

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchLibraryDebouncesAudioChanges(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	triggers := make(chan struct{}, 8)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		_ = watchLibrary(ctx, root, 120*time.Millisecond, 50*time.Millisecond, log, func() bool {
			triggers <- struct{}{}
			return true
		})
	}()
	time.Sleep(150 * time.Millisecond)

	for _, name := range []string{"a.flac", "b.mp3", "c.lrc"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-triggers:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a scan trigger after library changes")
	}
	select {
	case <-triggers:
		t.Fatal("changes within the debounce window should produce a single scan")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestWatchLibraryIgnoresUnrelatedAndHiddenFiles(t *testing.T) {
	root := t.TempDir()
	incoming := filepath.Join(root, ".incoming", "ex-1")
	if err := os.MkdirAll(incoming, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	triggers := make(chan struct{}, 8)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		_ = watchLibrary(ctx, root, 80*time.Millisecond, 50*time.Millisecond, log, func() bool {
			triggers <- struct{}{}
			return true
		})
	}()
	time.Sleep(150 * time.Millisecond)

	_ = os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".DS_Store"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(incoming, "staged.m4a"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "partial.flac.tmp"), []byte("x"), 0o644)

	select {
	case <-triggers:
		t.Fatal("unrelated or hidden changes should not trigger a scan")
	case <-time.After(350 * time.Millisecond):
	}
}

func TestWatchLibraryAddsNewSubdirectories(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	triggers := make(chan struct{}, 8)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		_ = watchLibrary(ctx, root, 80*time.Millisecond, 50*time.Millisecond, log, func() bool {
			triggers <- struct{}{}
			return true
		})
	}()
	time.Sleep(150 * time.Millisecond)

	album := filepath.Join(root, "Artist", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	select {
	case <-triggers:
	case <-time.After(2 * time.Second):
		t.Fatal("creating a directory should trigger a scan")
	}
	// Let the watcher settle and register the new directory before writing.
	time.Sleep(150 * time.Millisecond)

	if err := os.WriteFile(filepath.Join(album, "01 Song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-triggers:
	case <-time.After(2 * time.Second):
		t.Fatal("file created in a new subdirectory should trigger a scan")
	}
}
