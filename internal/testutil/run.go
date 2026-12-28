// Package testutil holds mechanical helpers shared by test suites across
// the module. It deliberately contains no operations under test: suites
// keep their own subject interfaces and case logic, and share only the
// iteration plumbing here.
//
// The house test shape (see the :memory: test-style preference in
// .tasks.org): each suite defines a subject interface for the behavior
// under test plus a slice of case structs implementing Case (Name/Run),
// executed via RunCases. Case Run methods obtain the got value through
// the subject, then assert by composing Check values (type Check in
// this package: StringEqual, Contains, ErrExact, ...) and calling
// CheckAll, using Custom for genuinely bespoke comparisons. A suite
// that has no got-value-shaped assertions may call the compare.go
// primitives directly from Run.
package testutil

import "testing"

// Case is a single named table-test case. Implementations are structs
// with a name field plus the case data, exposing Name() string and
// Run(t *testing.T) methods.
type Case interface {
	Name() string
	Run(t *testing.T)
}

// RunCases executes each case as a named subtest.
func RunCases[T Case](t *testing.T, cases []T) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.Name(), c.Run)
	}
}
