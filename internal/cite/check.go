package cite

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

// Where a cited paper was found.
const (
	StatusSaved    = "saved"     // in the project's library
	StatusNotSaved = "not_saved" // rnd has a record of it, but the library does not
	StatusUnknown  = "unknown"   // rnd has no record of the identifier
)

// Report is the result of checking the citations in a document against the
// local database. It shows whether the cited papers are known and described
// correctly, not whether they support what the document says.
type Report struct {
	Papers    []CitedPaper   `json:"papers"`    // cited by identifier, problems first
	Unmatched []TextCitation `json:"unmatched"` // cited without an identifier, no match found
	Matched   int            `json:"matched"`   // cited without an identifier, match found
	Summary   Summary        `json:"summary"`
}

// Summary counts the papers in a report. Differs overlaps with Saved and
// NotSaved.
type Summary struct {
	Papers    int `json:"papers"`
	Saved     int `json:"saved"`
	NotSaved  int `json:"not_saved"`
	Unknown   int `json:"unknown"`
	Differs   int `json:"differs"`
	Unmatched int `json:"unmatched"`
}

// Issues counts what a reader should look at.
func (r *Report) Issues() int {
	n := len(r.Unmatched)
	for _, p := range r.Papers {
		if p.Status != StatusSaved || len(p.Differences) > 0 {
			n++
		}
	}
	return n
}

// CitedPaper is a paper that a document cites by identifier.
type CitedPaper struct {
	Ref         string       `json:"ref"` // the identifier as the document gives it, normalised
	Status      string       `json:"status"`
	Lines       []int        `json:"lines"`
	PaperID     string       `json:"paper_id,omitempty"`
	Title       string       `json:"title,omitempty"`
	AuthorYear  string       `json:"author_year,omitempty"`
	Differences []Difference `json:"differences,omitempty"`
}

// Difference is a detail written next to an identifier that does not fit the
// paper the identifier belongs to.
type Difference struct {
	Line     int    `json:"line"`
	Field    string `json:"field"` // title, author or year
	Written  string `json:"written"`
	Recorded string `json:"recorded"`
}

// TextCitation is a citation without an identifier, such as "(Smith et al.,
// 2020)" or a reference entry that gives none.
type TextCitation struct {
	Text  string `json:"text"`
	Lines []int  `json:"lines"`
}

// maxYearGap allows for a preprint that precedes the published version.
const maxYearGap = 3

// CheckDocument checks the citations in a document. It uses only the local
// database.
func CheckDocument(st *store.Store, doc *model.Document) (*Report, error) {
	items, err := st.ListLibrary(doc.ProjectID)
	if err != nil {
		return nil, err
	}
	library := make([]*model.Paper, 0, len(items))
	for _, it := range items {
		library = append(library, it.Paper)
	}
	return check(doc.Content, library, func(ref string) (*model.Paper, error) {
		p, err := st.GetPaperByAlias(ref)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return p, err
	})
}

type checker struct {
	lookup  func(ref string) (*model.Paper, error)
	saved   map[string]bool
	records []*paperRecord // papers a citation without an identifier can mean
	byID    map[string]*paperRecord
	byRef   map[string]*paperRecord // nil for an unknown identifier
	papers  map[string]*CitedPaper
	order   []string
	written []writtenText // reference entries and citations with an identifier
}

// writtenText is text that describes a paper.
type writtenText struct {
	text  string
	words []string
}

// describe remembers text that describes a paper, for citations that give only
// its author and year.
func (c *checker) describe(text string) {
	c.written = append(c.written, writtenText{text, nameWords(text)})
}

// paperRecord is a known paper with its details prepared for comparison.
type paperRecord struct {
	*model.Paper
	title   []string
	authors map[string]bool
	team    bool
}

func newPaperRecord(p *model.Paper) *paperRecord {
	r := &paperRecord{Paper: p, title: keyWords(p.Title), authors: map[string]bool{}}
	for _, a := range p.Authors {
		for _, w := range nameWords(a.Name) {
			r.authors[w] = true
		}
		r.team = r.team || isTeam(a.Name)
	}
	return r
}

