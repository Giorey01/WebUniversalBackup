package media

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"time"
)

// Exif is what is read of a photo's EXIF data.
type Exif struct {
	Orientation int // 1–8, 0 when unknown
	TakenAt     *time.Time
	Camera      string
	Lat, Lon    *float64
}

// maxExif bounds the EXIF block read.
const maxExif = 256 << 10

// ReadJPEGExif finds the EXIF block of a JPEG and decodes it. A JPEG without
// EXIF gives an empty Exif and no error.
func ReadJPEGExif(r io.Reader) (Exif, error) {
	br := bufio.NewReader(r)
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil || soi != [2]byte{0xFF, 0xD8} {
		return Exif{}, errors.New("not a JPEG")
	}
	for {
		var m [4]byte
		if _, err := io.ReadFull(br, m[:2]); err != nil {
			return Exif{}, nil
		}
		for m[1] == 0xFF { // padding
			b, err := br.ReadByte()
			if err != nil {
				return Exif{}, nil
			}
			m[1] = b
		}
		if m[0] != 0xFF || m[1] == 0xDA || m[1] == 0xD9 { // start of scan or end: no EXIF
			return Exif{}, nil
		}
		if _, err := io.ReadFull(br, m[2:4]); err != nil {
			return Exif{}, nil
		}
		n := int(binary.BigEndian.Uint16(m[2:4])) - 2
		if n < 0 {
			return Exif{}, nil
		}
		if m[1] == 0xE1 && n > 6 && n <= maxExif {
			seg := make([]byte, n)
			if _, err := io.ReadFull(br, seg); err != nil {
				return Exif{}, nil
			}
			if bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
				return parseTIFF(seg[6:]), nil
			}
			continue
		}
		if _, err := br.Discard(n); err != nil {
			return Exif{}, nil
		}
	}
}

type tiff struct {
	b  []byte
	bo binary.ByteOrder
}

func (t tiff) u16(o int) (uint16, bool) {
	if o < 0 || o+2 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint16(t.b[o:]), true
}

func (t tiff) u32(o int) (uint32, bool) {
	if o < 0 || o+4 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint32(t.b[o:]), true
}

type tag struct {
	typ   uint16
	count uint32
	off   int // where the value is: in the entry when it fits, else the offset
}

// ifd reads the tags of the directory at off.
func (t tiff) ifd(off int) map[uint16]tag {
	n, ok := t.u16(off)
	if !ok || n > 512 {
		return nil
	}
	out := make(map[uint16]tag, n)
	for i := 0; i < int(n); i++ {
		e := off + 2 + 12*i
		id, ok1 := t.u16(e)
		typ, ok2 := t.u16(e + 2)
		cnt, ok3 := t.u32(e + 4)
		if !ok1 || !ok2 || !ok3 {
			break
		}
		size := map[uint16]uint32{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}[typ] * cnt
		valOff := e + 8
		if size > 4 {
			v, _ := t.u32(e + 8)
			valOff = int(v)
		}
		out[id] = tag{typ, cnt, valOff}
	}
	return out
}

func (t tiff) str(g tag) string {
	if g.typ != 2 || g.off < 0 || g.off+int(g.count) > len(t.b) || g.count > 256 {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(string(t.b[g.off:g.off+int(g.count)]), "\x00"))
}

func (t tiff) short(g tag) int {
	if g.typ != 3 {
		return 0
	}
	v, _ := t.u16(g.off)
	return int(v)
}

func (t tiff) rationals(g tag) []float64 {
	if g.typ != 5 || g.count > 8 {
		return nil
	}
	out := make([]float64, 0, g.count)
	for i := 0; i < int(g.count); i++ {
		n, ok1 := t.u32(g.off + 8*i)
		d, ok2 := t.u32(g.off + 8*i + 4)
		if !ok1 || !ok2 || d == 0 {
			return nil
		}
		out = append(out, float64(n)/float64(d))
	}
	return out
}

func parseTIFF(b []byte) Exif {
	var t tiff
	switch {
	case bytes.HasPrefix(b, []byte("II*\x00")):
		t = tiff{b, binary.LittleEndian}
	case bytes.HasPrefix(b, []byte("MM\x00*")):
		t = tiff{b, binary.BigEndian}
	default:
		return Exif{}
	}
	first, _ := t.u32(4)
	ifd0 := t.ifd(int(first))
	var x Exif
	if g, ok := ifd0[0x0112]; ok {
		if o := t.short(g); o >= 1 && o <= 8 {
			x.Orientation = o
		}
	}
	x.Camera = strings.TrimSpace(t.str(ifd0[0x010F]) + " " + t.str(ifd0[0x0110]))
	if mk := t.str(ifd0[0x010F]); mk != "" && strings.HasPrefix(t.str(ifd0[0x0110]), mk) {
		x.Camera = t.str(ifd0[0x0110]) // "Google Pixel 8", not "Google Google Pixel 8"
	}
	date := ""
	if g, ok := ifd0[0x8769]; ok {
		if off, ok := t.u32(g.off); ok {
			sub := t.ifd(int(off))
			date = t.str(sub[0x9003])
			if date == "" {
				date = t.str(sub[0x9004])
			}
		}
	}
	if date == "" {
		date = t.str(ifd0[0x0132])
	}
	if ts, err := time.ParseInLocation("2006:01:02 15:04:05", date, time.Local); err == nil && ts.Year() > 1900 {
		x.TakenAt = &ts
	}
	if g, ok := ifd0[0x8825]; ok {
		if off, ok := t.u32(g.off); ok {
			gps := t.ifd(int(off))
			lat := dms(t.rationals(gps[0x0002]))
			lon := dms(t.rationals(gps[0x0004]))
			if lat != nil && lon != nil && !(*lat == 0 && *lon == 0) {
				if t.str(gps[0x0001]) == "S" {
					*lat = -*lat
				}
				if t.str(gps[0x0003]) == "W" {
					*lon = -*lon
				}
				if math.Abs(*lat) <= 90 && math.Abs(*lon) <= 180 {
					x.Lat, x.Lon = lat, lon
				}
			}
		}
	}
	return x
}

func dms(v []float64) *float64 {
	if len(v) != 3 {
		return nil
	}
	d := v[0] + v[1]/60 + v[2]/3600
	return &d
}
