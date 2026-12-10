package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/rclone"
)

// CloudBackupKind is the job kind that copies a cloud account.
const CloudBackupKind = "cloud_backup"

// CloudField is something asked before connecting (for example the Apple ID).
type CloudField struct {
	Name   string // rclone option name
	Label  string
	Secret bool
}

// CloudProvider is a service the server can copy.
type CloudProvider struct {
	ID      string
	Label   string
	Backend string            // rclone backend
	Params  map[string]string // fixed options
	Fields  []CloudField      // asked before connecting
	// OAuth providers end with a token made by `rclone authorize` on a computer with a browser.
	OAuth bool
}

// CloudProviders lists the services offered, in display order.
var CloudProviders = []CloudProvider{
	{ID: "icloud_photos", Label: "iCloud Photos", Backend: "iclouddrive", Params: map[string]string{"service": "photos"},
		Fields: []CloudField{{Name: "apple_id", Label: "Apple ID"}, {Name: "password", Label: "Password", Secret: true}}},
	{ID: "icloud_drive", Label: "iCloud Drive", Backend: "iclouddrive", Params: map[string]string{"service": "drive"},
		Fields: []CloudField{{Name: "apple_id", Label: "Apple ID"}, {Name: "password", Label: "Password", Secret: true}}},
	{ID: "google_drive", Label: "Google Drive", Backend: "drive", Params: map[string]string{"scope": "drive.readonly"}, OAuth: true},
	{ID: "onedrive", Label: "OneDrive", Backend: "onedrive", OAuth: true},
	{ID: "dropbox", Label: "Dropbox", Backend: "dropbox", OAuth: true},
}

func (c *Clouds) provider(id string) (CloudProvider, bool) {
	for _, p := range c.providers {
		if p.ID == id {
			return p, true
		}
	}
	return CloudProvider{}, false
}

// CloudStore keeps cloud accounts and their sealed rclone configs.
type CloudStore interface {
	CreateCloudAccount(ctx context.Context, a domain.CloudAccount) (domain.CloudAccount, error)
	GetCloudAccount(ctx context.Context, userID, id string) (domain.CloudAccount, error)
	ListCloudAccounts(ctx context.Context, userID string) ([]domain.CloudAccount, error)
	CloudConfig(ctx context.Context, userID, id string) (sealed []byte, state string, err error)
	SaveCloudConfig(ctx context.Context, userID, id string, sealed []byte, state, status string) error
	SetCloudFolder(ctx context.Context, userID, id, folder string) error
	TouchCloudBackup(ctx context.Context, userID, id string, at time.Time) error
	DeleteCloudAccount(ctx context.Context, userID, id string) error
}

// CloudDevices is what cloud backups need of devices: the archive shows each
// account as a device with its name.
type CloudDevices interface {
	ListDevices(ctx context.Context, userID string) ([]domain.Device, error)
	TouchDevice(ctx context.Context, userID, name string) (domain.Device, error)
	UpdateDeviceInfo(ctx context.Context, userID, id, platform, model, osVersion string) error
}

// Rclone runs rclone (internal/rclone.Runner).
type Rclone interface {
	Create(ctx context.Context, config, kind string, params map[string]string) (rclone.Step, error)
	Continue(ctx context.Context, config, state, answer string) (rclone.Step, error)
	Copy(ctx context.Context, config, dir string, opts rclone.CopyOptions, onStats func(rclone.Stats)) (rclone.CopyResult, error)
}

// Clouds connects cloud accounts and backs them up into plain storage.
type Clouds struct {
	store     CloudStore
	devices   CloudDevices
	vault     Sealer
	rclone    Rclone // nil: rclone is not installed
	jobs      JobStarter
	library   *Library
	tmpDir    string // where configs live during a call (0700)
	log       *slog.Logger
	locks     keyedMutex // one rclone call per account: each may rewrite the config
	providers []CloudProvider

	settings  AppSettings
	publicURL string // scheme://host the browser uses, for OAuth redirects
	http      *http.Client
	oauthEnds map[string]OAuthEndpoint
	oauthMu   sync.Mutex
	pending   map[string]oauthPending // by state
}

