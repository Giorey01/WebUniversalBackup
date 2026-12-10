package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSniff(t *testing.T) {
	ftyp := func(brand string) []byte {
		return append([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p'}, []byte(brand+"\x00\x00\x00\x00isom")...)
	}
	cases := []struct {
		name string
		b    []byte
		want Kind
		mime string
	}{
		{"html", []byte("<!DOCTYPE html><script>alert(1)</script>"), NotShown, ""},
		{"svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), NotShown, ""},
		{"svg bare", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), NotShown, ""},
		{"binary", []byte{0, 1, 2, 3, 0, 0, 7}, NotShown, ""},
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 16, 'J', 'F', 'I', 'F'}, Image, "image/jpeg"},
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), Image, "image/png"},
		{"heic", ftyp("heic"), Image, "image/heic"},
		{"mov", ftyp("qt  "), Video, "video/quicktime"},
		{"mp4", ftyp("isom"), Video, "video/mp4"},
		{"m4a", ftyp("M4A "), Audio, "audio/mp4"},
		{"mp3 id3", []byte("ID3\x04\x00\x00\x00\x00\x00\x00"), Audio, "audio/mpeg"},
		{"mp3 frame", []byte{0xFF, 0xFB, 0x90, 0x64, 0, 0}, Audio, "audio/mpeg"},
		{"pdf", []byte("%PDF-1.7\n"), PDF, "application/pdf"},
		{"text", []byte("ciao, è un testo"), Text, "text/plain; charset=utf-8"},
	}
	for _, c := range cases {
		got := Sniff(c.b)
		if got.Kind != c.want || got.MIME != c.mime {
			t.Errorf("%s: got %q %q, want %q %q", c.name, got.Kind, got.MIME, c.want, c.mime)
		}
	}
	if got := SniffNamed(ftyp("isom"), "voce.m4a"); got.Kind != Audio {
		t.Errorf("m4a by name: %v", got)
	}
	// The name never turns unknown content into something shown.
	if got := SniffNamed([]byte("<html>"), "foto.jpg"); got.Kind != NotShown {
		t.Errorf("html named jpg: %v", got)
	}
	// A multibyte letter cut by the 512-byte limit is still text.
	cut := append(bytes.Repeat([]byte("a"), 511), 0xC3)
	if got := Sniff(cut); got.Kind != Text {
		t.Errorf("cut rune: %v", got)
	}
}

// exifJPEG makes a JPEG with an EXIF block: orientation, camera, date, GPS.
func exifJPEG(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	le := binary.LittleEndian
	var tf bytes.Buffer
	tf.WriteString("II*\x00")
	_ = binary.Write(&tf, le, uint32(8))
	// IFD0 at 8: 5 entries.
	type ent struct {
		id, typ uint16
		count   uint32
		val     uint32
	}
	const ifd0 = 8
	n0 := 5
	data0 := ifd0 + 2 + 12*n0 + 4 // where out-of-entry values start
	make0 := data0
	model0 := make0 + 8 // "Google\0" + pad
	exifIFD := model0 + 8
	gpsIFD := exifIFD + 2 + 12 + 4 + 20
	entries := []ent{
		{0x010F, 2, 7, uint32(make0)},
		{0x0110, 2, 8, uint32(model0)},
		{0x0112, 3, 1, uint32(orientation)},
		{0x8769, 4, 1, uint32(exifIFD)},
		{0x8825, 4, 1, uint32(gpsIFD)},
	}
	_ = binary.Write(&tf, le, uint16(n0))
	for _, e := range entries {
		_ = binary.Write(&tf, le, e)
	}
	_ = binary.Write(&tf, le, uint32(0))
	tf.WriteString("Google\x00\x00")
	tf.WriteString("Pixel 8\x00")
	// Exif IFD: DateTimeOriginal.
	_ = binary.Write(&tf, le, uint16(1))
	_ = binary.Write(&tf, le, ent{0x9003, 2, 20, uint32(exifIFD + 2 + 12 + 4)})
	_ = binary.Write(&tf, le, uint32(0))
	tf.WriteString("2026:07:14 18:30:05\x00")
	// GPS IFD: N 45°30'0", E 9°12'0".
	gpsData := gpsIFD + 2 + 12*4 + 4
	_ = binary.Write(&tf, le, uint16(4))
	_ = binary.Write(&tf, le, ent{0x0001, 2, 2, 'N'})
	_ = binary.Write(&tf, le, ent{0x0002, 5, 3, uint32(gpsData)})
	_ = binary.Write(&tf, le, ent{0x0003, 2, 2, 'E'})
	_ = binary.Write(&tf, le, ent{0x0004, 5, 3, uint32(gpsData + 24)})
	_ = binary.Write(&tf, le, uint32(0))
	for _, r := range [][2]uint32{{45, 1}, {30, 1}, {0, 1}, {9, 1}, {12, 1}, {0, 1}} {
		_ = binary.Write(&tf, le, r)
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w/2; x++ { // red left half
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{255, 0, 0, 255})
		}
	}
	var body bytes.Buffer
	if err := jpeg.Encode(&body, img, nil); err != nil {
		t.Fatal(err)
	}
	app1 := append([]byte("Exif\x00\x00"), tf.Bytes()...)
	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	_ = binary.Write(&out, binary.BigEndian, uint16(len(app1)+2))
	out.Write(app1)
	out.Write(body.Bytes()[2:]) // without its own SOI
	return out.Bytes()
}

