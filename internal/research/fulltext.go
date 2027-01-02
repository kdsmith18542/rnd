package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	gopdf "github.com/ledongthuc/pdf"

	"github.com/kdsmith18542/rnd/internal/model"
)

type FullTextResult struct {
	PaperID  string `json:"paper_id"`
	Title    string `json:"title,omitempty"`
	PDFURL   string `json:"pdf_url,omitempty"`
	PDFPath  string `json:"pdf_path,omitempty"`
	TextPath string `json:"text_path,omitempty"`
	Text     string `json:"text,omitempty"`
	Chars    int    `json:"chars"`
	Pages    int    `json:"pages,omitempty"`
}

func safeFileStem(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_")
	if len(s) > 60 {
		s = s[:60]
	}
	if s == "" {
		s = "paper"
	}
	return s + "_" + sha1hex(id)[:8]
}

// fetchPDF downloads a paper's open-access PDF to dest and returns the URL that
// worked. Listed PDF links are often landing pages or publisher URLs that block
// downloads, so it moves on to the next known location when one fails.
func (s *Service) fetchPDF(ctx context.Context, p *model.Paper, dest string, fresh bool) (string, error) {
	locations := []func() string{
		func() string { return p.PDFURL },
		func() string {
			if p.ArxivID == "" {
				return ""
			}
			return strings.TrimRight(s.ArxivPDFBaseURL, "/") + "/" + p.ArxivID
		},
		func() string { return s.openalexPDFURL(ctx, p, fresh) },
		func() string { return s.unpaywallPDFURL(ctx, p, fresh) },
	}
	tried := map[string]bool{}
	var firstErr error
	for _, locate := range locations {
		u := locate()
		if u == "" || tried[u] {
			continue
		}
		tried[u] = true
		err := s.downloadPDF(ctx, u, dest)
		if err == nil {
			return u, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return "", fmt.Errorf("no working open-access PDF for %s (tried %d): %w", p.ID, len(tried), firstErr)
	}
	return "", fmt.Errorf("no open-access PDF URL found for %s", p.ID)
}

func (s *Service) openalexPDFURL(ctx context.Context, p *model.Paper, fresh bool) string {
	if p.DOI == "" {
		return ""
	}
	oa, err := s.openalexLookup(ctx, "doi:"+p.DOI, fresh)
	if err != nil || oa == nil || oa.PDFURL == "" {
		return ""
	}
	u := oa.PDFURL
	model.MergeInto(p, oa)
	_, _ = s.store.SavePaper(p)
	return u
}

// unpaywallPDFURL needs a contact email, which Unpaywall requires.
func (s *Service) unpaywallPDFURL(ctx context.Context, p *model.Paper, fresh bool) string {
	email := strings.TrimSpace(s.cfg.Get().OpenAlexEmail)
	if email == "" || p.DOI == "" {
		return ""
	}
	u := "https://api.unpaywall.org/v2/" + url.PathEscape(p.DOI) + "?email=" + url.QueryEscape(email)
	raw, err := s.getCached(ctx, "unpaywall", u, nil, "unpaywall:"+sha1hex(p.DOI), 7*24*time.Hour, fresh)
	if err != nil {
		return ""
	}
	var resp struct {
		BestOA *struct {
			URLForPDF string `json:"url_for_pdf"`
			URL       string `json:"url"`
		} `json:"best_oa_location"`
	}
	if json.Unmarshal(raw, &resp) != nil || resp.BestOA == nil {
		return ""
	}
	if resp.BestOA.URLForPDF != "" {
		return resp.BestOA.URLForPDF
	}
	if strings.HasSuffix(strings.ToLower(resp.BestOA.URL), ".pdf") {
		return resp.BestOA.URL
	}
	return ""
}

func (s *Service) downloadPDF(ctx context.Context, pdfURL, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", pdfURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/pdf,*/*;q=0.8")
	resp, err := s.dl.Do(req)
	if err != nil {
		return fmt.Errorf("download PDF from %s: %w", pdfURL, fetchProblem(err))
	}
	defer resp.Body.Close()
	// Errors reach the model, so they never quote what the server sent.
	if resp.StatusCode != 200 {
		return fmt.Errorf("download PDF: HTTP %d from %s", resp.StatusCode, pdfURL)
	}
	// A unique temp name keeps parallel downloads of one paper from clobbering each other.
	f, err := os.CreateTemp(filepath.Dir(dest), filepath.Base(dest)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	const maxPDF = 80 << 20
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxPDF+1))
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		var local *os.PathError // writing the file failed, not the download
		if errors.As(copyErr, &local) {
			return fmt.Errorf("save PDF: %w", copyErr)
		}
		return fmt.Errorf("download PDF from %s: %w", pdfURL, fetchProblem(copyErr))
	}
	if closeErr != nil {
		os.Remove(tmp)
		return closeErr
	}
	if n > maxPDF {
		os.Remove(tmp)
		return fmt.Errorf("PDF is larger than 80 MB; not downloading")
	}
	if n < 5 {
		os.Remove(tmp)
		return fmt.Errorf("downloaded file is empty (is the URL a landing page instead of a PDF?)")
	}
	head := make([]byte, 5)
	if fh, err := os.Open(tmp); err == nil {
		_, _ = fh.Read(head)
		fh.Close()
	}
	if string(head) != "%PDF-" {
		os.Remove(tmp)
		if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") {
			return fmt.Errorf("URL returned a web page instead of a PDF: %s", pdfURL)
		}
		return fmt.Errorf("URL did not return a PDF: %s", pdfURL)
	}
	return os.Rename(tmp, dest)
}

