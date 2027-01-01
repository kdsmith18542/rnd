package cite

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

func authors(names ...string) []model.Author {
	var out []model.Author
	for _, n := range names {
		out = append(out, model.Author{Name: n})
	}
	return out
}

var (
	attention = &model.Paper{ID: "arxiv:1706.03762", ArxivID: "1706.03762", Title: "Attention Is All You Need", Year: 2017, Venue: "Neural Information Processing Systems",
		Authors: authors("Ashish Vaswani", "Noam Shazeer", "Niki Parmar")}
	speculative = &model.Paper{ID: "arxiv:2211.17192", ArxivID: "2211.17192", DOI: "10.48550/arXiv.2211.17192", Title: "Fast Inference from Transformers via Speculative Decoding", Year: 2022,
		Authors: authors("Yaniv Leviathan", "Matan Kalman", "Yossi Matias")}
	lancet = &model.Paper{ID: "doi:10.1016/s0140-6736(05)67489-4", DOI: "10.1016/S0140-6736(05)67489-4", Title: "Effect of Screening on Heart Disease", Year: 2005,
		Authors: authors("Jürgen Müller", "B. Jones")}
	// Seen in a search but not saved.
	bert = &model.Paper{ID: "arxiv:1810.04805", ArxivID: "1810.04805", DOI: "10.18653/v1/N19-1423", OpenAlexID: "W2896457183", CorpusID: "52967399",
		S2ID: "df2b0e26d0599ce3e70df8a9da02e51594e0e992", Title: "BERT: Pre-training of Deep Bidirectional Transformers for Language Understanding", Year: 2019,
		Authors: authors("Jacob Devlin", "Ming-Wei Chang")}
)

func checkText(t *testing.T, content string) *Report {
	t.Helper()
	known := map[string]*model.Paper{}
	for _, p := range []*model.Paper{attention, speculative, lancet, bert} {
		for _, a := range model.Aliases(p) {
			known[a] = p
		}
	}
	r, err := check(content, []*model.Paper{attention, speculative, lancet}, func(ref string) (*model.Paper, error) { return known[ref], nil })
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// describe renders a report compactly for comparison.
func describe(r *Report) []string {
	out := []string{}
	for _, p := range r.Papers {
		out = append(out, p.Ref+" "+p.Status)
		for _, d := range p.Differences {
			out = append(out, fmt.Sprintf("  %s: %s", d.Field, d.Written))
		}
	}
	for _, u := range r.Unmatched {
		out = append(out, "unmatched "+u.Text)
	}
	return out
}

func TestCheckIdentifiers(t *testing.T) {
	const a, s, l, b = "arxiv:1706.03762", "arxiv:2211.17192", "doi:10.1016/s0140-6736(05)67489-4", "arxiv:1810.04805"
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"As shown in arXiv:1706.03762v5.", []string{a + " saved"}},
		{"See <https://arxiv.org/pdf/1706.03762v7.pdf>, and arxiv.org/abs/1706.03762.", []string{a + " saved"}},
		{"See https://arxiv.org/html/1706.03762v7#S3 and `arxiv:1706.03762`.", []string{a + " saved"}},
		{"[arXiv:1706.03762](https://arxiv.org/abs/1706.03762)", []string{a + " saved"}},
		{"(arXiv preprint arXiv:1706.03762)", []string{a + " saved"}},
		{"arXiv ID: 1706.03762", []string{a + " saved"}},
		{"https://doi.org/10.48550/arXiv.2211.17192", []string{s + " saved"}},
		{"doi:10.48550/arXiv.1706.03762v2", []string{a + " saved"}},
		{"(doi:10.1016/S0140-6736(05)67489-4).", []string{l + " saved"}},
		{"DOI 10.1016/S0140-6736(05)67489-4; more", []string{l + " saved"}},
		{"[Heart](https://doi.org/10.1016/S0140-6736%2805%2967489-4)", []string{l + " saved"}},
		{"[10.1016/S0140-6736(05)67489-4](https://doi.org/10.1016/S0140-6736(05)67489-4),", []string{l + " saved"}},
		{"**10.1016/S0140-6736(05)67489-4**.", []string{l + " saved"}},
		{"https://aclanthology.org/doi/full/10.18653/v1/N19-1423/pdf?download=true", []string{"doi:10.18653/v1/n19-1423 not_saved"}},
		{"arXiv:1810.04805", []string{b + " not_saved"}},
		{"https://openalex.org/works/W2896457183", []string{"openalex:W2896457183 not_saved"}},
		{"https://www.semanticscholar.org/paper/BERT%3A-Devlin/df2b0e26d0599ce3e70df8a9da02e51594e0e992", []string{"s2:df2b0e26d0599ce3e70df8a9da02e51594e0e992 not_saved"}},
		{"CorpusID:52967399", []string{"corpusid:52967399 not_saved"}},
		{"10.5555/one,10.5555/two and 10.5555/three\\_x", []string{"doi:10.5555/one unknown", "doi:10.5555/two unknown", "doi:10.5555/three_x unknown"}},
		{"10.1002/(SICI)1097-0258(19980815/30)17:15/16<1661::AID-SIM968>3.0.CO;2-2.", []string{"doi:10.1002/(sici)1097-0258(19980815/30)17:15/16<1661::aid-sim968>3.0.co;2-2 unknown"}},
		{"PMID: 12345678 and arXiv:2499.99999", []string{"pubmed:12345678 unknown", "arxiv:2499.99999 unknown"}},
		{"math/0309136 alone is not recognised, arXiv:math.GT/0309136 is", []string{"arxiv:math.gt/0309136 unknown"}},
		{"<a href=\"https://arxiv.org/abs/1706.03762\">paper</a>", []string{a + " saved"}},
		// Not papers.
		{"https://github.com/kdsmith18542/rnd/pull/14, issue #12, version 10.1/2 and 2211.17192", []string{}},
		{"```\narXiv:2499.99999\n```\n\n~~~text\ndoi:10.5555/x\n~~~\n\n    arXiv:2499.99998\n\n<!-- arXiv:2499.99997 -->", []string{}},
		{"(cite papers by ID and title)", []string{}},
	} {
		if got := describe(checkText(t, tc.text)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q\n got %q\nwant %q", tc.text, got, tc.want)
		}
	}
}

