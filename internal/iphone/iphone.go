// Package iphone finds iPhones and iPads through usbmuxd (Apple Devices or
// iTunes on Windows, built in on macOS, the usbmuxd daemon on Linux): those on
// the cable and, with Wi-Fi sync on, those on the same network.
package iphone

import (
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/golog"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

func init() {
	golog.SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil))) // go-ios is chatty
}

// ErrNoUsbmuxd means the Apple device service is not running on this computer.
var ErrNoUsbmuxd = errors.New("usbmuxd is not running: install Apple Devices (or iTunes) on Windows, usbmuxd on Linux")

// Scanner lists iPhones and reads their info, remembering the slow parts.
type Scanner struct {
	mu         sync.Mutex
	cache      map[string]cached
	lastPairAt map[string]time.Time
}

type cached struct {
	at time.Time
	s  domain.Sighting
}

const refresh = 20 * time.Second

// Scan returns the iPhones and iPads usbmuxd sees now.
func (sc *Scanner) Scan() ([]domain.Sighting, error) {
	list, err := ios.ListDevices()
	if err != nil {
		return nil, ErrNoUsbmuxd
	}
	sc.mu.Lock()
	if sc.cache == nil {
		sc.cache, sc.lastPairAt = map[string]cached{}, map[string]time.Time{}
	}
	sc.mu.Unlock()
	seen := map[string]bool{}
	var out []domain.Sighting
	for _, d := range list.DeviceList {
		udid := d.Properties.SerialNumber
		conn := domain.ConnUSB
		if strings.EqualFold(d.Properties.ConnectionType, "Network") {
			conn = domain.ConnWiFi
		}
		key := udid + "|" + conn
		if seen[key] || udid == "" {
			continue // usbmuxd may list a phone twice on the same link
		}
		seen[key] = true
		s := sc.read(d, udid)
		s.Connection = conn
		out = append(out, s)
	}
	return out, nil
}

func (sc *Scanner) read(d ios.DeviceEntry, udid string) domain.Sighting {
	sc.mu.Lock()
	c, ok := sc.cache[udid]
	sc.mu.Unlock()
	if ok && time.Since(c.at) < refresh {
		return c.s
	}
	s := domain.Sighting{Serial: udid, Platform: domain.PlatformIOS, State: domain.StateReady}
	if _, err := ios.ReadPairRecord(udid); err != nil {
		// Not trusted yet: ask the phone ("Trust this computer?"), at most once a minute.
		s.State = domain.StateUnauthorized
		sc.mu.Lock()
		ask := time.Since(sc.lastPairAt[udid]) > time.Minute
		if ask {
			sc.lastPairAt[udid] = time.Now()
		}
		sc.mu.Unlock()
		if ask {
			go func() { _ = ios.Pair(d) }()
		}
		return s
	}
	values, err := ios.GetValues(d)
	if err != nil {
		if strings.Contains(err.Error(), "PasswordProtected") {
			s.State = domain.StateLocked
		} else {
			s.State = domain.StateUnauthorized
		}
		return s
	}
	v := values.Value
	s.Name = v.DeviceName
	s.Model = ModelName(v.ProductType)
	if strings.EqualFold(v.DeviceClass, "iPad") {
		s.Platform = domain.PlatformIPadOS
		s.OSVersion = "iPadOS " + v.ProductVersion
	} else {
		s.OSVersion = "iOS " + v.ProductVersion
	}
	if b, err := ios.GetBatteryDiagnostics(d); err == nil && b.HasBattery {
		pct := int(b.BatteryCurrentCapacity)
		charging := b.BatteryIsCharging
		s.Battery, s.Charging = &pct, &charging
	}
	if total, free, ok := diskUsage(d); ok {
		s.StorageTotal, s.StorageFree = &total, &free
	}
	sc.mu.Lock()
	sc.cache[udid] = cached{at: time.Now(), s: s}
	sc.mu.Unlock()
	return s
}

func diskUsage(d ios.DeviceEntry) (total, free int64, ok bool) {
	conn, err := ios.ConnectLockdownWithSession(d)
	if err != nil {
		return 0, 0, false
	}
	defer conn.Close()
	t, err1 := conn.GetValueForDomain("TotalDiskCapacity", "com.apple.disk_usage")
	f, err2 := conn.GetValueForDomain("AmountDataAvailable", "com.apple.disk_usage")
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	tv, ok1 := t.(uint64)
	fv, ok2 := f.(uint64)
	if !ok1 || !ok2 || tv == 0 || fv > tv {
		return 0, 0, false
	}
	return int64(tv), int64(fv), true
}

var models = map[string]string{
	"iPhone12,1": "iPhone 11", "iPhone12,3": "iPhone 11 Pro", "iPhone12,5": "iPhone 11 Pro Max", "iPhone12,8": "iPhone SE (2ª gen.)",
	"iPhone13,1": "iPhone 12 mini", "iPhone13,2": "iPhone 12", "iPhone13,3": "iPhone 12 Pro", "iPhone13,4": "iPhone 12 Pro Max",
	"iPhone14,4": "iPhone 13 mini", "iPhone14,5": "iPhone 13", "iPhone14,2": "iPhone 13 Pro", "iPhone14,3": "iPhone 13 Pro Max",
	"iPhone14,6": "iPhone SE (3ª gen.)", "iPhone14,7": "iPhone 14", "iPhone14,8": "iPhone 14 Plus",
	"iPhone15,2": "iPhone 14 Pro", "iPhone15,3": "iPhone 14 Pro Max", "iPhone15,4": "iPhone 15", "iPhone15,5": "iPhone 15 Plus",
	"iPhone16,1": "iPhone 15 Pro", "iPhone16,2": "iPhone 15 Pro Max",
	"iPhone17,1": "iPhone 16 Pro", "iPhone17,2": "iPhone 16 Pro Max", "iPhone17,3": "iPhone 16", "iPhone17,4": "iPhone 16 Plus", "iPhone17,5": "iPhone 16e",
	"iPhone18,1": "iPhone 17 Pro", "iPhone18,2": "iPhone 17 Pro Max", "iPhone18,3": "iPhone 17", "iPhone18,4": "iPhone Air",
}

// ModelName turns a product type ("iPhone15,2") into its marketing name when known.
func ModelName(productType string) string {
	if m, ok := models[productType]; ok {
		return m
	}
	return productType
}
