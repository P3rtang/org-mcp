package table

import "testing"

// tableProbe is the interface under test: everything the cold-range
// regression cases exercise, against a live table.
type tableProbe interface {
	probeRange(rng string) ([]TableRow, error)
	probeSelector(sel string) error
}

type liveTable struct{ t *Table }

func (l liveTable) probeRange(rng string) ([]TableRow, error) {
	rg, err := NewTableRange(rng).Split()
	if err != nil {
		return nil, err
	}
	return l.t.GetRange(rg)
}

func (l liveTable) probeSelector(sel string) error {
	var cs ColumnSelector
	if err := cs.UnmarshalText([]byte(sel)); err != nil {
		return err
	}
	_, err := l.t.ApplyColumnSelectors([]ColumnSelector{cs})
	return err
}

func coldTestTable() *Table {
	tbl := NewTable("t", []string{"A", "B"})
	r1 := NewContentRow([]string{"1", "2"})
	tbl.AddRow(1, &r1)
	r2 := NewContentRow([]string{"3", "4"})
	tbl.AddRow(2, &r2)
	return tbl
}

// Regression cases for server panics found by cold testing:
// out-of-bounds/reversed ranges and negative column selectors used
// to crash the whole server process.
func TestColdRangeRegressions(t *testing.T) {
	probe := liveTable{coldTestTable()}

	rangeCases := []struct {
		name     string
		rng      string
		wantRows int
	}{
		{"reversed out-of-bounds", "[5:2]", 1},
		{"reversed in-bounds is empty", "[2:1]", 1},
		{"fully out-of-range positive", "[99:100]", 1},
		{"oversized window clamps to all", "[-99:99]", 3},
		{"normal window", "[0:1]", 2},
	}
	for _, tc := range rangeCases {
		t.Run("range/"+tc.name, func(t *testing.T) {
			rows, err := probe.probeRange(tc.rng)
			if err != nil {
				t.Fatalf("range %s: unexpected error: %v", tc.rng, err)
			}
			if len(rows) != tc.wantRows {
				t.Errorf("range %s: got %d rows, want %d", tc.rng, len(rows), tc.wantRows)
			}
		})
	}

	selectorCases := []struct {
		name    string
		sel     string
		wantErr bool
	}{
		{"negative index", "$-1", true},
		{"index past end", "$99", true},
		{"negative range start", "$-5:$2", true},
		{"valid index", "$0", false},
		{"valid range", "$0:$1", false},
	}
	for _, tc := range selectorCases {
		t.Run("selector/"+tc.name, func(t *testing.T) {
			err := probe.probeSelector(tc.sel)
			if tc.wantErr && err == nil {
				t.Errorf("selector %s: expected error, got none", tc.sel)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("selector %s: unexpected error: %v", tc.sel, err)
			}
		})
	}
}
