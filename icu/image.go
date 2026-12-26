package icu

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	stdDraw "image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// FindWebPEncoder locates a cwebp binary for fast lossy WebP compression.
func FindWebPEncoder() string {
	if p, err := exec.LookPath("cwebp"); err == nil {
		return p
	}
	for _, cand := range []string{"/opt/homebrew/bin/cwebp", "/usr/local/bin/cwebp", "/usr/bin/cwebp"} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

// FindFFmpeg locates an ffmpeg binary for WebP compression when cwebp is absent.
func FindFFmpeg() string {
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	for _, cand := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg", "/usr/bin/ffmpeg"} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

// ParseCrop parses a pixel crop rectangle "x,y,w,h" (non-negative x,y; positive w,h).
func ParseCrop(s string) (image.Rectangle, error) {
	parts := strings.Split(strings.TrimSpace(s), ",")
	if len(parts) != 4 {
		return image.Rectangle{}, fmt.Errorf("invalid crop %q: expected x,y,w,h", s)
	}
	var vals [4]int
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return image.Rectangle{}, fmt.Errorf("invalid crop %q: expected integer x,y,w,h", s)
		}
		vals[i] = n
	}
	x, y, w, h := vals[0], vals[1], vals[2], vals[3]
	if x < 0 || y < 0 || w <= 0 || h <= 0 {
		return image.Rectangle{}, fmt.Errorf("invalid crop %q: x,y must be >= 0 and w,h must be > 0", s)
	}
	return image.Rect(x, y, x+w, y+h), nil
}

// CropAndCompressForTurn optionally crops raw image bytes to crop, scales down to maxWidth,
// and compresses to lossy WebP (or JPEG fallback). Returns compressed bytes, MIME type,
// output width/height, and original width/height.
func CropAndCompressForTurn(raw []byte, crop *image.Rectangle, maxWidth, quality int) ([]byte, string, int, int, int, int, error) {
	if maxWidth <= 0 {
		maxWidth = DefaultMaxWidth
	}
	if quality <= 0 {
		quality = 82
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, 0, 0, fmt.Errorf("decode image: %w", err)
	}
	if crop == nil {
		if format == "webp" && cfg.Width <= maxWidth && len(raw) <= 512<<10 {
			return raw, "image/webp", cfg.Width, cfg.Height, cfg.Width, cfg.Height, nil
		}
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, 0, 0, fmt.Errorf("decode image: %w", err)
	}
	var work image.Image = src
	if crop != nil {
		b := src.Bounds()
		shifted := crop.Add(b.Min)
		clamped := shifted.Intersect(b)
		if clamped.Empty() {
			return nil, "", 0, 0, cfg.Width, cfg.Height, fmt.Errorf("crop %d,%d,%d,%d is outside image bounds %dx%d", crop.Min.X, crop.Min.Y, crop.Dx(), crop.Dy(), b.Dx(), b.Dy())
		}
		dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx(), clamped.Dy()))
		stdDraw.Draw(dst, dst.Bounds(), src, clamped.Min, stdDraw.Src)
		work = dst
	}
	scaled := ResizeMaxWidth(work, maxWidth)
	b := scaled.Bounds()
	w, h := b.Dx(), b.Dy()
	var buf bytes.Buffer
	if FindWebPEncoder() != "" {
		if err := encodeImage(&buf, scaled, "webp", quality); err == nil && buf.Len() > 0 {
			return buf.Bytes(), "image/webp", w, h, cfg.Width, cfg.Height, nil
		}
		buf.Reset()
	}
	if ff := FindFFmpeg(); ff != "" {
		if err := encodeWebPFFmpeg(&buf, scaled, ff, quality); err == nil && buf.Len() > 0 {
			return buf.Bytes(), "image/webp", w, h, cfg.Width, cfg.Height, nil
		}
		buf.Reset()
	}
	if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: quality}); err != nil {
		return nil, "", 0, 0, cfg.Width, cfg.Height, err
	}
	return buf.Bytes(), "image/jpeg", w, h, cfg.Width, cfg.Height, nil
}

