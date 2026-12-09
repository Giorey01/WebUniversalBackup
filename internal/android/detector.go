package android

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// Owners maps each paired serial to the users who paired it.
type Owners func(ctx context.Context) (map[string][]string, error)

// Report sends what the server sees for one user (an empty list clears it).
type Report func(ctx context.Context, userID string, sightings []domain.Sighting) error

// Services lists mDNS services of a type; *Browser provides it.
type Services interface {
	Services(svc string) []Service
}

// Detector finds Android phones on the home Wi-Fi that a user paired with the
// server: it connects to them when they announce themselves, reads their info
// and reports it to their owners.
type Detector struct {
	ADB      Bridge
	Browser  Services
	Owners   Owners
	Report   Report
	Log      *slog.Logger
	Interval time.Duration

	mu        sync.Mutex
	cache     map[string]cachedInfo // by transport id
	reported  map[string]bool       // users with a non-empty last report
	connected map[string]time.Time  // addr -> last connect attempt
}

type cachedInfo struct {
	at time.Time
	s  domain.Sighting
}

const infoRefresh = 20 * time.Second

func (d *Detector) Run(ctx context.Context) {
	interval := d.Interval
	if interval == 0 {
		interval = 3 * time.Second
	}
	for {
		if err := d.Scan(ctx); err != nil && ctx.Err() == nil {
			d.Log.Warn("android scan failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Scan does one round: connect, read, report.
func (d *Detector) Scan(ctx context.Context) error {
	d.mu.Lock()
	if d.cache == nil {
		d.cache, d.reported, d.connected = map[string]cachedInfo{}, map[string]bool{}, map[string]time.Time{}
	}
	d.mu.Unlock()

	owners, err := d.Owners(ctx)
	if err != nil {
		return err
	}
	transports, err := d.ADB.Devices(ctx)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, t := range transports {
		have[t.ID] = true
	}
	// Connect to paired phones that announce themselves and are not connected yet.
	for _, s := range d.Browser.Services(ServiceConnect) {
		serial := SerialFromServiceName(s.Instance)
		if len(owners[serial]) == 0 || have[s.Addr] || have[s.Instance+"."+ServiceConnect] {
			continue
		}
		d.mu.Lock()
		recent := time.Since(d.connected[s.Addr]) < 10*time.Second
		d.connected[s.Addr] = time.Now()
		d.mu.Unlock()
		if recent {
			continue
		}
		if err := d.ADB.Connect(ctx, s.Addr); err != nil {
			d.Log.Info("android connect failed", "err", err)
			continue
		}
		if more, err := d.ADB.Devices(ctx); err == nil {
			transports = more
		}
	}

	byUser := map[string][]domain.Sighting{}
	live := map[string]bool{}
	for _, t := range transports {
		if t.State == "offline" && !t.USB {
			_ = d.ADB.Disconnect(ctx, t.ID) // the phone left the Wi-Fi
			continue
		}
		if t.State != "device" {
			continue // unauthorized phones on the server's own USB ports are not ours to show
		}
		live[t.ID] = true
		s, err := d.info(ctx, t)
		if err != nil {
			d.Log.Info("android read failed", "err", err)
			continue
		}
		for _, u := range owners[s.Serial] {
			byUser[u] = append(byUser[u], s)
		}
	}
	d.mu.Lock()
	for id := range d.cache {
		if !live[id] {
			delete(d.cache, id)
		}
	}
	users := map[string]bool{}
	for u := range d.reported {
		users[u] = true
	}
	for u := range byUser {
		users[u] = true
	}
	d.mu.Unlock()
	for u := range users {
		if err := d.Report(ctx, u, byUser[u]); err != nil {
			d.Log.Warn("android report failed", "user_id", u, "err", err)
		}
		d.mu.Lock()
		d.reported[u] = len(byUser[u]) > 0
		if !d.reported[u] {
			delete(d.reported, u)
		}
		d.mu.Unlock()
	}
	return nil
}

func (d *Detector) info(ctx context.Context, t Transport) (domain.Sighting, error) {
	d.mu.Lock()
	c, ok := d.cache[t.ID]
	d.mu.Unlock()
	if ok && time.Since(c.at) < infoRefresh {
		return c.s, nil
	}
	s, err := ReadInfo(ctx, d.ADB, t)
	if err != nil {
		return s, err
	}
	if s.Serial == "" {
		s.Serial = SerialFromServiceName(strings.TrimSuffix(t.ID, "."+ServiceConnect))
	}
	if s.Serial == "" {
		s.Serial = t.ID
	}
	d.mu.Lock()
	d.cache[t.ID] = cachedInfo{at: time.Now(), s: s}
	d.mu.Unlock()
	return s, nil
}
