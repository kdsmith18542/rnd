package cite

import (
	"strings"
	"testing"

	"github.com/kdsmith18542/rnd/internal/model"
)

func samplePaper() *model.Paper {
	return &model.Paper{
		Title:    "Fast Inference from Transformers via Speculative Decoding",
		Year:     2023,
		Venue:    "ICML",
		Authors:  []model.Author{{Name: "Yaniv Leviathan"}, {Name: "Matan Kalman"}},
		DOI:      "10.5555/example.1",
		ArxivID:  "2211.17192",
		URL:      "https://example.org/paper",
		Abstract: "We accelerate decoding.\nWith exact verification.",
		Fields:   []string{"Computer Science"},
	}
}

func TestKeys(t *testing.T) {
	p := samplePaper()
	if got := BaseKey(p); got != "leviathan2023fast" {
		t.Fatalf("BaseKey = %q", got)
	}
	noAuthor := &model.Paper{Title: "The", Year: 0}
	if got := BaseKey(noAuthor); got != "anonndpaper" {
		t.Fatalf("BaseKey fallback = %q", got)
	}
	a := &model.Paper{Title: "Speculative Decoding", Year: 2024, Authors: []model.Author{{Name: "Ada Lovelace"}}}
	b := &model.Paper{Title: "Speculative Sampling", Year: 2024, Authors: []model.Author{{Name: "Bob Lovelace"}}}
	c := &model.Paper{Title: "Speculative Notes", Year: 2024, Authors: []model.Author{{Name: "Cid Lovelace"}}}
	keys := Keys([]*model.Paper{a, b, c})
	want := []string{"lovelace2024speculative", "lovelace2024speculativea", "lovelace2024speculativeb"}
	for i := range want {
		if keys[i] != want[i] {
			t.Errorf("key %d = %q, want %q", i, keys[i], want[i])
		}
	}
}

func TestExportBibTeX(t *testing.T) {
	p := samplePaper()
	out := ExportBibTeX([]*model.Paper{p})
	for _, want := range []string{
		"@article{leviathan2023fast,",
		"author = {Yaniv Leviathan and Matan Kalman}",
		"title = {Fast Inference from Transformers via Speculative Decoding}",
		"year = {2023}",
		"journal = {ICML}",
		"doi = {10.5555/example.1}",
		"eprint = {2211.17192}",
		"archivePrefix = {arXiv}",
		"url = {https://example.org/paper}",
		"abstract = {We accelerate decoding. With exact verification.}",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("BibTeX missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "@") != 1 {
		t.Errorf("expected one entry:\n%s", out)
	}
	// Escaping of BibTeX special characters and URL fallback.
	weird := &model.Paper{Title: "50% Faster & {Cheap}_Models #1 $x$ ~ ^ \\", Authors: []model.Author{{Name: "A. Author"}}, DOI: "10.1/abc"}
	out = ExportBibTeX([]*model.Paper{weird})
	if !strings.Contains(out, `title = {50\% Faster \& \{Cheap\}\_Models \#1 \$x\$ \textasciitilde{} \textasciicircum{} \textbackslash{}}`) {
		t.Errorf("escaping wrong:\n%s", out)
	}
	if !strings.Contains(out, "url = {https://doi.org/10.1/abc}") {
		t.Errorf("URL fallback missing:\n%s", out)
	}
	if !strings.Contains(out, "@misc{") {
		t.Errorf("paper without venue should be @misc:\n%s", out)
	}
}

func TestExportRIS(t *testing.T) {
	out := ExportRIS([]*model.Paper{samplePaper()})
	for _, want := range []string{
		"TY  - JOUR\n",
		"TI  - Fast Inference from Transformers via Speculative Decoding\n",
		"AU  - Yaniv Leviathan\n",
		"AU  - Matan Kalman\n",
		"PY  - 2023\n",
		"JO  - ICML\n",
		"DO  - 10.5555/example.1\n",
		"UR  - https://example.org/paper\n",
		"KW  - Computer Science\n",
		"ER  - \n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("RIS missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "AB  - We accelerate decoding.\n") {
		t.Errorf("RIS abstract should be collapsed to one line:\n%s", out)
	}
	if !strings.Contains(out, "AB  - We accelerate decoding. With exact verification.\n") {
		t.Errorf("RIS abstract missing:\n%s", out)
	}
	// A bare preprint uses GEN and falls back to an arXiv URL.
	pre := &model.Paper{Title: "Preprint", ArxivID: "2401.00001"}
	out = ExportRIS([]*model.Paper{pre})
	if !strings.Contains(out, "TY  - GEN\n") || !strings.Contains(out, "UR  - https://arxiv.org/abs/2401.00001\n") {
		t.Errorf("preprint RIS wrong:\n%s", out)
	}
	multi := ExportRIS([]*model.Paper{samplePaper(), pre})
	if strings.Count(multi, "ER  - ") != 2 {
		t.Errorf("expected two records:\n%s", multi)
	}
}

func TestFirstAuthorYear(t *testing.T) {
	if got := FirstAuthorYear(samplePaper()); got != "Leviathan et al., 2023" {
		t.Errorf("FirstAuthorYear = %q", got)
	}
	solo := &model.Paper{Year: 2020, Authors: []model.Author{{Name: "Ada Lovelace"}}}
	if got := FirstAuthorYear(solo); got != "Lovelace, 2020" {
		t.Errorf("solo = %q", got)
	}
	if got := FirstAuthorYear(&model.Paper{Year: 2020}); got != "2020" {
		t.Errorf("year only = %q", got)
	}
}

func TestBibTeXBracesAlwaysPairUp(t *testing.T) {
	out := ExportBibTeX([]*model.Paper{{
		Title: "An open } brace {{", Abstract: "}{", Venue: "V{", Authors: []model.Author{{Name: "A }"}},
		URL: `https://example.org/a}b{\c?x=1%20_~`, DOI: "10.1/a}b", ArxivID: "1}",
	}})
	if !balancedBraces(out) {
		t.Errorf("braces do not pair up:\n%s", out)
	}
	for _, want := range []string{
		`title = {An open \textbraceright{} brace \textbraceleft{}\textbraceleft{}}`,
		`url = {https://example.org/a%7Db%7B%5Cc?x=1%20_~}`,
		`doi = {10.1/a%7Db}`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}
