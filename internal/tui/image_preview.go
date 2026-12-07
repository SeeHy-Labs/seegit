package tui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"path/filepath"
	"strings"

	"github.com/SeeHy-Labs/seegit/internal/tui/theme"
)

const (
	maxImageDimension = 8192
	maxImagePixels    = 32_000_000 // 32 MP

	asciiLuminanceRamp = " .:-=+*#%@"
	rawMetaHexLimit    = 64
)

// isSVGPath reports whether path has an SVG file extension (case-insensitive).
func isSVGPath(path string) bool {
	ext := filepath.Ext(strings.TrimSpace(path))
	return strings.EqualFold(ext, ".svg")
}

// renderImagePreview decodes a raster image (PNG, JPEG, GIF) from data and renders
// a terminal half-block (`▀`) or ASCII-luminance preview fitted within maxW×maxH.
// It validates image dimensions with image.DecodeConfig before decoding pixels to
// guard against decompression bombs.
func renderImagePreview(
	path string,
	data []byte,
	maxW, maxH int,
	noColor bool,
	styles theme.Styles,
) (metaLine string, imgLines []string, rawMetaLines []string, ok bool, errMsg string) {
	if len(data) == 0 {
		hint := detectFormatHint(path, data)
		if hint != "" {
			return "", nil, nil, false, fmt.Sprintf("empty %s image data (0 B)", hint)
		}
		return "", nil, nil, false, "empty image data (0 B)"
	}

	rawHeader := buildRawHexHeaderLines(data, rawMetaHexLimit)

	if isSVGPath(path) {
		raw := append([]string{
			fmt.Sprintf("Format: SVG (vector)  Size: %s (%d B)", formatBytes(int64(len(data))), len(data)),
			"Header (hex):",
		}, rawHeader...)
		return "", nil, raw, false, fmt.Sprintf("SVG vector preview is not supported (%s): raster formats supported are PNG, JPEG, GIF", formatBytes(int64(len(data))))
	}

	cfg, format, cfgErr := image.DecodeConfig(bytes.NewReader(data))
	if cfgErr != nil {
		hint := detectFormatHint(path, data)
		var raw []string
		if hint != "" {
			raw = append(raw, fmt.Sprintf("Format: %s (undecodable)  Size: %s (%d B)", hint, formatBytes(int64(len(data))), len(data)))
		} else {
			raw = append(raw, fmt.Sprintf("Size: %s (%d B)", formatBytes(int64(len(data))), len(data)))
		}
		raw = append(raw, "Header (hex):")
		raw = append(raw, rawHeader...)

		if hint != "" {
			return "", nil, raw, false, fmt.Sprintf("unsupported or corrupt %s image (%s): %v", hint, formatBytes(int64(len(data))), cfgErr)
		}
		return "", nil, raw, false, fmt.Sprintf("unable to decode image (%s): %v", formatBytes(int64(len(data))), cfgErr)
	}

	formatUpper := strings.ToUpper(strings.TrimSpace(format))
	if formatUpper == "" {
		formatUpper = "IMAGE"
	}

	if cfg.Width <= 0 || cfg.Height <= 0 {
		raw := buildImageRawMetaLines(formatUpper, cfg.Width, cfg.Height, 0, len(data), image.Rect(0, 0, cfg.Width, cfg.Height), rawHeader)
		return "", nil, raw, false, fmt.Sprintf("invalid %s image dimensions %d×%d (%s)", formatUpper, cfg.Width, cfg.Height, formatBytes(int64(len(data))))
	}

	pixels := int64(cfg.Width) * int64(cfg.Height)
	if cfg.Width > maxImageDimension || cfg.Height > maxImageDimension || pixels > maxImagePixels {
		raw := buildImageRawMetaLines(formatUpper, cfg.Width, cfg.Height, 0, len(data), image.Rect(0, 0, cfg.Width, cfg.Height), rawHeader)
		return "", nil, raw, false, fmt.Sprintf(
			"%s image %d×%d exceeds preview limit (%d×%d max, %d MP max; %s)",
			formatUpper, cfg.Width, cfg.Height, maxImageDimension, maxImageDimension, maxImagePixels/1_000_000, formatBytes(int64(len(data))),
		)
	}

	var (
		img        image.Image
		frameCount int
		decodeErr  error
	)

	if format == "gif" {
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil {
			decodeErr = err
		} else if len(g.Image) == 0 {
			decodeErr = fmt.Errorf("GIF contains no frames")
		} else {
			frameCount = len(g.Image)
			img = normalizeGIFFrame(g.Image[0], cfg.Width, cfg.Height)
		}
	} else {
		img, _, decodeErr = image.Decode(bytes.NewReader(data))
	}

	if decodeErr != nil {
		raw := buildImageRawMetaLines(formatUpper, cfg.Width, cfg.Height, frameCount, len(data), image.Rect(0, 0, cfg.Width, cfg.Height), rawHeader)
		return "", nil, raw, false, fmt.Sprintf("corrupt or truncated %s image (%d×%d, %s): %v", formatUpper, cfg.Width, cfg.Height, formatBytes(int64(len(data))), decodeErr)
	}

	bounds := img.Bounds()
	metaLine = fmt.Sprintf("%s · %d×%d · %s", formatUpper, cfg.Width, cfg.Height, formatBytes(int64(len(data))))
	if format == "gif" && frameCount > 1 {
		metaLine = fmt.Sprintf("%s · %d frames", metaLine, frameCount)
	}

	rawMetaLines = buildImageRawMetaLines(formatUpper, cfg.Width, cfg.Height, frameCount, len(data), bounds, rawHeader)

	if maxW <= 0 || maxH <= 0 {
		return metaLine, nil, rawMetaLines, true, ""
	}

	dstW, dstH := fitImageDimensions(bounds.Dx(), bounds.Dy(), maxW, maxH*2)
	if dstW <= 0 || dstH <= 0 {
		return metaLine, nil, rawMetaLines, true, ""
	}

	bgR, bgG, bgB := themeBackgroundRGB(styles)
	sampled := downsampleAndComposite(img, dstW, dstH, bgR, bgG, bgB)

	effectiveNoColor := noColor || styles.NoColor
	if effectiveNoColor {
		imgLines = renderASCIILuminance(sampled, dstW, dstH)
	} else {
		imgLines = renderHalfBlockTruecolor(sampled, dstW, dstH, bgR, bgG, bgB)
	}

	return metaLine, imgLines, rawMetaLines, true, ""
}

