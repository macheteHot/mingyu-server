package transcode

import (
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/media"
)

// Plan decides what to send for a track. An empty format means "serve the
// original". Three rules:
//
//   - No format request for a format no client can decode (DSD, AIFF, APE)
//     falls back to FLAC, or MP3 when the client also sent a bitrate cap.
//   - A requested format the client can already decode itself is ignored when
//     the source bitrate fits the cap: re-encoding would only lose quality.
//   - A lossy source is never encoded above its own bitrate; lossless sources
//     are exempt because their bitrate is not a quality ceiling.
func Plan(suffix, codec string, sourceBitRate int, requestedFormat, requestedBitRate string) (format string, bitRate int, needsTranscode bool) {
	format = strings.ToLower(strings.TrimSpace(requestedFormat))
	bitRate, _ = strconv.Atoi(strings.TrimSpace(requestedBitRate))
	source := strings.ToLower(strings.TrimSpace(suffix))
	// An m4a can hold ALAC; the extension alone is not enough.
	playable := media.BrowserPlayable(source) && media.PlayableCodec(codec)

	if format == "" && !playable {
		if bitRate > 0 {
			format = "mp3"
		} else {
			format = "flac"
		}
	}
	needsTranscode = format != "" && format != "raw" && format != source
	if needsTranscode && playable &&
		(bitRate == 0 || sourceBitRate == 0 || sourceBitRate <= bitRate) {
		needsTranscode = false
	}
	if needsTranscode && bitRate > 0 && sourceBitRate > 0 && bitRate > sourceBitRate && !media.Lossless(source) {
		bitRate = sourceBitRate
	}
	return format, bitRate, needsTranscode
}
