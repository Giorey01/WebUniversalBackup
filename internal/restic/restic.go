// Package restic runs the restic CLI with JSON output. It knows nothing about users
// or HTTP: give it a repository location and password, get typed results back.
package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Repo is one restic repository.
type Repo struct {
	Bin      string // restic executable
	Path     string // repository location
	Password string
	CacheDir string
}

// ErrNotFound is returned when a snapshot or a path inside it does not exist.
var ErrNotFound = errors.New("not found in the repository")

var snapshotIDRe = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// ValidSnapshotID reports whether id looks like a full or short restic snapshot id.
func ValidSnapshotID(id string) bool { return snapshotIDRe.MatchString(id) }

// Error is a failed restic run.
type Error struct {
	Op       string
	ExitCode int
	Stderr   string // last lines only
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("restic %s failed (exit %d)", e.Op, e.ExitCode)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (r Repo) command(ctx context.Context, args ...string) *exec.Cmd {
	// --retry-lock: backups take shared locks and prune an exclusive one; waiting a
	// little is better than failing when two jobs of the same user meet.
	full := append([]string{"--retry-lock", "2m"}, args...)
	cmd := exec.CommandContext(ctx, r.Bin, full...)
	env := []string{
		"RESTIC_REPOSITORY=" + r.Path,
		"RESTIC_PASSWORD=" + r.Password,
		"RESTIC_PROGRESS_FPS=1",
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"TMPDIR=" + os.TempDir(),
	}
	if r.CacheDir != "" {
		env = append(env, "RESTIC_CACHE_DIR="+r.CacheDir)
	}
	cmd.Env = env
	// On cancel, ask restic to stop cleanly (it removes its lock on SIGINT); kill it
	// if it has not exited after a grace period.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = 30 * time.Second
	return cmd
}

// tail keeps the last few lines written to it, for error messages.
type tail struct{ buf bytes.Buffer }

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if t.buf.Len() > 8<<10 {
		b := t.buf.Bytes()
		t.buf = *bytes.NewBuffer(append([]byte(nil), b[len(b)-4<<10:]...))
	}
	return len(p), nil
}

func (t *tail) String() string {
	lines := strings.Split(strings.TrimSpace(t.buf.String()), "\n")
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return strings.Join(lines, " | ")
}

// PublicMessage describes the failure to the user (jobs.PublicMessager) without
// restic's raw output, which names server paths and the user's files.
func (e *Error) PublicMessage() string {
	msg := fmt.Sprintf("The backup tool failed (restic %s, exit code %d)", e.Op, e.ExitCode)
	low := strings.ToLower(e.Stderr)
	switch {
	case strings.Contains(low, "no space left"):
		msg += ": the server's disk is full."
	case strings.Contains(low, "wrong password"):
		msg += ": the repository key does not match. The master key may have changed."
	case strings.Contains(low, "already locked"), strings.Contains(low, "unable to create lock"):
		msg += ": another operation is using the repository. Try again later."
	case strings.Contains(low, "permission denied"):
		msg += ": the server cannot access the repository (permissions)."
	default:
		msg += ". The server log has the details."
	}
	return msg
}

// LogValue keeps restic's output out of server logs: it can name the user's files.
// The full message still reaches the user through the job's error.
func (e *Error) LogValue() slog.Value {
	return slog.GroupValue(slog.String("restic_op", e.Op), slog.Int("exit_code", e.ExitCode))
}

func runErr(ctx context.Context, op string, err error, stderr *tail) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &Error{Op: op, ExitCode: exit.ExitCode(), Stderr: stderr.String()}
	}
	return fmt.Errorf("restic %s: %w", op, err)
}

// run executes restic and returns its stdout.
func (r Repo) run(ctx context.Context, op string, args ...string) ([]byte, error) {
	cmd := r.command(ctx, args...)
	var out bytes.Buffer
	var stderr tail
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, runErr(ctx, op, err, &stderr)
	}
	return out.Bytes(), nil
}

// Initialized reports whether the repository exists at Path (local repositories only).
func (r Repo) Initialized() bool {
	_, err := os.Stat(path.Join(r.Path, "config"))
	return err == nil
}