func normalizeGIFFrame(frame *image.Paletted, screenW, screenH int) image.Image {
	if frame == nil {
		return image.NewRGBA(image.Rect(0, 0, screenW, screenH))
	}
	b := frame.Bounds()
	if b.Min.X == 0 && b.Min.Y == 0 && b.Dx() == screenW && b.Dy() == screenH {
		return frame
	}
	canvas := image.NewRGBA(image.Rect(0, 0, screenW, screenH))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if y < 0 || y >= screenH {
			continue
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			if x < 0 || x >= screenW {
				continue
			}
			canvas.Set(x, y, frame.At(x, y))
		}
	}
	return canvas
}

func fitImageDimensions(srcW, srcH, maxPixW, maxPixH int) (dstW, dstH int) {
	if srcW <= 0 || srcH <= 0 || maxPixW <= 0 || maxPixH <= 0 {
		return 0, 0
	}
	if srcW <= maxPixW && srcH <= maxPixH {
		return srcW, srcH
	}
	scaleW := float64(maxPixW) / float64(srcW)
	scaleH := float64(maxPixH) / float64(srcH)
	scale := math.Min(scaleW, scaleH)

	dstW = max(1, min(maxPixW, int(math.Round(float64(srcW)*scale))))
	dstH = max(1, min(maxPixH, int(math.Round(float64(srcH)*scale))))
	return dstW, dstH
}

type rgbPixel struct {
	r, g, b uint8
}

func downsampleAndComposite(img image.Image, dstW, dstH int, bgR, bgG, bgB uint8) []rgbPixel {
	b := img.Bounds()
	srcW := b.Dx()
	srcH := b.Dy()
	out := make([]rgbPixel, dstW*dstH)

	for dy := 0; dy < dstH; dy++ {
		sy0 := b.Min.Y + (dy*srcH)/dstH
		sy1 := b.Min.Y + ((dy+1)*srcH+dstH-1)/dstH
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		if sy1 > b.Max.Y {
			sy1 = b.Max.Y
		}
		stepY := max(1, (sy1-sy0)/8)

		for dx := 0; dx < dstW; dx++ {
			sx0 := b.Min.X + (dx*srcW)/dstW
			sx1 := b.Min.X + ((dx+1)*srcW+dstW-1)/dstW
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			if sx1 > b.Max.X {
				sx1 = b.Max.X
			}
			stepX := max(1, (sx1-sx0)/8)

			var sumR, sumG, sumB, sumA uint64
			var count uint64
			for sy := sy0; sy < sy1; sy += stepY {
				for sx := sx0; sx < sx1; sx += stepX {
					r, g, bl, a := img.At(sx, sy).RGBA()
					sumR += uint64(r)
					sumG += uint64(g)
					sumB += uint64(bl)
					sumA += uint64(a)
					count++
				}
			}

			if count == 0 {
				out[dy*dstW+dx] = rgbPixel{r: bgR, g: bgG, b: bgB}
				continue
			}

			// Go color.Color.RGBA() returns premultiplied 16-bit values in [0, 65535].
			avgR := float64(sumR) / float64(count) / 65535.0
			avgG := float64(sumG) / float64(count) / 65535.0
			avgB := float64(sumB) / float64(count) / 65535.0
			alpha := float64(sumA) / float64(count) / 65535.0
			invAlpha := 1.0 - alpha

			out[dy*dstW+dx] = rgbPixel{
				r: clampUint8(avgR*255.0 + float64(bgR)*invAlpha),
				g: clampUint8(avgG*255.0 + float64(bgG)*invAlpha),
				b: clampUint8(avgB*255.0 + float64(bgB)*invAlpha),
			}
		}
	}
	return out
}