// cleanPDFText drops the control bytes pdftotext emits for unmapped glyphs in
// figures and formulas. They make terminals misbehave and grep treat the text
// as binary. Tabs, line breaks and page breaks (form feeds) are kept.
func cleanPDFText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\f' || r == '\r':
			return r
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
}

// ErrNoPDFTool means PDF text cannot be extracted on this machine. It is kept
// for callers such as linked-folder indexing that treat "no PDF tool" as a
// retryable condition; the built-in reader means extraction normally succeeds
// without pdftotext.
var ErrNoPDFTool = errors.New("pdftotext not found: install poppler-utils (e.g. `sudo apt install poppler-utils`) to extract PDF text")

// pdfTextTimeout limits PDF extraction, which can run forever on a damaged
// file. It is shortened in tests.
var pdfTextTimeout = 2 * time.Minute

func writeExtractedText(txtPath, text string) error {
	f, err := os.CreateTemp(filepath.Dir(txtPath), filepath.Base(txtPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.WriteString(cleanPDFText(text)); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, txtPath)
}

func extractPDFWithTool(ctx context.Context, bin, pdfPath, txtPath string) error {
	f, err := os.CreateTemp(filepath.Dir(txtPath), filepath.Base(txtPath)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()
	defer os.Remove(tmp)
	cctx, cancel := context.WithTimeout(ctx, pdfTextTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "-layout", pdfPath, tmp)
	cmd.WaitDelay = 2 * time.Second // do not wait for output held open by a child process
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if cctx.Err() != nil {
			return fmt.Errorf("pdftotext did not finish within %s: %w", pdfTextTimeout, context.DeadlineExceeded)
		}
		return fmt.Errorf("pdftotext failed: %v (%s)", err, truncate(strings.TrimSpace(string(out)), 300))
	}
	raw, err := os.ReadFile(tmp)
	if err != nil {
		return err
	}
	return writeExtractedText(txtPath, string(raw))
}

// extractPDFWithGo reads a PDF with the pure-Go reader. Each page's text is
// joined with a form feed, matching the page breaks pdftotext produces.
func extractPDFWithGo(pdfPath string) (text string, err error) {
	f, r, err := gopdf.Open(pdfPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// The library recovers most panics itself, but malformed objects can still
	// panic while walking the page tree.
	defer func() {
		if e := recover(); e != nil {
			text, err = "", fmt.Errorf("malformed PDF: %v", e)
		}
	}()
	pages := r.NumPage()
	if pages < 1 {
		return "", errors.New("PDF has no pages")
	}
	var b strings.Builder
	for i := 1; i <= pages; i++ {
		if i > 1 {
			b.WriteByte('\f')
		}
		pageText, perr := r.Page(i).GetPlainText(nil)
		if perr != nil {
			return "", perr
		}
		b.WriteString(pageText)
	}
	return b.String(), nil
}

func extractPDFWithGoTimed(ctx context.Context, pdfPath, txtPath string) error {
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		text, err := extractPDFWithGo(pdfPath)
		done <- result{text, err}
	}()
	cctx, cancel := context.WithTimeout(ctx, pdfTextTimeout)
	defer cancel()
	select {
	case r := <-done:
		if r.err != nil {
			return r.err
		}
		return writeExtractedText(txtPath, r.text)
	case <-cctx.Done():
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("built-in PDF reader did not finish within %s: %w", pdfTextTimeout, context.DeadlineExceeded)
	}
}

// extractPDFText prefers pdftotext when it is installed and falls back to the
// pure-Go reader when it is missing or fails on a file.
func extractPDFText(ctx context.Context, pdfPath, txtPath string) error {
	var toolErr error
	if bin, err := exec.LookPath("pdftotext"); err == nil {
		toolErr = extractPDFWithTool(ctx, bin, pdfPath, txtPath)
		if toolErr == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(toolErr, context.DeadlineExceeded) {
			return toolErr
		}
	}
	if err := extractPDFWithGoTimed(ctx, pdfPath, txtPath); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if toolErr != nil {
			return fmt.Errorf("%v; built-in PDF reader failed: %w", toolErr, err)
		}
		return fmt.Errorf("built-in PDF reader failed: %w", err)
	}
	return nil
}

