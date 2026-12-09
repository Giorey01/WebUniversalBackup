// Package agent is the desktop agent: it finds the phones plugged into (or
// synced with) this computer and tells the server, every few seconds.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/android"
	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// SightingJSON is a detected phone as the API takes it (POST /v1/live/sightings).
type SightingJSON struct {
	Serial       string `json:"serial"`
	Platform     string `json:"platform"`
	Name         string `json:"name,omitempty"`
	Model        string `json:"model,omitempty"`
	OSVersion    string `json:"os_version,omitempty"`
	Connection   string `json:"connection"`
	State        string `json:"state"`
	Battery      *int   `json:"battery,omitempty"`
	Charging     *bool  `json:"charging,omitempty"`
	StorageTotal *int64 `json:"storage_total,omitempty"`
	StorageFree  *int64 `json:"storage_free,omitempty"`
}

// ReportJSON is the body of POST /v1/live/sightings.
type ReportJSON struct {
	Source    string         `json:"source"`
	Reporter  string         `json:"reporter"`
	Sightings []SightingJSON `json:"sightings"`
}

func ToJSON(s domain.Sighting) SightingJSON {
	return SightingJSON{Serial: s.Serial, Platform: s.Platform, Name: s.Name, Model: s.Model, OSVersion: s.OSVersion,
		Connection: s.Connection, State: s.State, Battery: s.Battery, Charging: s.Charging,
		StorageTotal: s.StorageTotal, StorageFree: s.StorageFree}
}

// IPhones lists iPhones; *iphone.Scanner provides it.
type IPhones interface {
	Scan() ([]domain.Sighting, error)
}

// Agent scans and reports.
type Agent struct {
	Server   string // e.g. https://phones.example.com
	Token    string
	Reporter string // this computer's name
	ADB      *android.ADB
	IPhones  IPhones
	HTTP     *http.Client
	Log      *slog.Logger
	Interval time.Duration

	warned map[string]bool
	last   string
}

// Scan reads every phone this computer sees.
func (a *Agent) Scan(ctx context.Context) []domain.Sighting {
	var out []domain.Sighting
	if a.ADB != nil {
		phones, err := scanAndroid(ctx, a.ADB)
		a.warnOnce("android", err, "Android: adb non trovato. Installa gli Android platform-tools per vedere i telefoni Android.")
		out = append(out, phones...)
	}
	if a.IPhones != nil {
		phones, err := a.IPhones.Scan()
		a.warnOnce("ios", err, "iPhone: servizio Apple non attivo. Su Windows installa \"Apple Devices\" (o iTunes), su Linux usbmuxd.")
		out = append(out, phones...)
	}
	return out
}

func scanAndroid(ctx context.Context, adb *android.ADB) ([]domain.Sighting, error) {
	transports, err := adb.Devices(ctx)
	if err != nil {
		return nil, err
	}
	var out []domain.Sighting
	for _, t := range transports {
		conn := domain.ConnWiFi
		if t.USB {
			conn = domain.ConnUSB
		}
		switch t.State {
		case "device":
			s, err := android.ReadInfo(ctx, adb, t)
			if err != nil {
				continue
			}
			if s.Serial == "" {
				s.Serial = t.ID
			}
			out = append(out, s)
		case "unauthorized":
			out = append(out, domain.Sighting{Serial: t.ID, Platform: domain.PlatformAndroid, Model: t.Model,
				Connection: conn, State: domain.StateUnauthorized})
		}
	}
	return out, nil
}

func (a *Agent) warnOnce(key string, err error, msg string) {
	if a.warned == nil {
		a.warned = map[string]bool{}
	}
	if err != nil && !a.warned[key] {
		a.Log.Warn(msg)
		a.warned[key] = true
	}
	if err == nil {
		a.warned[key] = false
	}
}

// ErrUnauthorized means the token was refused: the agent stops.
var ErrUnauthorized = errors.New("the server refused the token: create a new one in Account and run setup again")

// Send reports what this computer sees now.
func (a *Agent) Send(ctx context.Context, phones []domain.Sighting) error {
	body := ReportJSON{Source: domain.SourceAgent, Reporter: a.Reporter, Sightings: []SightingJSON{}}
	for _, s := range phones {
		body.Sightings = append(body.Sightings, ToJSON(s))
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.Server, "/")+"/v1/live/sightings", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case res.StatusCode >= 300:
		return fmt.Errorf("server answered %d: %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// Run scans and reports until ctx ends or the token is refused.
func (a *Agent) Run(ctx context.Context) error {
	interval := a.Interval
	if interval == 0 {
		interval = 3 * time.Second
	}
	failing := false
	for {
		phones := a.Scan(ctx)
		a.logChanges(phones)
		err := a.Send(ctx, phones)
		if errors.Is(err, ErrUnauthorized) {
			return err
		}
		if err != nil && !failing {
			a.Log.Warn("cannot reach the server, retrying", "err", err)
		}
		if err == nil && failing {
			a.Log.Info("server reachable again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// logChanges prints which phones are connected when that changes.
func (a *Agent) logChanges(phones []domain.Sighting) {
	var names []string
	for _, s := range phones {
		label := s.Model
		if s.Name != "" {
			label = s.Name
		}
		if label == "" {
			label = s.Platform
		}
		names = append(names, fmt.Sprintf("%s (%s, %s)", label, s.Connection, s.State))
	}
	sort.Strings(names)
	now := strings.Join(names, ", ")
	if now == a.last {
		return
	}
	a.last = now
	if now == "" {
		a.Log.Info("no phone connected")
	} else {
		a.Log.Info("phones: " + now)
	}
}
