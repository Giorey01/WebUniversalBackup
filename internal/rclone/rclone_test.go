package rclone

import "testing"

func TestConfigReason(t *testing.T) {
	apple := "Error: authSRPComplete: sign in failed: 401 : {\n  \"serviceErrors\" : [ {\n    \"code\" : \"-20283\",\n    \"message\" : \"Check the account information you entered and try again.\",\n  } ]\n}\nUsage:\n  rclone config create name type [key value]* [flags]\n"
	if got := configReason(apple); got != "Check the account information you entered and try again." {
		t.Errorf("apple: %q", got)
	}
	if got := configReason("Error: couldn't find type \"nope\"\nUsage:\n  rclone config\n"); got != `couldn't find type "nope"` {
		t.Errorf("plain: %q", got)
	}
	if got := configReason("one\ntwo\nthree\nfour"); got != "two\nthree\nfour" {
		t.Errorf("no error line: %q", got)
	}
}
