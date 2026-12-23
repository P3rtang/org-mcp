package sqlite

import (
	"slices"
	"sort"
)

// ScoreAggregator ranks scored candidates, optionally boosting
// parent items by their direct children's scores. A "parent" is
// any item with children — headers, but also bullets with
// sub-bullets — never a fixed type; only direct children
// contribute, so a finding lifts at most its immediate parent.
// Mode "" or "none" is the plain per-item ranking (the
// long-standing behaviour). "max" scores a parent by its best
// direct-child score; "topk" by the mean of its k best
// direct-child scores (k<=0 means 3) — bounded dilution for
// long sections, unlike a plain mean. A parent's final score is
// the max of its own embedding score (when it has one) and its
// aggregated direct-child score; parents without any embedding
// surface purely through children. In aggregation modes only
// parents are returned: each result slot is a distinct subtree
// root (located via its best direct children), instead of a
// leaf item plus its parent competing for slots. Ties keep
// candidate (document) order. All aggregation state lives in
// the struct; callers only construct it and ask for the ranking.
type ScoreAggregator struct {
	candidates []Hit
	mode       string
	k          int
	byKey      map[string]int
	hasChild   map[string]bool
	childScore map[string][]float64
	bestChild  map[string]Hit
}

// NewScoreAggregator builds an aggregator over the candidates
// (hits with Score/HasScore already populated for embedded items)
// and precomputes direct-child scores per parent item.
func NewScoreAggregator(candidates []Hit, mode string, k int) *ScoreAggregator {
	if mode == "topk" && k <= 0 {
		k = 3
	}
	a := &ScoreAggregator{
		candidates: candidates,
		mode:       mode,
		k:          k,
		byKey:      make(map[string]int, len(candidates)),
		hasChild:   map[string]bool{},
		childScore: map[string][]float64{},
		bestChild:  map[string]Hit{},
	}
	for i, c := range candidates {
		a.byKey[hitKey(c)] = i
	}
	for _, c := range candidates {
		if c.ParentUid == "" || c.ParentUid == "0" {
			continue
		}
		if _, ok := a.byKey[c.File+"\x00"+c.ParentUid]; ok {
			a.hasChild[c.File+"\x00"+c.ParentUid] = true
		}
	}
	if a.enabled() {
		a.collectDirectChildScores()
	}
	return a
}

func (a *ScoreAggregator) enabled() bool {
	return a.mode == "max" || a.mode == "topk"
}

// collectDirectChildScores records each scored candidate's own
// score under its direct parent (any parent item type).
func (a *ScoreAggregator) collectDirectChildScores() {
	for _, c := range a.candidates {
		if !c.HasScore || c.ParentUid == "" || c.ParentUid == "0" {
			continue
		}
		key := c.File + "\x00" + c.ParentUid
		if _, ok := a.byKey[key]; !ok {
			continue
		}
		a.childScore[key] = append(a.childScore[key], c.Score)
		if best, ok := a.bestChild[key]; !ok || c.Score > best.Score {
			a.bestChild[key] = c
		}
	}
}

// aggregateValue reduces one parent's direct-child scores under
// the configured mode.
func (a *ScoreAggregator) aggregateValue(scores []float64) float64 {
	if a.mode == "max" {
		return slices.Max(scores)
	}
	// topk: mean of the k highest direct-child scores.
	sorted := slices.Clone(scores)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] > sorted[j] })
	k := a.k
	if k > len(sorted) {
		k = len(sorted)
	}
	sum := 0.0
	for _, s := range sorted[:k] {
		sum += s
	}
	return sum / float64(k)
}

// boostedScore returns a candidate's final score: its own
// embedding score, raised to the aggregated direct-child score
// for parents when that is higher. When aggregation wins, the
// best contributing direct child is returned alongside so the
// result can show what lifted the parent.
func (a *ScoreAggregator) boostedScore(c Hit) (float64, bool, Hit, bool) {
	score, has := c.Score, c.HasScore
	key := hitKey(c)
	if scores, ok := a.childScore[key]; ok && len(scores) > 0 {
		if agg := a.aggregateValue(scores); !has || agg > score {
			return agg, true, a.bestChild[key], true
		}
	}
	return score, has, Hit{}, false
}

// Rank returns the scored candidates (own or boosted scores) in
// descending score order, stable for ties. In aggregation modes
// only parent items (items with children) are returned.
func (a *ScoreAggregator) Rank() []Hit {
	scored := make([]Hit, 0, len(a.candidates))
	for _, c := range a.candidates {
		if a.enabled() && !a.hasChild[hitKey(c)] {
			continue
		}
		score, has, best, boosted := a.boostedScore(c)
		if !has {
			continue
		}
		c.Score, c.HasScore = score, true
		if boosted {
			c.BoostedBy = best.Uid
			c.BoostedByScore = best.Score
		}
		scored = append(scored, c)
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	return scored
}