func TestReadJPEGExif(t *testing.T) {
	x, err := ReadJPEGExif(bytes.NewReader(exifJPEG(t, 40, 20, 6)))
	if err != nil {
		t.Fatal(err)
	}
	if x.Orientation != 6 || x.Camera != "Google Pixel 8" || x.TakenAt == nil || x.TakenAt.Format("2006-01-02 15:04") != "2026-07-14 18:30" {
		t.Fatalf("exif: %+v", x)
	}
	if x.Lat == nil || *x.Lat != 45.5 || *x.Lon != 9.2 {
		t.Fatalf("gps: %v %v", x.Lat, x.Lon)
	}
	// No EXIF, or garbage: no error, nothing read.
	var plain bytes.Buffer
	_ = jpeg.Encode(&plain, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil)
	if x, err := ReadJPEGExif(&plain); err != nil || x.Orientation != 0 {
		t.Fatalf("plain: %+v %v", x, err)
	}
	if _, err := ReadJPEGExif(bytes.NewReader([]byte("nope"))); err == nil {
		t.Fatal("not a JPEG accepted")
	}
	broken := exifJPEG(t, 8, 8, 1)
	for i := 30; i < 120; i++ {
		broken[i] = 0xFF
	}
	_, _ = ReadJPEGExif(bytes.NewReader(broken)) // must not panic
}

func TestThumbnail(t *testing.T) {
	dir := t.TempDir()
	tools := Tools{}
	ctx := context.Background()

	// A rotated photo (orientation 6, 40×20 stored) gives a portrait thumbnail.
	src := filepath.Join(dir, "a.jpg")
	if err := os.WriteFile(src, exifJPEG(t, 400, 200, 6), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "thumbs", "a.jpg")
	if err := tools.Thumbnail(ctx, src, dst, 100); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(dst)
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != 50 || cfg.Height != 100 {
		t.Fatalf("thumbnail %dx%d %v", cfg.Width, cfg.Height, err)
	}
	info, err := tools.Probe(ctx, src)
	if err != nil || info.Width != 200 || info.Height != 400 || info.Camera != "Google Pixel 8" {
		t.Fatalf("probe: %+v %v", info, err)
	}

	// Small images are not enlarged.
	small := filepath.Join(dir, "s.png")
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 30, 10)))
	_ = os.WriteFile(small, b.Bytes(), 0o600)
	if err := tools.Thumbnail(ctx, small, filepath.Join(dir, "s.jpg"), 100); err != nil {
		t.Fatal(err)
	}

	// Text, or a video without ffmpeg: no thumbnail, and nothing left behind.
	txt := filepath.Join(dir, "n.txt")
	_ = os.WriteFile(txt, []byte("ciao"), 0o600)
	if err := tools.Thumbnail(ctx, txt, filepath.Join(dir, "n.jpg"), 100); err != ErrNoThumbnail {
		t.Fatalf("text: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "n.jpg")); !os.IsNotExist(err) {
		t.Fatal("thumbnail file left for text")
	}
}

func TestOrient(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255}) // red on the left
	for o, want := range map[int]image.Point{6: {0, 0}, 8: {0, 1}, 3: {1, 0}} {
		out := orient(img, o)
		r, _, _, _ := out.At(want.X, want.Y).RGBA()
		if r == 0 {
			t.Errorf("orientation %d: red not at %v", o, want)
		}
	}
}

func TestISO6709(t *testing.T) {
	lat, lon, ok := iso6709("+45.4642+009.1900+120.000/")
	if !ok || lat != 45.4642 || lon != 9.19 {
		t.Fatalf("%v %v %v", lat, lon, ok)
	}
}

func TestDateFromName(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.Local)
	for name, want := range map[string]string{
		"IMG_20240512_101010.jpg":               "2024-05-12 10:10:10",
		"IMG-20231014-WA0002.jpg":               "2023-10-14 00:00:00",
		"PXL_20240101_123456789.jpg":            "2024-01-01 12:34:56",
		"Screenshot_2024-05-12-10-10-10.png":    "2024-05-12 10:10:10",
		"Screenshot_20240512-101010_Chrome.png": "2024-05-12 10:10:10",
		"VID-20230101-WA0001.mp4":               "2023-01-01 00:00:00",
		"2019-07-04 18.30.00.jpg":               "2019-07-04 18:30:00",
		"16509572910_91d5f9bba1_b.jpg":          "",
		"IMG_20241345_000000.jpg":               "", // month 13
		"IMG_20240230.jpg":                      "", // 30 February
		"IMG_20300101.jpg":                      "", // future
		"photo.jpg":                             "",
		"1234520240512.jpg":                     "", // inside a longer number
	} {
		got, ok := DateFromName(name, now)
		if s := got.Format("2006-01-02 15:04:05"); (want == "" && ok) || (want != "" && (!ok || s != want)) {
			t.Errorf("%s: %v %s, want %q", name, ok, s, want)
		}
	}
}
