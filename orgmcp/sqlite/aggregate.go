package sqlite

import (
	"slices"
	"sort"
)

// ScoreAggregator ranks scored candidates, optionally boosting
// headers by their descendants' scores. Mode "" or "none" is the
// plain per-item ranking (the long-standing behaviour). "max"
// scores a header by its best descendant score; "topk" by the
// mean of its k best descendant scores (k<=0 means 3) — bounded
// dilution for long sections, unlike a plain mean. A header's
// final score is the max of its own embedding score (when it has
// one) and its aggregated descendant score; headers without any
// embedding surface purely through descendants. Descendant scores
// bubble through every header ancestor. Ties keep candidate
// (document) order. All aggregation state lives in the struct;
// callers only construct it and ask for the ranking.
type ScoreAggregator struct {
	candidates []Hit
	mode       string
	k          int
	byKey      map[string]int
	descScores map[string][]float64
}

// NewScoreAggregator builds an aggregator over the candidates
// (hits with Score/HasScore already populated for embedded items)
// and precomputes descendant scores per header.
func NewScoreAggregator(candidates []Hit, mode string, k int) *ScoreAggregator {
	if mode == "topk" && k <= 0 {
		k = 3
	}
	a := &ScoreAggregator{
		candidates: candidates,
		mode:       mode,
		k:          k,
		byKey:      make(map[string]int, len(candidates)),
		descScores: map[string][]float64{},
	}
	for i, c := range candidates {
		a.byKey[hitKey(c)] = i
	}
	if a.enabled() {
		a.collectDescendantScores()
	}
	return a
}

func (a *ScoreAggregator) enabled() bool {
	return a.mode == "max" || a.mode == "topk"
}

func (a *ScoreAggregator) collectDescendantScores() {
	for _, c := range a.candidates {
		if !c.HasScore {
			continue
		}
		visited := map[string]bool{}
		for parent := c.ParentUid; parent != "" && parent != "0"; {
			key := c.File + "\x00" + parent
			if visited[key] {
				break
			}
			visited[key] = true
			idx, ok := a.byKey[key]
			if !ok {
				break
			}
			if a.candidates[idx].Type == "header" {
				a.descScores[key] = append(a.descScores[key], c.Score)
			}
			parent = a.candidates[idx].ParentUid
		}
	}
}

// aggregateValue reduces one header's descendant scores under the
// configured mode.
func (a *ScoreAggregator) aggregateValue(scores []float64) float64 {
	if a.mode == "max" {
		return slices.Max(scores)
	}
	// topk: mean of the k highest descendant scores.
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
// embedding score, raised to the aggregated descendant score for
// headers when that is higher.
func (a *ScoreAggregator) boostedScore(c Hit) (float64, bool) {
	score, has := c.Score, c.HasScore
	if scores, ok := a.descScores[hitKey(c)]; ok && len(scores) > 0 {
		if agg := a.aggregateValue(scores); !has || agg > score {
			score, has = agg, true
		}
	}
	return score, has
}

// Rank returns the scored candidates (own or boosted scores) in
// descending score order, stable for ties.
func (a *ScoreAggregator) Rank() []Hit {
	scored := make([]Hit, 0, len(a.candidates))
	for _, c := range a.candidates {
		score, has := a.boostedScore(c)
		if !has {
			continue
		}
		c.Score, c.HasScore = score, true
		scored = append(scored, c)
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	return scored
}
