package tui

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

func TestImagePreviewIsSVGPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{path: "logo.svg", want: true},
		{path: "assets/icons/LOGO.SVG", want: true},
		{path: "  dir/badge.Svg  ", want: true},
		{path: ".svg", want: true},
		{path: "logo.png", want: false},
		{path: "logo.jpg", want: false},
		{path: "logo.webp", want: false},
		{path: "svg.png", want: false},
		{path: "svg", want: false},
		{path: "", want: false},
	}

	for _, tc := range cases {
		if got := isSVGPath(tc.path); got != tc.want {
			t.Errorf("isSVGPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestImagePreviewPNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			if y < 2 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
			}
		}
	}
	data := encodePNGForTest(t, img)
	styles := theme.NewStyles(theme.Default(), false)

	metaLine, imgLines, rawMetaLines, ok, errMsg := renderImagePreview("assets/test.png", data, 40, 20, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("expected ok=true, errMsg='', got ok=%v errMsg=%q", ok, errMsg)
	}
	if !strings.HasPrefix(metaLine, "PNG · 8×4 · ") {
		t.Fatalf("unexpected metaLine: %q", metaLine)
	}
	if len(imgLines) != 2 {
		t.Fatalf("expected 2 half-block lines for 8x4 image, got %d", len(imgLines))
	}
	for i, line := range imgLines {
		if w := lipgloss.Width(line); w != 8 {
			t.Errorf("line %d display width = %d, want 8", i, w)
		}
		if !strings.Contains(line, "▀") {
			t.Errorf("line %d missing half-block rune: %q", i, line)
		}
		if !strings.HasSuffix(line, "\x1b[0m") {
			t.Errorf("line %d missing reset suffix: %q", i, line)
		}
	}
	if !strings.Contains(imgLines[0], "\x1b[38;2;255;0;0;48;2;255;0;0m") {
		t.Errorf("top row expected solid red truecolor sequence, got %q", imgLines[0])
	}
	if !strings.Contains(imgLines[1], "\x1b[38;2;0;0;255;48;2;0;0;255m") {
		t.Errorf("bottom row expected solid blue truecolor sequence, got %q", imgLines[1])
	}

	rawJoined := strings.Join(rawMetaLines, "\n")
	if !strings.Contains(rawJoined, "Format: PNG") || !strings.Contains(rawJoined, "8×4") {
		t.Errorf("rawMetaLines missing format/dimensions summary: %q", rawJoined)
	}
	if !strings.Contains(rawJoined, "89 50 4e 47") {
		t.Errorf("rawMetaLines missing PNG magic hex header: %q", rawJoined)
	}
}

func TestImagePreviewOddHeightUsesBackgroundForBottomHalf(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 10, G: 200, B: 30, A: 255})
		}
	}
	data := encodePNGForTest(t, img)
	styles := theme.NewStyles(theme.ByName("Catppuccin Mocha"), false) // Base #1e1e2e -> 30,30,46

	_, imgLines, _, ok, errMsg := renderImagePreview("odd.png", data, 10, 10, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("unexpected failure: %q", errMsg)
	}
	if len(imgLines) != 2 {
		t.Fatalf("expected 2 rows for height 3, got %d", len(imgLines))
	}
	if !strings.Contains(imgLines[1], "\x1b[38;2;10;200;30;48;2;30;30;46m") {
		t.Fatalf("expected odd bottom row to pair pixel fg with theme bg (30,30,46), got %q", imgLines[1])
	}
}

