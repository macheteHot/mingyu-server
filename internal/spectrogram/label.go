package spectrogram

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

//go:embed logo.png
var brandLogoPNG []byte

// AudioInfo is the technical/quality metadata shown in the header center.
type AudioInfo struct {
	Codec          string
	BitDepth       int
	SampleRate     int
	BitRate        int
	Channels       int
	Duration       float64
	Year           int
	Genre          string
	QualityVerdict string
	QualityLabel   string
}

// Metadata is the song information and cover burned into the spectrogram header.
type Metadata struct {
	Title        string
	Artist       string
	Album        string
	CoverPath    string
	CoverVersion string
	Audio        AudioInfo
}

// key returns a short stable hash used in the cache file name so metadata,
// cover or quality changes generate a fresh image instead of reusing a stale one.
func (m Metadata) key() string {
	// Bump renderVersion whenever the visual layout changes so previously
	// cached PNGs are regenerated instead of served with the old design.
	const renderVersion = "card-v7"
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d\x00%d\x00%.3f\x00%d\x00%s\x00%s\x00%s\x00",
		renderVersion, m.Title, m.Artist, m.Album, m.CoverVersion,
		m.Audio.Codec, m.Audio.BitDepth, m.Audio.SampleRate, m.Audio.BitRate, m.Audio.Channels,
		m.Audio.Duration, m.Audio.Year, m.Audio.Genre, m.Audio.QualityVerdict, m.Audio.QualityLabel)
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (m Metadata) empty() bool {
	return strings.TrimSpace(m.Title) == "" &&
		strings.TrimSpace(m.Artist) == "" &&
		strings.TrimSpace(m.Album) == ""
}

var fontCandidates = []string{
	"/usr/share/fonts/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
	"/usr/share/fonts/wqy-zenhei/wqy-zenhei.ttc",
	"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
	"/System/Library/Fonts/STHeiti Medium.ttc",
	"/System/Library/Fonts/STHeiti Light.ttc",
	"/System/Library/Fonts/Hiragino Sans GB.ttc",
	"/System/Library/Fonts/PingFang.ttc",
	"/System/Library/Fonts/Supplemental/Arial Unicode.ttf",
	"/Library/Fonts/Arial Unicode.ttf",
	"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
}

var brandFontCandidates = []string{
	"/usr/share/fonts/noto/NotoSansCJK-Bold.ttc",
	"/usr/share/fonts/noto-cjk/NotoSansCJK-Bold.ttc",
	"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc",
	"/usr/share/fonts/google-noto-cjk/NotoSansCJK-Bold.ttc",
	"/usr/share/fonts/truetype/noto/NotoSansCJK-Bold.ttc",
	"/System/Library/Fonts/STHeiti Medium.ttc",
	"/System/Library/Fonts/Hiragino Sans GB.ttc",
}

var (
	fontMu          sync.Mutex
	fontParsed      bool
	labelFont       *sfnt.Font
	brandFontParsed bool
	brandFont       *sfnt.Font

	logoOnce       sync.Once
	brandLogoImage image.Image
)

func fontOverrideCandidates(base []string) []string {
	candidates := make([]string, 0, len(base)+1)
	if override := strings.TrimSpace(os.Getenv("MINGYU_SPECTROGRAM_FONT")); override != "" {
		candidates = append(candidates, override)
	}
	return append(candidates, base...)
}

func loadFontFromFiles(candidates []string) *sfnt.Font {
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			continue
		}
		if f := parseLabelFont(data); f != nil {
			return f
		}
	}
	return nil
}

func loadLabelFont() *sfnt.Font {
	fontMu.Lock()
	defer fontMu.Unlock()
	if fontParsed {
		return labelFont
	}
	fontParsed = true
	labelFont = loadFontFromFiles(fontOverrideCandidates(fontCandidates))
	return labelFont
}

