// Package rclone runs the rclone CLI: it connects cloud accounts (rclone's
// non-interactive configuration, one question at a time) and copies their files.
// It knows nothing about users or HTTP. Every call works on a config file the
// caller gives and removes: secrets never stay on disk between calls.
package rclone

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Runner runs one rclone executable.
type Runner struct {
	Bin string
}

// Remote is the single remote of a config file: every config holds one account.
const Remote = "account"

// Option is a question rclone asks while connecting an account.
type Option struct {
	Name       string    `json:"Name"`
	Help       string    `json:"Help"`
	Type       string    `json:"Type"` // string, bool, int, …
	DefaultStr string    `json:"DefaultStr"`
	Examples   []Example `json:"Examples"`
	Required   bool      `json:"Required"`
	IsPassword bool      `json:"IsPassword"`
	Exclusive  bool      `json:"Exclusive"`
	Sensitive  bool      `json:"Sensitive"`
}

// Example is one suggested answer.
type Example struct {
	Value string `json:"Value"`
	Help  string `json:"Help"`
}

// Step is where the connection stands: a question to answer, or done (Option nil).
type Step struct {
	State  string  `json:"State"`
	Option *Option `json:"Option"`
	Error  string  `json:"Error"`
}

// Done reports whether rclone has no more questions.
func (s Step) Done() bool { return s.Option == nil && s.State == "" }

// Error is a failed rclone run.
type Error struct {
	Op       string
	ExitCode int
	Stderr   string // last lines only
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("rclone %s failed (exit %d)", e.Op, e.ExitCode)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (r Runner) command(ctx context.Context, config string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.Bin, append([]string{"--config", config}, args...)...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"TMPDIR=" + os.TempDir(),
		"RCLONE_ASK_PASSWORD=false", // never wait on a terminal
	}
	// On cancel, let rclone finish the file it is writing; kill it after a grace period.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 20 * time.Second
	return cmd
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var serviceMessage = regexp.MustCompile(`"message"\s*:\s*"([^"]{1,300})"`)

// configReason keeps what matters of a failed `rclone config`: the error (with
// the service's own message when it sent one), not the usage text after it.
func configReason(stderr string) string {
	i := strings.Index(stderr, "Error: ")
	if i < 0 {
		return lastLines(stderr, 3)
	}
	msg := stderr[i+len("Error: "):]
	if j := strings.Index(msg, "\nUsage:"); j >= 0 {
		msg = msg[:j]
	}
	if m := serviceMessage.FindStringSubmatch(msg); m != nil {
		return m[1]
	}
	if j := strings.IndexByte(msg, '\n'); j >= 0 {
		msg = msg[:j]
	}
	return strings.TrimSpace(msg)
}

func (r Runner) configStep(ctx context.Context, op, config string, args ...string) (Step, error) {
	cmd := r.command(ctx, config, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		code := -1
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		if ctx.Err() != nil {
			return Step{}, ctx.Err()
		}
		return Step{}, &Error{Op: op, ExitCode: code, Stderr: configReason(stderr.String())}
	}
	var s Step
	if len(strings.TrimSpace(string(out))) == 0 {
		return s, nil // older versions print nothing when done
	}
	if err := json.Unmarshal(out, &s); err != nil {
		return Step{}, fmt.Errorf("rclone %s: unexpected output", op)
	}
	return s, nil
}

// Create starts connecting an account of backend kind (drive, iclouddrive, …)
// with the given parameters. Passwords are given in clear: rclone obscures them.
func (r Runner) Create(ctx context.Context, config, kind string, params map[string]string) (Step, error) {
	args := []string{"config", "create", Remote, kind}
	for k, v := range params {
		args = append(args, k+"="+v)
	}
	return r.configStep(ctx, "config create", config, append(args, "--non-interactive", "--obscure")...)
}

// Continue answers the question of state.
func (r Runner) Continue(ctx context.Context, config, state, answer string) (Step, error) {
	return r.configStep(ctx, "config update", config,
		"config", "update", Remote, "--continue", "--state", state, "--result", answer, "--non-interactive")
}

// Stats is the progress of a copy.
type Stats struct {
	Bytes          int64 `json:"bytes"`
	TotalBytes     int64 `json:"totalBytes"`
	Transfers      int64 `json:"transfers"`
	TotalTransfers int64 `json:"totalTransfers"`
	Checks         int64 `json:"checks"`
	TotalChecks    int64 `json:"totalChecks"`
	Errors         int64 `json:"errors"`
	// Transferring are the files being copied now.
	Transferring []Transfer `json:"transferring"`
}

// Transfer is a file being copied.
type Transfer struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Bytes int64  `json:"bytes"`
}

// Failure is a file rclone could not copy.
type Failure struct {
	Object string
	Reason string
}

// CopyResult is what a copy did.
type CopyResult struct {
	Stats    Stats
	Failures []Failure
}

// CopyOptions tunes Copy.
type CopyOptions struct {
	// From is the folder of the account to copy ("" for all of it).
	From string
	// BackupDir receives the previous copy of files that change (never lose a version).
	BackupDir string
	// Exclude lists rclone filter patterns not to copy (relative to the destination).
	Exclude []string
}

type logLine struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Object string `json:"object"`
	Stats  *Stats `json:"stats"`
}

// Copy copies new and changed files of the account into dir, like `rclone copy`:
// nothing is deleted in dir. onStats receives the progress every few seconds.
// Files that fail are listed in the result; the copy goes on with the others.
func (r Runner) Copy(ctx context.Context, config, dir string, opts CopyOptions, onStats func(Stats)) (CopyResult, error) {
	args := []string{"copy", Remote + ":" + strings.TrimPrefix(opts.From, "/"), dir,
		"--use-json-log", "--stats", "2s", "--stats-log-level", "NOTICE", "--log-level", "NOTICE",
		"--create-empty-src-dirs", "--retries", "3", "--low-level-retries", "10"}
	if opts.BackupDir != "" {
		args = append(args, "--backup-dir", opts.BackupDir)
	}
	for _, e := range opts.Exclude {
		args = append(args, "--exclude", e)
	}
	cmd := r.command(ctx, config, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return CopyResult{}, err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		return CopyResult{}, err
	}
	var res CopyResult
	var tail []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(stderr)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l logLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			tail = append(tail, sc.Text())
			continue
		}
		if l.Stats != nil {
			res.Stats = *l.Stats
			if onStats != nil {
				onStats(*l.Stats)
			}
			continue
		}
		if l.Level == "error" {
			if l.Object != "" && !seen[l.Object] {
				seen[l.Object] = true
				res.Failures = append(res.Failures, Failure{Object: l.Object, Reason: shortReason(l.Msg)})
			} else if l.Object == "" {
				tail = append(tail, l.Msg)
			}
		}
		if len(tail) > 5 {
			tail = tail[len(tail)-5:]
		}
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if err != nil {
		// Exit 1 with failed files is a partial copy: the caller lists them.
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(res.Failures) > 0 && exit.ExitCode() == 1 {
			return res, nil
		}
		code := -1
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		return res, &Error{Op: "copy", ExitCode: code, Stderr: lastLines(strings.Join(tail, "\n"), 3)}
	}
	return res, nil
}

// shortReason keeps the first line of an rclone error, without the file name it may repeat.
func shortReason(msg string) string {
	msg = strings.TrimSpace(strings.SplitN(msg, "\n", 2)[0])
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		msg = msg[i+2:]
	}
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// Version returns the first line of `rclone version`, to check the binary works.
func (r Runner) Version(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, r.Bin, "version").Output()
	if err != nil {
		return "", err
	}
	return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0], nil
}
