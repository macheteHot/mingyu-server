// Package audioquality runs background spectral checks on library audio files
// to flag likely lossy-transcoded lossless files, upsampled Hi-Res files and
// padded bit depths.
package audioquality

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"time"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const (
	fftSize     = 4096
	maxFrames   = 450
	maxDuration = 300 // seconds decoded per track
	cutoffRelDb = -45.0
)

// Result is the analysis output for one track.
type Result struct {
	Verdict           string
	Confidence        float64
	CutoffHz          int
	NyquistHz         int
	SampleRate        int
	BitDepth          int
	EffectiveBitDepth int
	BitRate           int
	Codec             string
	Reasons           []string
	Metrics           map[string]any
}

func isLossless(track store.Track) bool {
	codec := strings.ToLower(strings.TrimSpace(track.Codec))
	suffix := strings.ToLower(strings.TrimSpace(track.Suffix))
	switch codec {
	case "flac", "alac", "ape", "wavpack":
		return true
	}
	if strings.HasPrefix(codec, "pcm_") || strings.HasPrefix(codec, "dsd_") {
		return true
	}
	switch suffix {
	case "flac", "wav", "aiff", "aif", "ape", "dsf", "dff":
		return true
	}
	return false
}

func isLosslessSuffix(suffix string) bool {
	switch strings.ToLower(strings.TrimSpace(suffix)) {
	case "flac", "wav", "aiff", "aif", "ape", "dsf", "dff":
		return true
	}
	return false
}

func isLossyCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "aac", "mp3", "mp2", "vorbis", "opus", "wma", "wmav1", "wmav2":
		return true
	}
	return false
}

// fft computes an in-place radix-2 FFT.
func fft(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		angle := -2 * math.Pi / float64(length)
		wRe, wIm := math.Cos(angle), math.Sin(angle)
		for i := 0; i < n; i += length {
			curRe, curIm := 1.0, 0.0
			half := length >> 1
			for j := 0; j < half; j++ {
				uRe, uIm := re[i+j], im[i+j]
				vRe := re[i+j+half]*curRe - im[i+j+half]*curIm
				vIm := re[i+j+half]*curIm + im[i+j+half]*curRe
				re[i+j], im[i+j] = uRe+vRe, uIm+vIm
				re[i+j+half], im[i+j+half] = uRe-vRe, uIm-vIm
				nextRe := curRe*wRe - curIm*wIm
				curIm = curRe*wIm + curIm*wRe
				curRe = nextRe
			}
		}
	}
}

func trailingZeros(v int64) int {
	if v < 0 {
		v = -v
	}
	if v == 0 {
		return 32
	}
	n := 0
	for v&1 == 0 {
		v >>= 1
		n++
	}
	return n
}

func medianInt(values []int) int {
	if len(values) == 0 {
		return 0
	}
	// small insertion sort copy
	buf := append([]int(nil), values...)
	for i := 1; i < len(buf); i++ {
		for j := i; j > 0 && buf[j] < buf[j-1]; j-- {
			buf[j], buf[j-1] = buf[j-1], buf[j]
		}
	}
	return buf[len(buf)/2]
}

