package config

import "testing"

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"0": 0, "1024": 1024, "500MiB": 500 << 20, "50GiB": 50 << 30, "2TB": 2e12, " 3 KiB ": 3072} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("%q: got %d %v, want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-1", "lots", "1.5GiB", "9999999999TiB"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