func check(content string, library []*model.Paper, lookup func(string) (*model.Paper, error)) (*Report, error) {
	c := &checker{lookup: lookup, saved: map[string]bool{}, byID: map[string]*paperRecord{}, byRef: map[string]*paperRecord{}, papers: map[string]*CitedPaper{}}
	for _, p := range library {
		c.saved[p.ID] = true
		c.byID[p.ID] = newPaperRecord(p)
		c.records = append(c.records, c.byID[p.ID])
	}
	var blocks []parsedBlock
	for _, b := range splitBlocks(content) {
		p := parseBlock(b)
		if err := c.identify(p); err != nil {
			return nil, err
		}
		blocks = append(blocks, p)
	}
	for _, b := range blocks {
		switch {
		case b.reference:
			c.compareEntry(b, true)
		case b.isAuthorRow():
			// What looks like a title here can be the name of a method.
			c.compareEntry(b, false)
		default:
			c.compareInline(b)
		}
	}
	report := &Report{Papers: []CitedPaper{}, Unmatched: []TextCitation{}}
	c.matchText(blocks, report)
	for _, key := range c.order {
		report.Papers = append(report.Papers, *c.papers[key])
	}
	for _, p := range report.Papers {
		slices.SortStableFunc(p.Differences, func(a, b Difference) int {
			return cmp.Or(a.Line-b.Line, slices.Index(fields, a.Field)-slices.Index(fields, b.Field))
		})
	}
	slices.SortStableFunc(report.Papers, func(a, b CitedPaper) int { return rank(a) - rank(b) })
	s := &report.Summary
	s.Papers, s.Unmatched = len(report.Papers), len(report.Unmatched)
	for _, p := range report.Papers {
		switch p.Status {
		case StatusSaved:
			s.Saved++
		case StatusNotSaved:
			s.NotSaved++
		case StatusUnknown:
			s.Unknown++
		}
		if len(p.Differences) > 0 {
			s.Differs++
		}
	}
	return report, nil
}

var fields = []string{"title", "author", "year"}

func rank(p CitedPaper) int {
	switch {
	case len(p.Differences) > 0:
		return 0
	case p.Status == StatusUnknown:
		return 1
	case p.Status == StatusNotSaved:
		return 2
	}
	return 3
}

// identify looks up every identifier in a block.
func (c *checker) identify(b parsedBlock) error {
	for _, id := range b.ids {
		ref := id.refs[0]
		rec, seen := c.byRef[ref]
		for _, r := range id.refs {
			if seen {
				break
			}
			p, err := c.lookup(r)
			if err != nil {
				return err
			}
			if p == nil {
				continue
			}
			if rec = c.byID[p.ID]; rec == nil {
				rec = newPaperRecord(p)
				c.byID[p.ID] = rec
				c.records = append(c.records, rec)
			}
			break
		}
		c.byRef[ref] = rec
		key := ref
		if rec != nil {
			key = rec.ID
		}
		cp := c.papers[key]
		if cp == nil {
			cp = &CitedPaper{Ref: ref, Status: StatusUnknown}
			if rec != nil {
				cp.PaperID, cp.Title, cp.AuthorYear = rec.ID, rec.Title, FirstAuthorYear(rec.Paper)
				cp.Status = StatusNotSaved
				if c.saved[rec.ID] {
					cp.Status = StatusSaved
				}
			}
			c.papers[key] = cp
			c.order = append(c.order, key)
		}
		if !slices.Contains(cp.Lines, id.line) {
			cp.Lines = append(cp.Lines, id.line)
		}
	}
	return nil
}

// paperOf returns the one paper that a group of identifiers belongs to, or nil
// if none is known or they can mean different papers.
func (c *checker) paperOf(ids []mention) *paperRecord {
	var rec *paperRecord
	kinds := map[string]string{}
	for _, id := range ids {
		if prev, ok := kinds[id.kind]; ok && prev != id.refs[0] {
			return nil
		}
		kinds[id.kind] = id.refs[0]
		r := c.byRef[id.refs[0]]
		if r == nil {
			continue
		}
		if rec != nil && rec.ID != r.ID {
			return nil
		}
		rec = r
	}
	return rec
}