func loadBrandFont() *sfnt.Font {
	fontMu.Lock()
	defer fontMu.Unlock()
	if brandFontParsed {
		return brandFont
	}
	brandFontParsed = true
	brandFont = loadFontFromFiles(fontOverrideCandidates(brandFontCandidates))
	if brandFont == nil {
		if !fontParsed {
			fontParsed = true
			labelFont = loadFontFromFiles(fontOverrideCandidates(fontCandidates))
		}
		brandFont = labelFont
	}
	return brandFont
}

func loadBrandLogo() image.Image {
	logoOnce.Do(func() {
		if img, err := png.Decode(bytes.NewReader(brandLogoPNG)); err == nil {
			brandLogoImage = img
		}
	})
	return brandLogoImage
}

func parseLabelFont(data []byte) *sfnt.Font {
	if coll, err := opentype.ParseCollection(data); err == nil && coll.NumFonts() > 0 {
		var best *sfnt.Font
		bestScore := math.MinInt
		for i := 0; i < coll.NumFonts(); i++ {
			f, err := coll.Font(i)
			if err != nil {
				continue
			}
			var buf sfnt.Buffer
			family, _ := f.Name(&buf, sfnt.NameIDFamily)
			if score := fontFamilyScore(family); best == nil || score > bestScore {
				best, bestScore = f, score
			}
		}
		if best != nil {
			return best
		}
	}
	if f, err := opentype.Parse(data); err == nil {
		return f
	}
	return nil
}

// fontFamilyScore prefers upright Simplified Chinese sans families in a TTC
// and rejects monospace variants such as "Noto Sans Mono CJK SC".
func fontFamilyScore(family string) int {
	l := strings.ToLower(strings.TrimSpace(family))
	if l == "" {
		return -1000
	}
	score := 0
	if strings.Contains(l, "sans") {
		score += 10
	}
	if strings.Contains(l, "noto") {
		score += 5
	}
	if strings.Contains(l, "cjk") || strings.Contains(l, "source han") {
		score += 5
	}
	if strings.Contains(l, "sc") || strings.Contains(l, "gb") ||
		strings.Contains(l, "simplified") || strings.Contains(l, "heiti") ||
		strings.Contains(l, "pingfang") {
		score += 50
	}
	if strings.Contains(l, "serif") {
		score -= 5
	}
	if strings.Contains(l, "mono") {
		score -= 200
	}
	return score
}

func formatAudioSpecs(info AudioInfo) string {
	parts := make([]string, 0, 5)
	if codec := strings.ToUpper(strings.TrimSpace(info.Codec)); codec != "" && codec != "UNKNOWN" {
		parts = append(parts, codec)
	}
	sampleParts := make([]string, 0, 2)
	if info.BitDepth > 0 {
		sampleParts = append(sampleParts, fmt.Sprintf("%d bit", info.BitDepth))
	}
	if info.SampleRate > 0 {
		khz := float64(info.SampleRate) / 1000
		sampleParts = append(sampleParts, strconv.FormatFloat(khz, 'f', -1, 64)+" kHz")
	}
	if len(sampleParts) > 0 {
		parts = append(parts, strings.Join(sampleParts, " / "))
	}
	if info.BitRate > 0 {
		parts = append(parts, fmt.Sprintf("%d kbps", info.BitRate))
	}
	switch {
	case info.Channels == 1:
		parts = append(parts, "单声道")
	case info.Channels == 2:
		parts = append(parts, "双声道")
	case info.Channels > 2:
		parts = append(parts, fmt.Sprintf("%d 声道", info.Channels))
	}
	return strings.Join(parts, "  ·  ")
}

func formatDuration(seconds float64) string {
	total := int(math.Round(seconds))
	if total < 0 {
		total = 0
	}
	hours := total / 3600
	minutes := (total % 3600) / 60
	secs := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%02d:%02d", minutes, secs)
}

func formatAudioMeta(info AudioInfo) string {
	parts := make([]string, 0, 3)
	if info.Duration > 0 {
		parts = append(parts, "时长 "+formatDuration(info.Duration))
	}
	if info.Year > 0 {
		parts = append(parts, strconv.Itoa(info.Year))
	}
	if genre := strings.TrimSpace(info.Genre); genre != "" {
		parts = append(parts, genre)
	}
	return strings.Join(parts, "  ·  ")
}

