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
	Mode       string // StorageEncrypted or StoragePlain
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

// Storage modes, chosen by the user for each upload.
const (
	// StorageEncrypted keeps versioned, deduplicated, encrypted snapshots (restic).
	StorageEncrypted = "encrypted"
	// StoragePlain keeps the files as they are, in a folder per device, so they can
	// be opened at once. Nothing is ever deleted: a changed file's old copy is kept
	// as a version, and a checksum manifest lists every file.
	StoragePlain = "plain"
)

// LibraryFile is a file kept in plain storage.
type LibraryFile struct {
	UserID    string
	Device    string
	Path      string
	Size      int64
	ModTime   time.Time
	SHA256    string // hex
	CreatedAt time.Time
	UpdatedAt time.Time
	Versions  int // older copies kept under .wub/versions
	// TakenAt is when a photo or video was taken, from its metadata; zero when
	// unknown. TakenRead tells whether the metadata was read already.
	TakenAt   time.Time
	TakenRead bool
}

// LibraryVersion is an older copy of a library file, kept when it changed.
type LibraryVersion struct {
	UserID     string
	Device     string
	Path       string
	StoredPath string // relative to the device folder
	Size       int64
	ModTime    time.Time
	SHA256     string
	ArchivedAt time.Time
}

// LibraryDevice summarizes one device folder of plain storage.
type LibraryDevice struct {
	Name      string
	Files     int64
	Bytes     int64
	UpdatedAt time.Time
}

// Plan actions: what a backup would do with a file.
const (
	ActionNew       = "new"       // not in the library yet
	ActionChanged   = "changed"   // in the library with other content: the old copy becomes a version
	ActionUnchanged = "unchanged" // already there: nothing to send
)

// LibraryPending is a plain storage import between its first file operation and
// the database record of its result (see service.Library for the protocol).
type LibraryPending struct {
	UserID, Device, Path string
	Size                 int64
	ModTime              time.Time
	SHA256               string
	TempPath             string // the new copy, until renamed into place
	VersionPath          string // where the previous copy is kept; empty for a new file
	OldSize              int64
	OldModTime           time.Time
	OldSHA256            string
}
