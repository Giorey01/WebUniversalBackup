package jobs

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

// PublicMessager is implemented by adapter errors that know how to describe
// themselves to the user without internal details (paths, raw tool output).
type PublicMessager interface {
	PublicMessage() string
}

const internalFailure = "The job failed because of an internal error. The server log has the details."

// PublicMessage is the error text stored on a failed job and shown to its user.
// Handlers' own messages pass through; filesystem, process and database errors,
// which can name server paths or files, become a generic message.
func PublicMessage(err error) string {
	if e, ok := domain.AsError(err); ok {
		return e.Message
	}
	var pm PublicMessager
	if errors.As(err, &pm) {
		return pm.PublicMessage()
	}
	if isInternal(err) {
		return internalFailure
	}
	return err.Error()
}

func isInternal(err error) bool {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	var sysErr *os.SyscallError
	var execErr *exec.Error
	var coded interface{ Code() int } // database drivers' errors
	return errors.As(err, &pathErr) || errors.As(err, &linkErr) || errors.As(err, &sysErr) ||
		errors.As(err, &execErr) || errors.As(err, &coded)
}

// logMessage is the error text for the server log: like err.Error(), but file
// errors keep their operation and cause without the file name.
// LogSafe is an error whose message may hold file names: the log gets LogText instead.
type LogSafe interface {
	error
	LogText() string
}

func logMessage(err error) string {
	var safe LogSafe
	if errors.As(err, &safe) {
		return safe.LogText()
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return "file " + pathErr.Op + ": " + pathErr.Err.Error()
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return "file " + linkErr.Op + ": " + linkErr.Err.Error()
	}
	return err.Error()
}
