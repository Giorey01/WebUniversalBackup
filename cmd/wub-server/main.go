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
	"io"
	"log/slog"
	"net/http"
	"os"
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
	snapshots := service.NewSnapshots(repos)
	library := service.NewLibrary(st, cfg.LibraryDir, log)
	devices := service.NewDevices(st, st, snapshots, repos, cfg.LibraryDir, log)
	// Before any job runs: finish or undo plain imports a crash interrupted.
	if err := library.Recover(ctx); err != nil {
		return fmt.Errorf("recover library imports: %w", err)
	}
	accounts.OnUserDeleted(library)

	jm := jobs.NewManager(st, log, cfg.Workers)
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

	// Job kinds.
	jm.Register("diagnostics", jobs.Diagnostics{ResticBin: cfg.ResticBin, DataDir: cfg.DataDir})
	jm.Register("repo_maintenance", service.MaintenanceJob{Repos: repos})
	jm.Register("library_verify", service.LibraryVerifyJob{Library: library})
	jm.RegisterInternal(service.UploadBackupKind, service.UploadBackupJob{Uploads: uploads, Repos: repos, Library: library})
	waitWorkers, err := jm.Start(ctx)
	if err != nil {
		return err
	}

	srv := httpapi.New(cfg, httpapi.Services{
		Accounts: accounts, Jobs: jm, Uploads: uploads, Snapshots: snapshots, Library: library, Devices: devices, Health: st,
		Web: web.Files(),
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