func TestImagePreviewTransparentPNGAlphaComposite(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		// Left half: fully transparent
		img.SetNRGBA(0, y, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
		img.SetNRGBA(1, y, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
		// Right half: ~50% translucent white
		img.SetNRGBA(2, y, color.NRGBA{R: 255, G: 255, B: 255, A: 128})
		img.SetNRGBA(3, y, color.NRGBA{R: 255, G: 255, B: 255, A: 128})
	}
	data := encodePNGForTest(t, img)

	// Dark theme background (#1e1e2e -> 30,30,46).
	darkStyles := theme.NewStyles(theme.ByName("Catppuccin Mocha"), false)
	_, darkLines, _, ok, errMsg := renderImagePreview("alpha.png", data, 20, 10, false, darkStyles)
	if !ok || errMsg != "" {
		t.Fatalf("dark theme alpha render failed: %q", errMsg)
	}
	if len(darkLines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(darkLines))
	}
	if !strings.Contains(darkLines[0], "38;2;30;30;46;48;2;30;30;46m") {
		t.Errorf("expected transparent cells composited onto Mocha Base (30,30,46), got %q", darkLines[0])
	}
	if !strings.Contains(darkLines[0], "38;2;143;143;151;48;2;143;143;151m") {
		t.Errorf("expected 50%% white composited onto Mocha Base ~(143,143,151), got %q", darkLines[0])
	}

	// Light theme background (#eff1f5 -> 239,241,245).
	lightStyles := theme.NewStyles(theme.ByName("Catppuccin Latte"), false)
	_, lightLines, _, ok, errMsg := renderImagePreview("alpha.png", data, 20, 10, false, lightStyles)
	if !ok || errMsg != "" {
		t.Fatalf("light theme alpha render failed: %q", errMsg)
	}
	if !strings.Contains(lightLines[0], "38;2;239;241;245;48;2;239;241;245m") {
		t.Errorf("expected transparent cells composited onto Latte Base (239,241,245), got %q", lightLines[0])
	}

	// Zero Styles fallback to dark neutral (30,30,46).
	_, zeroLines, _, ok, errMsg := renderImagePreview("alpha.png", data, 20, 10, false, theme.Styles{})
	if !ok || errMsg != "" {
		t.Fatalf("zero styles alpha render failed: %q", errMsg)
	}
	if !strings.Contains(zeroLines[0], "38;2;30;30;46;48;2;30;30;46m") {
		t.Errorf("expected zero Styles transparent cells to use dark neutral (30,30,46), got %q", zeroLines[0])
	}
}

func TestImagePreviewJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 20; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(x * 12),
				G: uint8(y * 25),
				B: 180,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode failed: %v", err)
	}

	styles := theme.NewStyles(theme.Default(), false)
	metaLine, imgLines, rawMetaLines, ok, errMsg := renderImagePreview("photo.jpg", buf.Bytes(), 40, 20, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("expected ok=true, got ok=%v errMsg=%q", ok, errMsg)
	}
	if !strings.HasPrefix(metaLine, "JPEG · 20×10 · ") {
		t.Fatalf("unexpected metaLine: %q", metaLine)
	}
	if len(imgLines) != 5 {
		t.Fatalf("expected 5 rows for 20x10 JPEG, got %d", len(imgLines))
	}
	for i, line := range imgLines {
		if w := lipgloss.Width(line); w != 20 {
			t.Errorf("line %d display width = %d, want 20", i, w)
		}
		if !strings.Contains(line, "\x1b[38;2;") {
			t.Errorf("line %d missing truecolor escape", i)
		}
	}
	if raw := strings.Join(rawMetaLines, "\n"); !strings.Contains(raw, "ff d8 ff") {
		t.Errorf("rawMetaLines missing JPEG SOI header: %q", raw)
	}
}

