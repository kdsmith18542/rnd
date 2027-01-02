package research

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
)

// Europe PMC indexes PubMed (MED) records and also serves as the PubMed source
// here: one request returns identifiers, abstract, authors, journal and PDF
// links, without NCBI E-utilities' two-step esearch/efetch flow.

type epmcAuthor struct {
	FullName  string `json:"fullName"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
}

type epmcFullTextURL struct {
	Availability  string `json:"availability"`
	DocumentStyle string `json:"documentStyle"`
	URL           string `json:"url"`
}

type epmcResult struct {
	ID                   string `json:"id"`
	Source               string `json:"source"`
	PMID                 string `json:"pmid"`
	PMCID                string `json:"pmcid"`
	DOI                  string `json:"doi"`
	Title                string `json:"title"`
	AuthorString         string `json:"authorString"`
	PubYear              string `json:"pubYear"`
	FirstPublicationDate string `json:"firstPublicationDate"`
	AbstractText         string `json:"abstractText"`
	CitedByCount         int    `json:"citedByCount"`
	IsOpenAccess         string `json:"isOpenAccess"`
	AuthorList           struct {
		Author []epmcAuthor `json:"author"`
	} `json:"authorList"`
	JournalInfo struct {
		Journal struct {
			Title string `json:"title"`
		} `json:"journal"`
		YearOfPublication int `json:"yearOfPublication"`
	} `json:"journalInfo"`
	FullTextURLList struct {
		FullTextURL []epmcFullTextURL `json:"fullTextUrl"`
	} `json:"fullTextUrlList"`
	KeywordList struct {
		Keyword []string `json:"keyword"`
	} `json:"keywordList"`
}

type epmcResponse struct {
	HitCount   int `json:"hitCount"`
	ResultList struct {
		Result []epmcResult `json:"result"`
	} `json:"resultList"`
}

func (r *epmcResult) pubmedID() string {
	if id := strings.TrimSpace(r.PMID); id != "" {
		return id
	}
	if strings.EqualFold(r.Source, "MED") {
		return strings.TrimSpace(r.ID)
	}
	return ""
}

func (r *epmcResult) toModel() *model.Paper {
	if r == nil {
		return nil
	}
	title := stripMarkup(r.Title)
	if title == "" {
		return nil
	}
	pubmedID := r.pubmedID()
	out := &model.Paper{
		Title:       title,
		Abstract:    stripMarkup(r.AbstractText),
		DOI:         model.NormalizeDOI(r.DOI),
		PubMedID:    pubmedID,
		PubDate:     strings.TrimSpace(r.FirstPublicationDate),
		CitationCnt: r.CitedByCount,
		Venue:       collapseSpace(r.JournalInfo.Journal.Title),
		Year:        r.JournalInfo.YearOfPublication,
		Sources:     []string{"pubmed"},
	}
	if r.PubYear != "" {
		if y, err := strconv.Atoi(strings.TrimSpace(r.PubYear)); err == nil && y > 0 {
			out.Year = y
		}
	}
	for _, a := range r.AuthorList.Author {
		name := collapseSpace(a.FullName)
		if name == "" {
			name = collapseSpace(strings.Join([]string{a.FirstName, a.LastName}, " "))
		}
		if name != "" {
			out.Authors = append(out.Authors, model.Author{Name: name})
		}
	}
	if len(out.Authors) == 0 && strings.TrimSpace(r.AuthorString) != "" {
		for _, name := range strings.Split(r.AuthorString, ",") {
			name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "."))
			if name != "" {
				out.Authors = append(out.Authors, model.Author{Name: name})
			}
		}
	}
	for _, kw := range r.KeywordList.Keyword {
		if kw = collapseSpace(kw); kw != "" {
			out.Fields = append(out.Fields, kw)
		}
	}
	if pubmedID != "" {
		out.URL = "https://pubmed.ncbi.nlm.nih.gov/" + url.PathEscape(pubmedID) + "/"
	} else if out.DOI != "" {
		out.URL = "https://doi.org/" + out.DOI
	} else if r.ID != "" {
		src := r.Source
		if src == "" {
			src = "MED"
		}
		out.URL = "https://europepmc.org/article/" + url.PathEscape(src) + "/" + url.PathEscape(r.ID)
	}
	for _, ft := range r.FullTextURLList.FullTextURL {
		u := strings.TrimSpace(ft.URL)
		if u == "" {
			continue
		}
		style := strings.ToLower(ft.DocumentStyle)
		if style == "pdf" || strings.HasSuffix(strings.ToLower(u), ".pdf") {
			out.PDFURL = u
			break
		}
	}
	out.ID = model.CanonicalID(out)
	return out
}

func (s *Service) pubmedQuery(ctx context.Context, query string, limit int, cacheKey string, ttl time.Duration, fresh bool) ([]*model.Paper, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("format", "json")
	q.Set("resultType", "core")
	q.Set("pageSize", strconv.Itoa(limit))
	u := s.PubmedBaseURL + "/search?" + q.Encode()
	raw, err := s.getCached(ctx, "pubmed", u, nil, cacheKey, ttl, fresh)
	if err != nil {
		return nil, err
	}
	var resp epmcResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("pubmed: decode search response: %w", err)
	}
	out := make([]*model.Paper, 0, len(resp.ResultList.Result))
	for i := range resp.ResultList.Result {
		if p := resp.ResultList.Result[i].toModel(); p != nil {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *Service) pubmedSearch(ctx context.Context, query string, limit int, fresh bool) ([]*model.Paper, error) {
	key := "pubmed:search:" + sha1hex(fmt.Sprintf("%s|%d", strings.ToLower(strings.Join(strings.Fields(query), " ")), limit))
	return s.pubmedQuery(ctx, query, limit, key, 24*time.Hour, fresh)
}

// pubmedLookup resolves a PMID to a paper through Europe PMC.
func (s *Service) pubmedLookup(ctx context.Context, pmid string, fresh bool) (*model.Paper, error) {
	query := "EXT_ID:" + pmid + " AND SRC:MED"
	key := "pubmed:lookup:" + sha1hex(pmid)
	papers, err := s.pubmedQuery(ctx, query, 1, key, 7*24*time.Hour, fresh)
	if err != nil {
		return nil, err
	}
	if len(papers) == 0 {
		return nil, fmt.Errorf("%w: no PubMed record for %s", ErrNotFound, pmid)
	}
	return papers[0], nil
}
