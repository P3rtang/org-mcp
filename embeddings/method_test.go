package embeddings

import (
	"slices"
	"testing"
)

// searchMethodSubject is the interface under test: per-call
// embedding method choice ("depth1" default vs "node") and the
// row filtering it implies. Pure key arithmetic — no model calls.
type searchMethodSubject interface {
	parse(input string) (string, bool)
	filteredKeys(loaded map[string]Embedding, method string) []string
}

type liveSearchMethod struct{}

func (liveSearchMethod) parse(input string) (string, bool) {
	return ParseSearchMethod(input)
}

func (liveSearchMethod) filteredKeys(loaded map[string]Embedding, method string) []string {
	keys := []string{}
	for k := range FilterBySearchMethod(loaded, method) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

type methodParseCase struct {
	caseName string
	input    string
	want     string
	wantOk   bool
}

func (c methodParseCase) name() string { return c.caseName }

func TestParseSearchMethod(t *testing.T) {
	cases := []methodParseCase{
		{"empty defaults to depth1", "", SearchMethodDepth1, true},
		{"depth1", "depth1", SearchMethodDepth1, true},
		{"depth1 case-insensitive", "Depth1", SearchMethodDepth1, true},
		{"node", "node", SearchMethodNode, true},
		{"node trimmed", " node ", SearchMethodNode, true},
		{"bogus rejected", "bogus", "", false},
		{"item is not a caller-facing name", "item", "", false},
	}
	subject := searchMethodSubject(liveSearchMethod{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			got, ok := subject.parse(tc.input)
			if got != tc.want || ok != tc.wantOk {
				t.Errorf("ParseSearchMethod(%q) = %q, %v; want %q, %v", tc.input, got, ok, tc.want, tc.wantOk)
			}
		})
	}
}

type methodFilterCase struct {
	caseName string
	method   string
	want     []string
}

func (c methodFilterCase) name() string { return c.caseName }

func TestFilterBySearchMethod(t *testing.T) {
	loaded := map[string]Embedding{
		"h1":                          {1, 2},
		MethodKey("h1", Depth1Method): {3, 4},
		"b0":                          {5, 6},
	}
	cases := []methodFilterCase{
		{"depth1 keeps only items with children rows", SearchMethodDepth1, []string{"h1", MethodKey("h1", Depth1Method)}},
		{"node keeps item rows only", SearchMethodNode, []string{"b0", "h1"}},
		{"empty defaults to depth1 filtering", "", []string{"h1", MethodKey("h1", Depth1Method)}},
		{"unknown mode keeps all rows", "bogus", []string{"b0", "h1", MethodKey("h1", Depth1Method)}},
	}
	subject := searchMethodSubject(liveSearchMethod{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			got := subject.filteredKeys(loaded, tc.method)
			want := append([]string{}, tc.want...)
			slices.Sort(want)
			if len(got) != len(want) {
				t.Fatalf("filtered keys = %v, want %v", got, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Errorf("filtered keys = %v, want %v", got, want)
					break
				}
			}
		})
	}
}
