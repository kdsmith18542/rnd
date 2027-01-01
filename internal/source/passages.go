package source

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
)

// splitterVersion changes whenever the code below would split the same file
// differently, so that existing indexes are rebuilt.
const splitterVersion = 1

// Passages aim for about 500 tokens, at roughly four bytes each. Blocks such as
// tables and code are kept whole up to maxPassage.
const (
	targetPassage = 2000
	maxPassage    = 4000
)

// splitText cuts a text file into passages with line numbers. Markdown is cut
// at headings first, then between paragraphs.
func splitText(name, text string) []model.Passage {
	markdown := false
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		markdown = true
	}
	var (
		out      []model.Passage
		headings []string // by level, "" for levels skipped
		cur      []string // lines of the passage being built
		curStart int
		curSize  int
		block    []string // lines of the current paragraph, table or code block
		blkStart int
		fence    string
		// A heading waits here until text or a deeper heading follows it.
		bareHeading int
	)
	headingPath := func() string {
		var parts []string
		for _, h := range headings {
			if h != "" {
				parts = append(parts, h)
			}
		}
		return strings.Join(parts, " > ")
	}
	emit := func() {
		if len(cur) > 0 {
			out = append(out, model.Passage{Heading: headingPath(), Text: strings.Join(cur, "\n"), LineStart: curStart, LineEnd: curStart + len(cur) - 1})
		}
		cur, curSize = nil, 0
	}
	endBlock := func() {
		if len(block) == 0 {
			return
		}
		size := 0
		for _, l := range block {
			size += len(l) + 1
		}
		if curSize > 0 && curSize+size > targetPassage {
			emit()
		}
		if len(cur) == 0 {
			curStart = blkStart
		}
		for len(cur) < blkStart-curStart { // blank lines between blocks
			cur = append(cur, "")
		}
		for i, l := range block {
			if curSize > 0 && curSize+len(l) > maxPassage {
				emit()
				curStart = blkStart + i
			}
			if len(l) > maxPassage { // a single huge line
				parts := splitLong(l, maxPassage)
				for _, part := range parts[:len(parts)-1] {
					out = append(out, model.Passage{Heading: headingPath(), Text: part, LineStart: blkStart + i, LineEnd: blkStart + i})
				}
				l = parts[len(parts)-1]
			}
			cur = append(cur, l)
			curSize += len(l) + 1
		}
		block = nil
	}
	endSection := func(nextLevel int) {
		endBlock()
		emit()
		if bareHeading > 0 && nextLevel <= len(headings) {
			// Nothing was written under it, so the heading itself is the text.
			out = append(out, model.Passage{Heading: headingPath(), Text: headings[len(headings)-1], LineStart: bareHeading, LineEnd: bareHeading})
		}
		bareHeading = 0
	}
	for i, line := range strings.Split(text, "\n") {
		n := i + 1
		trimmed := strings.TrimSpace(line)
		if markdown {
			if fence != "" {
				block = append(block, line)
				if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
					fence = ""
					endBlock()
				}
				continue
			}
			if f := fenceOf(trimmed); f != "" {
				endBlock()
				fence, block, blkStart, bareHeading = f, []string{line}, n, 0
				continue
			}
			if level, title := headingOf(line); level > 0 {
				endSection(level)
				for len(headings) < level {
					headings = append(headings, "")
				}
				headings = headings[:level]
				headings[level-1] = title
				bareHeading = n
				continue
			}
		}
		if trimmed == "" {
			endBlock()
			continue
		}
		if len(block) == 0 {
			blkStart = n
		}
		bareHeading = 0
		block = append(block, line)
	}
	endSection(0)
	return out
}

// fenceOf returns the opening marker of a fenced code block, or "".
func fenceOf(trimmed string) string {
	for _, c := range []string{"`", "~"} {
		if n := len(trimmed) - len(strings.TrimLeft(trimmed, c)); n >= 3 && !(c == "`" && strings.Contains(trimmed[n:], "`")) {
			return trimmed[:n]
		}
	}
	return ""
}

// headingOf parses an ATX heading ("## Title"); level 0 means it is not one.
func headingOf(line string) (int, string) {
	rest := strings.TrimLeft(line, " ")
	if len(line)-len(rest) > 3 {
		return 0, "" // indented code
	}
	title := strings.TrimLeft(rest, "#")
	level := len(rest) - len(title)
	if level == 0 || level > 6 || title != "" && title[0] != ' ' && title[0] != '\t' {
		return 0, ""
	}
	title = strings.TrimSpace(title)
	if t := strings.TrimRight(title, "#"); t == "" || strings.HasSuffix(t, " ") {
		title = strings.TrimSpace(t) // closing #s
	}
	if title == "" {
		return 0, ""
	}
	return level, title
}

// splitLong cuts s into pieces of at most size bytes, at a space if possible
// and never inside a character.
func splitLong(s string, size int) []string {
	var out []string
	for len(s) > size {
		cut := strings.LastIndexByte(s[:size], ' ')
		if cut < size/2 {
			cut = size
			for cut > 0 && !utf8.RuneStart(s[cut]) {
				cut--
			}
		}
		out = append(out, strings.TrimSpace(s[:cut]))
		s = strings.TrimSpace(s[cut:])
	}
	return append(out, s)
}

// splitPages cuts extracted PDF text into passages that never cross a page.
func splitPages(text string) []model.Passage {
	var out []model.Passage
	for i, page := range strings.Split(text, "\f") {
		cur := ""
		emit := func() {
			if cur != "" {
				out = append(out, model.Passage{Text: cur, Page: i + 1})
			}
			cur = ""
		}
		for _, para := range research.SplitParagraphs(page) {
			for _, part := range splitLong(strings.Join(strings.Fields(para), " "), maxPassage) {
				if cur != "" && len(cur)+len(part) > targetPassage {
					emit()
				}
				if cur != "" {
					cur += "\n\n"
				}
				cur += part
			}
		}
		emit()
	}
	return out
}
