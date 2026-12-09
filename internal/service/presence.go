package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// PresenceStore ties detected phones to the user's devices.
type PresenceStore interface {
	ListDevices(ctx context.Context, userID string) ([]domain.Device, error)
	DeviceBySerial(ctx context.Context, userID, serial string) (domain.Device, error)
	CreateDetectedDevice(ctx context.Context, userID, name, serial, platform, model, osVersion string) (domain.Device, error)
	LinkDeviceSerial(ctx context.Context, userID, id, serial string) error
	UpdateDetectedDevice(ctx context.Context, userID, id, platform, model, osVersion string) error
}

// Presence keeps, in memory, what each detector sees right now. A detector
// sends its complete list every few seconds; a list older than the TTL is
// dropped, so an unplugged phone disappears on its own.
type Presence struct {
	store PresenceStore
	ttl   time.Duration
	now   func() time.Time

	mu      sync.Mutex
	reports map[string]map[reporterKey]presenceReport // by user id
	written map[string]writtenInfo                    // by user id + serial: last info saved
}

type reporterKey struct{ source, name string }

type presenceReport struct {
	at        time.Time
	sightings []domain.Sighting
}

type writtenInfo struct {
	at   time.Time
	info string
}

// Reporter is a detector that reported recently.
type Reporter struct {
	Source string
	Name   string
	SeenAt time.Time
	Phones int
}

const (
	maxSightings     = 16
	presenceWriteGap = time.Minute // a seen device's last_seen_at is refreshed at most this often
)

func NewPresence(store PresenceStore, ttl time.Duration) *Presence {
	return &Presence{store: store, ttl: ttl, now: time.Now,
		reports: map[string]map[reporterKey]presenceReport{}, written: map[string]writtenInfo{}}
}

var errBadSource = domain.Invalid("invalid_source", "The source must be agent or browser.")

// Report replaces what a client detector (the desktop agent or the web app) sees.
func (p *Presence) Report(ctx context.Context, pr domain.Principal, source, reporter string, sightings []domain.Sighting) error {
	if source != domain.SourceAgent && source != domain.SourceBrowser {
		return errBadSource
	}
	return p.report(ctx, pr.User.ID, source, reporter, sightings)
}

// ReportFromServer replaces what the server's own detector sees for a user.
func (p *Presence) ReportFromServer(ctx context.Context, userID string, sightings []domain.Sighting) error {
	return p.report(ctx, userID, domain.SourceServer, "Server di casa", sightings)
}

func (p *Presence) report(ctx context.Context, userID, source, reporter string, sightings []domain.Sighting) error {
	if len(sightings) > maxSightings {
		return domain.Invalid("invalid_sighting", "Too many devices in one report.")
	}
	reporter = strings.TrimSpace(reporter)
	if reporter == "" || len(reporter) > 64 {
		return domain.Invalid("invalid_reporter", "The reporter name must be 1 to 64 characters.")
	}
	clean := make([]domain.Sighting, 0, len(sightings))
	for _, s := range sightings {
		n, err := s.Normalize()
		if err != nil {
			return err
		}
		clean = append(clean, n)
	}
	p.mu.Lock()
	if p.reports[userID] == nil {
		p.reports[userID] = map[reporterKey]presenceReport{}
	}
	p.reports[userID][reporterKey{source, reporter}] = presenceReport{at: p.now(), sightings: clean}
	p.mu.Unlock()

	for _, s := range clean {
		if s.State != domain.StateReady {
			continue
		}
		if err := p.attach(ctx, userID, s); err != nil {
			return err
		}
	}
	return nil
}

// attach records a ready sighting on its device; a phone seen for the first time
// gets a device of its own, unless the user has devices not tied to any phone
// yet: then the user picks (Link), since one of them may be this phone.
func (p *Presence) attach(ctx context.Context, userID string, s domain.Sighting) error {
	dev, err := p.store.DeviceBySerial(ctx, userID, s.Serial)
	if errors.Is(err, domain.ErrNotFound) {
		devices, err := p.store.ListDevices(ctx, userID)
		if err != nil {
			return err
		}
		for _, d := range devices {
			if d.Serial == "" {
				return nil // ambiguous: wait for the user
			}
		}
		_, err = p.store.CreateDetectedDevice(ctx, userID, domain.DeviceNameFor(s), s.Serial, s.Platform, s.Model, s.OSVersion)
		return err
	}
	if err != nil {
		return err
	}
	return p.touch(ctx, userID, dev.ID, s)
}

