package httpapi

import (
	"encoding/json"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/service"
)

// JSON shapes of the API, kept apart from domain entities so internal fields
// (password hashes, idempotency keys) can never leak by accident.

type userJSON struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	IsAdmin     bool   `json:"is_admin"`
	Disabled    bool   `json:"disabled"`
	TOTPEnabled bool   `json:"totp_enabled"`
	CreatedAt   string `json:"created_at"`
}

func toUserJSON(u domain.User) userJSON {
	return userJSON{ID: u.ID, Email: u.Email, IsAdmin: u.IsAdmin, Disabled: u.Disabled(), TOTPEnabled: u.TOTPEnabled,
		CreatedAt: u.CreatedAt.Format(time.RFC3339Nano)}
}

type tokenJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	Token      string  `json:"token,omitempty"`
}

func toTokenJSON(c domain.Credential) tokenJSON {
	return tokenJSON{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt.Format(time.RFC3339Nano),
		ExpiresAt: timePtr(c.ExpiresAt), LastUsedAt: timePtr(c.LastUsedAt)}
}

type sessionJSON struct {
	ID         string  `json:"id"`
	CreatedAt  string  `json:"created_at"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	Current    bool    `json:"current"`
}

type jobJSON struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Params     json.RawMessage `json:"params"`
	Progress   json.RawMessage `json:"progress"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`
	StartedAt  *string         `json:"started_at,omitempty"`
	FinishedAt *string         `json:"finished_at,omitempty"`
}

func toJobJSON(j domain.Job) jobJSON {
	return jobJSON{
		ID: j.ID, Kind: j.Kind, Status: j.Status, Params: j.Params, Progress: j.Progress,
		Result: j.Result, Error: j.Error,
		CreatedAt: j.CreatedAt.Format(time.RFC3339Nano), UpdatedAt: j.UpdatedAt.Format(time.RFC3339Nano),
		StartedAt: timePtr(j.StartedAt), FinishedAt: timePtr(j.FinishedAt),
	}
}

type uploadJSON struct {
	ID         string           `json:"id"`
	Status     string           `json:"status"`
	DeviceName string           `json:"device_name"`
	Mode       string           `json:"mode"`
	JobID      string           `json:"job_id,omitempty"`
	CreatedAt  string           `json:"created_at"`
	ExpiresAt  string           `json:"expires_at"`
	Files      []uploadFileJSON `json:"files,omitempty"`
}

func toUploadJSON(u domain.Upload) uploadJSON {
	return uploadJSON{ID: u.ID, Status: u.Status, DeviceName: u.DeviceName, Mode: u.Mode, JobID: u.JobID,
		CreatedAt: u.CreatedAt.Format(time.RFC3339Nano), ExpiresAt: u.ExpiresAt.Format(time.RFC3339Nano)}
}

type uploadFileJSON struct {
	ID           string  `json:"id"`
	Path         string  `json:"path"`
	Size         int64   `json:"size"`
	Received     int64   `json:"received"`
	ModifiedAt   *string `json:"modified_at,omitempty"`
	Status       string  `json:"status"`
	RejectReason string  `json:"reject_reason,omitempty"`
}

func toUploadFileJSON(f domain.UploadFile) uploadFileJSON {
	return uploadFileJSON{ID: f.ID, Path: f.Path, Size: f.Size, Received: f.Received,
		ModifiedAt: timePtr(f.ModifiedAt), Status: f.Status, RejectReason: f.RejectReason}
}

type snapshotJSON struct {
	ID        string   `json:"id"`
	ShortID   string   `json:"short_id"`
	Time      string   `json:"time"`
	Device    string   `json:"device"`
	Tags      []string `json:"tags"`
	Files     int64    `json:"files"`
	Bytes     int64    `json:"bytes"`
	DataAdded int64    `json:"data_added"`
}

func toSnapshotJSON(s domain.Snapshot) snapshotJSON {
	return snapshotJSON{ID: s.ID, ShortID: s.ShortID, Time: s.Time.UTC().Format(time.RFC3339Nano), Device: s.Device,
		Tags: s.Tags, Files: s.Files, Bytes: s.Bytes, DataAdded: s.DataAdded}
}

type entryJSON struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime string `json:"mtime"`
}

func toEntryJSON(e domain.Entry) entryJSON {
	return entryJSON{Name: e.Name, Type: e.Type, Path: e.Path, Size: e.Size, ModTime: e.ModTime.UTC().Format(time.RFC3339Nano)}
}

type libraryDeviceJSON struct {
	Name      string `json:"name"`
	Files     int64  `json:"files"`
	Bytes     int64  `json:"bytes"`
	UpdatedAt string `json:"updated_at"`
}

func toLibraryDeviceJSON(d domain.LibraryDevice) libraryDeviceJSON {
	return libraryDeviceJSON{Name: d.Name, Files: d.Files, Bytes: d.Bytes, UpdatedAt: d.UpdatedAt.UTC().Format(time.RFC3339Nano)}
}

type categoryJSON struct {
	Category string `json:"category"`
	Files    int64  `json:"files"`
	Bytes    int64  `json:"bytes"`
}

func toCategoriesJSON(cs []service.CategoryStat) []categoryJSON {
	out := make([]categoryJSON, len(cs))
	for i, c := range cs {
		out[i] = categoryJSON{Category: c.Category, Files: c.Files, Bytes: c.Bytes}
	}
	return out
}

type deviceJSON struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	Platform      string           `json:"platform"`
	Model         string           `json:"model"`
	OSVersion     string           `json:"os_version"`
	CreatedAt     time.Time        `json:"created_at"`
	LastSeenAt    *time.Time       `json:"last_seen_at,omitempty"`
	LastBackupAt  *time.Time       `json:"last_backup_at,omitempty"`
	PlainFiles    int64            `json:"plain_files"`
	PlainBytes    int64            `json:"plain_bytes"`
	Snapshots     int              `json:"snapshots"`
	SnapshotBytes int64            `json:"snapshot_bytes"`
	Categories    []categoryJSON   `json:"categories"`
	Serial        string           `json:"serial"`
	BackupPrefs   *backupPrefsJSON `json:"backup_prefs,omitempty"`
}

type backupPrefsJSON struct {
	Sections []string `json:"sections"`
	Mode     string   `json:"mode"`
	Photos   string   `json:"photos"`
}

func (p *backupPrefsJSON) toDomain() *domain.BackupPrefs {
	if p == nil {
		return nil
	}
	return &domain.BackupPrefs{Sections: append([]string{}, p.Sections...), Mode: p.Mode, Photos: p.Photos}
}

type devicesResponse struct {
	Devices []deviceJSON `json:"devices"`
}

func toDeviceJSON(d service.DeviceSummary) deviceJSON {
	cats := d.Categories
	if cats == nil {
		cats = []service.CategoryStat{}
	}
	out := deviceJSON{ID: d.ID, Name: d.Name, Platform: d.Platform, Model: d.Model, OSVersion: d.OSVersion,
		CreatedAt: d.CreatedAt.UTC(), LastSeenAt: utcPtr(d.LastSeenAt), LastBackupAt: utcPtr(d.LastBackupAt),
		PlainFiles: d.PlainFiles, PlainBytes: d.PlainBytes, Snapshots: d.Snapshots, SnapshotBytes: d.SnapshotBytes,
		Categories: toCategoriesJSON(cats), Serial: d.Serial}
	if p := d.BackupPrefs; p != nil {
		out.BackupPrefs = &backupPrefsJSON{Sections: append([]string{}, p.Sections...), Mode: p.Mode, Photos: p.Photos}
	}
	return out
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

type storageJSON struct {
	DiskTotal  int64          `json:"disk_total"`
	DiskFree   int64          `json:"disk_free"`
	UsedByYou  int64          `json:"used_by_you"`
	PlainBytes int64          `json:"plain_bytes"`
	Encrypted  int64          `json:"encrypted_bytes"`
	Folder     string         `json:"folder"`
	Categories []categoryJSON `json:"categories"`
}

type libraryFileJSON struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
	BackedUpAt time.Time `json:"backed_up_at"`
	Category   string    `json:"category"`
	Versions   int       `json:"versions"`
}

type libraryFilesResponse struct {
	Files []libraryFileJSON `json:"files"`
	Total int               `json:"total"`
}

type removeResultJSON struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}
