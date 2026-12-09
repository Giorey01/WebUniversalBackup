package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Diagnostics checks that the server can run backups: the backup engine answers
// and the data directory is writable, with its free space.
type Diagnostics struct {
	ResticBin string
	DataDir   string
}

func (d Diagnostics) ValidateParams(params json.RawMessage) error {
	var p map[string]any
	if err := json.Unmarshal(params, &p); err != nil {
		return errors.New("params must be a JSON object")
	}
	if len(p) != 0 {
		return errors.New("diagnostics takes no params")
	}
	return nil
}

type checkResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func (d Diagnostics) Run(ctx context.Context, run Run) (Outcome, error) {
	checks := []struct {
		name string
		fn   func(context.Context) (string, error)
	}{
		{"restic", d.checkRestic},
		{"data_dir", d.checkDataDir},
	}
	var results []checkResult
	var failed []Exclusion
	for i, c := range checks {
		if err := ctx.Err(); err != nil {
			return Outcome{}, err
		}
		run.Report(Progress{Phase: "checking", Message: c.name, Done: int64(i), Total: int64(len(checks)), Unit: "checks"})
		detail, err := c.fn(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return Outcome{}, ctx.Err()
			}
			results = append(results, checkResult{Name: c.name, OK: false, Detail: err.Error()})
			failed = append(failed, Exclusion{Item: c.name, Reason: err.Error()})
			continue
		}
		results = append(results, checkResult{Name: c.name, OK: true, Detail: detail})
	}
	run.Report(Progress{Phase: "done", Done: int64(len(checks)), Total: int64(len(checks)), Unit: "checks"})
	if len(failed) == len(checks) {
		return Outcome{}, fmt.Errorf("all checks failed: %s", failed[0].Reason)
	}
	return Outcome{Result: map[string]any{"checks": results}, Exclusions: failed}, nil
}

func (d Diagnostics) checkRestic(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, d.ResticBin, "version", "--json")
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("restic not usable: %v", err)
	}
	var v struct {
		Version   string `json:"version"`
		GoVersion string `json:"go_version"`
	}
	if err := json.Unmarshal(out.Bytes(), &v); err != nil || v.Version == "" {
		return "", errors.New("restic did not report its version as JSON")
	}
	return "restic " + v.Version, nil
}

func (d Diagnostics) checkDataDir(ctx context.Context) (string, error) {
	f, err := os.CreateTemp(d.DataDir, ".write-check-*")
	if err != nil {
		return "", fmt.Errorf("data directory is not writable: %v", err)
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	var st syscall.Statfs_t
	if err := syscall.Statfs(filepath.Clean(d.DataDir), &st); err != nil {
		return "writable", nil
	}
	free := st.Bavail * uint64(st.Bsize)
	return fmt.Sprintf("writable, %.1f GB free", float64(free)/1e9), nil
}
