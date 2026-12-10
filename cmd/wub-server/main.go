// Command wub-server runs the WebUniversalBackup server. It is the composition
// root: it reads the configuration, builds the adapters (SQLite, restic, vault),
// the services and the HTTP layer, and wires them together.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/giorey01/webuniversalbackup/internal/android"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/giorey01/webuniversalbackup/internal/config"
	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/httpapi"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/media"
	"github.com/giorey01/webuniversalbackup/internal/rclone"
	"github.com/giorey01/webuniversalbackup/internal/service"
	"github.com/giorey01/webuniversalbackup/internal/store"
	"github.com/giorey01/webuniversalbackup/internal/vault"
	"github.com/giorey01/webuniversalbackup/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage: wub-server <command> [options]

Commands:
  serve          Run the API server and the job workers
  create-admin   Create an administrator account (reads the password from stdin)
  healthcheck    Exit 0 if the local server answers /v1/health (for Docker)
  version        Print the version

Configuration comes from WUB_* environment variables; see README.md.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve()
	case "create-admin":
		err = createAdmin(os.Args[2:])
	case "healthcheck":
		err = healthcheck()
	case "version", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func openStore(ctx context.Context, cfg config.Config) (*store.Store, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	return store.Open(ctx, filepath.Join(cfg.DataDir, "wub.db"))
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	if n, _ := st.CountUsers(ctx); n == 0 {
		log.Warn("no users yet: create the first administrator with `wub-server create-admin --email you@example.com`")
	}

	v, created, err := vault.OpenOrCreate(ctx, cfg.MasterKeyFile, st, store.ErrNotFound)
	if err != nil {
		return err
	}
	if created {
		log.Warn("created a new master key: copy it somewhere safe, apart from the server; "+
			"without it the backups cannot be decrypted", "file", cfg.MasterKeyFile)
	}

	// Services.
	accounts := service.NewAccounts(service.AccountsDeps{Users: st, Creds: st, MFA: st, Sealer: v},
		service.AccountsConfig{SessionTTL: cfg.SessionTTL, MaxLoginFails: cfg.MaxLoginFails}, log)
	repos := service.NewRepositories(st, v,
		service.ResticOpener(cfg.ResticBin, filepath.Join(cfg.DataDir, "cache")),
		filepath.Join(cfg.DataDir, "repos"))
	accounts.OnUserDeleted(repos)
	jm := jobs.NewManager(st, log, cfg.Workers)
	snapshots := service.NewSnapshots(repos)
	library := service.NewLibrary(st, cfg.LibraryDir, log)
	library.SetUsers(st)
	if users, err := st.ListUsers(ctx); err == nil {
		ids := make([]string, len(users))
		for i, u := range users {
			ids[i] = u.ID
		}
		library.MigrateUserFolders(ctx, ids)
	}
	devices := service.NewDevices(st, st, snapshots, repos, cfg.LibraryDir, log, jm)
	devices.ShowFolders(library, cfg.LibraryDir, cfg.LibraryDisplayDir)
	tools := media.LookTools(cfg.FFmpegBin, cfg.FFprobeBin, cfg.HeifConvertBin)
	if tools.FFmpeg == "" || tools.HeifConvert == "" {
		log.Info("some preview tools are missing: videos or HEIC photos show an icon",
			"ffmpeg", tools.FFmpeg != "", "heif_convert", tools.HeifConvert != "")
	}
	previews := service.NewPreviews(ctx, library, tools, filepath.Join(cfg.DataDir, "cache", "thumbs"), log)
	library.SetWatcher(previews)
	presence := service.NewPresence(st, 15*time.Second)
	wifi := startAndroidWiFi(ctx, cfg, st, presence, log)
	// Before any job runs: finish or undo plain imports a crash interrupted.
	if err := library.Recover(ctx); err != nil {
		return fmt.Errorf("recover library imports: %w", err)
	}
	accounts.OnUserDeleted(library)

	uploads := service.NewUploads(st, jm, service.UploadsConfig{
		StagingDir:   filepath.Join(cfg.DataDir, "staging"),
		MaxFileSize:  cfg.MaxFileSize,
		StagingQuota: cfg.StagingQuota,
		MinFreeSpace: cfg.MinFreeSpace,
		TTL:          cfg.UploadTTL,
	}, log)
	for _, dir := range []string{filepath.Join(cfg.DataDir, "repos"), filepath.Join(cfg.DataDir, "staging"),
		filepath.Join(cfg.DataDir, "cache"), cfg.LibraryDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}

	// Cloud accounts, when rclone is installed.
	var rc service.Rclone
	if _, err := exec.LookPath(cfg.RcloneBin); err == nil {
		rc = rclone.Runner{Bin: cfg.RcloneBin}
	} else {
		log.Info("rclone not found: cloud backups are off", "bin", cfg.RcloneBin)
	}
	clouds := service.NewClouds(service.CloudsDeps{Store: st, Devices: st, Vault: v, Rclone: rc, Jobs: jm,
		Library: library, TmpDir: filepath.Join(cfg.DataDir, "rclone"), Log: log,
		Settings: st, PublicURL: cfg.Origin()})

	// Job kinds.
	jm.Register("diagnostics", jobs.Diagnostics{ResticBin: cfg.ResticBin, DataDir: cfg.DataDir})
	jm.Register("repo_maintenance", service.MaintenanceJob{Repos: repos})
	jm.Register("library_verify", service.LibraryVerifyJob{Library: library})
	jm.RegisterInternal(service.CloudBackupKind, service.CloudBackupJob{Clouds: clouds})
	jm.RegisterInternal(service.DeviceEraseKind, service.DeviceEraseJob{Devices: st, Library: library, Repos: repos})
	jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Repos: repos, Library: library})
	waitWorkers, err := jm.Start(ctx)
	if err != nil {
		return err
	}

	srv := httpapi.New(cfg, httpapi.Services{
		Accounts: accounts, Jobs: jm, Uploads: uploads, Snapshots: snapshots, Library: library, Devices: devices, Presence: presence, WiFi: wifi, Clouds: clouds, Previews: previews, Health: st,
		Agents: httpapi.AgentDownloads(cfg.AgentDir),
		Web:    web.Files(),
	}, log, version)
	go every(ctx, 10*time.Minute, func() {
		if err := accounts.CleanUp(ctx); err != nil && ctx.Err() == nil {
			log.Error("clean up credentials", "err", err)
		}
		if err := uploads.Sweep(ctx); err != nil && ctx.Err() == nil {
			log.Error("sweep uploads", "err", err)
		}
	})
	err = srv.ListenAndServe(ctx)
	stop()
	waitWorkers()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	log.Info("stopped")
	return err
}