func (c *checker) differ(rec *paperRecord, line int, field, written, recorded string) {
	cp := c.papers[rec.ID]
	written = clip(plainText(written), 160)
	for _, d := range cp.Differences {
		if d.Field == field && strings.EqualFold(d.Written, written) {
			return
		}
	}
	cp.Differences = append(cp.Differences, Difference{Line: line, Field: field, Written: written, Recorded: clip(recorded, 160)})
}

func (c *checker) compareYear(rec *paperRecord, line int, text string) {
	if rec.Year == 0 {
		return
	}
	written := ""
	for _, m := range reYear.FindAllStringSubmatch(reNumberRange.ReplaceAllString(text, " "), -1) {
		y, _ := strconv.Atoi(m[1])
		if max(y, rec.Year)-min(y, rec.Year) <= maxYearGap {
			return
		}
		if written == "" {
			written = m[1]
		}
	}
	if written != "" {
		c.differ(rec, line, "year", written, strconv.Itoa(rec.Year))
	}
}

func (r *paperRecord) authorLine() string {
	names := make([]string, 0, 3)
	for _, a := range r.Authors {
		if len(names) == 3 {
			names = append(names, "et al.")
			break
		}
		names = append(names, a.Name)
	}
	return strings.Join(names, ", ")
}

// ---- Citations in the text ----

var (
	reID          = regexp.MustCompile(`\x01(\d+)\x01`)
	reYear        = regexp.MustCompile(`\b((?:19|20)\d{2})[a-z]?\b`)
	reNumberRange = regexp.MustCompile(`\d+\s*[-–]\s*\d+`)
	rePageNumber  = regexp.MustCompile(`\bpp?\.\s*\d`)

	name = `(?:(?:van|von|de|der|den|di|da|la|le|del|dos|el|al|bin|ten|ter)\s+)*\p{Lu}[\p{L}'’\-]+`
	// reAuthors matches "Smith et al." and "Smith and Jones".
	reAuthors   = regexp.MustCompile(`(` + name + `)(?:,?\s+et\s+al\b\.?|(?:\s+(?:and|&)\s+|\s*&\s*)(` + name + `))`)
	reAuthorEnd = regexp.MustCompile(reAuthors.String() + `[,'’s]*\s*$`)
	// reAuthorYear matches those with a year: "Smith et al., 2020", "Smith and
	// Jones (2020)".
	reAuthorYear = regexp.MustCompile(reAuthors.String() + `[,'’s*_]*\s*[(\[]?\s*(?:19|20)\d{2}[a-z]?\b`)
	reLowerWord  = regexp.MustCompile(`\b\p{Ll}{3,}\b`)
)

// compareInline checks citations such as "Title" (Author et al., Year, ID).
func (c *checker) compareInline(b parsedBlock) {
	done := map[[2]int]bool{}
	for _, m := range reID.FindAllStringIndex(b.flat, -1) {
		open, end := enclosing(b.flat, m[0])
		if done[[2]int{open, end}] && open >= 0 {
			continue
		}
		done[[2]int{open, end}] = true
		if open < 0 {
			// Not in brackets: only a title directly before it belongs to it.
			ids := b.idsIn(b.flat[m[0]:m[1]])
			if rec := c.paperOf(ids); rec != nil {
				c.compareTitleBefore(rec, ids[0].line, b.flat[:m[0]])
			}
			continue
		}
		group := b.flat[open+1 : end]
		parts := splitCitations(group)
		for _, part := range parts {
			ids := b.idsIn(part)
			if len(ids) == 0 {
				continue
			}
			authors := reAuthors.FindStringSubmatchIndex(part)
			before := part
			if at := strings.IndexRune(part, markID); at >= 0 {
				before = part[:at]
			}
			if authors != nil && authors[0] < len(before) && hasOtherWords(before[min(authors[1], len(before)):]) {
				continue // "Smith et al., 2020, extended by ID"
			}
			c.describe(part)
			rec := c.paperOf(ids)
			if rec == nil {
				continue
			}
			line := ids[0].line
			c.compareYear(rec, line, withoutMarks(part))
			switch {
			case authors != nil:
				c.compareAuthors(rec, line, part[authors[0]:authors[1]])
			case len(parts) == 1:
				// "Smith et al. (2020, ID)"
				if a := reAuthorEnd.FindStringSubmatchIndex(b.flat[:open]); a != nil {
					c.compareAuthors(rec, line, b.flat[a[0]:open])
					c.describe(b.flat[a[0]:end])
				}
			}
			if len(parts) == 1 && !rePageNumber.MatchString(part) {
				c.compareTitleBefore(rec, line, b.flat[:open])
			}
		}
	}
}

