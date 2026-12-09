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