func TestImagePreviewGIFSingleAndMultiFrame(t *testing.T) {
	palette := color.Palette{
		color.RGBA{R: 0, G: 0, B: 0, A: 255},
		color.RGBA{R: 255, G: 128, B: 0, A: 255},
		color.RGBA{R: 0, G: 200, B: 255, A: 255},
	}

	// Single-frame GIF.
	frameSingle := image.NewPaletted(image.Rect(0, 0, 10, 6), palette)
	for y := 0; y < 6; y++ {
		for x := 0; x < 10; x++ {
			frameSingle.SetColorIndex(x, y, 1)
		}
	}
	var singleBuf bytes.Buffer
	if err := gif.Encode(&singleBuf, frameSingle, nil); err != nil {
		t.Fatalf("gif.Encode failed: %v", err)
	}

	styles := theme.NewStyles(theme.Default(), false)
	metaSingle, linesSingle, _, ok, errMsg := renderImagePreview("static.gif", singleBuf.Bytes(), 20, 10, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("single GIF failed: %q", errMsg)
	}
	if !strings.HasPrefix(metaSingle, "GIF · 10×6 · ") {
		t.Errorf("unexpected single GIF metaLine: %q", metaSingle)
	}
	if strings.Contains(metaSingle, "frames") {
		t.Errorf("single-frame GIF metaLine should not mention frames: %q", metaSingle)
	}
	if len(linesSingle) != 3 {
		t.Errorf("expected 3 rows for 10x6 GIF, got %d", len(linesSingle))
	}

	// Multi-frame GIF (3 frames; frame 0 has sub-rect offset inside 12x8 screen).
	f0 := image.NewPaletted(image.Rect(2, 2, 10, 6), palette)
	for y := 2; y < 6; y++ {
		for x := 2; x < 10; x++ {
			f0.SetColorIndex(x, y, 2)
		}
	}
	f1 := image.NewPaletted(image.Rect(0, 0, 12, 8), palette)
	f2 := image.NewPaletted(image.Rect(0, 0, 12, 8), palette)
	anim := &gif.GIF{
		Image: []*image.Paletted{f0, f1, f2},
		Delay: []int{10, 10, 10},
		Config: image.Config{
			ColorModel: palette,
			Width:      12,
			Height:     8,
		},
	}
	var multiBuf bytes.Buffer
	if err := gif.EncodeAll(&multiBuf, anim); err != nil {
		t.Fatalf("gif.EncodeAll failed: %v", err)
	}

	metaMulti, linesMulti, rawMulti, ok, errMsg := renderImagePreview("anim.gif", multiBuf.Bytes(), 30, 20, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("multi GIF failed: %q", errMsg)
	}
	if !strings.Contains(metaMulti, "GIF · 12×8 · ") || !strings.Contains(metaMulti, "· 3 frames") {
		t.Errorf("multi-frame GIF metaLine missing dimensions or frame count: %q", metaMulti)
	}
	if len(linesMulti) != 4 {
		t.Errorf("expected 4 rows for 12x8 GIF, got %d", len(linesMulti))
	}
	for i, line := range linesMulti {
		if w := lipgloss.Width(line); w != 12 {
			t.Errorf("multi GIF line %d width = %d, want 12", i, w)
		}
	}
	rawJoined := strings.Join(rawMulti, "\n")
	if !strings.Contains(rawJoined, "3 frames") || !strings.Contains(rawJoined, "47 49 46 38") {
		t.Errorf("multi GIF rawMetaLines missing frame count or GIF8 header: %q", rawJoined)
	}
}

