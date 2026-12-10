package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
)

// DeviceEraseKind is the job kind that deletes a device's backups.
const DeviceEraseKind = "device_erase"

// EraseInput says what to delete of a device. Forget also removes the device from
// the list; it needs both kinds of backup deleted, so nothing is left unlisted.
type EraseInput struct {
	Plain, Encrypted, Forget bool
}

type eraseParams struct {
	DeviceID  string `json:"device_id"`
	Device    string `json:"device"` // shown in the activity log
	Plain     bool   `json:"plain"`
	Encrypted bool   `json:"encrypted"`
	Forget    bool   `json:"forget"`
}

func (in EraseInput) validate() error {
	if !in.Plain && !in.Encrypted {
		return domain.Invalid("nothing_to_erase", "Choose the plain copy, the encrypted backups or both.")
	}
	if in.Forget && !(in.Plain && in.Encrypted) {
		return domain.Invalid("erase_all_to_forget", "To remove the device from the list, delete both its plain copy and its encrypted backups.")
	}
	return nil
}

// Erase starts the deletion of a device's backups, as a job: removing a large
// plain copy and freeing the space of encrypted backups take time.
func (d *Devices) Erase(ctx context.Context, p domain.Principal, id string, in EraseInput) (domain.Job, error) {
	if err := in.validate(); err != nil {
		return domain.Job{}, err
	}
	dev, err := d.store.GetDevice(ctx, p.User.ID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Job{}, domain.NotFound("You have no device with this id.")
	}
	if err != nil {
		return domain.Job{}, err
	}
	if d.jobs == nil {
		return domain.Job{}, errors.New("device erase: no job manager")
	}
	params, _ := json.Marshal(eraseParams{DeviceID: dev.ID, Device: dev.Name, Plain: in.Plain, Encrypted: in.Encrypted, Forget: in.Forget})
	job, _, err := d.jobs.CreateInternal(ctx, p.User.ID, DeviceEraseKind, params, "")
	return job, err
}

// DeviceEraseStore reads and removes devices.
type DeviceEraseStore interface {
	GetDevice(ctx context.Context, userID, id string) (domain.Device, error)
	DeleteDevice(ctx context.Context, userID, id string) error
}

// DeviceEraseJob deletes what a device has on the server: its plain copy, its
// encrypted snapshots (then prunes, so the space is really freed) and, if asked,
// the device itself.
type DeviceEraseJob struct {
	Devices DeviceEraseStore
	Library *Library
	Repos   *Repositories
}

func (j DeviceEraseJob) ValidateParams(raw json.RawMessage) error {
	var p eraseParams
	if err := json.Unmarshal(raw, &p); err != nil || p.DeviceID == "" {
		return errors.New("device_id is required; start this job with POST /v1/devices/{id}/erase")
	}
	return EraseInput{Plain: p.Plain, Encrypted: p.Encrypted, Forget: p.Forget}.validate()
}

func (j DeviceEraseJob) Run(ctx context.Context, run jobs.Run) (jobs.Outcome, error) {
	var p eraseParams
	_ = json.Unmarshal(run.Job.Params, &p)
	userID := run.Job.UserID
	dev, err := j.Devices.GetDevice(ctx, userID, p.DeviceID)
	if errors.Is(err, domain.ErrNotFound) {
		return jobs.Outcome{}, domain.NotFound("The device no longer exists.")
	}
	if err != nil {
		return jobs.Outcome{}, err
	}
	result := map[string]any{"device": dev.Name}
	steps, step := int64(0), int64(0)
	for _, on := range []bool{p.Plain, p.Encrypted, p.Forget} {
		if on {
			steps++
		}
	}
	report := func(phase string) {
		run.Report(jobs.Progress{Phase: phase, Done: step, Total: steps, Unit: "steps"})
	}

	if p.Plain {
		report("deleting_plain")
		res, err := j.Library.RemoveDevice(ctx, userID, dev.Name)
		if err != nil {
			return jobs.Outcome{}, err
		}
		result["plain_files"], result["plain_bytes"] = res.Files, res.Bytes
		step++
	}
	if p.Encrypted {
		report("deleting_encrypted")
		n, err := j.forgetSnapshots(ctx, userID, dev.Name)
		if err != nil {
			return jobs.Outcome{}, err
		}
		result["snapshots"] = n
		step++
	}
	if ctx.Err() != nil {
		return jobs.Outcome{}, ctx.Err()
	}
	if p.Forget {
		report("forgetting_device")
		if err := j.Devices.DeleteDevice(context.WithoutCancel(ctx), userID, dev.ID); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return jobs.Outcome{}, err
		}
		result["forgotten"] = true
		step++
	}
	report("done")
	return jobs.Outcome{Result: result}, nil
}

// forgetSnapshots forgets the device's snapshots and prunes the repository.
func (j DeviceEraseJob) forgetSnapshots(ctx context.Context, userID, device string) (int, error) {
	if j.Repos == nil { // a server without encrypted storage
		return 0, nil
	}
	archive, err := j.Repos.Open(ctx, userID, false)
	if errors.Is(err, errNoRepository) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	list, err := archive.Snapshots(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range list {
		if s.Hostname != device {
			continue
		}
		if err := archive.Forget(ctx, s.ID); err != nil {
			return n, fmt.Errorf("forget a backup: %w", err)
		}
		n++
	}
	if n > 0 {
		if err := archive.Prune(ctx); err != nil {
			return n, fmt.Errorf("free the space: %w", err)
		}
		if err := j.Repos.UpdateSize(ctx, userID); err != nil {
			return n, err
		}
	}
	return n, nil
}