// maxContext is how far before an identifier, in bytes, its description is
// looked for.
const maxContext = 600

// splitCitations separates "Smith et al., 2020; Jones et al., 2021". In "Smith
// et al., 2020; ID" the identifier belongs to the citation before it.
func splitCitations(group string) []string {
	var out []string
	for _, part := range strings.Split(group, ";") {
		onlyID := strings.ContainsRune(part, markID) && !strings.ContainsFunc(withoutMarks(part), unicode.IsLetter)
		if n := len(out); n > 0 && onlyID && !strings.ContainsRune(out[n-1], markID) {
			out[n-1] += "," + part
			continue
		}
		out = append(out, part)
	}
	return out
}

func hasOtherWords(s string) bool {
	for _, w := range reLowerWord.FindAllString(s, -1) {
		switch w {
		case "preprint", "and", "doi", "pdf", "see", "arxiv", "available":
		default:
			return true
		}
	}
	return false
}

// enclosing returns the positions of the outermost brackets around a position,
// or -1.
func enclosing(s string, at int) (open, end int) {
	open, end = -1, -1
	closer := map[byte]byte{'(': ')', '[': ']'}
	var stack []int
	for i := max(0, at-maxContext); i < at; i++ {
		switch ch := s[i]; ch {
		case '(', '[':
			stack = append(stack, i)
		case ')', ']':
			if n := len(stack); n > 0 && closer[s[stack[n-1]]] == ch {
				stack = stack[:n-1]
			}
		}
	}
	for _, o := range stack {
		depth := 0
		for i := o; i < len(s) && i < o+2*maxContext; i++ {
			switch s[i] {
			case s[o]:
				depth++
			case closer[s[o]]:
				depth--
			}
			if depth == 0 {
				if i > at {
					return o, i
				}
				break
			}
		}
	}
	return open, end
}

func (b *parsedBlock) idsIn(s string) []mention {
	var out []mention
	for _, m := range reID.FindAllStringSubmatch(s, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n < len(b.ids) {
			out = append(out, b.ids[n])
		}
	}
	return out
}

func (c *checker) compareAuthors(rec *paperRecord, line int, written string) {
	if len(rec.authors) == 0 || rec.team || isTeam(written) {
		return
	}
	words := nameWords(written)
	if len(words) == 0 || slices.ContainsFunc(words, func(w string) bool { return rec.authors[w] }) {
		return
	}
	c.differ(rec, line, "author", strings.TrimRight(written, " ,'’"), rec.authorLine())
}

// compareTitleBefore compares a quoted, emphasised or linked title that ends
// right before a citation. Other quoted text is common there, so it counts only
// if it is capitalised like a title.
func (c *checker) compareTitleBefore(rec *paperRecord, line int, before string) {
	title := markedEnd(before)
	if title == "" || !isTitleCase(title) || isVenue(title, rec.Paper) {
		return
	}
	c.compareTitle(rec, line, title)
}

func (c *checker) compareTitle(rec *paperRecord, line int, written string) {
	if similarity(keyWords(written), rec.title) < minSimilarity && comparable(written, rec.Title) {
		c.differ(rec, line, "title", written, rec.Title)
	}
}

// markedEnd returns the quoted, emphasised or linked text that s ends with.
func markedEnd(s string) string {
	s = strings.TrimRight(s[max(0, len(s)-maxContext):], " ,.:–—-")
	emphasis := s[len(strings.TrimRight(s, "*_")):]
	inner := strings.TrimRight(strings.TrimSuffix(s, emphasis), " ,.")
	for _, q := range [][2]string{{`"`, `"`}, {"“", "”"}, {string(markOpen), string(markClose)}} {
		if rest, ok := strings.CutSuffix(inner, q[1]); ok {
			if at := strings.LastIndex(rest, q[0]); at >= 0 {
				return tidyTitle(rest[at+len(q[0]):])
			}
			return ""
		}
	}
	if emphasis != "" {
		if at := strings.LastIndex(inner, emphasis); at >= 0 {
			return tidyTitle(inner[at+len(emphasis):])
		}
	}
	return ""
}

