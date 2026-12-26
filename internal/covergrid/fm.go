package covergrid

import (
	"bytes"
	_ "embed"
	"net/http"
	"time"
)

const FMID = "fm-cover-v1"

//go:embed fm.jpg
var fmCover []byte

func ServeFM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "fm.jpg", time.Time{}, bytes.NewReader(fmCover))
}