// every runs fn at each tick until ctx ends.
func every(ctx context.Context, d time.Duration, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
		}
	}
}

func createAdmin(args []string) error {
	fs := flag.NewFlagSet("create-admin", flag.ContinueOnError)
	emailFlag := fs.String("email", "", "email address of the new administrator")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *emailFlag == "" {
		return errors.New("--email is required")
	}
	password, err := readPassword()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	st, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	accounts := service.NewAccounts(service.AccountsDeps{Users: st, Creds: st}, service.AccountsConfig{SessionTTL: cfg.SessionTTL}, log)
	u, err := accounts.CreateUserFromConsole(ctx, service.CreateUserInput{Email: *emailFlag, Password: password, IsAdmin: true})
	if e, ok := domain.AsError(err); ok {
		return errors.New(e.Message)
	} else if err != nil {
		return err
	}
	fmt.Printf("Administrator %s created.\n", u.Email)
	return nil
}

// readPassword prompts twice on a terminal, or reads one line from a pipe.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "Password: ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat password: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("the passwords do not match")
	}
	return string(a), nil
}

func healthcheck() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	addr := cfg.Listen
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/v1/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health returned %s", resp.Status)
	}
	return nil
}

// startAndroidWiFi starts finding paired Android phones on the home Wi-Fi, when
// this server can: adb installed and not turned off.
func startAndroidWiFi(ctx context.Context, cfg config.Config, st *store.Store, presence *service.Presence, log *slog.Logger) *service.AndroidWiFi {
	home := filepath.Join(cfg.DataDir, "android") // adb keeps its key here: phones trust this key
	adb := &android.ADB{Bin: cfg.ADBBin, Env: []string{"ANDROID_USER_HOME=" + home, "HOME=" + cfg.DataDir}}
	switch {
	case !cfg.AndroidWiFi:
		return service.NewAndroidWiFi(nil, "Wi-Fi detection is turned off on this server (WUB_ANDROID_WIFI=off).")
	case !adb.Available():
		return service.NewAndroidWiFi(nil, "This server has no adb: install the Android platform tools, or use the official image.")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		log.Error("android key folder", "err", err)
		return service.NewAndroidWiFi(nil, "The server cannot store its adb key.")
	}
	browser := android.NewBrowser(log)
	go browser.Run(ctx)
	detector := &android.Detector{ADB: adb, Browser: browser, Owners: st.PairedPhones, Report: presence.ReportFromServer, Log: log}
	go detector.Run(ctx)
	log.Info("android wi-fi detection on")
	return service.NewAndroidWiFi(pairingEngine{&android.Pairings{ADB: adb, Browser: browser, Save: st.AddPairedPhone, Log: log}}, "")
}

// pairingEngine adapts android.Pairings to the service port.
type pairingEngine struct{ p *android.Pairings }

func toPairingInfo(p android.Pairing) service.PairingInfo {
	info := service.PairingInfo{ID: p.ID, Status: p.Status, Error: p.Error, ExpiresAt: p.ExpiresAt}
	if p.Service != "" && p.Status == android.PairWaiting {
		info.QR = p.QR()
	}
	return info
}

func (e pairingEngine) StartQR(ctx context.Context, userID string) service.PairingInfo {
	return toPairingInfo(e.p.StartQR(ctx, userID))
}

func (e pairingEngine) WithCode(ctx context.Context, userID, host string, port int, code string) service.PairingInfo {
	return toPairingInfo(e.p.WithCode(ctx, userID, host, port, code))
}

func (e pairingEngine) Get(userID, id string) (service.PairingInfo, bool) {
	p, err := e.p.Get(userID, id)
	return toPairingInfo(p), err == nil
}
