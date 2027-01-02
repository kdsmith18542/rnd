package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
)

func writePaperTable(w io.Writer, papers []*model.Paper) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  YEAR  CITES  TITLE\tID")
	for i, p := range papers {
		year := "—"
		if p.Year > 0 {
			year = fmt.Sprintf("%d", p.Year)
		}
		cites := "—"
		if p.CitationCnt > 0 {
			cites = fmt.Sprintf("%d", p.CitationCnt)
		}
		fmt.Fprintf(tw, "%d  %s  %s  %s\t%s\n", i+1, year, cites, research.TruncateText(strings.Join(strings.Fields(p.Title), " "), 86), p.ID)
	}
	_ = tw.Flush()
}

func printWarnings(w io.Writer, warnings []string) {
	for _, warn := range warnings {
		fmt.Fprintln(w, "warning:", warn)
	}
}

func newSearchCmd() *cobra.Command {
	var sources string
	var limit int
	var asJSON, fresh, brief bool
	cmd := &cobra.Command{
		Use:   "search <query...>",
		Short: "Search Semantic Scholar, OpenAlex, arXiv, Crossref, PubMed/Europe PMC, DBLP and Hugging Face (merged and de-duplicated)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.Join(args, " ")
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				res, err := rt.Research.Search(ctx, query, research.SearchOptions{
					Sources: splitCSV(sources),
					Limit:   limit,
					Fresh:   fresh,
				})
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				if asJSON {
					if brief {
						payload := map[string]any{"query": res.Query, "count": len(res.Papers), "papers": briefPapers(res.Papers), "per_source": res.PerSource}
						if len(res.Warnings) > 0 {
							payload["warnings"] = res.Warnings
						}
						return printJSON(out, payload)
					}
					return printJSON(out, res)
				}
				writePaperTable(out, res.Papers)
				if len(res.Papers) == 0 {
					fmt.Fprintln(cmd.ErrOrStderr(), "No results.")
				}
				printWarnings(cmd.ErrOrStderr(), res.Warnings)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&sources, "source", "", "Comma-separated sources: s2, openalex, arxiv, crossref, pubmed, dblp, huggingface (default: all)")
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "Number of merged results (1-50)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&brief, "brief", false, "With --json, output compact papers (no abstracts/author lists; for harnesses)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "Bypass the local cache")
	return cmd
}

func printPaper(w io.Writer, p *model.Paper) {
	fmt.Fprintln(w, p.Title)
	if len(p.Authors) > 0 {
		var names []string
		for i, a := range p.Authors {
			if i >= 8 {
				names = append(names, fmt.Sprintf("et al. (+%d)", len(p.Authors)-8))
				break
			}
			names = append(names, a.Name)
		}
		fmt.Fprintln(w, strings.Join(names, ", "))
	}
	meta := []string{}
	if p.Venue != "" {
		meta = append(meta, p.Venue)
	}
	if p.Year > 0 {
		meta = append(meta, fmt.Sprintf("%d", p.Year))
	}
	if p.CitationCnt > 0 {
		meta = append(meta, fmt.Sprintf("cited by %d", p.CitationCnt))
	}
	if p.Influential > 0 {
		meta = append(meta, fmt.Sprintf("%d influential citations", p.Influential))
	}
	if p.RefCount > 0 {
		meta = append(meta, fmt.Sprintf("%d references", p.RefCount))
	}
	if len(meta) > 0 {
		fmt.Fprintln(w, strings.Join(meta, " · "))
	}
	fmt.Fprintf(w, "ID: %s\n", p.ID)
	var ids []string
	if p.DOI != "" {
		ids = append(ids, "DOI: "+p.DOI)
	}
	if p.ArxivID != "" {
		ids = append(ids, "arXiv: "+p.ArxivID)
	}
	if p.S2ID != "" {
		ids = append(ids, "S2: "+p.S2ID)
	}
	if p.OpenAlexID != "" {
		ids = append(ids, "OpenAlex: "+p.OpenAlexID)
	}
	if p.PubMedID != "" {
		ids = append(ids, "PubMed: "+p.PubMedID)
	}
	if len(ids) > 0 {
		fmt.Fprintln(w, strings.Join(ids, " · "))
	}
	if p.URL != "" {
		fmt.Fprintln(w, "URL:", p.URL)
	}
	if p.PDFURL != "" {
		fmt.Fprintln(w, "PDF:", p.PDFURL)
	}
	if len(p.Sources) > 0 {
		fmt.Fprintln(w, "Sources:", strings.Join(p.Sources, ", "))
	}
	if p.TLDR != "" {
		fmt.Fprintln(w, "\nTLDR:", p.TLDR)
	}
	if p.Abstract != "" {
		fmt.Fprintln(w, "\nAbstract:")
		fmt.Fprintln(w, p.Abstract)
	}
}

