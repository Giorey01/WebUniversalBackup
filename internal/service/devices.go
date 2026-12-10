package service

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// DeviceStore keeps the user's devices.
type DeviceStore interface {
	ListDevices(ctx context.Context, userID string) ([]domain.Device, error)
	GetDevice(ctx context.Context, userID, id string) (domain.Device, error)
	UpdateDeviceInfo(ctx context.Context, userID, id, platform, model, osVersion string) error
	SetDeviceBackupPrefs(ctx context.Context, userID, id string, p domain.BackupPrefs) error
	DeleteDevice(ctx context.Context, userID, id string) error
}

// CategoryStat is how many files and bytes of one category a device has.
type CategoryStat struct {
	Category string
	Files    int64
	Bytes    int64
}

// DeviceSummary is a device with what is backed up from it.
type DeviceSummary struct {
	domain.Device
	PlainFiles    int64
	PlainBytes    int64
	Snapshots     int
	SnapshotBytes int64 // size of the latest encrypted snapshot
	LastBackupAt  *time.Time
	Categories    []CategoryStat // plain storage only: snapshots have no per-file index
	HasPlainCopy  bool
	HasEncrypted  bool
}

// StorageStats describes the space used and left where backups are kept.
type StorageStats struct {
	DiskTotal  int64 // the library disk
	DiskFree   int64
	UsedByUser int64 // plain copies plus the encrypted repository
	PlainBytes int64
	Encrypted  int64
	Categories []CategoryStat
	Folder     string // the user's folder of plain copies, as the owner sees it
}

// UserFolders finds a user's folder of plain copies (Library.UserFolder).
type UserFolders interface {
	UserFolder(ctx context.Context, userID string) (string, error)
}

// ShowFolders lets Storage say where the plain copies are: folders under
// root are shown under display (the host's path when the server runs in Docker).
func (d *Devices) ShowFolders(f UserFolders, root, display string) {
	d.folders, d.folderRoot, d.folderDisplay = f, root, display
}

// Devices summarizes the user's devices and the space their backups take.
type Devices struct {
	folders                   UserFolders
	folderRoot, folderDisplay string
	store                     DeviceStore
	library                   LibraryStore
	snapshots                 *Snapshots
	repos                     *Repositories
	diskDir                   string
	log                       *slog.Logger
	jobs                      JobStarter // starts device_erase; nil refuses Erase
}

func NewDevices(store DeviceStore, library LibraryStore, snapshots *Snapshots, repos *Repositories, diskDir string, log *slog.Logger, jobs JobStarter) *Devices {
	return &Devices{store: store, library: library, snapshots: snapshots, repos: repos, diskDir: diskDir, log: log, jobs: jobs}
}