func TestCheckDetails(t *testing.T) {
	const a, s, l, b = "arxiv:1706.03762", "arxiv:2211.17192", "doi:10.1016/s0140-6736(05)67489-4", "arxiv:1810.04805"
	ok := []string{a + " saved"}
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		// Correct citations.
		{"inline", `"Attention Is All You Need" (Vaswani et al., 2017, arXiv:1706.03762) is`, ok},
		{"inline italic", "*Attention Is All You Need* (Vaswani *et al.*, 2017, arXiv:1706.03762)", ok},
		{"narrative", "Vaswani et al. (2017, arXiv:1706.03762) show", ok},
		{"second author", "(Shazeer and Parmar, 2017, arXiv:1706.03762)", ok},
		{"several", "(Vaswani et al., 2017, arXiv:1706.03762; Leviathan et al., 2023, arXiv:2211.17192)", []string{a + " saved", s + " saved"}},
		{"published later", "(Leviathan et al., 2023, arXiv:2211.17192)", []string{s + " saved"}},
		{"accents", "(Mueller et al., 2005, doi:10.1016/S0140-6736(05)67489-4) and (Müller & Jones, 2005)", []string{l + " saved"}},
		{"short title", "## References\n- BERT. Devlin et al. NAACL 2019. arXiv:1810.04805", []string{b + " not_saved"}},
		{"entry", "## References\n\n1. Attention Is All You Need. Ashish Vaswani, Noam Shazeer. NeurIPS, 2017. arXiv:1706.03762. https://arxiv.org/abs/1706.03762", ok},
		{"APA entry", "# 7. References\nVaswani, A., Shazeer, N., & Parmar, N. (2017). Attention is all you need. *Advances in Neural Information Processing Systems*, 30, 5998–6008. https://arxiv.org/abs/1706.03762", ok},
		{"entry with details", "**References**\n\n- **Attention Is All You Need**\n  - Authors: Vaswani et al.\n  - Year: 2017\n\n  arXiv:1706.03762", ok},
		{"table", "## Sources\n| Title | Authors | Year | ID |\n|---|---|---|---|\n| Attention Is All You Need | Vaswani et al. | 2017 | arXiv:1706.03762 |", ok},
		{"entry without title", "## References\n- Vaswani et al., 2017. Advances in Neural Information Processing Systems. arXiv:1706.03762", ok},
		{"entry with remark", "## References\n- arXiv:1706.03762 — the foundation that current language models build on", ok},
		// Not clear enough to report.
		{"quotation", `"We find no improvement over recurrent baselines" (Vaswani et al., 2017, arXiv:1706.03762)`, ok},
		{"quotation with page", `"Scaled Dot Product Kernels" (Vaswani et al., 2017, p. 4, arXiv:1706.03762)`, ok},
		{"emphasis", "This is **very important for us** (arXiv:1706.03762)", ok},
		{"label", "[the original paper on sequence models](https://arxiv.org/abs/1706.03762)", ok},
		{"extension", "(Smith et al., 2024, which extends arXiv:1706.03762)", []string{a + " saved", "unmatched Smith et al., 2024"}},
		{"team", "(Gemini Team et al., 2017, arXiv:1706.03762)", ok},
		{"translated title", "## References\n- «Внимание — это всё, что вам нужно». 2017. arXiv:1706.03762", ok},
		{"two papers in one entry", "## References\n- Decoding Methods Compared Here: arXiv:1706.03762, arXiv:2211.17192", []string{a + " saved", s + " saved"}},
		// Wrong details on a real identifier.
		{"inline wrong title", `"Efficient Graph Neural Networks" (Vaswani et al., 2017, arXiv:1706.03762)`, []string{a + " saved", "  title: Efficient Graph Neural Networks"}},
		{"linked wrong title", "[Efficient Graph Neural Networks](https://arxiv.org/abs/1706.03762)", []string{a + " saved", "  title: Efficient Graph Neural Networks"}},
		{"inline wrong author", "(Smith et al., 2017, arXiv:1706.03762)", []string{a + " saved", "  author: Smith et al."}},
		{"narrative wrong author", "Smith and Brown (2017, arXiv:1706.03762)", []string{a + " saved", "  author: Smith and Brown"}},
		{"wrong year", "(Vaswani et al., 2023, arXiv:1706.03762)", []string{a + " saved", "  year: 2023"}},
		{"entry all wrong", "## References\n- Smith, J., & Doe, A. (2024). Graph learning with sparse kernels. *Nature*. arXiv:1706.03762",
			[]string{a + " saved", "  title: Graph learning with sparse kernels", "  author: Smith, J.", "  year: 2024"}},
		{"entry wrong title", "## References\n- Graph Learning With Sparse Kernels. Vaswani et al. 2017. arXiv:1706.03762", []string{a + " saved", "  title: Graph Learning With Sparse Kernels"}},
		{"wrong title, not saved", "### Bibliography\n[1] \"Graph learning with sparse kernels\", Devlin et al., 2019, arXiv:1810.04805", []string{b + " not_saved", "  title: Graph learning with sparse kernels"}},
		{"full names", "## References\n- Attention Is All You Need. Ada Lovelace, Alan Turing. 2017. arXiv:1706.03762", []string{a + " saved", "  author: Ada Lovelace, Alan Turing"}},
		{"identifier after a semicolon", "(Smith et al., 2017; arXiv:1706.03762)", []string{a + " saved", "  author: Smith et al."}},
		{"comparison table", "| Method | Paper | Speed | ID |\n|---|---|---|---|\n| Draft Model Token Trees | Smith et al. (2017) | 2x | arXiv:1706.03762 |\n| Draft Model Token Trees | 2017 | 3x | arXiv:2211.17192 |",
			[]string{a + " saved", "  author: Smith et al.", s + " saved"}},
		// Without an identifier.
		{"author and year", "As in (Vaswani et al., 2017) and Leviathan et al. (2023), unlike (Nobody et al., 2021) or Nobody et al. (2021).", []string{"unmatched Nobody et al., 2021"}},
		{"two names", "(Devlin & Chang, 2019); released (May and June 2020)", []string{"unmatched Devlin & Chang, 2019"}},
		{"defined in references", "(Nobody et al., 2021)\n\n## References\n- Nobody, A. (2021). Some Web Page About Things. https://example.com/x", []string{}},
		{"defined by unknown identifier", "(Nobody et al., 2021)\n\n## References\n- Nobody, A. (2021). Things. arXiv:2101.99999", []string{"arxiv:2101.99999 unknown"}},
		{"entry without identifier", "## References\n- Nobody, A. (2021). Invented Results on Graph Kernels. Journal of Things.\n- Vaswani et al. (2017). Attention is all you need.\n\n## Appendix\n- Released in 2021 with many new useful features",
			[]string{"unmatched Nobody, A. (2021). Invented Results on Graph Kernels. Journal of Things."}},
	} {
		if got := describe(checkText(t, tc.text)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %q\n got %q\nwant %q", tc.name, tc.text, got, tc.want)
		}
	}
}

