package source

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitMarkdown(t *testing.T) {
	text := "intro\n\n# A\n\nfirst\n\nsecond\n\n## B ##\n\n```sh\n# not a heading\n\necho\n```\n\n### Empty\n\n## C\n| a | b |\n|---|---|\n| 1 | 2 |\n"
	var got []string
	for _, p := range splitText("x.md", text) {
		got = append(got, fmt.Sprintf("[%s] %d-%d %q", p.Heading, p.LineStart, p.LineEnd, p.Text))
	}
	want := []string{
		`[] 1-1 "intro"`,
		`[A] 5-7 "first\n\nsecond"`,
		`[A > B] 11-15 "` + "```sh\\n# not a heading\\n\\necho\\n```" + `"`,
		`[A > B > Empty] 17-17 "Empty"`,
		`[A > C] 20-22 "| a | b |\n|---|---|\n| 1 | 2 |"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if p := splitText("x.txt", "# comment\n\nbody"); len(p) != 1 || p[0].Heading != "" {
		t.Errorf("plain text treated as Markdown: %+v", p)
	}
}

// Every word must be indexed once, on the lines it came from.
func TestSplitKeepsAllTextAndLines(t *testing.T) {
	var b strings.Builder
	word := 0
	add := func(n int) {
		for range n {
			fmt.Fprintf(&b, "w%dé ", word)
			word++
		}
	}
	for i := range 40 {
		if i%9 == 0 {
			fmt.Fprintf(&b, "\n## Section %d\n\n", i)
		}
		switch i % 4 {
		case 0, 1: // paragraph
			add(60)
			b.WriteString("\n\n")
		case 2: // long table
			for range 30 {
				b.WriteString("| ")
				add(20)
				b.WriteString("|\n")
			}
			b.WriteString("\n\n\n")
		case 3: // one huge line
			add(900)
			b.WriteString("\n")
		}
	}
	lines := strings.Split(b.String(), "\n")
	next := 0
	for _, p := range splitText("x.md", b.String()) {
		if len(p.Text) > maxPassage+1 || !utf8.ValidString(p.Text) {
			t.Fatalf("passage of %d bytes, valid %v", len(p.Text), utf8.ValidString(p.Text))
		}
		source := strings.Join(lines[p.LineStart-1:p.LineEnd], "\n")
		for _, w := range strings.Fields(p.Text) {
			if w == "|" {
				continue
			}
			if w != fmt.Sprintf("w%dé", next) {
				t.Fatalf("got %s, want word %d", w, next)
			}
			if !strings.Contains(source, w) {
				t.Fatalf("%s is not on lines %d-%d", w, p.LineStart, p.LineEnd)
			}
			next++
		}
	}
	if next != word {
		t.Errorf("indexed %d of %d words", next, word)
	}
}

func TestSplitLongWithoutSpaces(t *testing.T) {
	s := strings.Repeat("é", 5000)
	parts := splitLong(s, 999)
	if strings.Join(parts, "") != s {
		t.Error("text changed")
	}
	for _, p := range parts {
		if len(p) > 999 || !utf8.ValidString(p) {
			t.Fatalf("bad part: %d bytes", len(p))
		}
	}
}