type CloudsDeps struct {
	Store   CloudStore
	Devices CloudDevices
	Vault   Sealer
	Rclone  Rclone
	Jobs    JobStarter
	Library *Library
	TmpDir  string
	Log     *slog.Logger
	// Providers replaces CloudProviders (tests).
	Providers []CloudProvider
	// Settings keeps the OAuth apps; PublicURL is the server's address as the
	// browser sees it (WUB_PUBLIC_URL).
	Settings  AppSettings
	PublicURL string
	// HTTPClient and OAuthEndpoints replace the defaults (tests).
	HTTPClient     *http.Client
	OAuthEndpoints map[string]OAuthEndpoint
}

func NewClouds(d CloudsDeps) *Clouds {
	c := &Clouds{store: d.Store, devices: d.Devices, vault: d.Vault, rclone: d.Rclone, jobs: d.Jobs,
		library: d.Library, tmpDir: d.TmpDir, log: d.Log, providers: d.Providers,
		settings: d.Settings, publicURL: strings.TrimRight(d.PublicURL, "/"), http: d.HTTPClient, oauthEnds: d.OAuthEndpoints,
		pending: map[string]oauthPending{}}
	if c.providers == nil {
		c.providers = CloudProviders
	}
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	if c.oauthEnds == nil {
		c.oauthEnds = OAuthEndpoints
	}
	return c
}

// Available says why cloud backups cannot work, or "" when they can.
func (c *Clouds) Available() string {
	if c.rclone == nil {
		return "rclone is not installed on the server."
	}
	return ""
}

func (c *Clouds) unavailable() error {
	if msg := c.Available(); msg != "" {
		return domain.Unavailable("cloud_unavailable", msg)
	}
	return nil
}

// CloudStep is the next question while connecting, or nothing when connected.
type CloudStep struct {
	Question *rclone.Option
	// Error is rclone's complaint about the last answer. With no Question, the
	// last question is asked again.
	Error string
	// LoginURL, for the token question when the service's app is set up, signs
	// in from the browser; LoginNonce goes in the browser's cookie.
	LoginURL, LoginNonce string
}

// CloudStartInput connects a new account.
type CloudStartInput struct {
	Name     string
	Provider string
	Fields   map[string]string
	Folder   string
}

var errNoCloud = domain.NotFound("You have no cloud account with this id.")

func sealContextCloud(userID, id string) string { return "rclone-config:" + userID + ":" + id }

