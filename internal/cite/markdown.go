package cite

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// block is a piece of a Markdown document that is read on its own: a paragraph,
// a list item, a table row or, in a reference section, one entry.
type block struct {
	line      int // line number of the first line
	text      string
	reference bool // belongs to a reference section
}

var (
	reFence      = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
	reHeading    = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)
	reUnderline  = regexp.MustCompile(`^ {0,3}(=+|-+)\s*$`)
	reBoldLine   = regexp.MustCompile(`^\s*(?:\*\*|__)([^*_]+)(?:\*\*|__):?\s*$`)
	reListMarker = regexp.MustCompile(`^(\s*)(?:[-*+]|\d{1,4}[.)]|\[\^?[\w-]{1,20}\]:?)\s+`)
	reComment    = regexp.MustCompile(`(?s)<!--.*?-->`)
)

var referenceHeadings = map[string]bool{
	"reference": true, "reference list": true, "works cited": true, "cited works": true, "literature": true, "literature cited": true,
	"sources": true, "citations": true, "papers cited": true, "cited papers": true,
	"further reading": true, "reading list": true,
}

func isReferenceHeading(title string) bool {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) })
	return referenceHeadings[strings.Join(words, " ")] || len(words) > 0 && (words[0] == "references" || words[0] == "bibliography")
}

// blankKeepingLines replaces text with spaces so that line numbers stay right.
func blankKeepingLines(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		return ' '
	}, s)
}

// splitBlocks divides a document into blocks. Code blocks and comments are left
// out.
func splitBlocks(content string) []block {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' {
			return ' ' // parseBlock marks text with control characters
		}
		return r
	}, content)
	lines := strings.Split(content, "\n")

	// Fenced code first, since a comment inside it is not a comment.
	fence := ""
	for i, l := range lines {
		bare := strings.TrimLeft(l, "> \t")
		m := reFence.FindStringSubmatch(bare)
		switch {
		case fence == "" && m != nil && !(m[1][0] == '`' && strings.Contains(m[2], "`")):
			fence, lines[i] = m[1], ""
		case fence != "":
			if m != nil && strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			}
			lines[i] = ""
		}
	}
	lines = strings.Split(reComment.ReplaceAllStringFunc(strings.Join(lines, "\n"), blankKeepingLines), "\n")

	var out []block
	var cur []string
	start, curIndent := 0, -1 // curIndent is the marker's indentation inside a list item
	refLevel := 0             // heading level of the open reference section, 7 for a bold line
	afterBlank, inList := true, false
	flush := func() {
		if text := strings.Join(cur, "\n"); strings.TrimSpace(text) != "" {
			out = append(out, block{line: start + 1, text: text, reference: refLevel > 0})
		}
		cur, curIndent = nil, -1
	}
	heading := func(level int, title string) {
		flush()
		if refLevel > 0 && level <= refLevel {
			refLevel = 0
		}
		if refLevel == 0 && isReferenceHeading(title) {
			refLevel = level
		}
	}
	for i, l := range lines {
		for strings.HasPrefix(strings.TrimLeft(l, " "), ">") {
			l = strings.TrimPrefix(strings.TrimLeft(l, " "), ">")
			l = strings.TrimPrefix(l, " ")
		}
		l = strings.ReplaceAll(l, "\t", "    ")
		trimmed := strings.TrimSpace(l)
		indent := len(l) - len(strings.TrimLeft(l, " "))
		if trimmed == "" {
			afterBlank = true
			continue
		}
		wasBlank := afterBlank
		afterBlank = false
		if m := reHeading.FindStringSubmatch(l); m != nil {
			heading(len(m[1]), m[2])
			inList = false
			// The heading itself can name a paper.
			cur, start = []string{m[2]}, i
			wasRef := refLevel
			refLevel = 0
			flush()
			refLevel = wasRef
			continue
		}
		if m := reUnderline.FindStringSubmatch(l); m != nil && !wasBlank && len(cur) == 1 && curIndent < 0 {
			level := 1
			if m[1][0] == '-' {
				level = 2
			}
			title := cur[0]
			cur = nil
			heading(level, title)
			continue
		}
		if m := reBoldLine.FindStringSubmatch(l); m != nil && (refLevel == 0 || refLevel == 7) && isReferenceHeading(m[1]) {
			heading(7, m[1])
			continue
		}
		if m := reListMarker.FindStringSubmatch(l); m != nil && (indent < 4 || inList) {
			if refLevel > 0 && curIndent >= 0 && indent > curIndent+1 {
				cur = append(cur, l) // details of a reference entry
				continue
			}
			flush()
			inList = true
			cur, start, curIndent = []string{l}, i, indent
			continue
		}
		if strings.HasPrefix(trimmed, "|") {
			flush()
			cur, start = []string{l}, i
			flush()
			continue
		}
		if wasBlank {
			if curIndent >= 0 && indent > curIndent+1 {
				cur = append(cur, l)
				continue
			}
			flush()
			if indent < 2 {
				inList = false
			}
			if indent >= 4 && !inList {
				lines[i] = "" // indented code
				afterBlank = true
				continue
			}
		}
		if len(cur) == 0 {
			start = i
		}
		cur = append(cur, l)
	}
	flush()
	return splitReferenceLines(out)
}

