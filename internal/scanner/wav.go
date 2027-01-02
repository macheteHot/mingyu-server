package scanner

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/textutil"
)

// WAVInfoTags reads the RIFF INFO chunk of a WAV file. Chinese rips often keep
// artist/title/album there in GBK, which ffprobe converts to U+FFFD before we
// can see it; reading the chunk directly lets the scanner recover the names.
func WAVInfoTags(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var header [12]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return nil
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return nil
	}

	out := map[string]string{}
	var chunk [8]byte
	for {
		if _, err := io.ReadFull(f, chunk[:]); err != nil {
			return out
		}
		id := string(chunk[0:4])
		size := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		if size < 0 {
			return out
		}
		switch id {
		case "LIST":
			// INFO lists are small; a huge LIST is something else.
			if size < 4 || size > 4<<20 {
				if _, err := f.Seek(size+size%2, io.SeekCurrent); err != nil {
					return out
				}
				continue
			}
			payload := make([]byte, size)
			if _, err := io.ReadFull(f, payload); err != nil {
				return out
			}
			if size%2 == 1 {
				if _, err := f.Seek(1, io.SeekCurrent); err != nil {
					return out
				}
			}
			if string(payload[0:4]) == "INFO" {
				parseWAVInfo(payload[4:], out)
			}
		default:
			// Skip without reading the payload (data chunks are audio).
			if _, err := f.Seek(size+size%2, io.SeekCurrent); err != nil {
				return out
			}
		}
	}
}

func parseWAVInfo(payload []byte, out map[string]string) {
	for len(payload) >= 8 {
		id := string(payload[0:4])
		size := int(binary.LittleEndian.Uint32(payload[4:8]))
		if size < 0 || 8+size > len(payload) {
			return
		}
		value := bytes.TrimRight(payload[8:8+size], "\x00")
		if text, ok := textutil.DecodeLegacyText(value); ok {
			text = strings.TrimSpace(text)
			if text != "" && !textutil.LooksMojibake(text) {
				out[strings.ToUpper(id)] = text
			}
		}
		payload = payload[8+size:]
		if size%2 == 1 && len(payload) > 0 {
			payload = payload[1:]
		}
	}
}

// applyWAVInfo overrides the lossy ffprobe tags with the raw RIFF INFO values.
func applyWAVInfo(tags map[string]string, path string) {
	info := WAVInfoTags(path)
	if len(info) == 0 {
		return
	}
	for key, target := range map[string]string{
		"INAM": "title",
		"IART": "artist",
		"IPRD": "album",
		"ICRD": "date",
		"ITRK": "track",
		"IPRT": "track",
	} {
		if value := info[key]; value != "" {
			if target != "track" || tags[target] == "" {
				// A valid ID3 tag already read by ffprobe (for example UTF-16
				// tags in the ID3 chunk) is better than RIFF INFO. Only replace
				// missing or lossy values.
				existing := strings.TrimSpace(tags[target])
				if existing == "" || textutil.LooksMojibake(existing) {
					tags[target] = value
				}
			}
		}
	}
	if strings.TrimSpace(tags["artist"]) == "" || textutil.LooksMojibake(tags["artist"]) {
		if value := info["IPRO"]; value != "" {
			tags["artist"] = value
		}
	}
}
