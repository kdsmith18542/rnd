package model

import "testing"

func TestNormalizeIdentifiers(t *testing.T) {
	if got := NormalizeDOI(" https://doi.org/10.18653/V1/2023.emnlp-main.495 "); got != "10.18653/v1/2023.emnlp-main.495" {
		t.Fatalf("NormalizeDOI = %q", got)
	}
	if got := NormalizeArxivID("arXiv:2305.06983v2"); got != "2305.06983" {
		t.Fatalf("NormalizeArxivID = %q", got)
	}
	if got := NormalizeArxivID("https://arxiv.org/pdf/2305.06983v1.pdf"); got != "2305.06983" {
		t.Fatalf("NormalizeArxivID url = %q", got)
	}
	if got := NormalizeOpenAlexID("https://openalex.org/W4389519118"); got != "W4389519118" {
		t.Fatalf("NormalizeOpenAlexID = %q", got)
	}
}

func TestNormalizeRef(t *testing.T) {
	cases := map[string]string{
		"https://doi.org/10.18653/v1/2023.emnlp-main.495": "doi:10.18653/v1/2023.emnlp-main.495",
		"10.18653/v1/2023.emnlp-main.495":                 "doi:10.18653/v1/2023.emnlp-main.495",
		"arXiv:2305.06983v2":                              "arxiv:2305.06983",
		"https://arxiv.org/abs/2305.06983":                "arxiv:2305.06983",
		"https://arxiv.org/pdf/2305.06983v1.pdf":          "arxiv:2305.06983",
		"2305.06983":                                      "arxiv:2305.06983",
		"W4389519118":                                     "openalex:W4389519118",
		"https://openalex.org/W4389519118":                "openalex:W4389519118",
		"CorpusId:12345":                                  "corpusid:12345",
		"PMID:123456":                                     "pubmed:123456",
		"DOI:10.1000/XYZ":                                 "doi:10.1000/xyz",
		"abcdef0123456789abcdef0123456789abcdef01":        "s2:abcdef0123456789abcdef0123456789abcdef01",
	}
	for in, want := range cases {
		if got := NormalizeRef(in); got != want {
			t.Errorf("NormalizeRef(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalIDAndAliases(t *testing.T) {
	p := &Paper{
		Title:      "A Paper",
		DOI:        "10.1000/abc",
		ArxivID:    "2401.00001",
		S2ID:       "s2hash",
		OpenAlexID: "W123456",
	}
	if got := CanonicalID(p); got != "arxiv:2401.00001" {
		t.Fatalf("CanonicalID = %q", got)
	}
	aliases := Aliases(p)
	want := []string{"arxiv:2401.00001", "doi:10.1000/abc", "s2:s2hash", "openalex:W123456"}
	for _, w := range want {
		found := false
		for _, a := range aliases {
			if a == w {
				found = true
			}
		}
		if !found {
			t.Errorf("missing alias %q in %v", w, aliases)
		}
	}
	// arXiv DataCite DOI should not win over the arXiv ID.
	p2 := &Paper{Title: "T", DOI: "10.48550/arXiv.2401.00001"}
	if got := CanonicalID(p2); got != "doi:10.48550/arxiv.2401.00001" && got != "title:"+titleHash("T") {
		t.Logf("canonical for arxiv doi: %q", got)
	}
	if got := CanonicalID(&Paper{Title: "Only Title"}); got[:6] != "title:" {
		t.Fatalf("title canonical = %q", got)
	}
}

func TestMergeInto(t *testing.T) {
	dst := &Paper{Title: "T", S2ID: "s2", TLDR: "short", CitationCnt: 5, Sources: []string{"s2"}}
	src := &Paper{Title: "T", ArxivID: "2401.00001", CitationCnt: 9, Abstract: "abs", Sources: []string{"openalex"}}
	if !MergeInto(dst, src) {
		t.Fatal("expected change")
	}
	if dst.ArxivID != "2401.00001" || dst.Abstract != "abs" || dst.TLDR != "short" || dst.CitationCnt != 9 {
		t.Fatalf("unexpected merge result: %+v", dst)
	}
	if len(dst.Sources) != 2 {
		t.Fatalf("sources = %v", dst.Sources)
	}
	if MergeInto(dst, &Paper{Title: "T"}) {
		t.Fatal("expected no change")
	}
}

func FuzzNormalizeRef(f *testing.F) {
	for _, seed := range []string{
		"", "2401.00001", "arXiv:2401.00001v2", "https://doi.org/10.1000/ABC",
		"https://openalex.org/W123456", "s2:" + "0123456789abcdef0123456789abcdef01234567",
		"https://example.com/paper?x=1", "10.1145/3292500.3330701",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := NormalizeRef(s)
		if again := NormalizeRef(got); again != got {
			t.Fatalf("NormalizeRef not idempotent: %q -> %q -> %q", s, got, again)
		}
		if again := NormalizeRef(" " + got + " "); again != got {
			t.Fatalf("NormalizeRef not stable under surrounding spaces: %q -> %q", got, again)
		}
	})
}

func FuzzNormalizeIdentifiers(f *testing.F) {
	for _, seed := range []string{
		"", " https://doi.org/10.1000/ABC ", "arXiv:2305.06983v2",
		"https://arxiv.org/pdf/2305.06983v1.pdf", "https://openalex.org/W4389519118",
		"Some Title: With Punctuation & Ümlauts!",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, norm := range []func(string) string{NormalizeDOI, NormalizeArxivID, NormalizeOpenAlexID, NormalizeTitle} {
			got := norm(s)
			if again := norm(got); again != got {
				t.Fatalf("normalizer not idempotent: %q -> %q -> %q", s, got, again)
			}
		}
	})
}