// splitReferenceLines separates reference entries that are written one per line
// without list markers or blank lines between them.
func splitReferenceLines(blocks []block) []block {
	var out []block
	for _, b := range blocks {
		lines := strings.Split(b.text, "\n")
		split := b.reference && len(lines) > 1 && !reListMarker.MatchString(lines[0])
		for _, l := range lines {
			if !split {
				break
			}
			split = false
			for _, id := range findIdentifiers(l) {
				split = split || len(id.refs) > 0
			}
		}
		if !split {
			out = append(out, b)
			continue
		}
		for i, l := range lines {
			out = append(out, block{line: b.line + i, text: l, reference: true})
		}
	}
	return out
}

// Marks that parseBlock leaves in the text it returns.
const (
	markID    = '\x01' // around the index of an identifier
	markOpen  = '\x02' // before the label of a link
	markClose = '\x03' // after it
)

// mention is an identifier within a block.
type mention struct {
	identifier
	line int
}

// parsedBlock is a block whose links and identifiers have been taken apart.
type parsedBlock struct {
	block
	flat    string    // one line of text with marks in place of identifiers
	ids     []mention // in order
	webLink bool      // has a link that does not name a paper
}

var (
	reLink    = regexp.MustCompile(`!?\[((?:[^\[\]\\]|\\.|\[[^\[\]]*\])*)\]\(\s*<?((?:[^\s()<>]|\([^\s()]*\))*)>?(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	reIDTag   = regexp.MustCompile(`<[^<>\x01]*((?:\x01\d+\x01)+)[^<>]*>`)
	reEtAl    = regexp.MustCompile(`[*_]+(et al\.?)[*_]+`)
	reHTMLTag = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
)

func parseBlock(b block) parsedBlock {
	p := parsedBlock{block: b}
	var out strings.Builder
	counted, line := 0, b.line
	// add keeps an identifier found at an offset of the block.
	add := func(id identifier, offset int) {
		if len(id.refs) == 0 {
			p.webLink = true
			return
		}
		line += strings.Count(b.text[counted:offset], "\n")
		counted = offset
		out.WriteString(string(markID) + strconv.Itoa(len(p.ids)) + string(markID))
		p.ids = append(p.ids, mention{identifier: id, line: line})
	}
	text := func(from, to int) {
		piece, at := b.text[from:to], 0
		for _, id := range findIdentifiers(piece) {
			out.WriteString(piece[at:id.start])
			add(id, from+id.start)
			at = id.end
		}
		out.WriteString(piece[at:])
	}
	at := 0
	for _, m := range reLink.FindAllStringSubmatchIndex(b.text, -1) {
		text(at, m[0])
		out.WriteRune(markOpen)
		text(m[2], m[3])
		out.WriteRune(markClose)
		for _, id := range findIdentifiers(b.text[m[4]:m[5]]) {
			add(id, m[4]+id.start)
		}
		at = m[1]
	}
	text(at, len(b.text))

	flat := reIDTag.ReplaceAllString(out.String(), "$1")
	flat = reHTMLTag.ReplaceAllString(flat, "")
	flat = reEtAl.ReplaceAllString(flat, "$1")
	p.flat = strings.Join(strings.Fields(strings.ReplaceAll(flat, "`", "")), " ")
	return p
}
