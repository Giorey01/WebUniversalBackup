package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/restic"
)

// Snapshots lets a user browse, download and delete their backups.
type Snapshots struct {
	repos *Repositories
}

func NewSnapshots(repos *Repositories) *Snapshots { return &Snapshots{repos: repos} }

var errNoSnapshot = domain.NotFound("You have no backup with this id.")

func toSnapshot(s restic.Snapshot) domain.Snapshot {
	out := domain.Snapshot{ID: s.ID, ShortID: s.ShortID, Time: s.Time, Device: s.Hostname, Tags: s.Tags}
	if s.Summary != nil {
		out.Files, out.Bytes, out.DataAdded = s.Summary.TotalFilesProcessed, s.Summary.TotalBytesProcessed, s.Summary.DataAdded
	}
	if out.Tags == nil {
		out.Tags = []string{}
	}
	return out
}

// List returns the user's snapshots, newest first.
func (s *Snapshots) List(ctx context.Context, p domain.Principal) ([]domain.Snapshot, error) {
	archive, err := s.repos.Open(ctx, p.User.ID, false)
	if errors.Is(err, errNoRepository) {
		return []domain.Snapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := archive.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Snapshot, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		out = append(out, toSnapshot(list[i]))
	}
	return out, nil
}

// cleanPath validates a path inside a snapshot and returns it absolute and clean.
func cleanPath(p string) (string, error) {
	if p == "" {
		p = "/"
	}
	if strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", domain.Invalid("invalid_path", "The path is not valid.")
	}
	return path.Clean("/" + p), nil
}

func (s *Snapshots) archive(ctx context.Context, p domain.Principal, snapshotID string) (Archive, error) {
	if !restic.ValidSnapshotID(snapshotID) {
		return nil, errNoSnapshot
	}
	archive, err := s.repos.Open(ctx, p.User.ID, false)
	if errors.Is(err, errNoRepository) {
		return nil, errNoSnapshot
	}
	return archive, err
}

func toEntry(n restic.Node) domain.Entry {
	return domain.Entry{Name: n.Name, Type: n.Type, Path: n.Path, Size: n.Size, ModTime: n.MTime}
}

// Browse returns the entry at path and, for a directory, its contents sorted with
// directories first.
func (s *Snapshots) Browse(ctx context.Context, p domain.Principal, snapshotID, filePath string) (domain.Entry, []domain.Entry, error) {
	clean, err := cleanPath(filePath)
	if err != nil {
		return domain.Entry{}, nil, err
	}
	archive, err := s.archive(ctx, p, snapshotID)
	if err != nil {
		return domain.Entry{}, nil, err
	}
	self, kids, err := archive.List(ctx, snapshotID, clean)
	if errors.Is(err, restic.ErrNotFound) {
		return domain.Entry{}, nil, domain.NotFound("This backup has no file or folder at this path.")
	}
	if err != nil {
		return domain.Entry{}, nil, err
	}
	out := make([]domain.Entry, 0, len(kids))
	for _, k := range kids {
		out = append(out, toEntry(k))
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return toEntry(*self), out, nil
}

// Download describes what will be sent; Write streams it.
type Download struct {
	Entry domain.Entry
	// Zip is true for directories, which are sent as a zip archive.
	Zip   bool
	Write func(w io.Writer) error
}

// Download prepares the file, or a zip of the directory, at path.
func (s *Snapshots) Download(ctx context.Context, p domain.Principal, snapshotID, filePath string) (Download, error) {
	self, _, err := s.Browse(ctx, p, snapshotID, filePath)
	if err != nil {
		return Download{}, err
	}
	if self.Type != "file" && self.Type != "dir" {
		return Download{}, domain.Invalid("not_downloadable", "Only files and folders can be downloaded.")
	}
	archive, err := s.archive(ctx, p, snapshotID)
	if err != nil {
		return Download{}, err
	}
	zip := self.Type == "dir"
	return Download{Entry: self, Zip: zip, Write: func(w io.Writer) error {
		return archive.Dump(ctx, snapshotID, self.Path, zip, w)
	}}, nil
}

// Delete forgets a snapshot. Its space is freed by the next maintenance with prune.
func (s *Snapshots) Delete(ctx context.Context, p domain.Principal, snapshotID string) error {
	archive, err := s.archive(ctx, p, snapshotID)
	if err != nil {
		return err
	}
	if err := archive.Forget(ctx, snapshotID); errors.Is(err, restic.ErrNotFound) {
		return errNoSnapshot
	} else if err != nil {
		return err
	}
	return nil
}

// MaintenanceJob checks a user's repository and, optionally, frees the space of
// deleted snapshots. It never deletes snapshots itself: with granular uploads each
// snapshot holds different files, so an automatic retention policy would lose data.
type MaintenanceJob struct {
	Repos *Repositories
}

type maintenanceParams struct {
	Prune           bool `json:"prune"`
	ReadDataPercent int  `json:"read_data_percent"`
}

func (m MaintenanceJob) ValidateParams(raw json.RawMessage) error {
	var p maintenanceParams
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("params: %v", err)
	}
	if p.ReadDataPercent < 0 || p.ReadDataPercent > 100 {
		return errors.New("read_data_percent must be from 0 to 100")
	}
	return nil
}

func (m MaintenanceJob) Run(ctx context.Context, run jobs.Run) (jobs.Outcome, error) {
	var p maintenanceParams
	_ = json.Unmarshal(run.Job.Params, &p)
	archive, err := m.Repos.Open(ctx, run.Job.UserID, false)
	if errors.Is(err, errNoRepository) {
		return jobs.Outcome{Result: map[string]any{"checked": false, "message": "There are no backups yet."}}, nil
	}
	if err != nil {
		return jobs.Outcome{}, err
	}
	steps := 1
	if p.Prune {
		steps = 2
	}
	if p.Prune {
		run.Report(jobs.Progress{Phase: "pruning", Done: 0, Total: int64(steps), Unit: "steps"})
		if err := archive.Prune(ctx); err != nil {
			return jobs.Outcome{}, err
		}
	}
	run.Report(jobs.Progress{Phase: "checking", Done: int64(steps - 1), Total: int64(steps), Unit: "steps"})
	if err := archive.Check(ctx, p.ReadDataPercent); err != nil {
		return jobs.Outcome{}, err
	}
	if err := m.Repos.UpdateSize(ctx, run.Job.UserID); err != nil {
		return jobs.Outcome{}, err
	}
	run.Report(jobs.Progress{Phase: "done", Done: int64(steps), Total: int64(steps), Unit: "steps"})
	return jobs.Outcome{Result: map[string]any{"checked": true, "pruned": p.Prune, "read_data_percent": p.ReadDataPercent}}, nil
}
