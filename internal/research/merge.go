package research

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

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

// titleKey returns the key for title matching, or "" for titles too short to
// compare.
func titleKey(p *model.Paper) string {
	if t := model.NormalizeTitle(p.Title); len(t) >= 8 {
		return t
	}
	return ""
}

// samePaper reports whether two records with the same title describe the same
// paper. Generic titles such as "Introduction" are shared by many papers, so
// the identifiers must not conflict and the first author or the year must
// agree.
func samePaper(a, b *model.Paper) bool {
	if conflict(publisherDOI(a), publisherDOI(b)) || conflict(model.NormalizeArxivID(a.ArxivID), model.NormalizeArxivID(b.ArxivID)) {
		return false
	}
	years := a.Year > 0 && b.Year > 0
	gap := max(a.Year, b.Year) - min(a.Year, b.Year)
	if len(a.Authors) > 0 && len(b.Authors) > 0 {
		// A preprint can precede the published version by a few years.
		return sameAuthor(a.Authors[0].Name, b.Authors[0].Name) && (!years || gap <= 3)
	}
	return years && gap <= 1
}

func conflict(a, b string) bool { return a != "" && b != "" && a != b }

// publisherDOI leaves out the DOIs that arXiv assigns, since a preprint and its
// published version have different ones.
func publisherDOI(p *model.Paper) string {
	doi := model.NormalizeDOI(p.DOI)
	if strings.HasPrefix(doi, "10.48550/arxiv.") {
		return ""
	}
	return doi
}

// sameAuthor compares names across the forms sources use: "Ada B. Lovelace",
// "A. Lovelace" and "Lovelace, Ada".
func sameAuthor(a, b string) bool {
	sa, wa := nameParts(a)
	sb, wb := nameParts(b)
	return sa != "" && sb != "" && (slices.Contains(wb, sa) || slices.Contains(wa, sb))
}

// foldLetters maps accented letters to the plain ones that some sources use.
var foldLetters = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ą", "a", "ă", "a", "æ", "ae",
	"ç", "c", "ć", "c", "č", "c", "ď", "d", "đ", "d", "ð", "d",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ę", "e", "ě", "e", "ė", "e", "ğ", "g",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ı", "i", "ł", "l", "ñ", "n", "ń", "n", "ň", "n",
	"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o", "ő", "o", "œ", "oe",
	"ř", "r", "ś", "s", "š", "s", "ş", "s", "ș", "s", "ß", "ss", "ť", "t", "ţ", "t", "ț", "t",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ů", "u", "ű", "u", "ý", "y", "ÿ", "y",
	"ź", "z", "ż", "z", "ž", "z", "þ", "th",
)

var nameSuffixes = []string{"jr", "sr", "ii", "iii", "iv"}

// nameParts returns the surname and all words of a name, in lower case without
// accents or punctuation.
func nameParts(name string) (surname string, words []string) {
	split := func(s string) []string {
		s = foldLetters.Replace(strings.ToLower(s))
		s = strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Mn, r) { // accents stored as separate characters
				return -1
			}
			return r
		}, s)
		return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '\'' && r != '’' && r != '-' })
	}
	words = split(name)
	last, _, comma := strings.Cut(name, ",")
	if first := split(last); comma && len(first) > 0 {
		return first[len(first)-1], words
	}
	// The surname is the last word, apart from initials ("Lovelace A") and
	// suffixes ("King Jr").
	for _, w := range slices.Backward(words) {
		if utf8.RuneCountInString(w) > 1 && !slices.Contains(nameSuffixes, w) {
			return w, words
		}
	}
	return "", words
}

// mergePapers combines per-source ranked lists, de-duplicating by identifiers
// and, where nothing contradicts it, by normalised title. It merges metadata and
// re-ranks with weighted reciprocal-rank scores. Source order in `order` breaks
// ties.
func mergePapers(lists map[string][]*model.Paper, order []string, limit int) []*model.Paper {
	var entries []*mergedEntry
	byID := map[string]int{}
	byTitle := map[string][]int{}
	index := func(at int, p *model.Paper) {
		for _, k := range model.Aliases(p) {
			byID[k] = at
		}
		if t := titleKey(p); t != "" && !slices.Contains(byTitle[t], at) {
			byTitle[t] = append(byTitle[t], at)
		}
	}
	// fold merges the later of two entries into the earlier one.
	fold := func(i, j int) int {
		keep, drop := min(i, j), max(i, j)
		model.MergeInto(entries[keep].paper, entries[drop].paper)
		entries[keep].score += entries[drop].score
		entries[drop] = nil
		for key, at := range byID {
			if at == drop {
				byID[key] = keep
			}
		}
		for t, list := range byTitle {
			if i := slices.Index(list, drop); i >= 0 {
				list = slices.Delete(list, i, i+1)
				if !slices.Contains(list, keep) {
					list = append(list, keep)
				}
				byTitle[t] = list
			}
		}
		return keep
	}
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
			// p can link entries that looked distinct so far (one known by DOI,
			// the other by arXiv ID): fold them together.
			idx := -1
			for _, k := range model.Aliases(p) {
				if i, ok := byID[k]; ok && idx < 0 {
					idx = i
				} else if ok && i != idx {
					idx = fold(idx, i)
				}
			}
			for _, i := range slices.Clone(byTitle[titleKey(p)]) {
				if i == idx || entries[i] == nil || !samePaper(entries[i].paper, p) {
					continue
				}
				if idx < 0 {
					idx = i
				} else if samePaper(entries[i].paper, entries[idx].paper) {
					idx = fold(idx, i)
				}
			}
			score := w / float64(rank+3)
			if idx >= 0 {
				model.MergeInto(entries[idx].paper, p)
				entries[idx].score += score
				// Keep both spellings: merging retains only one title and DOI.
				index(idx, entries[idx].paper)
				index(idx, p)
				continue
			}
			cp := *p
			cp.Sources = append([]string(nil), p.Sources...)
			cp.Authors = append([]model.Author(nil), p.Authors...)
			cp.Fields = append([]string(nil), p.Fields...)
			entries = append(entries, &mergedEntry{paper: &cp, score: score, first: seq})
			seq++
			index(len(entries)-1, p)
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
