// Package media recognizes photos, videos, audio and documents by their
// content, reads their metadata and makes thumbnails. It is an adapter: ffmpeg
// and heif-convert are optional programs, used when installed.
package media

import (
	"bytes"
	"io"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

// Kind is what a file is, for showing it.
type Kind string

const (
	Image    Kind = "image"
	Video    Kind = "video"
	Audio    Kind = "audio"
	PDF      Kind = "pdf"
	Text     Kind = "text"
	NotShown Kind = "" // only downloadable
)

// Type is a file's sniffed type.
type Type struct {
	Kind Kind
	MIME string // what the browser is told; "" for NotShown
	// Browser is false for images a browser cannot show (HEIC): the server
	// converts them to JPEG for previews.
	Browser bool
}

// SniffNamed is Sniff with the file name as a hint between audio and video in
// MP4 files, which their first bytes cannot tell apart. The name never makes
// a file shown that its content would not.
func SniffNamed(b []byte, name string) Type {
	t := Sniff(b)
	if t.MIME == "video/mp4" {
		switch strings.ToLower(path.Ext(name)) {
		case ".m4a", ".m4b", ".m4r", ".aac":
			return Type{Audio, "audio/mp4", true}
		}
	}
	return t
}

// sniffLen is how much of a file Sniff needs.
const sniffLen = 512

// SniffReader reads the start of r and says what it is. Only types that are
// safe to show inline are recognized; HTML, SVG, XML, scripts and anything
// unknown are NotShown, whatever the file's name says.
func SniffReader(r io.Reader) Type {
	buf := make([]byte, sniffLen)
	n, _ := io.ReadFull(r, buf)
	return Sniff(buf[:n])
}

// Sniff says what a file is from its first bytes (512 are enough).
func Sniff(b []byte) Type {
	if t, ok := sniffISO(b); ok {
		return t
	}
	switch {
	case bytes.HasPrefix(b, []byte("fLaC")):
		return Type{Audio, "audio/flac", true}
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xF6 == 0xF0: // AAC ADTS
		return Type{Audio, "audio/aac", true}
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0 && b[1]&0x06 != 0: // MPEG audio frame (MP3 without ID3)
		return Type{Audio, "audio/mpeg", true}
	}
	switch ct := http.DetectContentType(b); ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return Type{Image, ct, true}
	case "video/webm", "video/avi":
		return Type{Video, ct, ct == "video/webm"}
	case "audio/mpeg", "audio/wave", "audio/ogg", "application/ogg", "audio/aiff", "audio/midi":
		if ct == "application/ogg" {
			ct = "audio/ogg"
		}
		return Type{Audio, ct, true}
	case "application/pdf":
		return Type{PDF, ct, true}
	case "text/plain; charset=utf-8":
		// Markup is never shown, even as text: it could be HTML or SVG to a lenient reader.
		lead := bytes.TrimLeft(bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF")), " \t\r\n")
		if bytes.IndexByte(b, 0) < 0 && utf8.Valid(trimPartialRune(b)) && !bytes.HasPrefix(lead, []byte("<")) {
			return Type{Text, "text/plain; charset=utf-8", true}
		}
	}
	return Type{}
}

// sniffISO recognizes ISO media files (MP4, MOV, M4A, HEIC) by their ftyp box.
func sniffISO(b []byte) (Type, bool) {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return Type{}, false
	}
	switch brand := string(b[8:12]); brand {
	case "heic", "heix", "hevc", "heim", "heis", "hevm", "hevs", "mif1", "msf1":
		return Type{Image, "image/heic", false}, true
	case "avif", "avis":
		return Type{Image, "image/avif", true}, true
	case "qt  ":
		return Type{Video, "video/quicktime", true}, true
	case "M4A ", "M4B ", "M4P ":
		return Type{Audio, "audio/mp4", true}, true
	case "3gp4", "3gp5", "3gp6", "3g2a":
		return Type{Video, "video/3gpp", false}, true
	default:
		return Type{Video, "video/mp4", true}, true
	}
}

// trimPartialRune drops a rune cut at the end of the sniffed bytes.
func trimPartialRune(b []byte) []byte {
	for i := 0; i < utf8.UTFMax && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