func qualityTagLabel(label, verdict string) string {
	if label = strings.TrimSpace(label); label != "" {
		return label
	}
	switch verdict {
	case "genuine":
		return "真无损"
	case "suspicious":
		return "疑似"
	case "fake_lossless":
		return "疑似假无损"
	case "fake_bitrate":
		return "疑似假高码率"
	case "upsampled":
		return "疑似升频"
	case "fake_bitdepth":
		return "疑似假位深"
	case "low_bitrate":
		return "低码率"
	default:
		return ""
	}
}

type qualityColors struct {
	fill   color.RGBA
	stroke color.RGBA
	text   color.RGBA
}

func qualityPalette(verdict string) qualityColors {
	switch verdict {
	case "genuine":
		return qualityColors{
			fill:   color.RGBA{R: 18, G: 72, B: 61, A: 255},
			stroke: color.RGBA{R: 52, G: 140, B: 116, A: 255},
			text:   color.RGBA{R: 154, G: 242, B: 211, A: 255},
		}
	case "suspicious", "low_bitrate":
		return qualityColors{
			fill:   color.RGBA{R: 74, G: 52, B: 19, A: 255},
			stroke: color.RGBA{R: 145, G: 103, B: 36, A: 255},
			text:   color.RGBA{R: 255, G: 205, B: 120, A: 255},
		}
	case "fake_lossless", "fake_bitrate", "fake_bitdepth", "upsampled":
		return qualityColors{
			fill:   color.RGBA{R: 74, G: 28, B: 32, A: 255},
			stroke: color.RGBA{R: 145, G: 55, B: 62, A: 255},
			text:   color.RGBA{R: 255, G: 150, B: 155, A: 255},
		}
	default:
		return qualityColors{
			fill:   color.RGBA{R: 28, G: 48, B: 57, A: 255},
			stroke: color.RGBA{R: 62, G: 96, B: 106, A: 255},
			text:   color.RGBA{R: 200, G: 222, B: 226, A: 255},
		}
	}
}

