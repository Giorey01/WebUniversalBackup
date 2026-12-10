package domain

import (
	"path"
	"strings"
	"time"
)

// Device platforms. Unknown until the user says, or a detector reads it.
const (
	PlatformUnknown = "unknown"
	PlatformAndroid = "android"
	PlatformIOS     = "ios"
	PlatformIPadOS  = "ipados"
	PlatformBrowser = "browser"
)

// ValidPlatform reports whether p is one of the platform constants.
func ValidPlatform(p string) bool {
	switch p {
	case PlatformUnknown, PlatformAndroid, PlatformIOS, PlatformIPadOS, PlatformBrowser:
		return true
	}
	return false
}

// Device is a phone or tablet a user backs up. Its name labels encrypted
// snapshots and names its plain storage folder, so it does not change.
type Device struct {
	ID         string
	UserID     string
	Name       string
	Platform   string
	Model      string // e.g. "Pixel 8", "iPhone 15 Pro"
	OSVersion  string // e.g. "Android 15", "iOS 18.2"
	CreatedAt  time.Time
	LastSeenAt *time.Time // last upload or detection
	Serial     string     // hardware id once a detector has seen it; empty before
	// BackupPrefs: the choices of the last phone backup; nil before the first.
	BackupPrefs *BackupPrefs
}

// File categories, for storage breakdowns and archive filters.
const (
	CategoryMedia     = "media"     // photos and videos
	CategoryChats     = "chats"     // WhatsApp, Telegram, Signal folders
	CategoryDocuments = "documents" // PDFs, office files, text
	CategoryOther     = "other"     // everything else: apps, system, unknown
)

var Categories = []string{CategoryMedia, CategoryChats, CategoryDocuments, CategoryOther}

var (
	mediaExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".heic": true, ".heif": true, ".gif": true,
		".webp": true, ".dng": true, ".raw": true, ".cr2": true, ".nef": true, ".arw": true, ".bmp": true, ".tif": true,
		".tiff": true, ".mp4": true, ".mov": true, ".m4v": true, ".3gp": true, ".mkv": true, ".avi": true, ".webm": true}
	docExt = map[string]bool{".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true,
		".pptx": true, ".odt": true, ".ods": true, ".odp": true, ".txt": true, ".md": true, ".rtf": true, ".csv": true,
		".pages": true, ".numbers": true, ".key": true, ".epub": true, ".vcf": true}
)

// CategoryOf classifies a file by its path: chat app folders first (their media
// belongs to the chat), then by extension.
func CategoryOf(p string) string {
	low := strings.ToLower(p)
	for _, app := range []string{"whatsapp", "telegram", "signal"} {
		if strings.Contains(low, app) {
			return CategoryChats
		}
	}
	ext := path.Ext(low)
	switch {
	case mediaExt[ext]:
		return CategoryMedia
	case docExt[ext]:
		return CategoryDocuments
	}
	return CategoryOther
}

// Sections of a phone a backup can read, and how photos are laid out in the archive.
const (
	SectionPhotos    = "photos"    // DCIM, Pictures, Movies
	SectionChats     = "chats"     // WhatsApp and Telegram media
	SectionDocuments = "documents" // Documents
	SectionDownloads = "downloads" // Download
	SectionAudio     = "audio"     // Music, Recordings, Podcasts

	PhotosByAlbum = "album" // Foto/<album>/...
	PhotosByDate  = "date"  // Foto/<year>/<month>/...
)

var PhoneSections = []string{SectionPhotos, SectionChats, SectionDocuments, SectionDownloads, SectionAudio}

// BackupPrefs is what the user chose for the last backup of a phone; the next
// backup starts from it.
type BackupPrefs struct {
	Sections []string `json:"sections"`
	Mode     string   `json:"mode"`   // StoragePlain or StorageEncrypted
	Photos   string   `json:"photos"` // PhotosByAlbum or PhotosByDate
}

// Validate checks every field against the known values.
func (p BackupPrefs) Validate() error {
	if len(p.Sections) > len(PhoneSections) {
		return Invalid("invalid_backup_prefs", "Too many sections.")
	}
	seen := map[string]bool{}
	for _, s := range p.Sections {
		known := false
		for _, k := range PhoneSections {
			known = known || s == k
		}
		if !known || seen[s] {
			return Invalid("invalid_backup_prefs", "Sections must be distinct values among photos, chats, documents, downloads and audio.")
		}
		seen[s] = true
	}
	if p.Mode != StoragePlain && p.Mode != StorageEncrypted {
		return Invalid("invalid_backup_prefs", "The mode must be plain or encrypted.")
	}
	if p.Photos != PhotosByAlbum && p.Photos != PhotosByDate {
		return Invalid("invalid_backup_prefs", "Photos must be laid out by album or by date.")
	}
	return nil
}

// IsPhotoOrVideo says, by extension, whether a file is a photo or a video,
// wherever it is (chat media included).
func IsPhotoOrVideo(p string) bool { return mediaExt[path.Ext(strings.ToLower(p))] }
