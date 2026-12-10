package media

import (
	"regexp"
	"time"
)

// A date (and maybe a time) in a file name, as phones and apps write them:
// IMG_20240512_101010.jpg, IMG-20231014-WA0002.jpg, PXL_20240101_123456789.jpg,
// Screenshot_2024-05-12-10-10-10.png, VID-20230101-WA0001.mp4.
var nameDate = regexp.MustCompile(`(?:^|\D)((?:19|20)\d{2})[-_.]?(\d{2})[-_.]?(\d{2})(?:[-_ T.]?(\d{2})[-_.:]?(\d{2})[-_.:]?(\d{2})\d{0,3})?(?:\D|$)`)

// DateFromName reads when a photo was taken from its file name, in the local
// time zone. It refuses impossible dates and dates in the future.
func DateFromName(name string, now time.Time) (time.Time, bool) {
	m := nameDate.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	n := func(s string) int {
		v := 0
		for _, c := range s {
			v = v*10 + int(c-'0')
		}
		return v
	}
	y, mo, d := n(m[1]), n(m[2]), n(m[3])
	h, mi, s := 0, 0, 0
	if m[4] != "" {
		h, mi, s = n(m[4]), n(m[5]), n(m[6])
		if h > 23 || mi > 59 || s > 59 {
			h, mi, s = 0, 0, 0
		}
	}
	t := time.Date(y, time.Month(mo), d, h, mi, s, 0, time.Local)
	if mo < 1 || mo > 12 || d < 1 || t.Day() != d || y < 1990 || t.After(now) {
		return time.Time{}, false
	}
	return t, true
}
