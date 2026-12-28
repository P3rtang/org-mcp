package testutil

import (
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/utils/diff"
)

// EqualString fails the test if got != want, printing a unified diff.
func EqualString(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("mismatch (-got +want):\n%s", diff.GetDiff("got", got, want))
	}
}

// ContainsAll fails for each wanted string missing from got. what labels
// got in failure messages (e.g. "response", "file"). Failures are
// reported per missing string (Errorf, not Fatalf) so one run shows all.
func ContainsAll(t *testing.T, what, got string, wants []string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s missing %q, got:\n%s", what, w, got)
		}
	}
}

// NotContainsAll fails for each unwanted string present in got.
func NotContainsAll(t *testing.T, what, got string, wants []string) {
	t.Helper()
	for _, w := range wants {
		if strings.Contains(got, w) {
			t.Errorf("%s unexpectedly contains %q, got:\n%s", what, w, got)
		}
	}
}

func WantNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func WantErrExact(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func WantErrContains(t *testing.T, err error, substr string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), substr) {
		t.Fatalf("error = %v, want containing %q", err, substr)
	}
}
