package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"time"

	"github.com/giorey01/webuniversalbackup/internal/domain"
	"github.com/giorey01/webuniversalbackup/internal/jobs"
	"github.com/giorey01/webuniversalbackup/internal/service"
)

// The interfaces below are what the controllers need from the service layer.
// service.Accounts and jobs.Manager implement them; tests may use fakes.

// Account interfaces, one per consumer. service.Accounts implements all of them;
// AccountService is their union, for wiring.

// Authenticator resolves the bearer secret of a request (requireAuth).
type Authenticator interface {
	Authenticate(ctx context.Context, secret string) (domain.Principal, error)
}

// SignInService is what authController needs: setup, sign-in and sign-out.
type SignInService interface {
	Login(ctx context.Context, in service.LoginInput) (service.LoginResult, error)
	Logout(ctx context.Context, p domain.Principal) error
	NeedsSetup(ctx context.Context) (bool, error)
	Setup(ctx context.Context, email, password string) (service.LoginResult, error)
}

// SelfService is what accountController needs: a user managing their own account.
type SelfService interface {
	ChangePassword(ctx context.Context, p domain.Principal, current, next, clientIP string) error
	ListSessions(ctx context.Context, p domain.Principal) ([]domain.Credential, error)
	EndSession(ctx context.Context, p domain.Principal, id string) error
	ListTokens(ctx context.Context, p domain.Principal) ([]domain.Credential, error)
	CreateToken(ctx context.Context, p domain.Principal, name string, expiresInDays *int) (service.NewToken, error)
	RevokeToken(ctx context.Context, p domain.Principal, id string) error
	BeginTOTP(ctx context.Context, p domain.Principal, password, clientIP string) (service.TOTPSetup, error)
	ConfirmTOTP(ctx context.Context, p domain.Principal, code string) ([]string, error)
	DisableTOTP(ctx context.Context, p domain.Principal, password, totpCode, recoveryCode, clientIP string) error
	TOTPStatus(ctx context.Context, p domain.Principal) (enabled bool, recoveryCodesLeft int, err error)
}

// UserAdminService is what userController needs: administrators managing users.
type UserAdminService interface {
	ListUsers(ctx context.Context, actor domain.Principal) ([]domain.User, error)
	CreateUser(ctx context.Context, actor domain.Principal, in service.CreateUserInput) (domain.User, error)
	UpdateUser(ctx context.Context, actor domain.Principal, id string, in service.UpdateUserInput) (domain.User, error)
	DeleteUser(ctx context.Context, actor domain.Principal, id string) error
}

type AccountService interface {
	Authenticator
	SignInService
	SelfService
	UserAdminService
}

type JobService interface {
	Create(ctx context.Context, userID, kind string, params json.RawMessage, idempotencyKey string) (domain.Job, bool, error)
	Get(ctx context.Context, userID, id string) (domain.Job, error)
	List(ctx context.Context, userID string, limit int, before string) ([]domain.Job, error)
	Cancel(ctx context.Context, userID, id string) (domain.Job, error)
	Subscribe(jobID string) *jobs.Subscription
}

type UploadService interface {
	Create(ctx context.Context, p domain.Principal, deviceName, mode string) (domain.Upload, error)
	List(ctx context.Context, p domain.Principal) ([]domain.Upload, error)
	Get(ctx context.Context, p domain.Principal, id string) (domain.Upload, []domain.UploadFile, error)
	AddFile(ctx context.Context, p domain.Principal, uploadID string, in service.AddFileInput) (domain.UploadFile, error)
	WriteChunk(ctx context.Context, p domain.Principal, uploadID, fileID string, offset int64, body io.Reader) (domain.UploadFile, error)
	Commit(ctx context.Context, p domain.Principal, uploadID string, dryRun bool) (domain.Job, error)
	Abort(ctx context.Context, p domain.Principal, uploadID string) error
}

// LibraryService is plain storage: files kept as they are, per device.
type LibraryService interface {
	Devices(ctx context.Context, p domain.Principal) ([]domain.LibraryDevice, error)
	Plan(ctx context.Context, p domain.Principal, device string, files []service.PlanFile) ([]service.PlanItem, service.PlanSummary, error)
	Browse(ctx context.Context, p domain.Principal, device, path string) (domain.Entry, []domain.Entry, error)
	Download(ctx context.Context, p domain.Principal, device, path string) (service.LibraryDownload, error)
	Files(ctx context.Context, p domain.Principal, device string, q service.FileQuery) ([]domain.LibraryFile, int, error)
	DownloadSelection(ctx context.Context, p domain.Principal, device string, paths []string) (service.LibraryDownload, error)
	Remove(ctx context.Context, p domain.Principal, device string, paths []string) (service.RemoveResult, error)
}

