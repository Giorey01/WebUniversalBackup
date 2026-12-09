package service

import (
	"context"
	"net/netip"
	"regexp"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// PairingInfo is one attempt to pair an Android phone with the server over Wi-Fi.
type PairingInfo struct {
	ID        string
	QR        string // text of the QR code, empty for code pairing
	Status    string // waiting, pairing, paired, failed
	Error     string
	ExpiresAt time.Time
}

// PairingEngine pairs phones with the server's adb.
type PairingEngine interface {
	StartQR(ctx context.Context, userID string) PairingInfo
	WithCode(ctx context.Context, userID, host string, port int, code string) PairingInfo
	Get(userID, id string) (PairingInfo, bool)
}

// AndroidWiFi lets users pair Android phones with the server, so that the server
// sees them whenever they are on the home Wi-Fi with wireless debugging on.
type AndroidWiFi struct {
	engine      PairingEngine
	unavailable string // why the server cannot do it; empty when it can
}

func NewAndroidWiFi(engine PairingEngine, unavailable string) *AndroidWiFi {
	return &AndroidWiFi{engine: engine, unavailable: unavailable}
}

// Unavailable says why Wi-Fi detection is off on this server, or "".
func (a *AndroidWiFi) Unavailable() string { return a.unavailable }

func (a *AndroidWiFi) check() error {
	if a.unavailable != "" {
		return domain.Conflict("wifi_detection_unavailable", a.unavailable)
	}
	return nil
}

func (a *AndroidWiFi) StartQR(ctx context.Context, p domain.Principal) (PairingInfo, error) {
	if err := a.check(); err != nil {
		return PairingInfo{}, err
	}
	return a.engine.StartQR(ctx, p.User.ID), nil
}

var pairingCode = regexp.MustCompile(`^[0-9]{6}$`)

// WithCode pairs using the address and six-digit code the phone shows.
// Only private (home network) addresses are accepted.
func (a *AndroidWiFi) WithCode(ctx context.Context, p domain.Principal, host string, port int, code string) (PairingInfo, error) {
	if err := a.check(); err != nil {
		return PairingInfo{}, err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !(ip.IsPrivate() || ip.IsLinkLocalUnicast()) || port < 1 || port > 65535 {
		return PairingInfo{}, domain.Invalid("invalid_address", "Write the IP address and port the phone shows, e.g. 192.168.1.23:37145.")
	}
	if !pairingCode.MatchString(code) {
		return PairingInfo{}, domain.Invalid("invalid_code", "The pairing code has six digits.")
	}
	return a.engine.WithCode(ctx, p.User.ID, ip.String(), port, code), nil
}

func (a *AndroidWiFi) Get(p domain.Principal, id string) (PairingInfo, error) {
	info, ok := a.engine.Get(p.User.ID, id)
	if !ok {
		return PairingInfo{}, domain.NotFound("No pairing with this id.")
	}
	return info, nil
}
