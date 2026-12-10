package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "image/gif" // decoders
	_ "image/png"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// ErrNoThumbnail: the file is not a photo or video this server can draw.
var ErrNoThumbnail = errors.New("no thumbnail for this file")

// Tools are the optional programs used for HEIC photos and videos.
type Tools struct {
	FFmpeg      string // "" when not installed
	FFprobe     string
	HeifConvert string
	// MaxPixels refuses to decode larger images (memory); 0 means 120 MP.
	MaxPixels int
}

// LookTools finds the programs on PATH (or the given names).
func LookTools(ffmpeg, ffprobe, heif string) Tools {
	find := func(name string) string {
		if name == "" {
			return ""
		}
		p, err := exec.LookPath(name)
		if err != nil {
			return ""
		}
		return p
	}
	return Tools{FFmpeg: find(ffmpeg), FFprobe: find(ffprobe), HeifConvert: find(heif)}
}

func (t Tools) maxPixels() int {
	if t.MaxPixels > 0 {
		return t.MaxPixels
	}
	return 120_000_000
}

// Thumbnail writes a JPEG of src whose longest side is at most size to dst
// (atomically). It returns ErrNoThumbnail for files it cannot draw.
func (t Tools) Thumbnail(ctx context.Context, src, dst string, size int) error {
	typ, err := sniffFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	defer os.Remove(tmp)
	switch {
	case typ.Kind == Image && typ.Browser:
		err = t.imageThumb(src, tmp, size)
	case typ.Kind == Image: // HEIC, AVIF
		err = t.heifThumb(ctx, src, tmp, size)
	case typ.Kind == Video:
		err = t.videoThumb(ctx, src, tmp, size)
	default:
		return ErrNoThumbnail
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func sniffFile(path string) (Type, error) {
	f, err := os.Open(path)
	if err != nil {
		return Type{}, err
	}
	defer f.Close()
	buf := make([]byte, sniffLen)
	n, _ := io.ReadFull(f, buf)
	return SniffNamed(buf[:n], filepath.Base(path)), nil
}

// SniffFile says what the file at path is.
func SniffFile(path string) (Type, error) { return sniffFile(path) }

func (t Tools) imageThumb(src, dst string, size int) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return ErrNoThumbnail
	}
	if cfg.Width*cfg.Height > t.maxPixels() {
		return ErrNoThumbnail
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return ErrNoThumbnail
	}
	orientation := 0
	if _, err := f.Seek(0, 0); err == nil {
		if x, err := ReadJPEGExif(f); err == nil {
			orientation = x.Orientation
		}
	}
	return writeJPEG(dst, orient(scale(img, size), orientation))
}

// heifThumb converts with heif-convert (which applies the photo's rotation),
// else with ffmpeg.
func (t Tools) heifThumb(ctx context.Context, src, dst string, size int) error {
	if t.HeifConvert == "" {
		if t.FFmpeg == "" {
			return ErrNoThumbnail
		}
		return t.videoThumb(ctx, src, dst, size)
	}
	dir, err := os.MkdirTemp(filepath.Dir(dst), "heif-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "out.jpg")
	if err := run(ctx, t.HeifConvert, "-q", "90", src, out); err != nil {
		if t.FFmpeg != "" && ctx.Err() == nil { // e.g. no HEVC decoder plugin
			return t.videoThumb(ctx, src, dst, size)
		}
		return err
	}
	if _, err := os.Stat(out); err != nil { // several images: out-1.jpg, …
		m, _ := filepath.Glob(filepath.Join(dir, "out*.jpg"))
		if len(m) == 0 {
			return ErrNoThumbnail
		}
		out = m[0]
	}
	return t.imageThumb(out, dst, size)
}

func (t Tools) videoThumb(ctx context.Context, src, dst string, size int) error {
	if t.FFmpeg == "" {
		return ErrNoThumbnail
	}
	vf := fmt.Sprintf("scale=w=%d:h=%d:force_original_aspect_ratio=decrease", size, size)
	frame := func(at string) error {
		return run(ctx, t.FFmpeg, "-nostdin", "-v", "error", "-y", "-ss", at, "-i", src,
			"-frames:v", "1", "-vf", vf, "-q:v", "4", "-f", "image2", "-c:v", "mjpeg", dst)
	}
	err := frame("1")
	if st, serr := os.Stat(dst); err != nil || serr != nil || st.Size() == 0 { // shorter than a second
		err = frame("0")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if st, serr := os.Stat(dst); err != nil || serr != nil || st.Size() == 0 {
		return ErrNoThumbnail // no picture in it (audio in an MP4, a damaged file)
	}
	return nil
}

// run runs a tool with a time limit; its output (which can name the file) is dropped.
func run(ctx context.Context, bin string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp"}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s failed: %w", filepath.Base(bin), err)
	}
	return nil
}