// Init creates the repository.
func (r Repo) Init(ctx context.Context) error {
	_, err := r.run(ctx, "init", "init", "--json")
	return err
}

// Status is a progress report during a backup.
type Status struct {
	PercentDone float64 `json:"percent_done"`
	TotalFiles  int64   `json:"total_files"`
	FilesDone   int64   `json:"files_done"`
	TotalBytes  int64   `json:"total_bytes"`
	BytesDone   int64   `json:"bytes_done"`
	// CurrentFiles are the files restic is reading now (absolute paths).
	CurrentFiles []string `json:"current_files"`
}

// Summary is restic's report at the end of a backup or stored with a snapshot.
type Summary struct {
	FilesNew            int64 `json:"files_new"`
	FilesChanged        int64 `json:"files_changed"`
	FilesUnmodified     int64 `json:"files_unmodified"`
	DataAdded           int64 `json:"data_added"`
	TotalFilesProcessed int64 `json:"total_files_processed"`
	TotalBytesProcessed int64 `json:"total_bytes_processed"`
}

// ItemError is a file restic could not read; the snapshot was made without it.
type ItemError struct {
	Item    string
	Message string
}

type BackupOptions struct {
	Host string
	Tags []string
	// DryRun reports what would be stored without writing to the repository.
	DryRun bool
}

type BackupResult struct {
	SnapshotID string
	Summary    Summary
	Skipped    []ItemError // non-empty means the snapshot is incomplete
}