func tidyTitle(s string) string {
	s = strings.Trim(plainText(s), ` "“”*_,.`)
	if utf8.RuneCountInString(s) > 300 {
		return ""
	}
	return s
}

// ---- Reference entries ----

var (
	reInitials   = regexp.MustCompile(`\p{Lu}[\p{L}'’\-]+,\s+(?:\p{Lu}\.[\s-]?)+|(?:\p{Lu}\.[\s-]?)+\p{Lu}[\p{L}'’\-]+`)
	reMarked     = regexp.MustCompile(`"([^"]+)"|“([^”]+)”|\x02([^\x02\x03]+)\x03|\*{1,3}([^*]+)\*{1,3}|\b_([^_]+)_\b`)
	reAfterYear  = regexp.MustCompile(`\((?:19|20)\d{2}[a-z]?(?:,[^()]*)?\)[.,:]?\s*(.+)$`)
	reSegmentEnd = regexp.MustCompile(`[.?!]["”*_]*\s+|\s+[—–-]+\s+|\s*[|;\x01-\x03]\s*|\s*\(|\)\s*`)
)

// isAuthorRow reports whether a block is a table row about one paper: it has an
// identifier and a cell that holds only authors, as in "Smith et al. (2020)".
func (b *parsedBlock) isAuthorRow() bool {
	if !strings.HasPrefix(b.flat, "|") || len(b.ids) == 0 {
		return false
	}
	return slices.ContainsFunc(strings.Split(b.flat, "|"), func(cell string) bool {
		rest := reYear.ReplaceAllString(reAuthors.ReplaceAllString(withoutMarks(cell), ""), "")
		return reAuthors.MatchString(cell) && !strings.ContainsFunc(rest, unicode.IsLetter)
	})
}

// compareEntry checks an entry of a reference section or a table row.
func (c *checker) compareEntry(b parsedBlock, titles bool) {
	text := withoutMarks(b.flat)
	if reYear.MatchString(text) {
		c.describe(text)
	}
	rec := c.paperOf(b.ids)
	if rec == nil {
		return
	}
	line := b.ids[0].line
	c.compareYear(rec, line, text)
	if titles {
		if title := entryTitle(b.flat, rec); title != "" {
			c.compareTitle(rec, line, title)
		}
	}
	if len(rec.authors) == 0 || rec.team {
		return
	}
	for _, w := range nameWords(text) {
		if rec.authors[w] {
			return
		}
	}
	written := reAuthors.FindString(text)
	if written == "" {
		written = reInitials.FindString(text)
	}
	if written == "" {
		for _, s := range segments(b.flat) {
			if isNameList(s) {
				written = s
				break
			}
		}
	}
	if written != "" && !isTeam(written) {
		c.differ(rec, line, "author", strings.TrimRight(written, " ,"), rec.authorLine())
	}
}