func TestImagePreviewAspectDownsampleAndNarrowWidths(t *testing.T) {
	styles := theme.NewStyles(theme.Default(), false)

	// Wide 120x30 (4:1) fitted into maxW=20, maxH=20 -> dst 20x5 -> 3 lines of width 20.
	wide := image.NewRGBA(image.Rect(0, 0, 120, 30))
	wideData := encodePNGForTest(t, wide)
	_, wideLines, _, ok, errMsg := renderImagePreview("wide.png", wideData, 20, 20, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("wide downsample failed: %q", errMsg)
	}
	if len(wideLines) != 3 {
		t.Fatalf("expected 3 rows for 120x30 -> 20x5, got %d", len(wideLines))
	}
	for i, line := range wideLines {
		if w := lipgloss.Width(line); w != 20 {
			t.Errorf("wide line %d width = %d, want 20", i, w)
		}
	}

	// Tall 30x120 (1:4) fitted into maxW=40, maxH=10 (maxPix=40x20) -> dst 5x20 -> 10 lines of width 5.
	tall := image.NewRGBA(image.Rect(0, 0, 30, 120))
	tallData := encodePNGForTest(t, tall)
	_, tallLines, _, ok, errMsg := renderImagePreview("tall.png", tallData, 40, 10, false, styles)
	if !ok || errMsg != "" {
		t.Fatalf("tall downsample failed: %q", errMsg)
	}
	if len(tallLines) != 10 {
		t.Fatalf("expected 10 rows for 30x120 -> 5x20, got %d", len(tallLines))
	}
	for i, line := range tallLines {
		if w := lipgloss.Width(line); w != 5 {
			t.Errorf("tall line %d width = %d, want 5", i, w)
		}
	}

	// Very narrow constraints should never panic or exceed maxW/maxH.
	for _, dims := range [][2]int{{1, 1}, {2, 2}, {3, 1}, {1, 3}, {5, 3}} {
		maxW, maxH := dims[0], dims[1]
		_, narrowLines, _, ok, errMsg := renderImagePreview("narrow.png", wideData, maxW, maxH, false, styles)
		if !ok || errMsg != "" {
			t.Fatalf("narrow %dx%d failed: %q", maxW, maxH, errMsg)
		}
		if len(narrowLines) == 0 || len(narrowLines) > maxH {
			t.Errorf("narrow %dx%d line count = %d, want 1..%d", maxW, maxH, len(narrowLines), maxH)
		}
		for i, line := range narrowLines {
			if w := lipgloss.Width(line); w <= 0 || w > maxW {
				t.Errorf("narrow %dx%d line %d width = %d, want <= %d", maxW, maxH, i, w, maxW)
			}
		}
	}

	// Zero dimensions yield valid metadata with empty imgLines.
	meta, zeroLines, _, ok, errMsg := renderImagePreview("zero.png", wideData, 0, 10, false, styles)
	if !ok || errMsg != "" || meta == "" || len(zeroLines) != 0 {
		t.Fatalf("expected ok=true, meta non-empty, empty imgLines for maxW=0; got ok=%v meta=%q lines=%d err=%q", ok, meta, len(zeroLines), errMsg)
	}
}

func TestImagePreviewNoColorASCII(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 6, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 6; x++ {
			switch {
			case x < 2:
				img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			case x < 4:
				img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 128, A: 255})
			default:
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	data := encodePNGForTest(t, img)

	for _, tc := range []struct {
		name    string
		noColor bool
		styles  theme.Styles
	}{
		{name: "explicit noColor", noColor: true, styles: theme.NewStyles(theme.Default(), false)},
		{name: "styles NoColor", noColor: false, styles: theme.NewStyles(theme.Default(), true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, imgLines, _, ok, errMsg := renderImagePreview("ramp.png", data, 40, 20, tc.noColor, tc.styles)
			if !ok || errMsg != "" {
				t.Fatalf("ASCII render failed: %q", errMsg)
			}
			if len(imgLines) != 2 {
				t.Fatalf("expected 2 ASCII lines, got %d", len(imgLines))
			}
			for i, line := range imgLines {
				if strings.Contains(line, "\x1b") {
					t.Errorf("line %d contains ANSI escape in noColor mode: %q", i, line)
				}
				if w := lipgloss.Width(line); w != 6 {
					t.Errorf("line %d width = %d, want 6", i, w)
				}
				for j := 0; j < len(line); j++ {
					if !strings.ContainsRune(asciiLuminanceRamp, rune(line[j])) {
						t.Errorf("line %d char %q outside ASCII ramp", i, line[j])
					}
				}
				if line[:2] != "  " {
					t.Errorf("line %d expected spaces for black columns, got %q", i, line[:2])
				}
				if line[4:6] != "@@" {
					t.Errorf("line %d expected @@ for white columns, got %q", i, line[4:6])
				}
			}
		})
	}
}

