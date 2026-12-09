package httpapi

import (
	"net/http"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// liveController serves the phones detected right now and Android Wi-Fi pairing.
type liveController struct {
	srv      *Server
	presence PresenceService
	wifi     AndroidWiFiService
}

func (c *liveController) routes() []Route {
	return []Route{
		{http.MethodGet, "/v1/live", signedIn, c.live},
		{http.MethodPost, "/v1/live/sightings", signedIn, c.report},
		{http.MethodPost, "/v1/live/link", signedIn, c.link},
		{http.MethodPost, "/v1/android/pairings", signedIn, c.startPairing},
		{http.MethodPost, "/v1/android/pairings/code", signedIn, c.pairWithCode},
		{http.MethodGet, "/v1/android/pairings/{id}", signedIn, c.getPairing},
	}
}

type liveDeviceJSON struct {
	Serial       string    `json:"serial"`
	Platform     string    `json:"platform"`
	Name         string    `json:"name"`
	Model        string    `json:"model"`
	OSVersion    string    `json:"os_version"`
	Connection   string    `json:"connection"`
	State        string    `json:"state"`
	Battery      *int      `json:"battery,omitempty"`
	Charging     *bool     `json:"charging,omitempty"`
	StorageTotal *int64    `json:"storage_total,omitempty"`
	StorageFree  *int64    `json:"storage_free,omitempty"`
	Source       string    `json:"source"`
	Reporter     string    `json:"reporter"`
	DeviceID     *string   `json:"device_id"`
	SeenAt       time.Time `json:"seen_at"`
}

type reporterJSON struct {
	Source string    `json:"source"`
	Name   string    `json:"name"`
	SeenAt time.Time `json:"seen_at"`
	Phones int       `json:"phones"`
}

func (c *liveController) live(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := c.presence.Live(r.Context(), p)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := struct {
		Devices   []liveDeviceJSON `json:"devices"`
		Reporters []reporterJSON   `json:"reporters"`
		WiFi      struct {
			Available bool   `json:"available"`
			Reason    string `json:"reason,omitempty"`
		} `json:"wifi"`
	}{Devices: []liveDeviceJSON{}, Reporters: []reporterJSON{}}
	for _, d := range list {
		j := liveDeviceJSON{Serial: d.Serial, Platform: d.Platform, Name: d.Name, Model: d.Model, OSVersion: d.OSVersion,
			Connection: d.Connection, State: d.State, Battery: d.Battery, Charging: d.Charging, StorageTotal: d.StorageTotal,
			StorageFree: d.StorageFree, Source: d.Source, Reporter: d.Reporter, SeenAt: d.SeenAt.UTC()}
		if d.DeviceID != "" {
			id := d.DeviceID
			j.DeviceID = &id
		}
		out.Devices = append(out.Devices, j)
	}
	for _, rep := range c.presence.Reporters(p) {
		out.Reporters = append(out.Reporters, reporterJSON{Source: rep.Source, Name: rep.Name, SeenAt: rep.SeenAt.UTC(), Phones: rep.Phones})
	}
	out.WiFi.Reason = c.wifi.Unavailable()
	out.WiFi.Available = out.WiFi.Reason == ""
	writeJSON(w, http.StatusOK, out)
}

type sightingIn struct {
	Serial       string `json:"serial"`
	Platform     string `json:"platform"`
	Name         string `json:"name"`
	Model        string `json:"model"`
	OSVersion    string `json:"os_version"`
	Connection   string `json:"connection"`
	State        string `json:"state"`
	Battery      *int   `json:"battery"`
	Charging     *bool  `json:"charging"`
	StorageTotal *int64 `json:"storage_total"`
	StorageFree  *int64 `json:"storage_free"`
}

func (c *liveController) report(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source    string       `json:"source"`
		Reporter  string       `json:"reporter"`
		Sightings []sightingIn `json:"sightings"`
	}
	if !decodeJSONLimit(w, r, &req, 64<<10) {
		return
	}
	list := make([]domain.Sighting, len(req.Sightings))
	for i, s := range req.Sightings {
		list[i] = domain.Sighting{Serial: s.Serial, Platform: s.Platform, Name: s.Name, Model: s.Model, OSVersion: s.OSVersion,
			Connection: s.Connection, State: s.State, Battery: s.Battery, Charging: s.Charging,
			StorageTotal: s.StorageTotal, StorageFree: s.StorageFree}
	}
	if err := c.presence.Report(r.Context(), principal(r), req.Source, req.Reporter, list); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *liveController) link(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Serial   string `json:"serial"`
		DeviceID string `json:"device_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, err := c.presence.Link(r.Context(), principal(r), req.Serial, req.DeviceID)
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"device_id": d.ID, "name": d.Name})
}

type pairingJSON struct {
	ID        string    `json:"id"`
	QR        string    `json:"qr,omitempty"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (c *liveController) writePairing(w http.ResponseWriter, r *http.Request, status int, p pairingInfo, err error) {
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, status, pairingJSON{ID: p.ID, QR: p.QR, Status: p.Status, Error: p.Error, ExpiresAt: p.ExpiresAt.UTC()})
}

func (c *liveController) startPairing(w http.ResponseWriter, r *http.Request) {
	p, err := c.wifi.StartQR(r.Context(), principal(r))
	c.writePairing(w, r, http.StatusCreated, p, err)
}

func (c *liveController) pairWithCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Host string `json:"host"`
		Port int    `json:"port"`
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := c.wifi.WithCode(r.Context(), principal(r), req.Host, req.Port, req.Code)
	c.writePairing(w, r, http.StatusOK, p, err)
}

func (c *liveController) getPairing(w http.ResponseWriter, r *http.Request) {
	p, err := c.wifi.Get(principal(r), r.PathValue("id"))
	c.writePairing(w, r, http.StatusOK, p, err)
}