// withConfig writes the account's config to a private temporary file, runs fn
// on it and seals the file again (rclone refreshes tokens in it). The file is
// always removed.
func (c *Clouds) withConfig(ctx context.Context, userID, id string, fn func(path, state string) (string, string, error)) error {
	unlock := c.locks.Lock(userID + "/" + id)
	defer unlock()
	sealed, state, err := c.store.CloudConfig(ctx, userID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return errNoCloud
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.tmpDir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.tmpDir, "rclone-*.conf")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if len(sealed) > 0 {
		plain, err := c.vault.Open(sealed, sealContextCloud(userID, id))
		if err != nil {
			f.Close()
			return fmt.Errorf("open the account's config: %w", err)
		}
		if _, err := f.Write(plain); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	newState, status, runErr := fn(name, state)
	after, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if status == "" {
		status = domain.CloudReady
		if newState != "" {
			status = domain.CloudConnecting
		}
	}
	if err := c.store.SaveCloudConfig(context.WithoutCancel(ctx), userID, id, c.vault.Seal(after, sealContextCloud(userID, id)), newState, status); err != nil {
		return err
	}
	return runErr
}

// Providers lists the services offered.
func (c *Clouds) Providers() []CloudProvider { return c.providers }

func (c *Clouds) List(ctx context.Context, p domain.Principal) ([]domain.CloudAccount, error) {
	return c.store.ListCloudAccounts(ctx, p.User.ID)
}

// Start connects a new account: it asks rclone to create it and returns the
// account with rclone's first question, if any.
func (c *Clouds) Start(ctx context.Context, p domain.Principal, in CloudStartInput) (domain.CloudAccount, CloudStep, error) {
	if err := c.unavailable(); err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	prov, ok := c.provider(in.Provider)
	if !ok {
		return domain.CloudAccount{}, CloudStep{}, domain.Invalid("invalid_provider", "Unknown cloud service.")
	}
	if err := domain.ValidCloudName(in.Name); err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	folder, err := cleanFolder(in.Folder)
	if err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	params := map[string]string{}
	for k, v := range prov.Params {
		params[k] = v
	}
	if app, ok := c.oauthApp(ctx, prov.ID); ok { // the token must come from the same app
		params["client_id"], params["client_secret"] = app.ClientID, app.ClientSecret
		for k, v := range c.oauthEnds[prov.ID].Rclone {
			params[k] = v
		}
	}
	for _, f := range prov.Fields {
		v := in.Fields[f.Name]
		if strings.TrimSpace(v) == "" {
			return domain.CloudAccount{}, CloudStep{}, domain.Invalid("missing_field", fmt.Sprintf("%s is required.", f.Label))
		}
		if len(v) > 1024 || strings.ContainsAny(v, "\r\n") {
			return domain.CloudAccount{}, CloudStep{}, domain.Invalid("invalid_field", fmt.Sprintf("%s is not valid.", f.Label))
		}
		params[f.Name] = v
	}
	// The archive keeps one folder per name: a phone's name cannot be reused.
	devices, err := c.devices.ListDevices(ctx, p.User.ID)
	if err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	for _, d := range devices {
		if strings.EqualFold(d.Name, in.Name) {
			return domain.CloudAccount{}, CloudStep{}, domain.Conflict("name_taken", "A device or account already has this name: choose another.")
		}
	}
	acct, err := c.store.CreateCloudAccount(ctx, domain.CloudAccount{UserID: p.User.ID, Name: in.Name, Provider: prov.ID, Folder: folder})
	if errors.Is(err, domain.ErrConflict) {
		return domain.CloudAccount{}, CloudStep{}, domain.Conflict("name_taken", "A device or account already has this name: choose another.")
	}
	if err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	var step CloudStep
	err = c.withConfig(ctx, p.User.ID, acct.ID, func(path, _ string) (string, string, error) {
		s, err := c.rclone.Create(ctx, path, prov.Backend, params)
		if err != nil {
			return "", domain.CloudConnecting, err
		}
		if s.Option == nil && s.Error != "" {
			return "", domain.CloudConnecting, &rclone.Error{Op: "config create", Stderr: s.Error}
		}
		return c.settle(ctx, path, s, &step)
	})
	if err != nil {
		_ = c.store.DeleteCloudAccount(context.WithoutCancel(ctx), p.User.ID, acct.ID)
		return domain.CloudAccount{}, CloudStep{}, connectError(err)
	}
	acct, err = c.store.GetCloudAccount(ctx, p.User.ID, acct.ID)
	if err == nil {
		c.withLogin(ctx, p.User.ID, acct, &step)
	}
	return acct, step, err
}

// Answer answers rclone's pending question and returns the next one, if any.
func (c *Clouds) Answer(ctx context.Context, p domain.Principal, id, answer string) (domain.CloudAccount, CloudStep, error) {
	acct, step, err := c.answerAs(ctx, p.User.ID, id, answer)
	if err == nil {
		c.withLogin(ctx, p.User.ID, acct, &step)
	}
	return acct, step, err
}

func (c *Clouds) answerAs(ctx context.Context, userID, id, answer string) (domain.CloudAccount, CloudStep, error) {
	if err := c.unavailable(); err != nil {
		return domain.CloudAccount{}, CloudStep{}, err
	}
	if len(answer) > 64<<10 {
		return domain.CloudAccount{}, CloudStep{}, domain.Invalid("invalid_answer", "The answer is too long.")
	}
	var step CloudStep
	err := c.withConfig(ctx, userID, id, func(path, state string) (string, string, error) {
		if state == "" {
			return "", domain.CloudReady, domain.Conflict("not_connecting", "This account is already connected.")
		}
		s, err := c.rclone.Continue(ctx, path, state, answer)
		if err != nil {
			return state, domain.CloudConnecting, err
		}
		if s.Option == nil && s.Error != "" {
			// Refused with nothing new to ask: the same question again.
			step.Error = strings.TrimSpace(s.Error)
			return state, domain.CloudConnecting, nil
		}
		return c.settle(ctx, path, s, &step)
	})
	if err != nil {
		return domain.CloudAccount{}, CloudStep{}, connectError(err)
	}
	acct, err := c.store.GetCloudAccount(ctx, userID, id)
	return acct, step, err
}

// settle answers the questions the server can answer itself (it has no browser)
// and returns the state to keep with the question to show.
func (c *Clouds) settle(ctx context.Context, path string, s rclone.Step, out *CloudStep) (string, string, error) {
	for i := 0; i < 5 && s.Option != nil && s.Option.Name == "config_is_local"; i++ {
		next, err := c.rclone.Continue(ctx, path, s.State, "false")
		if err != nil {
			return s.State, domain.CloudConnecting, err
		}
		s = next
	}
	out.Question, out.Error = s.Option, s.Error
	if s.Option == nil {
		return "", domain.CloudReady, nil
	}
	return s.State, domain.CloudConnecting, nil
}

// connectError turns an rclone failure into a message for the user.
func connectError(err error) error {
	var re *rclone.Error
	if errors.As(err, &re) {
		msg := strings.TrimSpace(re.Stderr)
		if msg == "" {
			msg = "no details"
		}
		return domain.Invalid("cloud_connect_failed", "The service refused the connection: "+msg)
	}
	return err
}

func cleanFolder(f string) (string, error) {
	f = strings.Trim(strings.TrimSpace(f), "/")
	if len(f) > 1024 || strings.ContainsAny(f, "\x00\r\n") || f == ".." || strings.HasPrefix(f, "../") || strings.Contains(f, "/../") {
		return "", domain.Invalid("invalid_folder", "The folder is not valid.")
	}
	return f, nil
}

// SetFolder chooses the folder of the account to copy ("" for all of it).
func (c *Clouds) SetFolder(ctx context.Context, p domain.Principal, id, folder string) (domain.CloudAccount, error) {
	f, err := cleanFolder(folder)
	if err != nil {
		return domain.CloudAccount{}, err
	}
	if err := c.store.SetCloudFolder(ctx, p.User.ID, id, f); errors.Is(err, domain.ErrNotFound) {
		return domain.CloudAccount{}, errNoCloud
	} else if err != nil {
		return domain.CloudAccount{}, err
	}
	return c.store.GetCloudAccount(ctx, p.User.ID, id)
}

// Delete forgets the account and its credentials. Its backups stay in the archive
// (a device with the same name), where they can be deleted.
func (c *Clouds) Delete(ctx context.Context, p domain.Principal, id string) error {
	unlock := c.locks.Lock(p.User.ID + "/" + id)
	defer unlock()
	if err := c.store.DeleteCloudAccount(ctx, p.User.ID, id); errors.Is(err, domain.ErrNotFound) {
		return errNoCloud
	} else if err != nil {
		return err
	}
	return nil
}

type cloudBackupParams struct {
	AccountID string `json:"account_id"`
	Device    string `json:"device"` // shown in the activity log
}

// Backup starts copying the account into its archive folder.
func (c *Clouds) Backup(ctx context.Context, p domain.Principal, id string) (domain.Job, error) {
	if err := c.unavailable(); err != nil {
		return domain.Job{}, err
	}
	acct, err := c.store.GetCloudAccount(ctx, p.User.ID, id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Job{}, errNoCloud
	}
	if err != nil {
		return domain.Job{}, err
	}
	if acct.Status != domain.CloudReady {
		return domain.Job{}, domain.Conflict("not_connected", "Finish connecting the account first.")
	}
	params, _ := json.Marshal(cloudBackupParams{AccountID: acct.ID, Device: acct.Name})
	job, _, err := c.jobs.CreateInternal(ctx, p.User.ID, CloudBackupKind, params, "")
	return job, err
}

// cloudCopyError shows rclone's reason to the user; the log gets no file names.
type cloudCopyError struct {
	label, detail string
	code          int
}

func (e cloudCopyError) Error() string {
	return fmt.Sprintf("the copy from %s failed: %s", e.label, e.detail)
}

func (e cloudCopyError) LogText() string {
	return fmt.Sprintf("the copy from %s failed (rclone exit %d)", e.label, e.code)
}

// CloudBackupJob copies a cloud account into plain storage: rclone writes the
// new and changed files straight into the device folder, moving the previous
// copy of a changed file to .wub/versions; nothing is ever deleted.
type CloudBackupJob struct {
	Clouds *Clouds
}

func (j CloudBackupJob) ValidateParams(raw json.RawMessage) error {
	var p cloudBackupParams
	if err := json.Unmarshal(raw, &p); err != nil || p.AccountID == "" {
		return errors.New("account_id is required; start this job with POST /v1/cloud/accounts/{id}/backup")
	}
	return nil
}

func (j CloudBackupJob) Run(ctx context.Context, run jobs.Run) (jobs.Outcome, error) {
	c := j.Clouds
	var params cloudBackupParams
	_ = json.Unmarshal(run.Job.Params, &params)
	userID := run.Job.UserID
	acct, err := c.store.GetCloudAccount(ctx, userID, params.AccountID)
	if errors.Is(err, domain.ErrNotFound) {
		return jobs.Outcome{}, domain.NotFound("The cloud account no longer exists.")
	}
	if err != nil {
		return jobs.Outcome{}, err
	}
	prov, _ := c.provider(acct.Provider)
	dev, err := c.devices.TouchDevice(ctx, userID, acct.Name)
	if err != nil {
		return jobs.Outcome{}, err
	}
	if dev.Model == "" {
		_ = c.devices.UpdateDeviceInfo(ctx, userID, dev.ID, dev.Platform, prov.Label, "")
	}

	run.Report(jobs.Progress{Phase: "copying", Unit: "files"})
	var copied rclone.CopyResult
	res, err := c.library.Sync(ctx, userID, acct.Name, func(devDir, versionsRel string) error {
		return c.withConfig(ctx, userID, acct.ID, func(path, state string) (string, string, error) {
			r, err := c.rclone.Copy(ctx, path, devDir, rclone.CopyOptions{
				From:      acct.Folder,
				BackupDir: filepath.Join(devDir, filepath.FromSlash(versionsRel)),
				Exclude:   []string{"/" + metaDir + "/**"},
			}, func(s rclone.Stats) {
				var current []string
				for _, t := range s.Transferring {
					if len(current) < 3 && t.Name != "" {
						current = append(current, t.Name)
					}
				}
				run.Report(jobs.Progress{Phase: "copying", Done: s.Transfers, Total: s.TotalTransfers, Unit: "files",
					BytesDone: s.Bytes, BytesTotal: s.TotalBytes, Current: current})
			})
			copied = r
			return state, "", err
		})
	}, func(done int) {
		run.Report(jobs.Progress{Phase: "recording", Done: int64(done), Unit: "files"})
	})
	if err != nil {
		if ctx.Err() != nil {
			return jobs.Outcome{}, ctx.Err()
		}
		var re *rclone.Error
		if errors.As(err, &re) {
			return jobs.Outcome{}, cloudCopyError{label: prov.Label, code: re.ExitCode, detail: strings.TrimSpace(re.Stderr)}
		}
		return jobs.Outcome{}, err
	}
	excl := res.Exclusions
	for _, f := range copied.Failures {
		excl = append(excl, domain.Exclusion{Item: "/" + f.Object, Reason: f.Reason})
	}
	_ = c.store.TouchCloudBackup(context.WithoutCancel(ctx), userID, acct.ID, time.Now())
	run.Report(jobs.Progress{Phase: "done"})
	return jobs.Outcome{
		Result: map[string]any{"device": acct.Name, "mode": "plain", "files_new": res.New, "files_changed": res.Changed,
			"files_unmodified": res.Unchanged, "bytes_added": res.Bytes},
		Exclusions: excl,
	}, nil
}
