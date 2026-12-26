package media

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

// Response metadata headers for audio streaming and downloads. They let clients
// show the quality actually produced (which may differ from the requested tier
// when the original file is served directly) and choose a download extension.
const (
	HeaderFormat     = "X-Mingyu-Format"
	HeaderBitRate    = "X-Mingyu-BitRate"
	HeaderSampleRate = "X-Mingyu-SampleRate"
	HeaderSize       = "X-Mingyu-Size"
	HeaderTranscoded = "X-Mingyu-Transcoded"
)

// FileETag returns a strong ETag for a file from its name, size and mtime.
func FileETag(name string, st os.FileInfo) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%d", name, st.Size(), st.ModTime().UnixNano())
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// BytesETag returns a strong ETag for an in-memory body.
func BytesETag(name string, data []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|", name, len(data))
	h.Write(data)
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// SetOutputMeta sets the X-Mingyu-* metadata headers, omitting unknown values.
func SetOutputMeta(h http.Header, format string, bitRateKbps, sampleRate int, size int64, transcoded bool) {
	if format != "" {
		h.Set(HeaderFormat, format)
	}
	if bitRateKbps > 0 {
		h.Set(HeaderBitRate, strconv.Itoa(bitRateKbps))
	} else {
		h.Del(HeaderBitRate)
	}
	if sampleRate > 0 {
		h.Set(HeaderSampleRate, strconv.Itoa(sampleRate))
	} else {
		h.Del(HeaderSampleRate)
	}
	if size > 0 {
		h.Set(HeaderSize, strconv.FormatInt(size, 10))
	} else {
		h.Del(HeaderSize)
	}
	if transcoded {
		h.Set(HeaderTranscoded, "true")
	} else {
		h.Set(HeaderTranscoded, "false")
	}
}

// ServeFile serves f with standard HTTP Range/conditional semantics, ETag,
// Last-Modified, Content-Length and Accept-Ranges headers.
func ServeFile(w http.ResponseWriter, r *http.Request, f *os.File, name, contentType string) error {
	return ServeFileWithModTime(w, r, f, name, contentType, time.Time{})
}

// ServeFileWithModTime is ServeFile with an explicit Last-Modified time. A zero
// modtime uses the file's own mtime.
func ServeFileWithModTime(w http.ResponseWriter, r *http.Request, f *os.File, name, contentType string, modtime time.Time) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if contentType == "" {
		contentType = ContentType(name)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	if w.Header().Get("ETag") == "" {
		w.Header().Set("ETag", FileETag(name, st))
	}
	if modtime.IsZero() {
		modtime = st.ModTime()
	}
	http.ServeContent(w, r, name, modtime, f)
	return nil
}
