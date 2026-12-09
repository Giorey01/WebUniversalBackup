package domain

import "time"

// Repository is a user's restic repository. Its password is random and stored
// sealed with the server's master key.
type Repository struct {
	UserID         string
	PasswordSealed []byte
	CreatedAt      time.Time
	InitializedAt  *time.Time
	SizeBytes      int64
}

// Upload statuses.
const (
	UploadOpen      = "open"      // accepting files
	UploadCommitted = "committed" // a backup job was started for it
	UploadAborted   = "aborted"
	UploadExpired   = "expired"
	UploadDone      = "done" // backed up; staged files deleted
)

// Upload is a batch of files sent from a browser, backed up together as one snapshot.
type Upload struct {
	ID         string
	UserID     string
	Status     string
	DeviceName string
	JobID      string
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// Upload file statuses.
const (
	FilePending  = "pending"  // declared, bytes still arriving
	FileComplete = "complete" // all declared bytes received
	FileRejected = "rejected" // refused when declared (too large, over quota): an exclusion
)

type UploadFile struct {
	ID           string
	UploadID     string
	Path         string // slash-separated, relative, cleaned
	Size         int64
	Received     int64
	ModifiedAt   *time.Time
	Status       string
	RejectReason string
}

// Snapshot is one backup in a user's repository.
type Snapshot struct {
	ID        string
	ShortID   string
	Time      time.Time
	Device    string
	Tags      []string
	Files     int64
	Bytes     int64
	DataAdded int64
}

// Entry is a file or directory inside a snapshot.
type Entry struct {
	Name    string
	Type    string // file, dir, symlink, ...
	Path    string // absolute inside the snapshot, "/" is the root
	Size    int64
	ModTime time.Time
}
