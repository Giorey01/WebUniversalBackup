package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/media"
)

// MediaTools draws thumbnails and reads metadata (media.Tools).
type MediaTools interface {
	Thumbnail(ctx context.Context, src, dst string, size int) error
	Probe(ctx context.Context, src string) (media.Info, error)
}

// Thumbnail sizes: grid tiles, and the full-screen preview of photos a browser
// cannot show (HEIC).
const (
	ThumbSmall = "s"
	ThumbLarge = "l"
)

var thumbPixels = map[string]int{ThumbSmall: 360, ThumbLarge: 2048}

var (
	errNoThumb   = domain.Missing("no_thumbnail", "This file has no preview picture.")
	errNotViewed = domain.Invalid("not_viewable", "This kind of file can only be downloaded.")
	errNoVersion = domain.Missing("no_version", "This file has no such earlier version.")
)

// Previews shows the plain copies: thumbnails kept in a cache outside the
// backups, files a browser may show inline, and what is known of each file.
// After a backup it prepares the new thumbnails in the background, a few at a
// time, so the archive opens fast.
type Previews struct {
	lib   *Library
	tools MediaTools
	cache string // data/cache/thumbs
	log   *slog.Logger
	ctx   context.Context // the server's: background work stops with it

	sem    chan struct{} // thumbnails drawn at once (requests and background)
	flight singleflight.Group

	mu      sync.Mutex
	warming map[string]bool // user/device being prepared
	again   map[string]bool // changed again meanwhile: run once more
}

func NewPreviews(ctx context.Context, lib *Library, tools MediaTools, cacheDir string, log *slog.Logger) *Previews {
	n := min(max(runtime.NumCPU()/2, 1), 4)
	return &Previews{lib: lib, tools: tools, cache: cacheDir, log: log, ctx: ctx,
		sem: make(chan struct{}, n), warming: map[string]bool{}, again: map[string]bool{}}
}

func hashHex(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

// deviceCache is where a device's thumbnails live.
func (v *Previews) deviceCache(userID, device string) string {
	return filepath.Join(v.cache, userID, hashHex(device)[:20])
}

// thumbFile is the cache file of one version of one file: a changed file gets
// a new thumbnail.
func (v *Previews) thumbFile(userID, device, rel string, st fs.FileInfo, size string) string {
	key := hashHex(rel, fmt.Sprint(st.Size()), fmt.Sprint(st.ModTime().UnixNano()), size)
	return filepath.Join(v.deviceCache(userID, device), key[:2], key+".jpg")
}

// thumb returns the thumbnail of the file at abs, drawing it if needed.
func (v *Previews) thumb(ctx context.Context, userID, device, rel, abs string, st fs.FileInfo, size string) (string, error) {
	dst := v.thumbFile(userID, device, rel, st, size)
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	none := strings.TrimSuffix(dst, ".jpg") + ".none"
	if _, err := os.Stat(none); err == nil {
		return "", errNoThumb
	}
	_, err, _ := v.flight.Do(dst, func() (any, error) {
		if _, err := os.Stat(dst); err == nil { // drawn by the call before
			return nil, nil
		}
		select {
		case v.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-v.sem }()
		// Not canceled with one request: others may be waiting for the same picture.
		err := v.tools.Thumbnail(context.WithoutCancel(ctx), abs, dst, thumbPixels[size])
		if errors.Is(err, media.ErrNoThumbnail) {
			_ = os.MkdirAll(filepath.Dir(none), 0o700)
			_ = os.WriteFile(none, nil, 0o600)
			return nil, errNoThumb
		}
		return nil, err
	})
	if err != nil {
		if !errors.Is(err, errNoThumb) && ctx.Err() == nil {
			v.log.Warn("thumbnail failed", "err", err.Error()[:min(len(err.Error()), 60)])
			return "", errNoThumb
		}
		return "", err
	}
	return dst, nil
}

// file finds a regular file of a device, or one of its earlier versions.
func (v *Previews) file(ctx context.Context, p domain.Principal, device, rel, version string) (abs, clean string, st fs.FileInfo, err error) {
	abs, clean, err = v.lib.resolve(ctx, p, device, rel)
	if err != nil {
		return "", "", nil, err
	}
	if version != "" {
		vs, err := v.lib.store.LibraryVersions(ctx, p.User.ID, device, strings.TrimPrefix(clean, "/"))
		if err != nil {
			return "", "", nil, err
		}
		found := false
		for _, ver := range vs {
			if ver.StoredPath == version {
				found = true
			}
		}
		if !found {
			return "", "", nil, errNoVersion
		}
		devDir, err := v.lib.deviceDir(ctx, p.User.ID, device)
		if err != nil {
			return "", "", nil, err
		}
		abs, clean = filepath.Join(devDir, filepath.FromSlash(version)), "/"+version
	}
	st, err = os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return "", "", nil, errNoPath
	}
	return abs, clean, st, nil
}

// Thumbnail returns the path of a file's thumbnail (a JPEG) and its time.
func (v *Previews) Thumbnail(ctx context.Context, p domain.Principal, device, rel, version, size string) (string, time.Time, error) {
	if _, ok := thumbPixels[size]; !ok {
		size = ThumbSmall
	}
	abs, clean, st, err := v.file(ctx, p, device, rel, version)
	if err != nil {
		return "", time.Time{}, err
	}
	dst, err := v.thumb(ctx, p.User.ID, device, clean, abs, st, size)
	return dst, st.ModTime(), err
}