func TestCheckReport(t *testing.T) {
	r := checkText(t, "# Notes\r\n\r\nSaved: arXiv:1706.03762\r\nand again\narXiv:1706.03762.\n\nSeen: arXiv:1810.04805\n\nInvented: arXiv:2499.99999\n\n"+
		"(Smith et al., 2022, arXiv:2211.17192)\n\n(Nobody et al., 2021)\n\n(Vaswani et al., 2017)\n\n(Nobody et al., 2021)\n")
	want := Summary{Papers: 4, Saved: 2, NotSaved: 1, Unknown: 1, Differs: 1, Unmatched: 1}
	if r.Summary != want || r.Issues() != 4 || r.Matched != 1 {
		t.Fatalf("summary = %+v, issues = %d, matched = %d", r.Summary, r.Issues(), r.Matched)
	}
	var refs []string
	for _, p := range r.Papers {
		refs = append(refs, p.Ref)
	}
	if !slices.Equal(refs, []string{"arxiv:2211.17192", "arxiv:2499.99999", "arxiv:1810.04805", "arxiv:1706.03762"}) {
		t.Errorf("order = %v", refs)
	}
	if got := r.Papers[3].Lines; !slices.Equal(got, []int{3, 5}) {
		t.Errorf("lines = %v", got)
	}
	if d := r.Papers[0].Differences[0]; d.Line != 11 || d.Recorded != "Yaniv Leviathan, Matan Kalman, Yossi Matias" {
		t.Errorf("difference = %+v", d)
	}
	if got := r.Unmatched[0].Lines; !slices.Equal(got, []int{13, 17}) {
		t.Errorf("unmatched lines = %v", got)
	}
	if r := checkText(t, ""); r.Papers == nil || r.Unmatched == nil || r.Issues() != 0 {
		t.Errorf("empty report = %+v", r)
	}
}