func newPaperCmd() *cobra.Command {
	var asJSON, fresh, brief bool
	cmd := &cobra.Command{
		Use:   "paper <ref>",
		Short: "Show one paper (DOI, arXiv ID, S2 ID, OpenAlex ID or search query)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := strings.Join(args, " ")
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				ref, err := rt.Research.ResolveTitle(ctx, ref, fresh)
				if err != nil {
					return err
				}
				p, err := rt.Research.PaperDetails(ctx, ref, fresh)
				if err != nil {
					return err
				}
				if asJSON {
					if brief {
						return printJSON(cmd.OutOrStdout(), briefPaper(p))
					}
					return printJSON(cmd.OutOrStdout(), p)
				}
				printPaper(cmd.OutOrStdout(), p)
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&brief, "brief", false, "With --json, output the compact paper summary (no abstract)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "Bypass the local cache")
	return cmd
}

func printRelated(w io.Writer, res *research.RelatedResult) {
	noun := "citations"
	if res.Source == "openalex" && len(res.Items) > 0 {
		noun = "items"
	}
	fmt.Fprintf(w, "Showing %d %s for %s (via %s)\n\n", len(res.Items), noun, res.PaperID, res.Source)
	papers := make([]*model.Paper, 0, len(res.Items))
	for _, it := range res.Items {
		if it.Paper != nil {
			papers = append(papers, it.Paper)
		}
	}
	writePaperTable(w, papers)
	shown := 0
	for _, it := range res.Items {
		if len(it.Contexts) == 0 || it.Paper == nil {
			continue
		}
		if shown >= 3 {
			break
		}
		fmt.Fprintf(w, "\n> %s\n  — %s\n", research.TruncateText(strings.Join(strings.Fields(it.Contexts[0]), " "), 240), research.TruncateText(it.Paper.Title, 80))
		shown++
	}
}

func newRelatedCmd(use, short, kind string) *cobra.Command {
	var limit, offset int
	var asJSON, fresh, brief bool
	cmd := &cobra.Command{
		Use:   use + " <ref>",
		Short: short,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := args[0]
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				ref, err := rt.Research.ResolveTitle(ctx, ref, fresh)
				if err != nil {
					return err
				}
				var res *research.RelatedResult
				if kind == "citations" {
					res, err = rt.Research.Citations(ctx, ref, limit, offset, fresh)
				} else {
					res, err = rt.Research.References(ctx, ref, limit, offset, fresh)
				}
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				if asJSON {
					if brief {
						if err := printJSON(out, briefRelated(res)); err != nil {
							return err
						}
					} else if err := printJSON(out, res); err != nil {
						return err
					}
				} else {
					printRelated(out, res)
				}
				printWarnings(cmd.ErrOrStderr(), res.Warnings)
				return nil
			})
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "Maximum items (1-100)")
	cmd.Flags().IntVar(&offset, "offset", 0, "Offset for pagination")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&brief, "brief", false, "With --json, output compact items (no abstracts; up to 3 short contexts)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "Bypass the local cache")
	return cmd
}

func newCitationsCmd() *cobra.Command {
	return newRelatedCmd("citations", "List papers citing a paper (with citation contexts when available)", "citations")
}

func newReferencesCmd() *cobra.Command {
	return newRelatedCmd("references", "List papers referenced by a paper", "references")
}

func newRecommendCmd() *cobra.Command {
	var limit int
	var asJSON, fresh, brief bool
	cmd := &cobra.Command{
		Use:   "recommend <ref>",
		Short: "Get related-work recommendations for a paper",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				ref, err := rt.Research.ResolveTitle(ctx, args[0], fresh)
				if err != nil {
					return err
				}
				res, err := rt.Research.Recommend(ctx, ref, limit, fresh)
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				if asJSON {
					if brief {
						payload := map[string]any{"paper_id": res.PaperID, "source": res.Source, "count": len(res.Papers), "papers": briefPapers(res.Papers)}
						if len(res.Warnings) > 0 {
							payload["warnings"] = res.Warnings
						}
						if err := printJSON(out, payload); err != nil {
							return err
						}
					} else if err := printJSON(out, res); err != nil {
						return err
					}
				} else {
					fmt.Fprintf(out, "Recommendations for %s (via %s)\n\n", res.PaperID, res.Source)
					writePaperTable(out, res.Papers)
				}
				printWarnings(cmd.ErrOrStderr(), res.Warnings)
				return nil
			})
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "Number of recommendations (1-50)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&brief, "brief", false, "With --json, output compact papers (no abstracts/author lists; for harnesses)")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "Bypass the local cache")
	return cmd
}

func newPDFCmd() *cobra.Command {
	var outPath string
	var textOnly, asJSON, fresh bool
	cmd := &cobra.Command{
		Use:   "pdf <ref>",
		Short: "Download the open-access PDF for a paper (and optionally extract text)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), 200*time.Second)
				defer cancel()
				ref, err := rt.Research.ResolveTitle(ctx, args[0], fresh)
				if err != nil {
					return err
				}
				if textOnly {
					ft, err := rt.Research.FullText(ctx, ref, fresh)
					if err != nil {
						return err
					}
					if asJSON {
						return printJSON(cmd.OutOrStdout(), map[string]any{
							"paper_id": ft.PaperID, "title": ft.Title, "pdf_url": ft.PDFURL,
							"pdf_path": ft.PDFPath, "text_path": ft.TextPath, "text": ft.Text,
							"chars": ft.Chars, "pages": ft.Pages,
						})
					}
					fmt.Fprintln(cmd.ErrOrStderr(), "PDF:", ft.PDFPath)
					fmt.Fprintln(cmd.ErrOrStderr(), "Text:", ft.TextPath)
					fmt.Fprintln(cmd.OutOrStdout(), ft.Text)
					return nil
				}
				path, p, err := rt.Research.DownloadPDF(ctx, ref, outPath, fresh)
				if err != nil {
					return err
				}
				if asJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"paper_id": p.ID, "title": p.Title, "pdf_url": p.PDFURL, "pdf_path": path})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", path, p.Title)
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "Destination file or directory (default: rnd data dir)")
	cmd.Flags().BoolVar(&textOnly, "text", false, "Also extract text (pdftotext when available, built-in PDF reader as fallback) and print it to stdout")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	cmd.Flags().BoolVar(&fresh, "fresh", false, "Re-download and re-extract")
	return cmd
}
