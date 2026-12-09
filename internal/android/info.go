package android

import (
	"context"
	"strconv"
	"strings"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// One shell round trip reads everything; each value follows a marker line.
const infoCommand = `echo @serial; getprop ro.serialno; ` +
	`echo @model; getprop ro.product.model; ` +
	`echo @market; getprop ro.product.marketname; ` +
	`echo @vendormarket; getprop ro.product.vendor.marketname; ` +
	`echo @release; getprop ro.build.version.release; ` +
	`echo @name; settings get global device_name; ` +
	`echo @battery; dumpsys battery; ` +
	`echo @df; df -k /data`

// ReadInfo reads a phone's identity, system, battery and storage.
func ReadInfo(ctx context.Context, b Bridge, t Transport) (domain.Sighting, error) {
	out, err := b.Shell(ctx, t.ID, infoCommand)
	if err != nil {
		return domain.Sighting{}, err
	}
	s := ParseInfo(out)
	if s.Model == "" {
		s.Model = t.Model
	}
	s.Connection = domain.ConnWiFi
	if t.USB {
		s.Connection = domain.ConnUSB
	}
	return s, nil
}

// ParseInfo reads the output of infoCommand.
func ParseInfo(out string) domain.Sighting {
	sections := map[string][]string{}
	key := ""
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if strings.HasPrefix(line, "@") && !strings.Contains(line, " ") {
			key = line[1:]
			continue
		}
		if key != "" {
			sections[key] = append(sections[key], line)
		}
	}
	first := func(k string) string {
		for _, l := range sections[k] {
			if v := strings.TrimSpace(l); v != "" && v != "null" {
				return v
			}
		}
		return ""
	}
	s := domain.Sighting{Platform: domain.PlatformAndroid, State: domain.StateReady, Serial: first("serial")}
	s.Model = first("market")
	if s.Model == "" {
		s.Model = first("vendormarket")
	}
	if s.Model == "" {
		s.Model = first("model")
	}
	if r := first("release"); r != "" {
		s.OSVersion = "Android " + r
	}
	s.Name = first("name")

	powered := false
	for _, l := range sections["battery"] {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "level":
			if n, err := strconv.Atoi(v); err == nil {
				s.Battery = &n
			}
		case "AC powered", "USB powered", "Wireless powered", "Dock powered":
			powered = powered || v == "true"
		case "status":
			c := v == "2" || v == "5" // charging, full
			s.Charging = &c
		}
	}
	if s.Charging == nil && s.Battery != nil {
		s.Charging = &powered
	}
	for _, l := range sections["df"] {
		f := strings.Fields(l)
		if len(f) < 4 || f[0] == "Filesystem" {
			continue
		}
		total, err1 := strconv.ParseInt(f[1], 10, 64)
		avail, err2 := strconv.ParseInt(f[3], 10, 64)
		if err1 == nil && err2 == nil && total > 0 {
			t, a := total*1024, avail*1024
			s.StorageTotal, s.StorageFree = &t, &a
		}
	}
	return s
}