func TestImagePreviewDecompressionBombGuard(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{name: "PNG width > 8192", data: makeSyntheticPNGHeader(8193, 10)},
		{name: "PNG height > 8192", data: makeSyntheticPNGHeader(10, 8193)},
		{name: "PNG pixels > 32MP", data: makeSyntheticPNGHeader(6000, 6000)},
		{name: "GIF 9000x9000", data: makeSyntheticGIFHeader(9000, 9000)},
	}

	styles := theme.NewStyles(theme.Default(), false)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, imgLines, rawMeta, ok, errMsg := renderImagePreview("bomb.png", tc.data, 40, 20, false, styles)
			if ok {
				t.Fatalf("expected decompression bomb to be rejected, got ok=true")
			}
			if len(imgLines) != 0 {
				t.Errorf("expected no imgLines on rejected image, got %d", len(imgLines))
			}
			if !strings.Contains(errMsg, "exceeds preview limit") {
				t.Errorf("expected limit error message, got %q", errMsg)
			}
			if len(rawMeta) == 0 {
				t.Errorf("expected rawMetaLines to still report header/dimensions")
			}
		})
	}
}

func TestImagePreviewUnsupportedAndCorrupt(t *testing.T) {
	styles := theme.NewStyles(theme.Default(), false)

	// Empty payload.
	_, _, _, ok, errMsg := renderImagePreview("empty.png", nil, 40, 20, false, styles)
	if ok || !strings.Contains(errMsg, "empty") {
		t.Errorf("expected empty error, got ok=%v err=%q", ok, errMsg)
	}

	// Unsupported WebP payload.
	webpData := []byte("RIFF\x24\x00\x00\x00WEBPVP8 \x18\x00\x00\x00\x30\x01\x00\x9d\x01\x2a\x01\x00\x01\x00")
	_, _, rawWebp, ok, errMsg := renderImagePreview("photo.webp", webpData, 40, 20, false, styles)
	if ok || !strings.Contains(errMsg, "WEBP") {
		t.Errorf("expected WEBP unsupported error, got ok=%v err=%q", ok, errMsg)
	}
	if len(rawWebp) == 0 || !strings.Contains(strings.Join(rawWebp, "\n"), "52 49 46 46") {
		t.Errorf("expected RIFF hex header in rawMetaLines for webp, got %v", rawWebp)
	}

	// SVG payload passed to raster renderer.
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"></svg>`)
	_, _, _, ok, errMsg = renderImagePreview("icon.svg", svgData, 40, 20, false, styles)
	if ok || !strings.Contains(errMsg, "SVG") {
		t.Errorf("expected SVG error, got ok=%v err=%q", ok, errMsg)
	}

	// Valid PNG header (16x16) with truncated pixel stream.
	validPNG := encodePNGForTest(t, image.NewRGBA(image.Rect(0, 0, 16, 16)))
	truncatedPNG := validPNG[:len(validPNG)-12]
	_, _, rawTrunc, ok, errMsg := renderImagePreview("broken.png", truncatedPNG, 40, 20, false, styles)
	if ok || !strings.Contains(errMsg, "PNG") || !strings.Contains(errMsg, "16×16") {
		t.Errorf("expected corrupt/truncated PNG error with dimensions, got ok=%v err=%q", ok, errMsg)
	}
	if len(rawTrunc) == 0 {
		t.Errorf("expected rawMetaLines on truncated PNG")
	}

	// Arbitrary garbage bytes.
	_, _, _, ok, errMsg = renderImagePreview("mystery.bin", []byte("not an image at all"), 40, 20, false, styles)
	if ok || errMsg == "" {
		t.Errorf("expected failure on random garbage, got ok=%v err=%q", ok, errMsg)
	}
}

func encodePNGForTest(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	return buf.Bytes()
}

func makeSyntheticPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // RGBA

	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
	buf.Write(lenBuf[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])

	crc := crc32.NewIEEE()
	crc.Write([]byte("IHDR"))
	crc.Write(ihdr[:])
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	buf.Write(crcBuf[:])

	return buf.Bytes()
}

func makeSyntheticGIFHeader(width, height uint16) []byte {
	var buf bytes.Buffer
	buf.WriteString("GIF89a")
	var dims [4]byte
	binary.LittleEndian.PutUint16(dims[0:2], width)
	binary.LittleEndian.PutUint16(dims[2:4], height)
	buf.Write(dims[:])
	buf.Write([]byte{0x00, 0x00, 0x00, ';'})
	return buf.Bytes()
}
