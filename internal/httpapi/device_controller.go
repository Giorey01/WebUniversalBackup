package httpapi

import (
	"net/http"

	"github.com/giorey01/webuniversalbackup/internal/service"
)

// deviceController serves the user's devices and storage overview.
type deviceController struct {
	srv     *Server
	devices DeviceService
}

func (c *deviceController) routes() []Route {
	return []Route{
		{http.MethodGet, "/v1/devices", signedIn, c.list},
		{http.MethodPatch, "/v1/devices/{id}", signedIn, c.update},
		{http.MethodPost, "/v1/devices/{id}/erase", signedIn, c.erase},
		{http.MethodGet, "/v1/storage", signedIn, c.storage},
	}
}

func (c *deviceController) list(w http.ResponseWriter, r *http.Request) {
	list, err := c.devices.List(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	out := make([]deviceJSON, len(list))
	for i, d := range list {
		out[i] = toDeviceJSON(d)
	}
	writeJSON(w, http.StatusOK, devicesResponse{Devices: out})
}

func (c *deviceController) update(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Platform    string           `json:"platform"`
		Model       string           `json:"model"`
		OSVersion   string           `json:"os_version"`
		BackupPrefs *backupPrefsJSON `json:"backup_prefs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if _, err := c.devices.UpdateInfo(r.Context(), principal(r), r.PathValue("id"),
		service.DeviceInfoInput{Platform: req.Platform, Model: req.Model, OSVersion: req.OSVersion, BackupPrefs: req.BackupPrefs.toDomain()}); err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *deviceController) storage(w http.ResponseWriter, r *http.Request) {
	st, err := c.devices.Storage(r.Context(), principal(r))
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, storageJSON{DiskTotal: st.DiskTotal, DiskFree: st.DiskFree, UsedByYou: st.UsedByUser,
		PlainBytes: st.PlainBytes, Encrypted: st.Encrypted, Folder: st.Folder, Categories: toCategoriesJSON(st.Categories)})
}

func (c *deviceController) erase(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Plain     bool `json:"plain"`
		Encrypted bool `json:"encrypted"`
		Forget    bool `json:"forget"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	job, err := c.devices.Erase(r.Context(), principal(r), r.PathValue("id"),
		service.EraseInput{Plain: req.Plain, Encrypted: req.Encrypted, Forget: req.Forget})
	if err != nil {
		c.srv.fail(w, r, err)
		return
	}
	w.Header().Set("Location", "/v1/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, toJobJSON(job))
}
