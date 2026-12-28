package testutil

import "testing"

// Check is a single assertion. Suites compose their comparisons from
// Check values (the constructors below) instead of ad-hoc asserts inside
// case Run methods, so tests written by different authors/agents share
// one shape: build the got value, assemble []Check, CheckAll. Suite-
// specific comparisons that fit no constructor go through Custom.
type Check interface {
	Check(t *testing.T)
}

type checkFunc func(t *testing.T)

func (f checkFunc) Check(t *testing.T) {
	t.Helper()
	f(t)
}

// Custom wraps an arbitrary assertion function as a Check.
func Custom(fn func(t *testing.T)) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		fn(t)
	})
}

// CheckAll runs every check in order. Like direct Fatalf-based asserts,
// a fatal check stops the current subtest.
func CheckAll(t *testing.T, checks ...Check) {
	t.Helper()
	for _, c := range checks {
		c.Check(t)
	}
}

// Every frame between the case's Run method and the primitive assert
// calls t.Helper() (here in the constructor closures, in
// checkFunc.Check, and in CheckAll), so failure locations resolve to the
// asserting line in the suite's own test file. Go test prints those as
// `file:line: message`, which Neovim's quickfix (:make / :copen with a go
// errorformat) can jump to directly.
func StringEqual(got, want string) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		EqualString(t, got, want)
	})
}

func Contains(what, got string, wants []string) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		ContainsAll(t, what, got, wants)
	})
}

func NotContains(what, got string, wants []string) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		NotContainsAll(t, what, got, wants)
	})
}

func NoErr(err error) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		WantNoErr(t, err)
	})
}

func ErrExact(err error, want string) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		WantErrExact(t, err, want)
	})
}

func ErrContains(err error, substr string) Check {
	return checkFunc(func(t *testing.T) {
		t.Helper()
		WantErrContains(t, err, substr)
	})
}
