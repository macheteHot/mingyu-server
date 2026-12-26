package lyric

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSimplifyLyricWrites(t *testing.T) {
	s, st, root, id := newTestService(t)
	ctx := t.Context()
	path := filepath.Join(root, "Artist", "Album", "01 Title.lrc")
	raw := "[1000,800](1000,300,0)聽(1300,500,0)風"
	if err := s.ApplyText(ctx, id, raw, "lrclib", ""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if i == 1 {
			if err := os.WriteFile(path, []byte("[00:01.000]聽風\n[00:01.000]Listen\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.ImportSidecar(ctx, id, filepath.Join(root, "Artist", "Album", "01 Title.m4a")); !ok || err != nil {
				t.Fatal(err)
			}
		}
		l, err := st.Lyric(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "[00:01.000]听风\n"
		if string(data) != want || l.Content != want {
			t.Fatalf("disk=%q db=%q", data, l.Content)
		}
		if i == 1 {
			tr, err := st.LyricTranslation(ctx, id, LangEnglish)
			if err != nil || tr == nil || tr.Content != "[00:01.000]Listen\n" {
				t.Fatalf("translation layer = %+v, %v", tr, err)
			}
		}
		w := DecodeWords(l.WordTiming)
		if len(w) != 1 || len(w[0].Words) != 2 || w[0].Words[1].Text != "风" || w[0].Words[1].End != 1800 {
			t.Fatalf("words: %+v", w)
		}
	}
}

func TestSimplifyMixedLyrics(t *testing.T) {
	raw := "[ar:張學友]\r\n[00:01.20]風が吹くたびに思い出す\r\n[00:01.20]每當風吹起\r\n[00:03.50]It's you!\r\n"
	want := "[ar:張學友]\r\n[00:01.20]風が吹くたびに思い出す\r\n[00:01.20]每当风吹起\r\n[00:03.50]It's you!\r\n"
	if got := SimplifyLRC(raw); got != want || SimplifyLRC(got) != got {
		t.Fatalf("got %q", got)
	}
}