// annotateSpectrogram builds the final card: metadata header, framed rounded
// spectrogram panel and branding. If the source cannot be decoded or no
// usable font is available it returns src unchanged so viewing still works.
func annotateSpectrogram(src []byte, meta Metadata) []byte {
	if meta.empty() {
		return src
	}
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return src
	}
	sfntFont := loadLabelFont()
	if sfntFont == nil {
		return src
	}

	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return src
	}
	// All layout metrics are authored for a 1682px-wide spectrogram and
	// scaled proportionally so 2x renders stay crisp in the Web UI.
	scale := float64(width) / 1682.0
	sp := func(v float64) int { return int(math.Round(v * scale)) }
	sf := func(v float64) float64 { return v * scale }

	headerH := sp(92)
	padX := sp(28)
	coverSize := sp(64)
	brandLogoSize := sp(38)
	brandGap := sp(10)
	const brandName = "Mingyu"

	framePadX := sp(24)
	frameGapTop := sp(16)
	framePadBottom := sp(18)
	cardRadius := sp(12)
	cardInnerPad := sp(12)

	if width <= padX*2 {
		return src
	}
	cardW := width - framePadX*2
	contentW := cardW - cardInnerPad*2
	if contentW <= 0 {
		return src
	}
	contentH := int(math.Round(float64(height) * float64(contentW) / float64(width)))
	if contentH <= 0 {
		return src
	}
	cardH := contentH + cardInnerPad*2
	canvasH := headerH + frameGapTop + cardH + framePadBottom

	title := strings.TrimSpace(meta.Title)
	subParts := make([]string, 0, 2)
	if artist := strings.TrimSpace(meta.Artist); artist != "" {
		subParts = append(subParts, artist)
	}
	if album := strings.TrimSpace(meta.Album); album != "" {
		subParts = append(subParts, album)
	}
	subtitle := strings.Join(subParts, " · ")
	if title == "" {
		title, subtitle = subtitle, ""
	}

	titleFont := loadBrandFont()
	if titleFont == nil {
		titleFont = sfntFont
	}
	titleFace, err := opentype.NewFace(titleFont, &opentype.FaceOptions{Size: sf(27), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return src
	}
	defer titleFace.Close()
	subFace, err := opentype.NewFace(sfntFont, &opentype.FaceOptions{Size: sf(17), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return src
	}
	defer subFace.Close()

	dst := image.NewRGBA(image.Rect(0, 0, width, canvasH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{R: 11, G: 19, B: 24, A: 255}), image.Point{}, draw.Src)

	// Framed rounded spectrogram card with inner padding so the ffmpeg
	// "CREATED BY LIBAVFILTER" watermark never touches the rounded border.
	cardX, cardY := framePadX, headerH+frameGapTop
	fillRoundedRect(dst, cardX, cardY, cardW, cardH, cardRadius, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	scaled := image.NewRGBA(image.Rect(0, 0, contentW, contentH))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, bounds, draw.Src, nil)
	draw.Draw(dst, image.Rect(cardX+cardInnerPad, cardY+cardInnerPad, cardX+cardInnerPad+contentW, cardY+cardInnerPad+contentH), scaled, image.Point{}, draw.Src)
	strokeRoundedRect(dst, cardX, cardY, cardW, cardH, cardRadius, color.RGBA{R: 52, G: 132, B: 128, A: 255}, 0.75*scale, 0.72)

	textX := padX
	if cover, ok := loadCover(meta.CoverPath); ok {
		coverX := sp(24)
		coverY := (headerH - coverSize) / 2
		drawRoundedImage(dst, cover, coverX, coverY, coverSize, sp(9))
		textX = coverX + coverSize + sp(20)
	}

	brandFontObj := loadBrandFont()
	var brandFace font.Face
	brandLogoX := 0
	brandTextWidth := 0
	brandBaseline := 0
	brandVisible := false
	if brandFontObj != nil {
		if face, faceErr := opentype.NewFace(brandFontObj, &opentype.FaceOptions{Size: sf(22), DPI: 72, Hinting: font.HintingFull}); faceErr == nil {
			brandFace = face
			defer brandFace.Close()
			brandTextWidth = font.MeasureString(brandFace, brandName).Ceil()
			brandTextX := width - padX - brandTextWidth
			brandLogoX = brandTextX - brandGap - brandLogoSize
			metrics := brandFace.Metrics()
			brandBaseline = (headerH + metrics.Ascent.Ceil() - metrics.Descent.Ceil()) / 2
			if brandLogoX > textX+sp(260) {
				brandVisible = true
			}
		}
	}
	rightBound := width - padX
	if brandVisible {
		rightBound = brandLogoX - sp(24)
	} else {
		brandFace = nil
	}

	// Center info: audio specs on the first line, quality pill + song metadata
	// on the second line.
	specsLine := formatAudioSpecs(meta.Audio)
	metaLine := formatAudioMeta(meta.Audio)
	tagText := qualityTagLabel(meta.Audio.QualityLabel, meta.Audio.QualityVerdict)
	hasSecondary := tagText != "" || metaLine != ""
	var specFace font.Face
	if specsLine != "" {
		if face, faceErr := opentype.NewFace(sfntFont, &opentype.FaceOptions{Size: sf(20), DPI: 72, Hinting: font.HintingFull}); faceErr == nil {
			specFace = face
			defer specFace.Close()
		}
	}
	var centerMetaFace font.Face
	if hasSecondary {
		if face, faceErr := opentype.NewFace(sfntFont, &opentype.FaceOptions{Size: sf(15), DPI: 72, Hinting: font.HintingFull}); faceErr == nil {
			centerMetaFace = face
			defer centerMetaFace.Close()
		} else {
			hasSecondary = false
		}
	}

	centerMaxW := 0
	if specsLine != "" || hasSecondary {
		leftMinRight := textX + sp(180)
		if leftAvail := width/2 - leftMinRight; leftAvail > 0 {
			centerMaxW = leftAvail * 2
		}
		if rightAvail := rightBound - sp(16) - width/2; rightAvail > 0 {
			if rightBoundW := rightAvail * 2; centerMaxW == 0 || rightBoundW < centerMaxW {
				centerMaxW = rightBoundW
			}
		} else {
			centerMaxW = 0
		}
	}

	pillPad := sp(11)
	pillGap := sp(12)
	specsText := ""
	metaText := ""
	metaTextIndent := 0
	centerW := 0
	if centerMaxW > 0 {
		if specFace != nil && specsLine != "" {
			specsText = fitText(specFace, specsLine, centerMaxW)
		}
		if hasSecondary && centerMetaFace != nil {
			pillW := 0
			if tagText != "" {
				pillW = font.MeasureString(centerMetaFace, tagText).Ceil() + pillPad*2 + pillGap
			}
			metaText = fitText(centerMetaFace, metaLine, centerMaxW-pillW)
			metaTextIndent = pillW
		}
		if specsText != "" && specFace != nil {
			centerW = max(centerW, font.MeasureString(specFace, specsText).Ceil())
		}
		if hasSecondary && centerMetaFace != nil {
			rowW := 0
			if tagText != "" {
				rowW += font.MeasureString(centerMetaFace, tagText).Ceil() + pillPad*2 + pillGap
			}
			if metaText != "" {
				rowW += font.MeasureString(centerMetaFace, metaText).Ceil()
			}
			centerW = max(centerW, rowW)
		}
	}
	centerLeft := (width - centerW) / 2
	leftMaxRight := rightBound
	if centerW > 0 {
		leftMaxRight = centerLeft - sp(24)
	}
	maxWidth := leftMaxRight - textX
	if maxWidth < 0 {
		maxWidth = 0
	}
	titleText := fitText(titleFace, title, maxWidth)
	subText := fitText(subFace, subtitle, maxWidth)

	titleDrawer := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(color.RGBA{R: 237, G: 245, B: 244, A: 255}),
		Face: titleFace,
		Dot:  fixed.P(textX, sp(42)),
	}
	if titleText != "" {
		titleDrawer.DrawString(titleText)
	}
	if subText != "" {
		subDrawer := &font.Drawer{
			Dst:  dst,
			Src:  image.NewUniform(color.RGBA{R: 157, G: 180, B: 186, A: 255}),
			Face: subFace,
			Dot:  fixed.P(textX, sp(71)),
		}
		subDrawer.DrawString(subText)
	}

	if centerW > 0 {
		specBaseline := sp(39)
		if !hasSecondary {
			specBaseline = sp(54)
		}
		if specsText != "" && specFace != nil {
			specW := font.MeasureString(specFace, specsText).Ceil()
			specDrawer := &font.Drawer{
				Dst:  dst,
				Src:  image.NewUniform(color.RGBA{R: 230, G: 242, B: 240, A: 255}),
				Face: specFace,
				Dot:  fixed.P(centerLeft+(centerW-specW)/2, specBaseline),
			}
			specDrawer.DrawString(specsText)
		}
		if hasSecondary && centerMetaFace != nil {
			rowW := metaTextIndent
			if metaText != "" {
				rowW += font.MeasureString(centerMetaFace, metaText).Ceil()
			}
			rowX := centerLeft + (centerW-rowW)/2
			metaBaseline := sp(70)
			pillY := sp(52)
			if specsText == "" {
				metaBaseline = sp(58)
				pillY = sp(40)
			}
			if tagText != "" {
				tagW := font.MeasureString(centerMetaFace, tagText).Ceil()
				pillW := tagW + pillPad*2
				pal := qualityPalette(meta.Audio.QualityVerdict)
				fillRoundedRect(dst, rowX, pillY, pillW, sp(25), sp(12), pal.fill)
				strokeRoundedRect(dst, rowX, pillY, pillW, sp(25), sp(12), pal.stroke, 0.75*scale, 1)
				tagDrawer := &font.Drawer{
					Dst:  dst,
					Src:  image.NewUniform(pal.text),
					Face: centerMetaFace,
					Dot:  fixed.P(rowX+pillPad, metaBaseline),
				}
				tagDrawer.DrawString(tagText)
				rowX += pillW + pillGap
			}
			if metaText != "" {
				metaDrawer := &font.Drawer{
					Dst:  dst,
					Src:  image.NewUniform(color.RGBA{R: 157, G: 180, B: 186, A: 255}),
					Face: centerMetaFace,
					Dot:  fixed.P(rowX, metaBaseline),
				}
				metaDrawer.DrawString(metaText)
			}
		}
	}

	if brandFace != nil {
		if logo := loadBrandLogo(); logo != nil {
			drawRoundedImage(dst, logo, brandLogoX, (headerH-brandLogoSize)/2, brandLogoSize, sp(9))
		}
		brandDrawer := &font.Drawer{
			Dst:  dst,
			Src:  image.NewUniform(color.RGBA{R: 230, G: 242, B: 240, A: 255}),
			Face: brandFace,
			Dot:  fixed.P(width-padX-brandTextWidth, brandBaseline),
		}
		brandDrawer.DrawString(brandName)
	}

	maskOuterCorners(dst, cardRadius)

	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return src
	}
	return out.Bytes()
}

