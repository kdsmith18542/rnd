package research

import (
	"slices"
	"sort"

	"github.com/kdsmith18542/rnd/internal/model"
)

var sourceWeights = map[string]float64{
	"s2":       1.0,
	"openalex": 0.8,
	"arxiv":    0.7,
}

type mergedEntry struct {
	paper *model.Paper
	score float64
	first int
}

func dedupeKeys(p *model.Paper) []string {
	keys := model.Aliases(p)
	if t := model.NormalizeTitle(p.Title); len(t) >= 8 {
		keys = append(keys, "title:"+t)
	}
	return keys
}

// mergePapers combines per-source ranked lists, de-duplicating by identifiers
// and normalised title, merging metadata and re-ranking with weighted
// reciprocal-rank scores. Source order in `order` breaks ties.
func mergePapers(lists map[string][]*model.Paper, order []string, limit int) []*model.Paper {
	var entries []*mergedEntry
	index := map[string]int{}
	seq := 0
	for _, src := range order {
		w := sourceWeights[src]
		if w == 0 {
			w = 0.5
		}
		for rank, p := range lists[src] {
			if p == nil || p.Title == "" {
				continue
			}
			keys := dedupeKeys(p)
			idx := -1
			for _, k := range keys {
				i, ok := index[k]
				if !ok || i == idx {
					continue
				}
				if idx < 0 {
					idx = i
					continue
				}
				// p links two entries that looked distinct so far (one known by
				// DOI, the other by arXiv ID): fold the later one into the earlier.
				keep, drop := min(idx, i), max(idx, i)
				model.MergeInto(entries[keep].paper, entries[drop].paper)
				entries[keep].score += entries[drop].score
				entries[drop] = nil
				for key, at := range index {
					if at == drop {
						index[key] = keep
					}
				}
				idx = keep
			}
			score := w / float64(rank+3)
			if idx >= 0 {
				e := entries[idx]
				model.MergeInto(e.paper, p)
				e.score += score
				for _, k := range dedupeKeys(e.paper) {
					if _, ok := index[k]; !ok {
						index[k] = idx
					}
				}
				for _, k := range keys {
					if _, ok := index[k]; !ok {
						index[k] = idx
					}
				}
			} else {
				cp := *p
				cp.Sources = append([]string(nil), p.Sources...)
				cp.Authors = append([]model.Author(nil), p.Authors...)
				cp.Fields = append([]string(nil), p.Fields...)
				e := &mergedEntry{paper: &cp, score: score, first: seq}
				seq++
				entries = append(entries, e)
				idx = len(entries) - 1
				for _, k := range keys {
					index[k] = idx
				}
				for _, k := range dedupeKeys(e.paper) {
					index[k] = idx
				}
			}
		}
	}
	entries = slices.DeleteFunc(entries, func(e *mergedEntry) bool { return e == nil })
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].score != entries[j].score {
			return entries[i].score > entries[j].score
		}
		return entries[i].first < entries[j].first
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	out := make([]*model.Paper, 0, len(entries))
	for _, e := range entries {
		e.paper.Score = e.score
		out = append(out, e.paper)
	}
	return out
}