func clampUint8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func renderHalfBlockTruecolor(pixels []rgbPixel, dstW, dstH int, bgR, bgG, bgB uint8) []string {
	rows := (dstH + 1) / 2
	lines := make([]string, 0, rows)
	bg := rgbPixel{r: bgR, g: bgG, b: bgB}

	for row := 0; row < rows; row++ {
		topY := row * 2
		botY := topY + 1

		var sb strings.Builder
		var prevTop, prevBot rgbPixel
		hasPrev := false

		for x := 0; x < dstW; x++ {
			top := pixels[topY*dstW+x]
			bot := bg
			if botY < dstH {
				bot = pixels[botY*dstW+x]
			}
			if !hasPrev || top != prevTop || bot != prevBot {
				fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", top.r, top.g, top.b, bot.r, bot.g, bot.b)
				prevTop = top
				prevBot = bot
				hasPrev = true
			}
			sb.WriteRune('▀')
		}
		sb.WriteString("\x1b[0m")
		lines = append(lines, sb.String())
	}

	return lines
}

func renderASCIILuminance(pixels []rgbPixel, dstW, dstH int) []string {
	rows := (dstH + 1) / 2
	lines := make([]string, 0, rows)
	rampLen := len(asciiLuminanceRamp)

	for row := 0; row < rows; row++ {
		topY := row * 2
		botY := topY + 1
		hasBot := botY < dstH

		var sb strings.Builder
		sb.Grow(dstW)
		for x := 0; x < dstW; x++ {
			top := pixels[topY*dstW+x]
			lum := pixelLuminance(top)
			if hasBot {
				bot := pixels[botY*dstW+x]
				lum = (lum + pixelLuminance(bot)) * 0.5
			}
			idx := int(math.Round(lum / 255.0 * float64(rampLen-1)))
			if idx < 0 {
				idx = 0
			} else if idx >= rampLen {
				idx = rampLen - 1
			}
			sb.WriteByte(asciiLuminanceRamp[idx])
		}
		lines = append(lines, sb.String())
	}

	return lines
}

func pixelLuminance(p rgbPixel) float64 {
	return 0.2126*float64(p.r) + 0.7152*float64(p.g) + 0.0722*float64(p.b)
}

func themeBackgroundRGB(styles theme.Styles) (uint8, uint8, uint8) {
	c := styles.Palette.Base
	if c == nil {
		return 0x1e, 0x1e, 0x2e
	}
	r, g, b, a := color.RGBAModel.Convert(c).RGBA()
	if a == 0 {
		return 0x1e, 0x1e, 0x2e
	}
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

func buildImageRawMetaLines(formatUpper string, width, height, frameCount, byteLen int, bounds image.Rectangle, hexHeader []string) []string {
	formatSummary := fmt.Sprintf("Format: %s  Dimensions: %d×%d", formatUpper, width, height)
	if frameCount > 1 {
		formatSummary += fmt.Sprintf(" (%d frames)", frameCount)
	}
	boundsSummary := fmt.Sprintf("Bounds: %s  Size: %s (%d B)", bounds.String(), formatBytes(int64(byteLen)), byteLen)

	out := make([]string, 0, 3+len(hexHeader))
	out = append(out, formatSummary, boundsSummary, "Header (hex):")
	out = append(out, hexHeader...)
	return out
}

func buildRawHexHeaderLines(data []byte, limit int) []string {
	n := min(len(data), limit)
	if n == 0 {
		return nil
	}
	const cols = 8
	lines := make([]string, 0, (n+cols-1)/cols)
	for off := 0; off < n; off += cols {
		end := min(off+cols, n)
		var sb strings.Builder
		fmt.Fprintf(&sb, "%04x:", off)
		for i := off; i < off+cols; i++ {
			if i < end {
				fmt.Fprintf(&sb, " %02x", data[i])
			} else {
				sb.WriteString("   ")
			}
		}
		sb.WriteString("  |")
		for i := off; i < end; i++ {
			b := data[i]
			if b >= 0x20 && b <= 0x7e {
				sb.WriteByte(b)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteByte('|')
		lines = append(lines, sb.String())
	}
	return lines
}

func detectFormatHint(path string, data []byte) string {
	switch {
	case len(data) >= 8 && bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "PNG"
	case len(data) >= 3 && bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "JPEG"
	case len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		return "GIF"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "WEBP"
	case len(data) >= 2 && bytes.HasPrefix(data, []byte("BM")):
		return "BMP"
	case len(data) >= 4 && (bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))):
		return "TIFF"
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		brand := strings.TrimSpace(string(data[8:12]))
		if brand != "" {
			return strings.ToUpper(brand)
		}
	}

	ext := strings.TrimPrefix(strings.ToUpper(filepath.Ext(strings.TrimSpace(path))), ".")
	if ext == "JPG" {
		return "JPEG"
	}
	return ext
}