// ExtractPDF returns the text of a PDF held in memory, with a form feed between
// pages.
func ExtractPDF(ctx context.Context, pdf []byte) (string, error) {
	dir, err := os.MkdirTemp("", "rnd-pdf-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in.pdf"), filepath.Join(dir, "out.txt")
	if err := os.WriteFile(in, pdf, 0o600); err != nil {
		return "", err
	}
	if err := extractPDFText(ctx, in, out); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(out)
	return string(raw), err
}

// FullText downloads the open-access PDF (cached on disk) and extracts its text.
func (s *Service) FullText(ctx context.Context, ref string, fresh bool) (*FullTextResult, error) {
	p, err := s.GetPaper(ctx, ref, fresh)
	if err != nil {
		return nil, err
	}
	dataDir := s.cfg.DataDir()
	stem := safeFileStem(p.ID)
	pdfPath := filepath.Join(dataDir, "pdfs", stem+".pdf")
	txtPath := filepath.Join(dataDir, "fulltext", stem+".txt")

	if !fresh {
		if raw, err := os.ReadFile(txtPath); err == nil && len(raw) > 0 {
			text := cleanPDFText(string(raw)) // files cached by older versions are not clean
			// Best-effort: keep the full-text search index up to date for cached files too.
			_ = s.store.SaveFullText(p.ID, text)
			return &FullTextResult{PaperID: p.ID, Title: p.Title, PDFURL: p.PDFURL, PDFPath: pdfPath, TextPath: txtPath, Text: text, Chars: utf8.RuneCountInString(text), Pages: PageCount(text)}, nil
		}
	}

	pdfURL := p.PDFURL
	if st, err := os.Stat(pdfPath); fresh || err != nil || st.Size() < 16 {
		if pdfURL, err = s.fetchPDF(ctx, p, pdfPath, fresh); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(txtPath), 0o700); err != nil {
		return nil, err
	}
	if err := extractPDFText(ctx, pdfPath, txtPath); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(txtPath)
	if err != nil {
		return nil, err
	}
	text := cleanPDFText(string(raw))
	_ = s.store.SaveFullText(p.ID, text)
	return &FullTextResult{PaperID: p.ID, Title: p.Title, PDFURL: pdfURL, PDFPath: pdfPath, TextPath: txtPath, Text: text, Chars: utf8.RuneCountInString(text), Pages: PageCount(text)}, nil
}

// DownloadPDF downloads the open-access PDF and returns its local path.
// If out is non-empty the PDF is copied there.
func (s *Service) DownloadPDF(ctx context.Context, ref, out string, fresh bool) (string, *model.Paper, error) {
	p, err := s.GetPaper(ctx, ref, fresh)
	if err != nil {
		return "", nil, err
	}
	dataDir := s.cfg.DataDir()
	stem := safeFileStem(p.ID)
	pdfPath := filepath.Join(dataDir, "pdfs", stem+".pdf")
	if st, err := os.Stat(pdfPath); fresh || err != nil || st.Size() < 16 {
		pdfURL, err := s.fetchPDF(ctx, p, pdfPath, fresh)
		if err != nil {
			return "", p, err
		}
		p.PDFURL = pdfURL
	}
	if strings.TrimSpace(out) != "" {
		dest := out
		if st, err := os.Stat(dest); err == nil && st.IsDir() {
			dest = filepath.Join(dest, filepath.Base(pdfPath))
		} else if strings.HasSuffix(strings.ToLower(dest), string(os.PathSeparator)) {
			dest = filepath.Join(dest, filepath.Base(pdfPath))
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return "", p, err
		}
		raw, err := os.ReadFile(pdfPath)
		if err != nil {
			return "", p, err
		}
		if err := os.WriteFile(dest, raw, 0o644); err != nil {
			return "", p, err
		}
		return dest, p, nil
	}
	return pdfPath, p, nil
}
