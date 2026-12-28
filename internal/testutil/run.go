// Package testutil holds mechanical helpers shared by test suites across
// the module. It deliberately contains no operations under test: suites
// keep their own subject interfaces and case logic, and share only the
// iteration plumbing here.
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