// Analyze decodes the file with ffmpeg and computes spectral/cutoff metrics.
func Analyze(ctx context.Context, path string, track store.Track) (Result, error) {
	sampleRate := track.SampleRate
	if sampleRate <= 0 {
		return Result{}, errors.New("unknown sample rate")
	}
	nyquist := sampleRate / 2
	binWidth := float64(sampleRate) / fftSize
	avgPower := make([]float64, fftSize/2+1)
	totalFrames := 0
	if track.Duration > 0 {
		totalFrames = int(track.Duration * float64(sampleRate) / fftSize)
	}
	step := 1
	if totalFrames > maxFrames {
		step = (totalFrames + maxFrames - 1) / maxFrames
	}
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "ffmpeg", "-v", "error", "-nostdin",
		"-t", fmt.Sprintf("%d", maxDuration), "-i", path,
		"-vn", "-map", "0:a:0", "-ac", "1", "-f", "s32le", "-")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	reader := bufio.NewReaderSize(stdout, 1<<20)
	samples := make([]int64, fftSize)
	var trailing []int
	frameIndex := 0
	analyzed := 0
	var readErr error
	for {
		if runCtx.Err() != nil {
			readErr = runCtx.Err()
			break
		}
		n, err := readSamples(reader, samples)
		if n < fftSize {
			if err != nil {
				readErr = err
			}
			break
		}
		// Collect a bounded sample for effective bit-depth estimation.
		if len(trailing) < 60000 {
			for _, v := range samples[:min(256, len(samples))] {
				if v != 0 {
					trailing = append(trailing, trailingZeros(v))
					if len(trailing) >= 60000 {
						break
					}
				}
			}
		}
		if frameIndex%step == 0 {
			re := make([]float64, fftSize)
			im := make([]float64, fftSize)
			var energy float64
			for i, v := range samples {
				x := float64(v) / 2147483648.0
				energy += x * x
				// Hann window
				w := 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(fftSize-1)))
				re[i] = x * w
			}
			if energy/float64(fftSize) > 1e-8 {
				fft(re, im)
				for b := 0; b <= fftSize/2; b++ {
					avgPower[b] += re[b]*re[b] + im[b]*im[b]
				}
				analyzed++
			}
		}
		frameIndex++
		if err != nil {
			break
		}
	}
	waitErr := cmd.Wait()
	if readErr != nil && readErr.Error() != "EOF" {
		if runCtx.Err() != nil {
			return Result{}, runCtx.Err()
		}
	}
	if waitErr != nil {
		return Result{}, fmt.Errorf("ffmpeg decode: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	if analyzed == 0 {
		return Result{}, errors.New("no audio energy analyzed")
	}
	for b := range avgPower {
		avgPower[b] /= float64(analyzed)
	}

	bandPower := func(lo, hi float64) float64 {
		if hi > float64(nyquist) {
			hi = float64(nyquist)
		}
		if lo < 0 {
			lo = 0
		}
		if hi <= lo {
			return 0
		}
		start := int(math.Ceil(lo / binWidth))
		end := int(math.Floor(hi / binWidth))
		if start < 0 {
			start = 0
		}
		if end > fftSize/2 {
			end = fftSize / 2
		}
		if end <= start {
			end = start + 1
			if end > fftSize/2 {
				end = fftSize / 2
				start = end - 1
			}
		}
		var sum float64
		for b := start; b <= end && b <= fftSize/2; b++ {
			sum += avgPower[b]
		}
		return sum / float64(end-start+1)
	}
	toDB := func(p float64) float64 {
		if p <= 1e-30 {
			return -300
		}
		return 10 * math.Log10(p)
	}
	ref := bandPower(200, 4000)
	if ref <= 0 {
		ref = bandPower(0, float64(nyquist))
	}
	if ref <= 0 {
		return Result{}, errors.New("empty spectrum")
	}
	relDB := func(lo, hi float64) float64 {
		p := bandPower(lo, hi)
		if p <= 0 {
			return -300
		}
		return toDB(p) - toDB(ref)
	}

	// Estimate the highest frequency with meaningful energy using a 300Hz
	// moving average to avoid narrow spikes.
	smoothBins := max(1, int(300/binWidth))
	cutoffHz := 0
	for b := fftSize / 2; b >= int(1000/binWidth); b-- {
		lo := max(0, b-smoothBins)
		hi := min(fftSize/2, b+smoothBins)
		var sum float64
		for i := lo; i <= hi; i++ {
			sum += avgPower[i]
		}
		if sum/float64(hi-lo+1) > 0 && toDB(sum/float64(hi-lo+1))-toDB(ref) >= cutoffRelDb {
			cutoffHz = int(math.Round(float64(b) * binWidth))
			break
		}
	}
	if cutoffHz > nyquist {
		cutoffHz = nyquist
	}

	effectiveBitDepth := 0
	if len(trailing) > 0 {
		effectiveBitDepth = 32 - medianInt(trailing)
		if effectiveBitDepth < 1 {
			effectiveBitDepth = 1
		}
		if effectiveBitDepth > 32 {
			effectiveBitDepth = 32
		}
		// Round to common bit depths.
		switch {
		case effectiveBitDepth <= 16:
			effectiveBitDepth = 16
		case effectiveBitDepth <= 24:
			effectiveBitDepth = 24
		default:
			effectiveBitDepth = 32
		}
	}

	metrics := map[string]any{
		"band_0_2k":      round1(relDB(0, 2000)),
		"band_2k_8k":     round1(relDB(2000, 8000)),
		"band_8k_16k":    round1(relDB(8000, 16000)),
		"band_16k_18k":   round1(relDB(16000, 18000)),
		"band_18k_20k":   round1(relDB(18000, 20000)),
		"band_20k_nyq":   round1(relDB(20000, float64(nyquist))),
		"frames":         analyzed,
		"samples_tested": len(trailing),
	}

	res := Result{
		SampleRate:        sampleRate,
		BitDepth:          track.BitDepth,
		EffectiveBitDepth: effectiveBitDepth,
		BitRate:           track.BitRate,
		Codec:             track.Codec,
		CutoffHz:          cutoffHz,
		NyquistHz:         nyquist,
		Metrics:           metrics,
	}

	ratio := 0.0
	if nyquist > 0 {
		ratio = float64(cutoffHz) / float64(nyquist)
	}
	lossless := isLossless(track)

	if !lossless {
		if track.BitRate < 320 {
			res.Verdict = store.AudioQualityLowBitrate
			res.Confidence = 1
			res.Reasons = []string{"low_bitrate"}
			return res, nil
		}
		if cutoffHz > 0 && cutoffHz <= 17500 {
			if oldRecording(track) {
				res.Verdict = store.AudioQualitySuspicious
				res.Confidence = 0.4
				res.Reasons = []string{"old_recording_rolloff"}
			} else {
				res.Verdict = store.AudioQualityFakeBitrate
				res.Confidence = 0.85
				res.Reasons = []string{"high_bitrate_lowpass"}
			}
			return res, nil
		}
		if cutoffHz > 0 && cutoffHz < 19000 {
			res.Verdict = store.AudioQualitySuspicious
			res.Confidence = 0.5
			res.Reasons = []string{"rolloff_early"}
			return res, nil
		}
		res.Verdict = store.AudioQualityGenuine
		res.Confidence = 0.8
		return res, nil
	}

	if isLosslessSuffix(track.Suffix) && track.Codec != "" && isLossyCodec(track.Codec) {
		res.Verdict = store.AudioQualityFakeLossless
		res.Confidence = 0.95
		res.Reasons = []string{"lossy_codec_in_lossless_container"}
		return res, nil
	}
	if sampleRate >= 88200 && cutoffHz > 0 && ratio < 0.62 {
		res.Verdict = store.AudioQualityUpsampled
		res.Confidence = 0.85
		res.Reasons = []string{"upsampled_empty_high_band"}
		return res, nil
	}
	if cutoffHz > 0 {
		switch {
		case ratio < 0.76:
			// Old recordings often have a naturally band-limited master, so an
			// early rolloff is only suspicious there. A low-bitrate lossless file
			// can also legitimately roll off early; only call it fake when the
			// bitrate is actually high relative to uncompressed PCM.
			switch {
			case oldRecording(track):
				res.Verdict = store.AudioQualitySuspicious
				res.Confidence = 0.35
				res.Reasons = []string{"old_recording_rolloff"}
			case highBitrateLossless(track):
				res.Verdict = store.AudioQualityFakeLossless
				res.Confidence = 0.85
				res.Reasons = []string{"cutoff_low", "high_band_empty"}
			default:
				res.Verdict = store.AudioQualitySuspicious
				res.Confidence = 0.4
				res.Reasons = []string{"rolloff_early"}
			}
		case ratio < 0.88:
			res.Verdict = store.AudioQualitySuspicious
			res.Confidence = 0.5
			res.Reasons = []string{"rolloff_early"}
		}
	}
	if res.Verdict == "" && track.BitDepth >= 24 && effectiveBitDepth > 0 && effectiveBitDepth <= 16 {
		res.Verdict = store.AudioQualityFakeBitDepth
		res.Confidence = 0.7
		res.Reasons = []string{"bit_depth_padding"}
		return res, nil
	}
	if res.Verdict == "" {
		res.Verdict = store.AudioQualityGenuine
		res.Confidence = 0.85
	}
	return res, nil
}