// scale fits img in size×size: a fast pass down to twice the size, then a good one.
func scale(img image.Image, size int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= size && h <= size {
		return img
	}
	fit := func(w, h, s int) (int, int) {
		if w >= h {
			return s, max(1, h*s/w)
		}
		return max(1, w*s/h), s
	}
	if w > 4*size || h > 4*size {
		iw, ih := fit(w, h, 2*size)
		mid := image.NewRGBA(image.Rect(0, 0, iw, ih))
		xdraw.ApproxBiLinear.Scale(mid, mid.Bounds(), img, b, draw.Src, nil)
		img, b = mid, mid.Bounds()
		w, h = iw, ih
	}
	tw, th := fit(w, h, size)
	out := image.NewRGBA(image.Rect(0, 0, tw, th))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Src, nil)
	return out
}

// orient applies an EXIF orientation (2–8) to a small image.
func orient(img image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			out.Set(nx, ny, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func writeJPEG(dst string, img image.Image) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 82}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Info is what the server tells about a photo, video or song.
type Info struct {
	Type
	Width, Height int
	Exif
	Duration float64 // seconds, for videos and audio
}

// Probe reads a file's type and metadata. Missing tools or data only leave
// fields empty.
func (t Tools) Probe(ctx context.Context, src string) (Info, error) {
	typ, err := sniffFile(src)
	if err != nil {
		return Info{}, err
	}
	info := Info{Type: typ}
	switch {
	case typ.Kind == Image && typ.Browser:
		f, err := os.Open(src)
		if err != nil {
			return info, err
		}
		defer f.Close()
		if cfg, _, err := image.DecodeConfig(f); err == nil {
			info.Width, info.Height = cfg.Width, cfg.Height
		}
		if _, err := f.Seek(0, 0); err == nil && typ.MIME == "image/jpeg" {
			if x, err := ReadJPEGExif(f); err == nil {
				info.Exif = x
				if x.Orientation >= 5 {
					info.Width, info.Height = info.Height, info.Width
				}
			}
		}
	case typ.Kind == Image: // HEIC, AVIF: EXIF near the start; ffprobe sees tiles, not the photo's size
		if x, ok := scanExif(src); ok {
			info.Exif = x
		}
	case typ.Kind == Video, typ.Kind == Audio:
		t.probeAV(ctx, src, &info)
	}
	return info, nil
}

// scanExif looks for an EXIF block in the first MiB of a file (HEIC keeps it
// there, as an item of its own).
func scanExif(src string) (Exif, bool) {
	f, err := os.Open(src)
	if err != nil {
		return Exif{}, false
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	for off := 0; ; {
		i := bytes.Index(buf[off:], []byte("Exif\x00\x00"))
		if i < 0 {
			return Exif{}, false
		}
		start := off + i + 6
		if x := parseTIFF(buf[start:]); x.TakenAt != nil || x.Camera != "" {
			return x, true
		}
		off = start
	}
}

func (t Tools) probeAV(ctx context.Context, src string, info *Info) {
	if t.FFprobe == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.FFprobe, "-v", "error", "-print_format", "json",
		"-show_entries", "format=duration:format_tags=creation_time,location:stream=codec_type,width,height:stream_side_data=rotation", src)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return
	}
	var p struct {
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Type     string `json:"codec_type"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			SideData []struct {
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
	}
	if json.Unmarshal(out, &p) != nil {
		return
	}
	if d, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil && info.Kind != Image {
		info.Duration = d
	}
	if info.Kind == Video {
		hasVideo := false
		for _, s := range p.Streams {
			hasVideo = hasVideo || (s.Type == "video" && s.Width > 0)
		}
		if !hasVideo && len(p.Streams) > 0 {
			info.Type = Type{Audio, "audio/mp4", true} // an MP4 with only sound
		}
	}
	for _, s := range p.Streams {
		if s.Type == "video" && s.Width > 0 && info.Width == 0 {
			info.Width, info.Height = s.Width, s.Height
			for _, sd := range s.SideData {
				if r := int(sd.Rotation); r == 90 || r == -90 || r == 270 || r == -270 {
					info.Width, info.Height = info.Height, info.Width
				}
			}
		}
	}
	for k, v := range p.Format.Tags {
		switch strings.ToLower(k) {
		case "creation_time":
			if ts, err := time.Parse(time.RFC3339Nano, v); err == nil && ts.Year() > 1970 && info.TakenAt == nil {
				info.TakenAt = &ts
			}
		case "location", "com.apple.quicktime.location.iso6709":
			if lat, lon, ok := iso6709(v); ok {
				info.Lat, info.Lon = &lat, &lon
			}
		}
	}
}

// iso6709 reads "+45.4642+009.1900/" (or with altitude).
func iso6709(s string) (float64, float64, bool) {
	s = strings.TrimSuffix(s, "/")
	idx := []int{}
	for i, c := range s {
		if (c == '+' || c == '-') && i > 0 {
			idx = append(idx, i)
		}
	}
	if len(s) == 0 || len(idx) == 0 {
		return 0, 0, false
	}
	end := len(s)
	if len(idx) > 1 {
		end = idx[1]
	}
	lat, err1 := strconv.ParseFloat(s[:idx[0]], 64)
	lon, err2 := strconv.ParseFloat(s[idx[0]:end], 64)
	return lat, lon, err1 == nil && err2 == nil
}
