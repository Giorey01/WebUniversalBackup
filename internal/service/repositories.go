package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/restic"
)

// RepositoryStore keeps the record of each user's repository.
type RepositoryStore interface {
	GetRepository(ctx context.Context, userID string) (domain.Repository, error)
	CreateRepository(ctx context.Context, userID string, passwordSealed []byte) error
	MarkRepositoryInitialized(ctx context.Context, userID string) error
	SetRepositorySize(ctx context.Context, userID string, size int64) error
}

// Sealer encrypts small secrets with the master key (internal/vault).
type Sealer interface {
	Seal(plaintext []byte, context string) []byte
	Open(sealed []byte, context string) ([]byte, error)
}

// Archive is one user's backup repository (internal/restic.Repo).
type Archive interface {
	Initialized() bool
	Init(ctx context.Context) error
	Backup(ctx context.Context, dir string, opts restic.BackupOptions, onStatus func(restic.Status)) (restic.BackupResult, error)
	Snapshots(ctx context.Context) ([]restic.Snapshot, error)
	List(ctx context.Context, snapshotID, path string) (*restic.Node, []restic.Node, error)
	Dump(ctx context.Context, snapshotID, path string, asZip bool, w io.Writer) error
	Forget(ctx context.Context, snapshotID string) error
	Prune(ctx context.Context) error
	Check(ctx context.Context, readDataPercent int) error
}

// ArchiveOpener returns the archive stored at path, unlocked with password.
type ArchiveOpener func(path, password string) Archive

// ResticOpener opens local restic repositories.
func ResticOpener(bin, cacheDir string) ArchiveOpener {
	return func(path, password string) Archive {
		return restic.Repo{Bin: bin, Path: path, Password: password, CacheDir: cacheDir}
	}
}

// Repositories gives each user a private, encrypted repository. The password is
// random, sealed with the master key and never shown: the server (and so its
// administrator) can read the backups; a stolen database alone cannot.
type Repositories struct {
	store RepositoryStore
	vault Sealer
	open  ArchiveOpener
	root  string // directory holding one repository per user

	mu    sync.Mutex
	inits map[string]*sync.Mutex
}

func NewRepositories(store RepositoryStore, vault Sealer, open ArchiveOpener, root string) *Repositories {
	return &Repositories{store: store, vault: vault, open: open, root: root, inits: map[string]*sync.Mutex{}}
}

var idRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (r *Repositories) dir(userID string) (string, error) {
	if !idRe.MatchString(userID) { // ids come from store.NewID; refuse anything that could escape root
		return "", fmt.Errorf("invalid user id")
	}
	return filepath.Join(r.root, userID), nil
}

func sealContext(userID string) string { return "repo-password:" + userID }

// errNoRepository means the user has not backed anything up yet.
var errNoRepository = errors.New("no repository yet")

// Open returns the user's archive. With create, the repository is made on first use;
// without it, errNoRepository is returned when there is none.
func (r *Repositories) Open(ctx context.Context, userID string, create bool) (Archive, error) {
	dir, err := r.dir(userID)
	if err != nil {
		return nil, err
	}
	rec, err := r.store.GetRepository(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		if !create {
			return nil, errNoRepository
		}
		pw := make([]byte, 32)
		if _, err := rand.Read(pw); err != nil {
			return nil, err
		}
		sealed := r.vault.Seal([]byte(base64.RawURLEncoding.EncodeToString(pw)), sealContext(userID))
		if err := r.store.CreateRepository(ctx, userID, sealed); err != nil && !errors.Is(err, domain.ErrConflict) {
			return nil, err
		}
		rec, err = r.store.GetRepository(ctx, userID) // the winner's password if two requests raced
	}
	if err != nil {
		return nil, err
	}
	pw, err := r.vault.Open(rec.PasswordSealed, sealContext(userID))
	if err != nil {
		return nil, fmt.Errorf("unseal repository password: %w", err)
	}
	archive := r.open(dir, string(pw))
	if rec.InitializedAt != nil {
		return archive, nil
	}
	if !create {
		return nil, errNoRepository
	}
	lock := r.initLock(userID)
	lock.Lock()
	defer lock.Unlock()
	if !archive.Initialized() {
		if err := os.MkdirAll(r.root, 0o700); err != nil {
			return nil, err
		}
		if err := archive.Init(ctx); err != nil {
			return nil, err
		}
	}
	if err := r.store.MarkRepositoryInitialized(ctx, userID); err != nil {
		return nil, err
	}
	return archive, nil
}

func (r *Repositories) initLock(userID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inits[userID] == nil {
		r.inits[userID] = &sync.Mutex{}
	}
	return r.inits[userID]
}

// UpdateSize records how much disk the user's repository uses.
func (r *Repositories) UpdateSize(ctx context.Context, userID string) error {
	dir, err := r.dir(userID)
	if err != nil {
		return err
	}
	var total int64
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.store.SetRepositorySize(ctx, userID, total)
}

// RemoveUserData deletes the user's repository from disk (service.UserDataRemover).
func (r *Repositories) RemoveUserData(_ context.Context, userID string) error {
	dir, err := r.dir(userID)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Size is the user's repository size on disk as last measured; 0 without one.
func (r *Repositories) Size(ctx context.Context, userID string) (int64, error) {
	repo, err := r.store.GetRepository(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, nil
	}
	return repo.SizeBytes, err
}
