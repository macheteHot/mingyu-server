// Package media maps audio/image filenames to their content types.
package media

import "strings"

var audioTypes = map[string]string{
	".m4a":  "audio/mp4",
	".mp4":  "audio/mp4",
	".mp3":  "audio/mpeg",
	".flac": "audio/flac",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
	".opus": "audio/ogg",
	".webm": "audio/webm",
	".wav":  "audio/wav",
	".aiff": "audio/aiff",
	".aif":  "audio/aiff",
	".dsf":  "audio/dsf",
	".dff":  "audio/dff",
	".ape":  "audio/x-ape",
}

// AudioContentType reports whether name is an audio file and, if so, the MIME
// type to serve it with.
func AudioContentType(name string) (string, bool) {
	ct, ok := audioTypes[strings.ToLower(ext(name))]
	return ct, ok
}

// IsAudio reports whether name has a recognised audio extension.
func IsAudio(name string) bool {
	_, ok := AudioContentType(name)
	return ok
}

// IsImage reports whether name has an image extension used for covers.
func IsImage(name string) bool {
	switch strings.ToLower(ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

// ContentType returns the MIME type for a known audio file. Callers only use it
// for files that already passed IsAudio, so the fallback matches the old
// behaviour of treating unknown extensions as MP4.
func ContentType(name string) string {
	if ct, ok := AudioContentType(name); ok {
		return ct
	}
	return "audio/mp4"
}

// BrowserPlayable reports whether a browser can be expected to play the file
// directly. Other formats should be transcoded for the web player.
func BrowserPlayable(name string) bool {
	switch strings.ToLower(ext(name)) {
	case ".m4a", ".mp4", ".mp3", ".flac", ".ogg", ".oga", ".opus", ".webm", ".wav":
		return true
	}
	return false
}

// PlayableCodec reports whether browsers and typical clients can decode this
// codec. ffprobe names it, so an m4a holding ALAC is not playable even though
// the container extension looks friendly.
func PlayableCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "", "aac", "mp3", "mp2", "mp4a", "flac", "vorbis", "opus",
		"pcm_s16le", "pcm_s24le", "pcm_s32le", "pcm_f32le", "pcm_u8",
		"pcm_s16be", "pcm_s24be", "pcm_alaw", "pcm_mulaw":
		return true
	}
	return false
}

// Lossless reports whether the format keeps every bit of the source, so its
// bitrate must not be used as an upper bound when transcoding to a lossy target.
func Lossless(name string) bool {
	switch strings.ToLower(ext(name)) {
	case ".flac", ".wav", ".aiff", ".aif", ".ape", ".dsf", ".dff":
		return true
	}
	return false
}

// ext returns the extension of name with its leading dot. A bare extension is
// accepted too, because callers also pass track.Suffix, which is stored without
// the dot ("m4a", not ".m4a"). Without this, lookups on "m4a" would miss the
// audio map and mark every track as non-playable.
func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	if name == "" {
		return ""
	}
	return "." + name
}
