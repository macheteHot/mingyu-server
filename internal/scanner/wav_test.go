package scanner

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func buildTestWAV(t *testing.T, info map[string][]byte) string {
	t.Helper()
	var payload []byte
	ids := make([]string, 0, len(info))
	for id := range info {
		ids = append(ids, id)
	}
	// Stable order is not required, but keep tests deterministic.
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	for _, id := range ids {
		value := info[id]
		payload = append(payload, id...)
		var size [4]byte
		binary.LittleEndian.PutUint32(size[:], uint32(len(value)))
		payload = append(payload, size[:]...)
		payload = append(payload, value...)
		if len(value)%2 == 1 {
			payload = append(payload, 0)
		}
	}
	list := append([]byte("INFO"), payload...)

	var file []byte
	file = append(file, "RIFF"...)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(4+8+len(list)+8+4))
	file = append(file, size[:]...)
	file = append(file, "WAVE"...)
	file = append(file, "LIST"...)
	binary.LittleEndian.PutUint32(size[:], uint32(len(list)))
	file = append(file, size[:]...)
	file = append(file, list...)
	file = append(file, "data"...)
	binary.LittleEndian.PutUint32(size[:], 4)
	file = append(file, size[:]...)
	file = append(file, 0, 0, 0, 0)

	path := filepath.Join(t.TempDir(), "sample.wav")
	if err := os.WriteFile(path, file, 0o644); err != nil {
		t.Fatalf("write wav: %v", err)
	}
	return path
}

func TestWAVInfoTagsGBK(t *testing.T) {
	path := buildTestWAV(t, map[string][]byte{
		"IART": {0xB7, 0xEF, 0xBB, 0xCB, 0xB4, 0xAB, 0xC6, 0xE6}, // 凤凰传奇
		"INAM": {0xB4, 0xF3, 0xC9, 0xF9, 0xB3, 0xAA},             // 大声唱
		"IPRD": {0xB4, 0xF3, 0xC9, 0xF9, 0xB3, 0xAA},
		"IPRT": []byte("5"),
		"ICRD": []byte("2011"),
	})
	tags := WAVInfoTags(path)
	if tags["IART"] != "凤凰传奇" || tags["INAM"] != "大声唱" {
		t.Fatalf("tags = %v", tags)
	}

	probed := map[string]string{"title": "������", "artist": "���˴���"}
	applyWAVInfo(probed, path)
	if probed["title"] != "大声唱" || probed["artist"] != "凤凰传奇" {
		t.Fatalf("applyWAVInfo = %v", probed)
	}
	if probed["track"] != "5" || probed["date"] != "2011" {
		t.Fatalf("number/date = %v", probed)
	}
}

func TestWAVInfoGarbageDoesNotOverrideID3(t *testing.T) {
	path := buildTestWAV(t, map[string][]byte{
		"IART": []byte("????"),
		"INAM": []byte("??"),
		"IPRD": []byte("????"),
	})
	probed := map[string]string{"title": "传奇", "artist": "凤凰传奇", "album": "胡杨新娘"}
	applyWAVInfo(probed, path)
	if probed["title"] != "传奇" || probed["artist"] != "凤凰传奇" || probed["album"] != "胡杨新娘" {
		t.Fatalf("applyWAVInfo overwrote good tags: %v", probed)
	}
	if tags := WAVInfoTags(path); len(tags) != 0 {
		t.Fatalf("WAVInfoTags kept lossy values: %v", tags)
	}
}

func TestWAVInfoTagsUTF8(t *testing.T) {
	path := buildTestWAV(t, map[string][]byte{
		"IART": []byte("周杰伦"),
		"INAM": []byte("七里香"),
	})
	tags := WAVInfoTags(path)
	if tags["IART"] != "周杰伦" || tags["INAM"] != "七里香" {
		t.Fatalf("tags = %v", tags)
	}
}

func TestEmbeddedLyricsPrefersSynced(t *testing.T) {
	tags := map[string]string{
		"lyrics-xxx":     "[00:01.00]plain description",
		"unsyncedlyrics": "plain",
		"syncedlyrics":   "[00:01.00]synced",
	}
	if got := embeddedLyrics(tags); got != "[00:01.00]synced" {
		t.Fatalf("embeddedLyrics = %q", got)
	}
	if got := embeddedLyrics(map[string]string{"lyrics-eng": "[00:02.00]hello"}); got != "[00:02.00]hello" {
		t.Fatalf("embeddedLyrics(description key) = %q", got)
	}
	if got := embeddedLyrics(map[string]string{"title": "not lyrics"}); got != "" {
		t.Fatalf("embeddedLyrics(none) = %q", got)
	}
}