// CompressForTurn scales raw image bytes down to maxWidth and compresses to lossy WebP
// locally (via cwebp or ffmpeg, falling back to JPEG if neither encoder is installed).
// Already-compact WebP images within maxWidth and <= 512 KiB are kept as-is.
func CompressForTurn(raw []byte, maxWidth, quality int) ([]byte, string, int, int, error) {
	out, mime, w, h, _, _, err := CropAndCompressForTurn(raw, nil, maxWidth, quality)
	return out, mime, w, h, err
}

func encodeWebPFFmpeg(w io.Writer, img image.Image, ffmpegPath string, quality int) error {
	var in, stderr bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&in, img); err != nil {
		return err
	}
	// Use image2pipe so older ffmpeg versions do not leave RIFF size as 0 on non-seekable stdout.
	cmd := exec.Command(ffmpegPath, "-v", "error", "-f", "image2pipe", "-vcodec", "png", "-i", "-", "-c:v", "libwebp", "-quality", fmt.Sprint(quality), "-f", "image2pipe", "-")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &in, w, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg webp failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// ResolveFormat resolves "auto" into "webp" (when cwebp is available) or "jpg".
func ResolveFormat(format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	switch f {
	case "", "auto":
		if FindWebPEncoder() != "" {
			return "webp", nil
		}
		return "jpg", nil
	case "webp":
		if FindWebPEncoder() == "" {
			return "", fmt.Errorf("webp encoding requires cwebp in PATH (or use --format jpg/png)")
		}
		return "webp", nil
	case "jpg", "jpeg":
		return "jpg", nil
	case "png":
		return "png", nil
	default:
		return "", fmt.Errorf("unsupported format %q (use auto, webp, jpg, or png)", format)
	}
}

// ResizeMaxWidth scales src down proportionally so its width is at most maxWidth using high-quality CatmullRom.
func ResizeMaxWidth(src image.Image, maxWidth int) *image.RGBA {
	return resizeMaxWidth(src, maxWidth, draw.CatmullRom)
}

// ResizeMaxWidthFast scales src down using ApproxBiLinear (~7x faster than CatmullRom),
// ideal for intermediate script steps where only landmark detection runs.
func ResizeMaxWidthFast(src image.Image, maxWidth int) *image.RGBA {
	return resizeMaxWidth(src, maxWidth, draw.ApproxBiLinear)
}

func resizeMaxWidth(src image.Image, maxWidth int, scaler draw.Scaler) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	if maxWidth <= 0 || w <= maxWidth {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		stdDraw.Draw(dst, dst.Bounds(), src, b.Min, stdDraw.Src)
		return dst
	}
	nw := maxWidth
	nh := max(1, (h*nw+w/2)/w)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	scaler.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// CropImage returns a 0-based *image.RGBA cropped to r (clamped to src bounds).
func CropImage(src image.Image, r image.Rectangle) *image.RGBA {
	b := src.Bounds()
	clamped := r.Intersect(b)
	if clamped.Empty() {
		clamped = b
	}
	dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx(), clamped.Dy()))
	stdDraw.Draw(dst, dst.Bounds(), src, clamped.Min, stdDraw.Src)
	return dst
}

// DrawMarkers adds a subtle cursor crosshair and last-action red ring on top of
// the uimark overlay so the model can visually verify where the last click landed.
func DrawMarkers(dst *image.RGBA, cursor *Point, lastAction *Point) {
	b := dst.Bounds()
	if lastAction != nil && image.Pt(lastAction.X, lastAction.Y).In(b) {
		drawRing(dst, lastAction.X, lastAction.Y, 9, color.RGBA{255, 59, 48, 255}, color.RGBA{255, 255, 255, 255})
	}
	if cursor != nil && image.Pt(cursor.X, cursor.Y).In(b) {
		drawCrosshair(dst, cursor.X, cursor.Y, 10, color.RGBA{0, 255, 128, 255}, color.RGBA{12, 18, 28, 255})
	}
}