// Backup stores the contents of dir as a snapshot whose root is dir itself
// (dir/a/b appears as /a/b). onStatus may be nil.
func (r Repo) Backup(ctx context.Context, dir string, opts BackupOptions, onStatus func(Status)) (BackupResult, error) {
	// "--flag=value" form: a value starting with "-" can never be read as a flag.
	args := []string{"backup", "--json", "--host=" + opts.Host}
	for _, t := range opts.Tags {
		args = append(args, "--tag="+t)
	}
	if opts.DryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, ".")
	cmd := r.command(ctx, args...)
	cmd.Dir = dir
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return BackupResult{}, err
	}
	// With --json, restic writes per-file errors to stderr as JSON lines.
	var res BackupResult
	errLines := &jsonLines{}
	errLines.onLine = func(line []byte) {
		var m struct {
			MessageType string `json:"message_type"`
			Item        string `json:"item"`
			Error       struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &m) == nil && m.MessageType == "error" {
			res.Skipped = append(res.Skipped, ItemError{Item: snapshotPath(dir, m.Item), Message: m.Error.Message})
		}
	}
	cmd.Stderr = errLines
	if err := cmd.Start(); err != nil {
		return BackupResult{}, fmt.Errorf("start restic: %w", err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var msg struct {
			MessageType string `json:"message_type"`
			Status
			Summary
			SnapshotID string `json:"snapshot_id"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		switch msg.MessageType {
		case "status":
			if onStatus != nil {
				onStatus(msg.Status)
			}
		case "summary":
			res.SnapshotID, res.Summary = msg.SnapshotID, msg.Summary
		}
	}
	_, _ = io.Copy(io.Discard, stdout)
	err = cmd.Wait()
	errLines.flush()
	stderr := &errLines.tail
	var exit *exec.ExitError
	// Exit code 3: snapshot created, but some files could not be read.
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 3 && res.SnapshotID != "") {
		return BackupResult{}, runErr(ctx, "backup", err, stderr)
	}
	if res.SnapshotID == "" {
		return BackupResult{}, &Error{Op: "backup", Stderr: "no snapshot was reported"}
	}
	return res, nil
}

// jsonLines calls onLine for each complete line and keeps a tail for error messages.
type jsonLines struct {
	tail
	partial []byte
	onLine  func([]byte)
}

func (j *jsonLines) Write(p []byte) (int, error) {
	j.tail.Write(p)
	j.partial = append(j.partial, p...)
	for {
		i := bytes.IndexByte(j.partial, '\n')
		if i < 0 {
			break
		}
		j.onLine(j.partial[:i])
		j.partial = j.partial[i+1:]
	}
	if len(j.partial) > 1<<20 { // a runaway line: drop it
		j.partial = nil
	}
	return len(p), nil
}

func (j *jsonLines) flush() {
	if len(j.partial) > 0 {
		j.onLine(j.partial)
		j.partial = nil
	}
}

// snapshotPath turns an absolute path under dir into the path it has inside the
// snapshot, where dir is the root.
func snapshotPath(dir, item string) string {
	if rel, err := filepath.Rel(dir, item); err == nil && !strings.HasPrefix(rel, "..") {
		return path.Clean("/" + filepath.ToSlash(rel))
	}
	return item
}

type Snapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Tags     []string  `json:"tags"`
	Summary  *Summary  `json:"summary"`
}

// Snapshots lists all snapshots, oldest first.
func (r Repo) Snapshots(ctx context.Context) ([]Snapshot, error) {
	out, err := r.run(ctx, "snapshots", "snapshots", "--json")
	if err != nil {
		return nil, err
	}
	var list []Snapshot
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("restic snapshots: unexpected output: %w", err)
	}
	return list, nil
}

// Node is a file or directory inside a snapshot.
type Node struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"` // file, dir, symlink, ...
	Path  string    `json:"path"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

// List returns the node at p and, when it is a directory, its direct children.
// p is an absolute path inside the snapshot; "/" is the root.
func (r Repo) List(ctx context.Context, snapshotID, p string) (self *Node, children []Node, err error) {
	if !ValidSnapshotID(snapshotID) {
		return nil, nil, ErrNotFound
	}
	p = path.Clean("/" + p)
	cmd := r.command(ctx, "ls", "--json", snapshotID, p)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	var stderr tail
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start restic: %w", err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var n struct {
			Node
			StructType string `json:"struct_type"`
		}
		if json.Unmarshal(sc.Bytes(), &n) != nil || n.StructType != "node" {
			continue
		}
		switch {
		case n.Path == p:
			node := n.Node
			self = &node
		case path.Dir(n.Path) == p:
			children = append(children, n.Node)
		}
	}
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if strings.Contains(stderr.String(), "no matching ID found") {
			return nil, nil, ErrNotFound
		}
		return nil, nil, runErr(ctx, "ls", err, &stderr)
	}
	if p == "/" {
		self = &Node{Name: "", Type: "dir", Path: "/"}
	}
	if self == nil {
		return nil, nil, ErrNotFound
	}
	return self, children, nil
}

// Dump writes the file at p to w, or a zip archive of the directory at p.
func (r Repo) Dump(ctx context.Context, snapshotID, p string, asZip bool, w io.Writer) error {
	if !ValidSnapshotID(snapshotID) {
		return ErrNotFound
	}
	args := []string{"dump"}
	if asZip {
		args = append(args, "--archive", "zip")
	}
	args = append(args, snapshotID, path.Clean("/"+p))
	cmd := r.command(ctx, args...)
	var stderr tail
	cmd.Stdout, cmd.Stderr = w, &stderr
	if err := cmd.Run(); err != nil {
		return runErr(ctx, "dump", err, &stderr)
	}
	return nil
}

// Forget removes one snapshot by its full or short id. Its data is freed by the next Prune.
func (r Repo) Forget(ctx context.Context, id string) error {
	if !ValidSnapshotID(id) {
		return ErrNotFound
	}
	// restic reports a missing full id as an I/O error; check first for a clear answer.
	snaps, err := r.Snapshots(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, s := range snaps {
		if strings.HasPrefix(s.ID, id) {
			found = true
			break
		}
	}
	if !found {
		return ErrNotFound
	}
	_, err = r.run(ctx, "forget", "forget", id)
	return err
}

// Prune deletes data no snapshot refers to.
func (r Repo) Prune(ctx context.Context) error {
	_, err := r.run(ctx, "prune", "prune")
	return err
}

// Check verifies the repository structure and, if readDataPercent > 0, re-reads
// that share of the stored data to detect damage.
func (r Repo) Check(ctx context.Context, readDataPercent int) error {
	args := []string{"check"}
	if readDataPercent > 0 {
		args = append(args, fmt.Sprintf("--read-data-subset=%d%%", readDataPercent))
	}
	_, err := r.run(ctx, "check", args...)
	return err
}
