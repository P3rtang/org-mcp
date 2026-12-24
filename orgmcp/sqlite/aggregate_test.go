package sqlite

import (
	"math"
	"testing"
)

// aggregatorSubject is the interface under test: ranking scored
// candidates with optional header aggregation by descendant
// scores. Pure score arithmetic — no embeddings involved.
type aggregatorSubject interface {
	rank(candidates []Hit, mode string, k int) []Hit
}

type liveAggregator struct{}

func (liveAggregator) rank(candidates []Hit, mode string, k int) []Hit {
	return NewScoreAggregator(candidates, mode, k).Rank()
}

type aggregateCase struct {
	caseName   string
	candidates []Hit
	mode       string
	k          int
	wantUIDs   []string
	wantScores map[string]float64
	wantBoost  map[string]string
}

func (c aggregateCase) name() string { return c.caseName }

func scoredHit(uid, parent, typ string, score float64) Hit {
	return Hit{File: "f.org", Uid: uid, ParentUid: parent, Type: typ, Score: score, HasScore: true}
}

func unscoredHit(uid, parent, typ string) Hit {
	return Hit{File: "f.org", Uid: uid, ParentUid: parent, Type: typ}
}

func (c aggregateCase) run(t *testing.T) {
	t.Helper()
	subject := aggregatorSubject(liveAggregator{})
	got := subject.rank(c.candidates, c.mode, c.k)
	gotUIDs := make([]string, len(got))
	for i, h := range got {
		gotUIDs[i] = h.Uid
		if want, ok := c.wantScores[h.Uid]; ok && math.Abs(h.Score-want) > 1e-9 {
			t.Errorf("hit %s score = %v, want %v", h.Uid, h.Score, want)
		}
		if want := c.wantBoost[h.Uid]; h.BoostedBy != want {
			t.Errorf("hit %s BoostedBy = %q, want %q", h.Uid, h.BoostedBy, want)
		}
	}
	if len(gotUIDs) != len(c.wantUIDs) {
		t.Fatalf("ranked uids = %v, want %v", gotUIDs, c.wantUIDs)
	}
	for i := range gotUIDs {
		if gotUIDs[i] != c.wantUIDs[i] {
			t.Errorf("ranked uids = %v, want %v", gotUIDs, c.wantUIDs)
			break
		}
	}
}

func TestHeaderAggregation(t *testing.T) {
	// H1 (no own embedding) with bullets 0.9/0.5/0.1; H2 own score
	// 0.4 title-strong but weak descendants 0.2; nested H1.1 under
	// H1 with a 0.8 bullet.
	tree := []Hit{
		scoredHit("H2", "0", "header", 0.4),
		scoredHit("H2.b0", "H2", "bullet", 0.2),
		unscoredHit("H1", "0", "header"),
		scoredHit("H1.b0", "H1", "bullet", 0.9),
		scoredHit("H1.b1", "H1", "bullet", 0.5),
		scoredHit("H1.b1.b0", "H1.b1", "bullet", 0.95),
		scoredHit("H1.b2", "H1", "bullet", 0.1),
		unscoredHit("H1.1", "H1", "header"),
		scoredHit("H1.1.b0", "H1.1", "bullet", 0.8),
		unscoredHit("H1.1.b1", "H1.1", "bullet"),
	}

	cases := []aggregateCase{
		{
			caseName:   "none keeps plain per-item ranking",
			candidates: tree,
			mode:       "none",
			wantUIDs:   []string{"H1.b1.b0", "H1.b0", "H1.1.b0", "H1.b1", "H2", "H2.b0", "H1.b2"},
		},
		{
			caseName:   "max returns parents only, incl. bullets with children",
			candidates: tree,
			mode:       "max",
			wantUIDs:   []string{"H1.b1", "H1", "H1.1", "H2"},
			wantScores: map[string]float64{"H1.b1": 0.95, "H1": 0.9, "H1.1": 0.8, "H2": 0.4},
			wantBoost:  map[string]string{"H1.b1": "H1.b1.b0", "H1": "H1.b0", "H1.1": "H1.1.b0"},
		},
		{
			caseName:   "topk k=3 means descendant scores with bounded dilution",
			candidates: tree,
			mode:       "topk",
			k:          3,
			// Direct children only, parents only in results: H1 gets
			// 0.9/0.5/0.1 -> top3 mean 0.5; H1.b1 gets its sub-bullet
			// 0.95; H1.1 gets 0.8. Nested scores do not bubble.
			wantUIDs:   []string{"H1.b1", "H1.1", "H1", "H2"},
			wantScores: map[string]float64{"H1.b1": 0.95, "H1": (0.9 + 0.5 + 0.1) / 3, "H1.1": 0.8},
			wantBoost:  map[string]string{"H1.b1": "H1.b1.b0", "H1": "H1.b0", "H1.1": "H1.1.b0"},
		},
		{
			caseName:   "topk k=1 equals max",
			candidates: tree,
			mode:       "topk",
			k:          1,
			wantUIDs:   []string{"H1.b1", "H1", "H1.1", "H2"},
			wantScores: map[string]float64{"H1.b1": 0.95, "H1": 0.9},
			wantBoost:  map[string]string{"H1.b1": "H1.b1.b0", "H1": "H1.b0", "H1.1": "H1.1.b0"},
		},
		{
			caseName:   "topk default k=3 when k unset",
			candidates: tree,
			mode:       "topk",
			k:          0,
			wantUIDs:   []string{"H1.b1", "H1.1", "H1", "H2"},
			wantScores: map[string]float64{"H1.b1": 0.95, "H1": (0.9 + 0.5 + 0.1) / 3},
			wantBoost:  map[string]string{"H1.b1": "H1.b1.b0", "H1": "H1.b0", "H1.1": "H1.1.b0"},
		},
		{
			caseName: "parent cycle terminates",
			candidates: []Hit{
				scoredHit("A", "B", "header", 0.1),
				scoredHit("B", "A", "header", 0.2),
				scoredHit("A.b0", "A", "bullet", 0.9),
			},
			mode:       "max",
			wantUIDs:   []string{"A", "B"},
			wantScores: map[string]float64{"A": 0.9, "B": 0.2},
			wantBoost:  map[string]string{"A": "A.b0"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