// oldRecording reports whether the release year predates the wide use of
// full-band digital masters. Such recordings commonly roll off naturally and
// must not be treated as fake lossless from spectrum cutoff alone.
func oldRecording(track store.Track) bool {
	return track.Year > 0 && track.Year <= 1995
}

// highBitrateLossless reports whether the file's compressed bitrate is high
// enough relative to uncompressed PCM that an early cutoff is suspicious.
func highBitrateLossless(track store.Track) bool {
	if track.BitRate <= 0 {
		return false
	}
	sampleRate := track.SampleRate
	if sampleRate <= 0 {
		sampleRate = 44100
	}
	bitDepth := track.BitDepth
	if bitDepth <= 0 {
		bitDepth = 16
	}
	channels := track.Channels
	if channels <= 0 {
		channels = 2
	}
	uncompressedKbps := sampleRate * bitDepth * channels / 1000
	if uncompressedKbps <= 0 {
		return true
	}
	return track.BitRate >= uncompressedKbps/2
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func readSamples(r *bufio.Reader, out []int64) (int, error) {
	buf := make([]byte, len(out)*4)
	n, err := ioReadFull(r, buf)
	count := n / 4
	for i := 0; i < count; i++ {
		v := int32(binary.LittleEndian.Uint32(buf[i*4:]))
		out[i] = int64(v)
	}
	return count, err
}

func ioReadFull(r *bufio.Reader, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