func drawRing(dst *image.RGBA, cx, cy, r int, fg, border color.RGBA) {
	b := dst.Bounds()
	set := func(x, y int, c color.RGBA) {
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			dst.SetRGBA(x, y, c)
		}
	}
	for dy := -r - 2; dy <= r+2; dy++ {
		for dx := -r - 2; dx <= r+2; dx++ {
			d2 := dx*dx + dy*dy
			if d2 >= (r-1)*(r-1) && d2 <= (r+1)*(r+1) {
				set(cx+dx, cy+dy, fg)
			} else if d2 >= (r-2)*(r-2) && d2 <= (r+2)*(r+2) {
				set(cx+dx, cy+dy, border)
			}
		}
	}
}

func drawCrosshair(dst *image.RGBA, cx, cy, arm int, fg, border color.RGBA) {
	b := dst.Bounds()
	set := func(x, y int, c color.RGBA) {
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			dst.SetRGBA(x, y, c)
		}
	}
	// Outer dark outline then bright inner cross.
	for d := -arm; d <= arm; d++ {
		if d >= -2 && d <= 2 {
			continue
		}
		set(cx+d, cy-1, border)
		set(cx+d, cy+1, border)
		set(cx-1, cy+d, border)
		set(cx+1, cy+d, border)
	}
	for d := -arm; d <= arm; d++ {
		if d >= -2 && d <= 2 {
			continue
		}
		set(cx+d, cy, fg)
		set(cx, cy+d, fg)
	}
	set(cx, cy, fg)
}

// EncodeImage atomically writes a CLI screenshot.
func EncodeImage(img image.Image, path, format string, quality int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	err = encodeImage(f, img, format, quality)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func encodeImage(w io.Writer, img image.Image, format string, quality int) error {
	if quality <= 0 {
		quality = DefaultQuality
	}
	switch format {
	case "webp":
		cwebp := FindWebPEncoder()
		if cwebp == "" {
			return fmt.Errorf("cwebp not found")
		}
		var buf, stderr bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.NoCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return err
		}
		cmd := exec.Command(cwebp, "-quiet", "-q", fmt.Sprint(quality), "-m", "1", "-o", "-", "--", "-")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = &buf, w, &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("cwebp failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
		}
		return nil
	case "jpg", "jpeg":
		return jpeg.Encode(w, img, &jpeg.Options{Quality: quality})
	case "png":
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		return enc.Encode(w, img)
	default:
		return fmt.Errorf("unknown image format %q", format)
	}
}

// SaveFastCache retains a full-size JPEG for zoom and tracking between CLI invocations.
func SaveFastCache(img image.Image, path string) error {
	return EncodeImage(img, path, "jpg", 94)
}

// LoadImageFile decodes a cached image from disk.
func LoadImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

// compositePopupImage draws the overlapping portion of a top-level popup/menu
// screenshot (at screen origin popX, popY) onto a bound window screenshot (at
// screen origin winX, winY).
func compositePopupImage(dst *image.RGBA, winX, winY int, src image.Image, popX, popY int) bool {
	if dst == nil || src == nil {
		return false
	}
	db := dst.Bounds()
	sb := src.Bounds()
	winRect := image.Rect(winX, winY, winX+db.Dx(), winY+db.Dy())
	popRect := image.Rect(popX, popY, popX+sb.Dx(), popY+sb.Dy())
	inter := winRect.Intersect(popRect)
	if inter.Empty() {
		return false
	}
	dstRect := image.Rect(
		inter.Min.X-winX+db.Min.X,
		inter.Min.Y-winY+db.Min.Y,
		inter.Max.X-winX+db.Min.X,
		inter.Max.Y-winY+db.Min.Y,
	)
	srcPt := image.Pt(inter.Min.X-popX+sb.Min.X, inter.Min.Y-popY+sb.Min.Y)
	draw.Draw(dst, dstRect, src, srcPt, draw.Src)
	return true
}
