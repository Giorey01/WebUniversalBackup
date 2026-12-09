package jobs

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/giorey01/webuniversalbackup/internal/domain"
)

type fakeTool struct{}

func (fakeTool) Error() string         { return "tool failed: /data/repos/abc/secret.txt" }
func (fakeTool) PublicMessage() string { return "The tool failed." }

func TestPublicMessageHidesInternals(t *testing.T) {
	_, statErr := os.Stat("/nonexistent/diary-of-giulia.txt")
	cases := []struct {
		err        error
		want       string
		mustNotSay string
	}{
		{domain.Invalid("x", "Nice message."), "Nice message.", ""},
		{fmt.Errorf("load upload: %w", statErr), internalFailure, "diary"},
		{fmt.Errorf("wrapped: %w", fakeTool{}), "The tool failed.", "/data"},
		{errors.New("no file was uploaded completely"), "no file was uploaded completely", ""},
	}
	for _, c := range cases {
		got := PublicMessage(c.err)
		if got != c.want || (c.mustNotSay != "" && strings.Contains(got, c.mustNotSay)) {
			t.Errorf("%v: got %q", c.err, got)
		}
	}
	if strings.Contains(logMessage(statErr), "diary") {
		t.Fatalf("log message names the file: %s", logMessage(statErr))
	}
}
