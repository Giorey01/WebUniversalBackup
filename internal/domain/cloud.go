package domain

import (
	"strings"
	"time"
)

// Cloud account states.
const (
	CloudConnecting = "connecting" // rclone is still asking questions
	CloudReady      = "ready"
)

// CloudAccount is a cloud service (iCloud, Google Drive, OneDrive…) the server
// copies through rclone. Its files go to the plain storage of a device with the
// account's name, so the archive, search and deletion work as for phones.
type CloudAccount struct {
	ID           string
	UserID       string
	Name         string // also the device name in the archive
	Provider     string // a key of the provider list (service.CloudProviders)
	Status       string
	CreatedAt    time.Time
	LastBackupAt *time.Time
	// Folder of the account to copy; empty for all of it.
	Folder string
}

// ValidCloudName checks a cloud account name, which is also a device folder name.
func ValidCloudName(name string) error {
	n := strings.TrimSpace(name)
	if n == "" || len(n) > 64 || n != name || strings.HasPrefix(n, ".") || strings.ContainsAny(n, `/\`) ||
		strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Invalid("invalid_name", `The name must be 1 to 64 characters, without "/" or "\\", and not start with a dot.`)
	}
	return nil
}