// ViewFile is a file a browser may show inline.
type ViewFile struct {
	File    *os.File
	MIME    string
	Name    string
	ModTime time.Time
}

// View opens a file to show it: photos, videos, audio, PDF and plain text, by
// their content. Photos a browser cannot show (HEIC) come as a large JPEG.
func (v *Previews) View(ctx context.Context, p domain.Principal, device, rel, version string) (ViewFile, error) {
	abs, clean, st, err := v.file(ctx, p, device, rel, version)
	if err != nil {
		return ViewFile{}, err
	}
	typ, err := media.SniffFile(abs)
	if err != nil {
		return ViewFile{}, err
	}
	name := path.Base(clean)
	if typ.Kind == media.NotShown {
		return ViewFile{}, errNotViewed
	}
	if typ.Kind == media.Image && !typ.Browser {
		dst, err := v.thumb(ctx, p.User.ID, device, clean, abs, st, ThumbLarge)
		if err != nil {
			return ViewFile{}, errNotViewed
		}
		abs, typ.MIME, name = dst, "image/jpeg", strings.TrimSuffix(name, path.Ext(name))+".jpg"
	}
	f, err := os.Open(abs)
	if err != nil {
		return ViewFile{}, err
	}
	return ViewFile{File: f, MIME: typ.MIME, Name: name, ModTime: st.ModTime()}, nil
}

// Open opens a file or one of its earlier versions, to download it.
func (v *Previews) Open(ctx context.Context, p domain.Principal, device, rel, version string) (ViewFile, error) {
	abs, clean, st, err := v.file(ctx, p, device, rel, version)
	if err != nil {
		return ViewFile{}, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return ViewFile{}, err
	}
	return ViewFile{File: f, Name: path.Base(clean), ModTime: st.ModTime()}, nil
}

// FileDetails is everything known about one file of a plain copy.
type FileDetails struct {
	Entry    domain.Entry
	Record   *domain.LibraryFile // nil for files not recorded (written before recording)
	Versions []domain.LibraryVersion
	Media    media.Info
}

// Details reads a file's record, its earlier versions and its metadata.
func (v *Previews) Details(ctx context.Context, p domain.Principal, device, rel string) (FileDetails, error) {
	abs, clean, st, err := v.file(ctx, p, device, rel, "")
	if err != nil {
		return FileDetails{}, err
	}
	key := strings.TrimPrefix(clean, "/")
	d := FileDetails{Entry: entryFor(clean, st)}
	recs, err := v.lib.store.LibraryFiles(ctx, p.User.ID, device, []string{key})
	if err != nil {
		return FileDetails{}, err
	}
	if r, ok := recs[key]; ok {
		d.Record = &r
	}
	if d.Versions, err = v.lib.store.LibraryVersions(ctx, p.User.ID, device, key); err != nil {
		return FileDetails{}, err
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d.Media, _ = v.tools.Probe(pctx, abs)
	return d, nil
}

// LibraryChanged prepares the thumbnails of a device's new photos and videos.
func (v *Previews) LibraryChanged(userID, device string) {
	k := userID + "/" + device
	v.mu.Lock()
	if v.warming[k] {
		v.again[k] = true
		v.mu.Unlock()
		return
	}
	v.warming[k] = true
	v.mu.Unlock()
	go v.warm(userID, device, k)
}

// LibraryRemoved drops the thumbnails of a removed device (or user).
func (v *Previews) LibraryRemoved(userID, device string) {
	if !idRe.MatchString(userID) {
		return
	}
	dir := filepath.Join(v.cache, userID)
	if device != "" {
		dir = v.deviceCache(userID, device)
	}
	if err := os.RemoveAll(dir); err != nil {
		v.log.Warn("remove thumbnails", "err", diskReason(err))
	}
}

func (v *Previews) warm(userID, device, k string) {
	defer func() {
		v.mu.Lock()
		again := v.again[k]
		delete(v.again, k)
		if !again {
			delete(v.warming, k)
		}
		v.mu.Unlock()
		if again && v.ctx.Err() == nil {
			go v.warm(userID, device, k)
		}
	}()
	ctx := v.ctx
	files, err := v.lib.store.AllLibraryFiles(ctx, userID, device)
	if err != nil {
		return
	}
	devDir, err := v.lib.deviceDir(ctx, userID, device)
	if err != nil {
		return
	}
	made := 0
	for _, f := range files {
		if ctx.Err() != nil {
			return
		}
		if !domain.IsPhotoOrVideo(f.Path) {
			continue
		}
		abs := filepath.Join(devDir, filepath.FromSlash(f.Path))
		st, err := os.Stat(abs)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		dst := v.thumbFile(userID, device, "/"+f.Path, st, ThumbSmall)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		// One at a time in the background, leaving the rest to people browsing.
		if _, err := v.thumb(ctx, userID, device, "/"+f.Path, abs, st, ThumbSmall); err == nil {
			made++
		}
	}
	if made > 0 {
		v.log.Info("thumbnails prepared", "user_id", userID, "count", made)
	}
}
