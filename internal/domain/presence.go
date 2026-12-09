package domain

import (
	"strings"
	"time"
	"unicode"
)

// How a detected phone is connected.
const (
	ConnWiFi = "wifi"
	ConnUSB  = "usb"
)

// Who detected it: the server itself (Android on the home Wi-Fi), the desktop
// agent on a user's PC, or the web app through WebUSB.
const (
	SourceServer  = "server"
	SourceAgent   = "agent"
	SourceBrowser = "browser"
)

// Sighting states.
const (
	StateReady        = "ready"        // info read, a backup can start
	StateUnauthorized = "unauthorized" // the phone must allow this computer
	StateLocked       = "locked"       // iPhone: unlock it to read its data
)

// Sighting is a phone a detector sees right now and what it read from it.
type Sighting struct {
	Serial       string // hardware id: Android ro.serialno, iPhone UDID
	Platform     string
	Name         string // the name the owner gave the phone, if any
	Model        string // marketing name when known, e.g. "Pixel 8"
	OSVersion    string // e.g. "Android 15", "iOS 18.2"
	Connection   string
	State        string
	Battery      *int // percent
	Charging     *bool
	StorageTotal *int64
	StorageFree  *int64
}

// LiveDevice is a sighting as the user sees it: who reported it, when, and the
// device it belongs to (empty until it is linked).
type LiveDevice struct {
	Sighting
	Source   string
	Reporter string // e.g. the PC name of an agent, "Chrome"
	DeviceID string
	SeenAt   time.Time
}

// ValidSerial reports whether s can be a hardware id: printable ASCII without
// spaces or slashes, at most 128 bytes.
func ValidSerial(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "")
	}
	return s
}

// Normalize checks a sighting from a detector and trims its text fields.
func (s Sighting) Normalize() (Sighting, error) {
	if !ValidSerial(s.Serial) {
		return s, Invalid("invalid_sighting", "A detected device needs a serial of printable characters, at most 128.")
	}
	if s.Platform != PlatformAndroid && s.Platform != PlatformIOS && s.Platform != PlatformIPadOS {
		return s, Invalid("invalid_sighting", "A detected device must be android, ios or ipados.")
	}
	if s.Connection != ConnWiFi && s.Connection != ConnUSB {
		return s, Invalid("invalid_sighting", "The connection must be wifi or usb.")
	}
	switch s.State {
	case StateReady, StateUnauthorized, StateLocked:
	default:
		return s, Invalid("invalid_sighting", "The state must be ready, unauthorized or locked.")
	}
	s.Name, s.Model, s.OSVersion = cleanText(s.Name, 64), cleanText(s.Model, 64), cleanText(s.OSVersion, 64)
	if s.Battery != nil && (*s.Battery < 0 || *s.Battery > 100) {
		s.Battery = nil
	}
	if s.StorageTotal != nil && *s.StorageTotal <= 0 {
		s.StorageTotal, s.StorageFree = nil, nil
	}
	if s.StorageFree != nil && (*s.StorageFree < 0 || s.StorageTotal == nil || *s.StorageFree > *s.StorageTotal) {
		s.StorageFree = nil
	}
	return s, nil
}

// DeviceNameFor turns a phone's own name or model into a valid device name:
// no slashes, not starting with a dot, at most 64 bytes.
func DeviceNameFor(s Sighting) string {
	name := s.Name
	if name == "" {
		name = s.Model
	}
	name = strings.NewReplacer("/", "-", "\\", "-").Replace(cleanText(name, 64))
	name = strings.TrimLeft(name, ". ")
	if name == "" {
		name = "Telefono"
	}
	return name
}