// Every save checks the document, so the time must not grow out of hand with its size.
func TestCheckLargeDocument(t *testing.T) {
	for _, unit := range []string{
		"(Nobody et al., 2021, arXiv:2499.%05d) ", "(((([[[ \"Title Of \" ", "- (Name%05d et al., 2021)\n",
		"## References\n- Nobody%05d, A. (2021). Title. doi:10.5555/%[1]d\n", "[a](b) ** __ <a ", "10.5555/", "````\n", "https://x.org/10.5555/((((",
	} {
		var b strings.Builder
		for i := 0; b.Len() < 100_000; i++ {
			if strings.Contains(unit, "%") {
				fmt.Fprintf(&b, unit, i)
			} else {
				b.WriteString(unit)
			}
		}
		start := time.Now()
		checkText(t, b.String())
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%q took %v", unit, d)
		} else {
			t.Logf("%q took %v", unit, d)
		}
	}
}

// Correct citations of real papers must not be reported in any common format,
// and the same citations with another paper's identifier should be.
func TestCheckCommonFormats(t *testing.T) {
	papers := []*model.Paper{
		attention, speculative, bert,
		{ArxivID: "1412.6980", Title: "Adam: A Method for Stochastic Optimization", Year: 2014, Authors: authors("Diederik P. Kingma", "Jimmy Ba")},
		{ArxivID: "1406.2661", Title: "Generative Adversarial Nets", Year: 2014, Venue: "Neural Information Processing Systems", Authors: authors("Ian J. Goodfellow", "Jean Pouget-Abadie")},
		{ArxivID: "2005.11401", Title: "Retrieval-Augmented Generation for Knowledge-Intensive NLP Tasks", Year: 2020, Authors: authors("Patrick Lewis", "Ethan Perez")},
		{ArxivID: "2303.08774", Title: "GPT-4 Technical Report", Year: 2023, Authors: authors("OpenAI", "Josh Achiam", "Steven Adler")},
		{ArxivID: "2009.06732", Title: "Efficient Transformers: A Survey", Year: 2020, Venue: "ACM Computing Surveys", Authors: authors("Yi Tay", "M. Dehghani")},
		{ArxivID: "1312.6114", Title: "Auto-Encoding Variational Bayes", Year: 2013, Authors: authors("Diederik P. Kingma", "Max Welling")},
		{DOI: "10.1145/359576.359579", Title: "Can programming be liberated from the von Neumann style?: a functional style and its algebra of programs", Year: 1978, Venue: "Communications of the ACM", Authors: authors("J. Backus")},
		{DOI: "10.1038/nature14539", Title: "Deep learning", Year: 2015, Venue: "Nature", Authors: authors("Yann LeCun", "Yoshua Bengio", "Geoffrey E. Hinton")},
	}
	formats := []string{
		`"{title}" ({last} et al., {year}, {id})`,
		"**{title}** ({last} et al., {year}; {id})",
		"[{title}]({url}) ({last} et al., {year})",
		"{last} et al. ({year}, {id}) introduced it.",
		"| {title} | {last} et al. | {year} | {id} |",
		"## References\n- {title}. {names}. {venue}, {year}. {id}. {url}",
		"## References\n1. **{title}** — {names} ({year}). {venue}. [{id}]({url})",
		"## References\n- {last}, A., & Other, B. ({year}). {title}. *{venue}*. {url}",
		"## References\n[1] {names}, \"{title},\" in *Proceedings of {venue}*, {year}, pp. 1998-2011. {id}",
		"## References\n- {names}. {year}. {title}. In {venue}. {url}.",
		"## References\n| # | Title | Authors | Year | ID |\n|---|---|---|---|---|\n| 1 | {title} | {names} | {year} | [{id}]({url}) |",
		"## References\n- **{last} et al. ({year})** — *{title}*. {id}\n  - Why it matters: Introduces The Core Idea Used Here",
		"## References\n{names} ({year}). {title}. {venue}. {id}\n{names} ({year}). {title}. {venue}. {url}",
	}
	fill := func(format string, text, ids *model.Paper) string {
		id, url := "arXiv:"+ids.ArxivID, "https://arxiv.org/abs/"+ids.ArxivID
		if ids.ArxivID == "" {
			id, url = "doi:"+ids.DOI, "https://doi.org/"+ids.DOI
		}
		var names []string
		for _, a := range text.Authors {
			names = append(names, a.Name)
		}
		venue := text.Venue
		if venue == "" {
			venue = "International Conference on Learning Representations"
		}
		return strings.NewReplacer("{title}", text.Title, "{last}", lastName(text.Authors[len(text.Authors)-1].Name), "{names}", strings.Join(names, ", "),
			"{year}", fmt.Sprint(text.Year), "{venue}", venue, "{id}", id, "{url}", url).Replace(format)
	}
	known := map[string]*model.Paper{}
	for _, p := range papers {
		p.ID = model.CanonicalID(p)
		for _, a := range model.Aliases(p) {
			known[a] = p
		}
	}
	run := func(text string) []Difference {
		r, err := check(text, papers, func(ref string) (*model.Paper, error) { return known[ref], nil })
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Papers) != 1 || r.Papers[0].Status != StatusSaved || len(r.Unmatched) > 0 {
			t.Errorf("%q: %q", text, describe(r))
		}
		return r.Papers[0].Differences
	}
	for _, f := range formats {
		found, total := 0, 0
		for i, p := range papers {
			if text := fill(f, p, p); len(run(text)) > 0 {
				t.Errorf("correct citation reported: %q: %+v", text, run(text))
			}
			for j, other := range papers {
				if i == j {
					continue
				}
				total++
				if len(run(fill(f, p, other))) > 0 {
					found++
				}
			}
		}
		t.Logf("%3d%% of swapped identifiers found: %q", found*100/total, f)
		if found*100 < total*60 {
			t.Errorf("only %d of %d swapped identifiers found in %q", found, total, f)
		}
	}
}