func (p *Presence) touch(ctx context.Context, userID, deviceID string, s domain.Sighting) error {
	key := userID + "\x00" + s.Serial
	info := s.Platform + "\x00" + s.Model + "\x00" + s.OSVersion
	p.mu.Lock()
	last, ok := p.written[key]
	fresh := ok && last.info == info && p.now().Sub(last.at) < presenceWriteGap
	if !fresh {
		p.written[key] = writtenInfo{at: p.now(), info: info}
	}
	p.mu.Unlock()
	if fresh {
		return nil
	}
	return p.store.UpdateDetectedDevice(ctx, userID, deviceID, s.Platform, s.Model, s.OSVersion)
}

// current returns the user's unexpired reports, dropping the expired ones.
func (p *Presence) current(userID string) map[reporterKey]presenceReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[reporterKey]presenceReport{}
	for k, r := range p.reports[userID] {
		if p.now().Sub(r.at) > p.ttl {
			delete(p.reports[userID], k)
			continue
		}
		out[k] = r
	}
	return out
}

// Live lists the phones the user's detectors see now. A phone seen by several
// detectors appears once per detector: each is a way to reach it.
func (p *Presence) Live(ctx context.Context, pr domain.Principal) ([]domain.LiveDevice, error) {
	var out []domain.LiveDevice
	ids := map[string]string{}
	for k, r := range p.current(pr.User.ID) {
		for _, s := range r.sightings {
			id, ok := ids[s.Serial]
			if !ok {
				d, err := p.store.DeviceBySerial(ctx, pr.User.ID, s.Serial)
				if err != nil && !errors.Is(err, domain.ErrNotFound) {
					return nil, err
				}
				id = d.ID
				ids[s.Serial] = id
			}
			out = append(out, domain.LiveDevice{Sighting: s, Source: k.source, Reporter: k.name, DeviceID: id, SeenAt: r.at})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Serial != out[j].Serial {
			return out[i].Serial < out[j].Serial
		}
		return out[i].Connection > out[j].Connection // usb before wifi
	})
	return out, nil
}

// Reporters lists the user's detectors that reported recently.
func (p *Presence) Reporters(pr domain.Principal) []Reporter {
	var out []Reporter
	for k, r := range p.current(pr.User.ID) {
		out = append(out, Reporter{Source: k.source, Name: k.name, SeenAt: r.at, Phones: len(r.sightings)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source+out[i].Name < out[j].Source+out[j].Name })
	return out
}

var errNotLive = domain.NotFound("No detector sees this phone right now: connect it and try again.")

// Link ties a phone detected now to one of the user's devices, or to a new
// device when deviceID is empty.
func (p *Presence) Link(ctx context.Context, pr domain.Principal, serial, deviceID string) (domain.Device, error) {
	var seen *domain.Sighting
	for _, r := range p.current(pr.User.ID) {
		for _, s := range r.sightings {
			if s.Serial == serial && s.State == domain.StateReady {
				seen = &s
			}
		}
	}
	if seen == nil {
		return domain.Device{}, errNotLive
	}
	if d, err := p.store.DeviceBySerial(ctx, pr.User.ID, serial); err == nil {
		return d, domain.Conflict("already_linked", "This phone is already tied to the device \""+d.Name+"\".")
	} else if !errors.Is(err, domain.ErrNotFound) {
		return domain.Device{}, err
	}
	if deviceID == "" {
		return p.store.CreateDetectedDevice(ctx, pr.User.ID, domain.DeviceNameFor(*seen), serial, seen.Platform, seen.Model, seen.OSVersion)
	}
	switch err := p.store.LinkDeviceSerial(ctx, pr.User.ID, deviceID, serial); {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Device{}, domain.NotFound("You have no device with this id that is free to link.")
	case errors.Is(err, domain.ErrConflict):
		return domain.Device{}, domain.Conflict("already_linked", "This phone is already tied to another device.")
	case err != nil:
		return domain.Device{}, err
	}
	if err := p.store.UpdateDetectedDevice(ctx, pr.User.ID, deviceID, seen.Platform, seen.Model, seen.OSVersion); err != nil {
		return domain.Device{}, err
	}
	return p.store.DeviceBySerial(ctx, pr.User.ID, serial)
}