func segments(flat string) []string {
	flat = reListMarker.ReplaceAllString(flat, "")
	var out []string
	for _, s := range reSegmentEnd.Split(reID.ReplaceAllString(flat, "|"), -1) {
		if s = tidyTitle(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// entryTitle returns the title that an entry gives, or "" when it contains the
// recorded title or has nothing that is clearly a title.
func entryTitle(flat string, rec *paperRecord) string {
	all := keyWords(withoutMarks(flat))
	if contained(rec.title, all) >= 0.6 {
		return ""
	}
	parts := segments(flat)
	for _, s := range parts {
		if words := keyWords(s); len(words) >= 2 && similarity(words, rec.title) >= minSimilarity {
			return ""
		}
	}
	isTitle := func(s string) bool {
		return len(keyWords(s)) >= 3 && !isVenue(s, rec.Paper) && !isNameList(s) && !reAuthors.MatchString(s) && !reInitials.MatchString(s)
	}
	for _, m := range reMarked.FindAllStringSubmatch(flat, -1) {
		for _, s := range m[1:] {
			if s = tidyTitle(s); s != "" && isTitle(s) {
				return s
			}
		}
	}
	if m := reAfterYear.FindStringSubmatch(flat); m != nil {
		if after := segments(m[1]); len(after) > 0 && isTitle(after[0]) {
			return after[0]
		}
	}
	for _, s := range parts {
		if isTitle(s) && isTitleCase(s) {
			return s
		}
	}
	return ""
}

// ---- Citations without an identifier ----

// matchText matches citations that give no identifier by author and year or by
// title. Names and years are ambiguous, so those without a match are reported
// as unmatched, not as wrong.
func (c *checker) matchText(blocks []parsedBlock, report *Report) {
	index := map[string]int{} // citation -> position in Unmatched, or -1 if matched
	add := func(key, text string, line int, matches func() bool) {
		at, seen := index[key]
		switch {
		case !seen && matches():
			index[key] = -1
			report.Matched++
		case !seen:
			index[key] = len(report.Unmatched)
			report.Unmatched = append(report.Unmatched, TextCitation{Text: clip(text, 160), Lines: []int{line}})
		case at >= 0 && !slices.Contains(report.Unmatched[at].Lines, line):
			report.Unmatched[at].Lines = append(report.Unmatched[at].Lines, line)
		}
	}
	for _, b := range blocks {
		if b.reference {
			text := strings.TrimSpace(withoutMarks(reListMarker.ReplaceAllString(b.flat, "")))
			if len(b.ids) == 0 && !b.webLink && reYear.MatchString(text) && len(keyWords(text)) >= 4 {
				add(text, text, b.line, func() bool { return c.entryMatches(text) })
			}
			continue
		}
		for _, m := range reAuthorYear.FindAllStringSubmatchIndex(b.flat, -1) {
			text := strings.TrimLeft(b.flat[m[0]:m[1]], " ")
			if isMonth(b.flat[m[2]:m[3]]) || citedWithID(b.flat, m[1]) {
				continue
			}
			first := nameWords(b.flat[m[2]:m[3]])
			year := reYear.FindStringSubmatch(text)
			if len(first) == 0 || year == nil {
				continue
			}
			if strings.ContainsAny(text, "([") {
				text += map[bool]string{true: ")", false: "]"}[strings.Contains(text, "(")]
			}
			key := strings.Join(first, " ") + " " + year[1]
			add(key, plainText(text), b.lineOf(b.flat[m[2]:m[3]]), func() bool { return c.authorYearMatches(first, year[1]) })
		}
	}
}

// lineOf returns the line of the block on which a word first appears.
func (b *parsedBlock) lineOf(word string) int {
	at := strings.Index(b.text, word)
	return b.line + strings.Count(b.text[:max(at, 0)], "\n")
}

// citedWithID reports whether an author-year citation is followed by an
// identifier within the same brackets.
func citedWithID(flat string, to int) bool {
	rest := flat[to:min(len(flat), to+maxContext)]
	if at := strings.IndexAny(rest, ")]"); at >= 0 {
		rest = rest[:at]
	}
	rest = splitCitations(rest)[0]
	return strings.ContainsRune(rest, markID) && !hasOtherWords(rest)
}

func (c *checker) authorYearMatches(first []string, year string) bool {
	y, _ := strconv.Atoi(year)
	for _, r := range c.records {
		if r.Year != 0 && max(y, r.Year)-min(y, r.Year) > maxYearGap {
			continue
		}
		if slices.ContainsFunc(first, func(w string) bool { return r.authors[w] }) {
			return true
		}
	}
	// The document describes the paper elsewhere, where it is checked.
	for _, w := range c.written {
		if strings.Contains(w.text, year) && slices.ContainsFunc(first, func(f string) bool { return slices.Contains(w.words, f) }) {
			return true
		}
	}
	return false
}

func (c *checker) entryMatches(text string) bool {
	words := keyWords(text)
	for _, r := range c.records {
		if len(r.title) >= 2 && contained(r.title, words) >= 0.8 {
			return true
		}
	}
	return false
}

// ---- Words ----

// minSimilarity is the share of title words below which two titles clearly
// differ. Titles change between versions of a paper, so it is low.
const minSimilarity = 0.4

// keyWords returns the distinct words of a title that tell it apart.
func keyWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(model.FoldText(plainText(s)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if titleStopwords[w] || utf8.RuneCountInString(w) < 2 {
			continue
		}
		if len(w) > 3 {
			w = strings.TrimSuffix(w, "s")
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func overlap(a, b []string) int {
	n := 0
	for _, w := range a {
		if slices.Contains(b, w) {
			n++
		}
	}
	return n
}

// contained is the share of the words in a that b has too.
func contained(a, b []string) float64 {
	if len(a) == 0 {
		return 0
	}
	return float64(overlap(a, b)) / float64(len(a))
}

// similarity compares two titles, either of which can lack its subtitle.
func similarity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 1 // nothing to compare
	}
	return float64(overlap(a, b)) / float64(min(len(a), len(b)))
}

// comparable reports whether two titles use the same script. A title and its
// translation share no words.
func comparable(a, b string) bool {
	latin := func(s string) bool {
		n, all := 0, 0
		for _, r := range s {
			if unicode.IsLetter(r) {
				all++
				if unicode.Is(unicode.Latin, r) {
					n++
				}
			}
		}
		return n*2 > all
	}
	return latin(a) && latin(b)
}

// isTitleCase reports whether most of the words in s are capitalised.
func isTitleCase(s string) bool {
	words, capital := 0, 0
	for _, f := range strings.Fields(s) {
		w := strings.TrimFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		if w == "" || titleStopwords[strings.ToLower(w)] {
			continue
		}
		words++
		if r, _ := utf8.DecodeRuneInString(w); !unicode.IsLower(r) {
			capital++
		}
	}
	return words >= 3 && capital*10 >= words*7
}

var venueWords = []string{
	"proceedings", "proc", "conference", "journal", "transactions", "advance", "workshop", "symposium",
	"letter", "review", "annal", "bulletin", "magazine", "press", "university", "lecture note", "preprint",
}

func isVenue(s string, p *model.Paper) bool {
	words := keyWords(s)
	for _, v := range venueWords {
		if slices.Contains(words, v) {
			return true
		}
	}
	return p.Venue != "" && similarity(words, keyWords(p.Venue)) >= 0.6
}

// isNameList recognises "Ada Lovelace, Alan Turing and Grace Hopper".
func isNameList(s string) bool {
	chunks := strings.FieldsFunc(strings.NewReplacer(" and ", ",", " & ", ",").Replace(s), func(r rune) bool { return r == ',' })
	if len(chunks) < 2 {
		return false
	}
	for _, c := range chunks {
		words := strings.Fields(c)
		if len(words) == 0 {
			continue
		}
		if len(words) < 2 || len(words) > 4 {
			return false
		}
		for _, w := range words {
			if r, _ := utf8.DecodeRuneInString(w); unicode.IsLower(r) && len(w) > 3 || unicode.IsDigit(r) {
				return false
			}
		}
	}
	return true
}

// transliterated lets "Mueller" match "Müller", whose accent is removed.
var transliterated = strings.NewReplacer("ue", "u", "oe", "o", "ae", "a")

// nameWords returns the words of a name for comparison, without initials.
func nameWords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(model.FoldText(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if utf8.RuneCountInString(w) < 2 || w == "et" || w == "al" || w == "and" {
			continue
		}
		out = append(out, transliterated.Replace(w))
	}
	return out
}

var teamWords = []string{"team", "group", "consortium", "collaboration", "project", "initiative", "committee", "foundation", "lab", "labs", "inc", "ai", "openai", "research"}

func isTeam(s string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }), func(w string) bool { return slices.Contains(teamWords, w) })
}

func isMonth(s string) bool {
	switch s {
	case "January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December":
		return true
	}
	return false
}

// withoutMarks removes identifiers and link marks from parsed text.
func withoutMarks(s string) string {
	s = reID.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(strings.NewReplacer(string(markOpen), " ", string(markClose), " ").Replace(s)), " ")
}

var reTag = regexp.MustCompile(`</?[a-zA-Z][^<>]{0,40}>`)

// plainText removes marks, tags and emphasis.
func plainText(s string) string {
	s = strings.ReplaceAll(reTag.ReplaceAllString(withoutMarks(s), ""), "**", "")
	return strings.Join(strings.Fields(s), " ")
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