// List returns the user's devices with their backups, most recently backed up first.
func (d *Devices) List(ctx context.Context, p domain.Principal) ([]DeviceSummary, error) {
	devices, err := d.store.ListDevices(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	byName := map[string]*DeviceSummary{}
	out := make([]DeviceSummary, len(devices))
	for i, dev := range devices {
		out[i] = DeviceSummary{Device: dev}
		byName[dev.Name] = &out[i]
	}
	plain, err := d.library.LibraryDevices(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	for _, ld := range plain {
		s := byName[ld.Name]
		if s == nil {
			continue
		}
		s.HasPlainCopy, s.PlainFiles, s.PlainBytes = true, ld.Files, ld.Bytes
		s.LastBackupAt = later(s.LastBackupAt, ld.UpdatedAt)
		if s.Categories, err = d.categories(ctx, p.User.ID, ld.Name); err != nil {
			return nil, err
		}
	}
	if d.snapshots != nil {
		snaps, err := d.snapshots.List(ctx, p)
		if err != nil {
			// The repository may be busy (maintenance): show the rest.
			d.log.Warn("list snapshots for devices", "user_id", p.User.ID, "err", err)
		}
		for _, sn := range snaps { // newest first
			s := byName[sn.Device]
			if s == nil {
				continue
			}
			if !s.HasEncrypted {
				s.SnapshotBytes = sn.Bytes
			}
			s.HasEncrypted = true
			s.Snapshots++
			s.LastBackupAt = later(s.LastBackupAt, sn.Time)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].LastBackupAt, out[j].LastBackupAt
		if (a == nil) != (b == nil) {
			return a != nil
		}
		if a != nil && !a.Equal(*b) {
			return a.After(*b)
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func later(cur *time.Time, t time.Time) *time.Time {
	if cur == nil || t.After(*cur) {
		return &t
	}
	return cur
}

func (d *Devices) categories(ctx context.Context, userID, device string) ([]CategoryStat, error) {
	files, err := d.library.AllLibraryFiles(ctx, userID, device)
	if err != nil {
		return nil, err
	}
	return categorize(files), nil
}

func categorize(files []domain.LibraryFile) []CategoryStat {
	idx := map[string]int{}
	out := make([]CategoryStat, len(domain.Categories))
	for i, c := range domain.Categories {
		out[i].Category = c
		idx[c] = i
	}
	for _, f := range files {
		s := &out[idx[domain.CategoryOf(f.Path)]]
		s.Files++
		s.Bytes += f.Size
	}
	return out
}

// DeviceInfoInput sets what is known about a device. Empty fields keep their value.
type DeviceInfoInput struct {
	Platform, Model, OSVersion string
	BackupPrefs                *domain.BackupPrefs // nil: unchanged
}

func (d *Devices) UpdateInfo(ctx context.Context, p domain.Principal, id string, in DeviceInfoInput) (domain.Device, error) {
	dev, err := d.store.GetDevice(ctx, p.User.ID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Device{}, domain.NotFound("You have no device with this id.")
	}
	if err != nil {
		return domain.Device{}, err
	}
	if in.Platform != "" {
		if !domain.ValidPlatform(in.Platform) {
			return domain.Device{}, domain.Invalid("invalid_platform", "The platform must be android, ios, ipados, browser or unknown.")
		}
		dev.Platform = in.Platform
	}
	for _, f := range []struct {
		in  string
		dst *string
	}{{in.Model, &dev.Model}, {in.OSVersion, &dev.OSVersion}} {
		v := strings.TrimSpace(f.in)
		if v == "" {
			continue
		}
		if len(v) > 64 || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 }) {
			return domain.Device{}, domain.Invalid("invalid_request", "Model and system version must be at most 64 printable characters.")
		}
		*f.dst = v
	}
	if in.BackupPrefs != nil {
		if err := in.BackupPrefs.Validate(); err != nil {
			return domain.Device{}, err
		}
	}
	if err := d.store.UpdateDeviceInfo(ctx, p.User.ID, id, dev.Platform, dev.Model, dev.OSVersion); err != nil {
		return domain.Device{}, err
	}
	if in.BackupPrefs != nil {
		if err := d.store.SetDeviceBackupPrefs(ctx, p.User.ID, id, *in.BackupPrefs); err != nil {
			return domain.Device{}, err
		}
		dev.BackupPrefs = in.BackupPrefs
	}
	return dev, nil
}

// Storage reports the space of the library disk and what the user takes of it.
func (d *Devices) Storage(ctx context.Context, p domain.Principal) (StorageStats, error) {
	var st StorageStats
	var fs syscall.Statfs_t
	if err := syscall.Statfs(d.diskDir, &fs); err == nil {
		st.DiskTotal = int64(fs.Blocks) * int64(fs.Bsize)
		st.DiskFree = int64(fs.Bavail) * int64(fs.Bsize)
	}
	devices, err := d.library.LibraryDevices(ctx, p.User.ID)
	if err != nil {
		return StorageStats{}, err
	}
	var all []domain.LibraryFile
	for _, ld := range devices {
		st.PlainBytes += ld.Bytes
		files, err := d.library.AllLibraryFiles(ctx, p.User.ID, ld.Name)
		if err != nil {
			return StorageStats{}, err
		}
		all = append(all, files...)
	}
	st.Categories = categorize(all)
	if d.repos != nil {
		if n, err := d.repos.Size(ctx, p.User.ID); err == nil {
			st.Encrypted = n
		}
	}
	st.UsedByUser = st.PlainBytes + st.Encrypted
	if d.folders != nil {
		if dir, err := d.folders.UserFolder(ctx, p.User.ID); err == nil {
			if rel, err := filepath.Rel(d.folderRoot, dir); err == nil && !strings.HasPrefix(rel, "..") {
				dir = filepath.Join(d.folderDisplay, rel)
			}
			st.Folder = dir
		}
	}
	return st, nil
}
