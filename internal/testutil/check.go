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

func (f checkFunc) Check(t *testing.T) { f(t) }

// Custom wraps an arbitrary assertion function as a Check.
func Custom(fn func(t *testing.T)) Check { return checkFunc(fn) }

// CheckAll runs every check in order. Like direct Fatalf-based asserts,
// a fatal check stops the current subtest.
func CheckAll(t *testing.T, checks ...Check) {
	t.Helper()
	for _, c := range checks {
		c.Check(t)
	}
}

func StringEqual(got, want string) Check {
	return checkFunc(func(t *testing.T) { EqualString(t, got, want) })
}

func Contains(what, got string, wants []string) Check {
	return checkFunc(func(t *testing.T) { ContainsAll(t, what, got, wants) })
}

func NotContains(what, got string, wants []string) Check {
	return checkFunc(func(t *testing.T) { NotContainsAll(t, what, got, wants) })
}

func NoErr(err error) Check {
	return checkFunc(func(t *testing.T) { WantNoErr(t, err) })
}

func ErrExact(err error, want string) Check {
	return checkFunc(func(t *testing.T) { WantErrExact(t, err, want) })
}

func ErrContains(err error, substr string) Check {
	return checkFunc(func(t *testing.T) { WantErrContains(t, err, substr) })
}