func loadCover(path string) (image.Image, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil || img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		return nil, false
	}
	return img, true
}

func drawRoundedImage(dst *image.RGBA, src image.Image, x, y, size, radius int) {
	srcBounds := src.Bounds()
	side := min(srcBounds.Dx(), srcBounds.Dy())
	if side <= 0 {
		return
	}
	sx := srcBounds.Min.X + (srcBounds.Dx()-side)/2
	sy := srcBounds.Min.Y + (srcBounds.Dy()-side)/2
	scaled := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, image.Rect(sx, sy, sx+side, sy+side), draw.Src, nil)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			cov := roundedRectCoverage(float64(px), float64(py), float64(size), float64(size), float64(radius))
			if cov <= 0 {
				continue
			}
			si := scaled.PixOffset(px, py)
			di := dst.PixOffset(x+px, y+py)
			if di < 0 || di+3 >= len(dst.Pix) {
				continue
			}
			blendSourceOver(dst.Pix[di:di+4], scaled.Pix[si], scaled.Pix[si+1], scaled.Pix[si+2], scaled.Pix[si+3], cov)
		}
	}
}

func roundedRectOutside(x, y, w, h, r float64) float64 {
	qx := math.Abs(x-w/2) - (w/2 - r)
	qy := math.Abs(y-h/2) - (h/2 - r)
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

// roundedRectCoverage returns subpixel coverage using 4x4 supersampling so
// rounded thumbnails, pills and card corners stay smooth.
func roundedRectCoverage(x, y, w, h, r float64) float64 {
	outside := roundedRectOutside(x+0.5, y+0.5, w, h, r)
	if outside <= -1 {
		return 1
	}
	if outside >= 1 {
		return 0
	}
	const samples = 4
	inside := 0
	for sy := 0; sy < samples; sy++ {
		fy := y + (float64(sy)+0.5)/samples
		for sx := 0; sx < samples; sx++ {
			fx := x + (float64(sx)+0.5)/samples
			if roundedRectOutside(fx, fy, w, h, r) <= 0 {
				inside++
			}
		}
	}
	return float64(inside) / float64(samples*samples)
}

func roundedRectRingCoverage(x, y, w, h, r, thickness float64) float64 {
	const samples = 4
	inside := 0
	for sy := 0; sy < samples; sy++ {
		fy := y + (float64(sy)+0.5)/samples
		for sx := 0; sx < samples; sx++ {
			fx := x + (float64(sx)+0.5)/samples
			outside := roundedRectOutside(fx, fy, w, h, r)
			if outside <= 0 && outside >= -thickness {
				inside++
			}
		}
	}
	return float64(inside) / float64(samples*samples)
}

func blendSourceOver(dstPix []uint8, r, g, b, a uint8, cov float64) {
	if cov <= 0 {
		return
	}
	alpha := (float64(a) / 255) * cov
	inv := 1 - alpha
	dstPix[0] = uint8(float64(r)*cov + float64(dstPix[0])*inv + 0.5)
	dstPix[1] = uint8(float64(g)*cov + float64(dstPix[1])*inv + 0.5)
	dstPix[2] = uint8(float64(b)*cov + float64(dstPix[2])*inv + 0.5)
	dstPix[3] = 255
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func blendOver(dst *image.RGBA, index int, c color.RGBA, opacity float64) {
	if opacity <= 0 {
		return
	}
	if opacity > 1 {
		opacity = 1
	}
	dst.Pix[index] = uint8(float64(dst.Pix[index])*(1-opacity) + float64(c.R)*opacity + 0.5)
	dst.Pix[index+1] = uint8(float64(dst.Pix[index+1])*(1-opacity) + float64(c.G)*opacity + 0.5)
	dst.Pix[index+2] = uint8(float64(dst.Pix[index+2])*(1-opacity) + float64(c.B)*opacity + 0.5)
	dst.Pix[index+3] = 255
}

// maskOuterCorners makes the four corners of the final PNG rounded and
// transparent while leaving the interior untouched.
func maskOuterCorners(dst *image.RGBA, radius int) {
	bounds := dst.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	r := radius
	if r <= 0 {
		return
	}
	apply := func(x0, y0, x1, y1 int) {
		for py := y0; py < y1; py++ {
			for px := x0; px < x1; px++ {
				cov := roundedRectCoverage(float64(px), float64(py), float64(w), float64(h), float64(r))
				if cov >= 1 {
					continue
				}
				i := dst.PixOffset(bounds.Min.X+px, bounds.Min.Y+py)
				if cov <= 0 {
					dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 0, 0, 0, 0
					continue
				}
				// image.RGBA stores premultiplied alpha.
				dst.Pix[i] = uint8(float64(dst.Pix[i])*cov + 0.5)
				dst.Pix[i+1] = uint8(float64(dst.Pix[i+1])*cov + 0.5)
				dst.Pix[i+2] = uint8(float64(dst.Pix[i+2])*cov + 0.5)
				dst.Pix[i+3] = uint8(float64(dst.Pix[i+3])*cov + 0.5)
			}
		}
	}
	// Only the four corner squares can fall outside the rounded outline.
	apply(0, 0, r, r)
	apply(w-r, 0, w, r)
	apply(0, h-r, r, h)
	apply(w-r, h-r, w, h)
}

func fillRoundedRect(dst *image.RGBA, x, y, w, h, radius int, c color.RGBA) {
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			outside := roundedRectOutside(float64(px)+0.5, float64(py)+0.5, float64(w), float64(h), float64(radius))
			if outside >= 1 {
				continue
			}
			cov := 1.0
			if outside > -1 {
				cov = roundedRectCoverage(float64(px), float64(py), float64(w), float64(h), float64(radius))
			}
			if cov <= 0 {
				continue
			}
			blendOver(dst, dst.PixOffset(x+px, y+py), c, cov)
		}
	}
}

func strokeRoundedRect(dst *image.RGBA, x, y, w, h, radius int, c color.RGBA, halfWidth, opacity float64) {
	if halfWidth <= 0 {
		return
	}
	thickness := halfWidth * 2
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			outside := roundedRectOutside(float64(px)+0.5, float64(py)+0.5, float64(w), float64(h), float64(radius))
			if outside > 1 || outside < -thickness-1 {
				continue
			}
			ring := roundedRectRingCoverage(float64(px), float64(py), float64(w), float64(h), float64(radius), thickness)
			if ring <= 0 {
				continue
			}
			blendOver(dst, dst.PixOffset(x+px, y+py), c, ring*opacity)
		}
	}
}

func fitText(face font.Face, text string, maxWidth int) string {
	if maxWidth <= 0 || text == "" {
		return ""
	}
	if font.MeasureString(face, text).Ceil() <= maxWidth {
		return text
	}
	const ellipsis = "..."
	ellipsisWidth := font.MeasureString(face, ellipsis).Ceil()
	if ellipsisWidth >= maxWidth {
		return ""
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if font.MeasureString(face, string(runes[:mid])+ellipsis).Ceil() <= maxWidth {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ellipsis
	}
	return string(runes[:lo]) + ellipsis
}
