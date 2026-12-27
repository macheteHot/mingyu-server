package audioquality

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/macheteHot/mingyu-server/internal/store"
)

func makeTestAudio(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	out := filepath.Join(dir, name)
	all := append([]string{"-v", "error", "-y"}, args...)
	all = append(all, out)
	if data, err := exec.Command("ffmpeg", all...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %s: %v %s", name, err, data)
	}
	return out
}

func TestAnalyzeLosslessQuality(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	full := makeTestAudio(t, dir, "full.flac",
		"-f", "lavfi", "-i", "anoisesrc=d=3:c=white:r=44100:a=0.3", "-c:a", "flac")
	low := makeTestAudio(t, dir, "low.flac",
		"-f", "lavfi", "-i", "anoisesrc=d=3:c=white:r=44100:a=0.3",
		"-af", "lowpass=f=16000:poles=2,lowpass=f=16000:poles=2,lowpass=f=16000:poles=2",
		"-c:a", "flac")
	upsampled := makeTestAudio(t, dir, "up.flac",
		"-f", "lavfi", "-i", "anoisesrc=d=3:c=white:r=44100:a=0.3",
		"-ar", "96000", "-c:a", "flac")

	ctx := context.Background()
	base := store.Track{Codec: "flac", Suffix: "flac", BitRate: 850, BitDepth: 16, Duration: 3}
	fullTrack := base
	fullTrack.SampleRate = 44100
	res, err := Analyze(ctx, full, fullTrack)
	if err != nil {
		t.Fatalf("full analyze: %v", err)
	}
	if res.Verdict != store.AudioQualityGenuine {
		t.Fatalf("full-band flac verdict = %+v", res)
	}

	lowTrack := base
	lowTrack.SampleRate = 44100
	res, err = Analyze(ctx, low, lowTrack)
	if err != nil {
		t.Fatalf("low analyze: %v", err)
	}
	if res.Verdict != store.AudioQualityFakeLossless && res.Verdict != store.AudioQualitySuspicious {
		t.Fatalf("16k lowpass flac verdict = %+v", res)
	}
	if res.CutoffHz > 19800 {
		t.Fatalf("lowpass cutoff too high: %+v", res)
	}
	// Low-bitrate lossless with early rolloff must not be labeled fake.
	lowTrack.BitRate = 450
	res, err = Analyze(ctx, low, lowTrack)
	if err != nil {
		t.Fatalf("low bitrate analyze: %v", err)
	}
	if res.Verdict == store.AudioQualityFakeLossless {
		t.Fatalf("low bitrate lossless labeled fake: %+v", res)
	}

	// A strongly band-limited high-bitrate file is fake_lossless for a modern
	// release, but only suspicious when the release year is old.
	low12 := makeTestAudio(t, dir, "low12.flac",
		"-f", "lavfi", "-i", "anoisesrc=d=3:c=white:r=44100:a=0.3",
		"-af", "lowpass=f=9000:poles=2,lowpass=f=9000:poles=2,lowpass=f=9000:poles=2",
		"-c:a", "flac")
	modern := lowTrack
	modern.BitRate = 850
	modern.Year = 2020
	res, err = Analyze(ctx, low12, modern)
	if err != nil || res.Verdict != store.AudioQualityFakeLossless {
		t.Fatalf("modern lowpass verdict = %+v, %v", res, err)
	}
	old := modern
	old.Year = 1981
	res, err = Analyze(ctx, low12, old)
	if err != nil || res.Verdict != store.AudioQualitySuspicious {
		t.Fatalf("old recording verdict = %+v, %v", res, err)
	}

	upTrack := base
	upTrack.SampleRate = 96000
	res, err = Analyze(ctx, upsampled, upTrack)
	if err != nil {
		t.Fatalf("upsampled analyze: %v", err)
	}
	if res.Verdict != store.AudioQualityUpsampled {
		t.Fatalf("upsampled flac verdict = %+v", res)
	}
}