// pairingInfo is an Android Wi-Fi pairing attempt.
type pairingInfo = service.PairingInfo

// PresenceService tracks phones detected right now.
type PresenceService interface {
	Live(ctx context.Context, p domain.Principal) ([]domain.LiveDevice, error)
	Reporters(p domain.Principal) []service.Reporter
	Report(ctx context.Context, p domain.Principal, source, reporter string, sightings []domain.Sighting) error
	Link(ctx context.Context, p domain.Principal, serial, deviceID string) (domain.Device, error)
}

// AndroidWiFiService pairs Android phones with the server.
type AndroidWiFiService interface {
	Unavailable() string
	StartQR(ctx context.Context, p domain.Principal) (service.PairingInfo, error)
	WithCode(ctx context.Context, p domain.Principal, host string, port int, code string) (service.PairingInfo, error)
	Get(p domain.Principal, id string) (service.PairingInfo, error)
}

// DeviceService summarizes devices and storage.
type DeviceService interface {
	List(ctx context.Context, p domain.Principal) ([]service.DeviceSummary, error)
	UpdateInfo(ctx context.Context, p domain.Principal, id string, in service.DeviceInfoInput) (domain.Device, error)
	Storage(ctx context.Context, p domain.Principal) (service.StorageStats, error)
	Erase(ctx context.Context, p domain.Principal, id string, in service.EraseInput) (domain.Job, error)
}

type SnapshotService interface {
	List(ctx context.Context, p domain.Principal) ([]domain.Snapshot, error)
	Browse(ctx context.Context, p domain.Principal, snapshotID, path string) (domain.Entry, []domain.Entry, error)
	Download(ctx context.Context, p domain.Principal, snapshotID, path string) (service.Download, error)
	Delete(ctx context.Context, p domain.Principal, snapshotID string) error
}

// PreviewService shows plain copies: thumbnails, inline files, details.
type PreviewService interface {
	Thumbnail(ctx context.Context, p domain.Principal, device, rel, version, size string) (string, time.Time, error)
	View(ctx context.Context, p domain.Principal, device, rel, version string) (service.ViewFile, error)
	Open(ctx context.Context, p domain.Principal, device, rel, version string) (service.ViewFile, error)
	Details(ctx context.Context, p domain.Principal, device, rel string) (service.FileDetails, error)
	Gallery(ctx context.Context, p domain.Principal, device string, offset, limit int) (service.Gallery, error)
}

// CloudService connects cloud accounts and backs them up.
type CloudService interface {
	Available() string
	Providers() []service.CloudProvider
	List(ctx context.Context, p domain.Principal) ([]domain.CloudAccount, error)
	Start(ctx context.Context, p domain.Principal, in service.CloudStartInput) (domain.CloudAccount, service.CloudStep, error)
	Answer(ctx context.Context, p domain.Principal, id, answer string) (domain.CloudAccount, service.CloudStep, error)
	SetFolder(ctx context.Context, p domain.Principal, id, folder string) (domain.CloudAccount, error)
	Delete(ctx context.Context, p domain.Principal, id string) error
	Backup(ctx context.Context, p domain.Principal, id string) (domain.Job, error)
	// Signing in from the browser (OAuth).
	BrowserLogin(ctx context.Context) map[string]bool
	FinishOAuth(ctx context.Context, state, nonce, code, denied string) (domain.CloudAccount, error)
	RedirectURI() string
	OAuthApps(ctx context.Context) []service.OAuthApp
	SetOAuthApp(ctx context.Context, provider, clientID, secret string) (service.OAuthApp, error)
}

// HealthChecker reports whether the database answers.
type HealthChecker interface {
	Ping(ctx context.Context) error
}

// Services groups the dependencies of the HTTP layer.
type Services struct {
	Accounts  AccountService
	Jobs      JobService
	Uploads   UploadService
	Snapshots SnapshotService
	Library   LibraryService
	Devices   DeviceService
	Presence  PresenceService
	WiFi      AndroidWiFiService
	Clouds    CloudService
	Previews  PreviewService
	Agents    []AgentBuild
	Health    HealthChecker
	// Web holds the built web app; nil serves the API only.
	Web fs.FS
}
