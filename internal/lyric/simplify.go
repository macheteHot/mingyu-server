package lyric

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// SimplifyLRC preserves timing, line endings and metadata. For Japanese or
// Korean originals, convert the Chinese layer of timestamp pairs only.
func SimplifyLRC(content string) string {
	lines := strings.Split(content, "\n")
	han, kana, hangul, _ := scriptCounts(content)
	// A few Japanese words in a Chinese song should not exempt every line.
	foreign := kana+hangul >= 8 && (kana+hangul)*5 >= han
	prev := ""
	for i, raw := range lines {
		prefix, text, ok := lineText(raw)
		if !ok {
			continue
		}
		translation := prefix != "" && prefix == prev
		prev = prefix
		han, k, h, _ := scriptCounts(text)
		if han == 0 || k+h > 0 || foreign && !translation {
			continue
		}
		lines[i] = textutil.Simplify(raw)
	}
	return strings.Join(lines, "\n")
}

// Convert complete phrases first, then put each syllable back into its
// original time slot. A changed rune count must not shift later boundaries.
func simplifyWords(content string, words []WordLine) {
	if len(words) == 0 {
		return
	}
	byTime := map[int64]string{}
	for _, line := range Lines(content) {
		if _, ok := byTime[line.Start]; !ok {
			byTime[line.Start] = line.Value
		}
	}
	for _, line := range words {
		var b strings.Builder
		for _, w := range line.Words {
			b.WriteString(w.Text)
		}
		original := b.String()
		target := byTime[line.Start]
		if original == target || target == "" || textutil.Simplify(original) != target {
			continue
		}
		runes := []rune(target)
		pos := 0
		sameLength := len(runes) == utf8.RuneCountInString(original)
		for j := range line.Words {
			w := &line.Words[j]
			if !sameLength {
				w.Text = textutil.Simplify(w.Text)
				continue
			}
			n := utf8.RuneCountInString(w.Text)
			w.Text = string(runes[pos : pos+n])
			pos += n
		}
	}
}

func SimplifyStored(content, timing string) (string, string, error) {
	next := SimplifyLRC(content)
	if timing == "" {
		return next, "", nil
	}
	var words []WordLine
	if err := json.Unmarshal([]byte(timing), &words); err != nil {
		return "", "", err
	}
	before := encodeWords(words)
	simplifyWords(next, words)
	if after := encodeWords(words); after != before {
		return next, after, nil
	}
	return next, timing, nil
}

// Replace a complete sidecar on the same filesystem. Never follow a symlink
// or leave a half-written file if the disk fills up.
func WriteLRC(path, content string) error {
	mode := os.FileMode(0644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("not a regular lyric file")
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".lyric-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(content); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
