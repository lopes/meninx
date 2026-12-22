package search

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/lopes/meninx/internal/cortex"
)

const (
	bm25K1 = 1.5
	bm25B  = 0.75

	weightTitle       = 5.0
	weightTags        = 4.0
	weightSlug        = 3.0
	weightFrontmatter = 2.5
	weightHeadings    = 2.0
	weightBody        = 1.0
)

// Options controls document and entry search filtering and ranking.
type Options struct {
	Collection string
	Tag        string
	Since      string
	Until      string
	Regex      bool
	Limit      int
}

// DocHit represents a single ranked document search result.
type DocHit struct {
	Doc     *cortex.Document
	Score   float64
	Snippet string
}

// EntryHit represents a single ranked entry search result.
type EntryHit struct {
	Entry   cortex.Entry
	Score   float64
	Snippet string
}

type fieldIndex struct {
	tf     map[string]int
	length int
}

type indexedDoc struct {
	doc         *cortex.Document
	title       fieldIndex
	tags        fieldIndex
	slug        fieldIndex
	frontmatter fieldIndex
	headings    fieldIndex
	body        fieldIndex
	headText    string
	fmText      string
}

type indexedEntry struct {
	entry cortex.Entry
	title fieldIndex
	tags  fieldIndex
	body  fieldIndex
}

// Index is an in-memory field-weighted BM25 index over all cortex documents and entries.
type Index struct {
	cortex  *cortex.Cortex
	docs    []indexedDoc
	entries []indexedEntry

	docDF     map[string]int
	avgTitle  float64
	avgTags   float64
	avgSlug   float64
	avgFM     float64
	avgHead   float64
	avgBody   float64
	entryDF   map[string]int
	avgETitle float64
	avgETags  float64
	avgEBody  float64
}

// Build constructs an in-memory search index from v.
func Build(v *cortex.Cortex) *Index {
	idx := &Index{
		cortex:  v,
		docs:    make([]indexedDoc, 0, len(v.Docs)),
		docDF:   make(map[string]int),
		entryDF: make(map[string]int),
	}

	var sumTitle, sumTags, sumSlug, sumFM, sumHead, sumBody int
	var sumETitle, sumETags, sumEBody int

	for _, doc := range v.Docs {
		var hb strings.Builder
		for _, h := range doc.Headings {
			hb.WriteString(h.Text)
			hb.WriteByte(' ')
		}
		headText := hb.String()
		fmText := extractFrontmatterText(doc)

		id := indexedDoc{
			doc:         doc,
			title:       indexField(doc.Title),
			tags:        indexTagsField(doc.Tags),
			slug:        indexField(doc.Slug + " " + doc.RelSlug),
			frontmatter: indexField(fmText),
			headings:    indexField(headText),
			body:        indexField(doc.Body),
			headText:    headText,
			fmText:      fmText,
		}
		idx.docs = append(idx.docs, id)
		sumTitle += id.title.length
		sumTags += id.tags.length
		sumSlug += id.slug.length
		sumFM += id.frontmatter.length
		sumHead += id.headings.length
		sumBody += id.body.length

		seen := make(map[string]bool)
		for _, f := range []fieldIndex{id.title, id.tags, id.slug, id.frontmatter, id.headings, id.body} {
			for tok := range f.tf {
				if !seen[tok] {
					seen[tok] = true
					idx.docDF[tok]++
				}
			}
		}

		for _, entry := range doc.Entries {
			ie := indexedEntry{
				entry: entry,
				title: indexField(entry.Title),
				tags:  indexTagsField(entry.Tags),
				body:  indexField(entry.Body),
			}
			idx.entries = append(idx.entries, ie)
			sumETitle += ie.title.length
			sumETags += ie.tags.length
			sumEBody += ie.body.length

			eSeen := make(map[string]bool)
			for _, f := range []fieldIndex{ie.title, ie.tags, ie.body} {
				for tok := range f.tf {
					if !eSeen[tok] {
						eSeen[tok] = true
						idx.entryDF[tok]++
					}
				}
			}
		}
	}

	if n := float64(len(idx.docs)); n > 0 {
		idx.avgTitle = math.Max(1, float64(sumTitle)/n)
		idx.avgTags = math.Max(1, float64(sumTags)/n)
		idx.avgSlug = math.Max(1, float64(sumSlug)/n)
		idx.avgFM = math.Max(1, float64(sumFM)/n)
		idx.avgHead = math.Max(1, float64(sumHead)/n)
		idx.avgBody = math.Max(1, float64(sumBody)/n)
	}
	if n := float64(len(idx.entries)); n > 0 {
		idx.avgETitle = math.Max(1, float64(sumETitle)/n)
		idx.avgETags = math.Max(1, float64(sumETags)/n)
		idx.avgEBody = math.Max(1, float64(sumEBody)/n)
	}

	return idx
}

func extractFrontmatterText(doc *cortex.Document) string {
	if doc == nil {
		return ""
	}
	if len(doc.Frontmatter) == 0 {
		return strings.TrimSpace(doc.Description)
	}
	keys := make([]string, 0, len(doc.Frontmatter))
	for k := range doc.Frontmatter {
		if k == "title" || k == "tags" || k == "description" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var b strings.Builder
	if desc := strings.TrimSpace(doc.Description); desc != "" {
		b.WriteString(desc)
	}
	for _, k := range keys {
		if s, ok := doc.Frontmatter[k].(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				if b.Len() > 0 {
					b.WriteByte(' ')
				}
				b.WriteString(trimmed)
			}
		}
	}
	return b.String()
}

type parsedQuery struct {
	text       string
	collection string
	tags       []string
	since      string
	until      string
}

func parseQuery(raw string, opts Options) parsedQuery {
	pq := parsedQuery{
		collection: opts.Collection,
		since:      opts.Since,
		until:      opts.Until,
	}
	if opts.Tag != "" {
		pq.tags = append(pq.tags, opts.Tag)
	}
	if opts.Regex {
		pq.text = raw
		return pq
	}

	var terms []string
	for _, tok := range strings.Fields(raw) {
		low := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(low, "in:") && len(tok) > 3:
			if pq.collection == "" {
				pq.collection = tok[3:]
			}
		case strings.HasPrefix(low, "collection:") && len(tok) > 11:
			if pq.collection == "" {
				pq.collection = tok[11:]
			}
		case strings.HasPrefix(low, "tag:") && len(tok) > 4:
			pq.tags = append(pq.tags, tok[4:])
		case strings.HasPrefix(low, "since:") && len(tok) > 6:
			if pq.since == "" {
				pq.since = tok[6:]
			}
		case strings.HasPrefix(low, "until:") && len(tok) > 6:
			if pq.until == "" {
				pq.until = tok[6:]
			}
		default:
			terms = append(terms, tok)
		}
	}
	pq.text = strings.Join(terms, " ")
	return pq
}

// SearchDocs queries documents using field-weighted BM25 (or Go regexp when opts.Regex is true).
func (idx *Index) SearchDocs(query string, opts Options) ([]DocHit, error) {
	pq := parseQuery(query, opts)
	delim := idx.cortex.Config.Tags.Delimiter

	var re *regexp.Regexp
	var qTokens []string
	if opts.Regex {
		if pq.text != "" {
			var err error
			re, err = regexp.Compile(pq.text)
			if err != nil {
				return nil, fmt.Errorf("invalid regex %q: %w", pq.text, err)
			}
		}
	} else {
		qTokens = tokenizeQuery(pq.text)
	}

	nDocs := float64(len(idx.docs))
	var hits []DocHit

	for _, id := range idx.docs {
		doc := id.doc
		if pq.collection != "" && doc.Collection != pq.collection {
			continue
		}
		if !matchesAllTags(doc.Tags, pq.tags, delim) {
			continue
		}
		if !MatchDateRange(doc.Date, pq.since, pq.until) {
			continue
		}

		if pq.text == "" {
			hits = append(hits, DocHit{
				Doc:     doc,
				Score:   1.0,
				Snippet: buildDocSnippet(doc.Body, id.fmText, nil, nil),
			})
			continue
		}

		if opts.Regex {
			score := 0.0
			if re.MatchString(doc.Title) {
				score += weightTitle
			}
			for _, t := range doc.Tags {
				if re.MatchString(t) {
					score += weightTags
					break
				}
			}
			if re.MatchString(doc.Slug) || re.MatchString(doc.RelPath) {
				score += weightSlug
			}
			if id.fmText != "" && re.MatchString(id.fmText) {
				score += weightFrontmatter
			}
			if re.MatchString(id.headText) {
				score += weightHeadings
			}
			if matches := re.FindAllStringIndex(doc.Body, -1); len(matches) > 0 {
				score += weightBody * (1.0 + math.Log(float64(len(matches))))
			}
			if score > 0 {
				hits = append(hits, DocHit{
					Doc:     doc,
					Score:   roundScore(score),
					Snippet: buildDocSnippet(doc.Body, id.fmText, nil, re),
				})
			}
			continue
		}

		score := 0.0
		for _, tok := range qTokens {
			df := float64(idx.docDF[tok])
			if df == 0 {
				continue
			}
			idf := math.Log(1.0 + (nDocs-df+0.5)/(df+0.5))
			score += idf * (weightTitle*bm25TF(id.title, tok, idx.avgTitle) +
				weightTags*bm25TF(id.tags, tok, idx.avgTags) +
				weightSlug*bm25TF(id.slug, tok, idx.avgSlug) +
				weightFrontmatter*bm25TF(id.frontmatter, tok, idx.avgFM) +
				weightHeadings*bm25TF(id.headings, tok, idx.avgHead) +
				weightBody*bm25TF(id.body, tok, idx.avgBody))
		}
		if score > 0 {
			hits = append(hits, DocHit{
				Doc:     doc,
				Score:   roundScore(score),
				Snippet: buildDocSnippet(doc.Body, id.fmText, qTokens, nil),
			})
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Doc.RelPath < hits[j].Doc.RelPath
	})

	if opts.Limit > 0 && len(hits) > opts.Limit {
		hits = hits[:opts.Limit]
	}
	return hits, nil
}

// SearchEntries queries dated entries using field-weighted BM25 or Go regexp.
func (idx *Index) SearchEntries(query string, opts Options) ([]EntryHit, error) {
	pq := parseQuery(query, opts)
	delim := idx.cortex.Config.Tags.Delimiter

	var re *regexp.Regexp
	var qTokens []string
	if opts.Regex {
		if pq.text != "" {
			var err error
			re, err = regexp.Compile(pq.text)
			if err != nil {
				return nil, fmt.Errorf("invalid regex %q: %w", pq.text, err)
			}
		}
	} else {
		qTokens = tokenizeQuery(pq.text)
	}

	nEntries := float64(len(idx.entries))
	var hits []EntryHit

	for _, ie := range idx.entries {
		e := ie.entry
		if pq.collection != "" && e.Collection != pq.collection {
			continue
		}
		if !matchesAllTags(e.Tags, pq.tags, delim) {
			continue
		}
		if !MatchDateRange(e.Date, pq.since, pq.until) {
			continue
		}

		if pq.text == "" {
			hits = append(hits, EntryHit{
				Entry:   e,
				Score:   1.0,
				Snippet: buildSnippet(e.Body, nil, nil),
			})
			continue
		}

		if opts.Regex {
			score := 0.0
			if re.MatchString(e.Title) {
				score += weightTitle
			}
			for _, t := range e.Tags {
				if re.MatchString(t) {
					score += weightTags
					break
				}
			}
			if matches := re.FindAllStringIndex(e.Body, -1); len(matches) > 0 {
				score += weightBody * (1.0 + math.Log(float64(len(matches))))
			}
			if score > 0 {
				hits = append(hits, EntryHit{
					Entry:   e,
					Score:   roundScore(score),
					Snippet: buildSnippet(e.Body, nil, re),
				})
			}
			continue
		}

		score := 0.0
		for _, tok := range qTokens {
			df := float64(idx.entryDF[tok])
			if df == 0 {
				continue
			}
			idf := math.Log(1.0 + (nEntries-df+0.5)/(df+0.5))
			score += idf * (weightTitle*bm25TF(ie.title, tok, idx.avgETitle) +
				weightTags*bm25TF(ie.tags, tok, idx.avgETags) +
				weightBody*bm25TF(ie.body, tok, idx.avgEBody))
		}
		if score > 0 {
			hits = append(hits, EntryHit{
				Entry:   e,
				Score:   roundScore(score),
				Snippet: buildSnippet(e.Body, qTokens, nil),
			})
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Entry.Date != hits[j].Entry.Date {
			return hits[i].Entry.Date > hits[j].Entry.Date
		}
		if hits[i].Entry.File != hits[j].Entry.File {
			return hits[i].Entry.File < hits[j].Entry.File
		}
		return hits[i].Entry.Line < hits[j].Entry.Line
	})

	if opts.Limit > 0 && len(hits) > opts.Limit {
		hits = hits[:opts.Limit]
	}
	return hits, nil
}

// MatchTag checks whether any tag in tags matches queryTag (exact or hierarchical prefix).
func MatchTag(tags []string, queryTag, delimiter string) bool {
	q := strings.ToLower(strings.TrimSpace(queryTag))
	if q == "" {
		return true
	}
	prefix := q + delimiter
	for _, t := range tags {
		lt := strings.ToLower(t)
		if lt == q || (delimiter != "" && strings.HasPrefix(lt, prefix)) {
			return true
		}
	}
	return false
}

func matchesAllTags(docTags, required []string, delimiter string) bool {
	for _, req := range required {
		if !MatchTag(docTags, req, delimiter) {
			return false
		}
	}
	return true
}

// MatchDateRange checks ISO date string against optional inclusive since/until bounds.
func MatchDateRange(date, since, until string) bool {
	if since == "" && until == "" {
		return true
	}
	if date == "" {
		return false
	}
	if since != "" && compareISODate(date, since) < 0 {
		return false
	}
	if until != "" && compareISODate(date, until) > 0 {
		return false
	}
	return true
}

func compareISODate(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	return strings.Compare(a[:n], b[:n])
}

func bm25TF(f fieldIndex, tok string, avgLen float64) float64 {
	tf := float64(f.tf[tok])
	if tf == 0 {
		return 0
	}
	dl := float64(f.length)
	denom := tf + bm25K1*(1.0-bm25B+bm25B*(dl/avgLen))
	return (tf * (bm25K1 + 1.0)) / denom
}

func indexField(text string) fieldIndex {
	toks := tokenize(text)
	tf := make(map[string]int, len(toks))
	for _, t := range toks {
		tf[t]++
	}
	return fieldIndex{tf: tf, length: len(toks)}
}

func indexTagsField(tags []string) fieldIndex {
	tf := make(map[string]int, len(tags)*2)
	total := 0
	for _, raw := range tags {
		low := strings.ToLower(strings.TrimSpace(raw))
		if low != "" {
			tf[low]++
			total++
		}
		for _, tok := range tokenize(raw) {
			if tok != low {
				tf[tok]++
				total++
			}
		}
	}
	return fieldIndex{tf: tf, length: total}
}

func tokenize(s string) []string {
	var toks []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return toks
}

func tokenizeQuery(s string) []string {
	seen := make(map[string]bool)
	var out []string
	// Preserve exact tag-like tokens (containing ':' or '/') alongside split terms.
	for _, word := range strings.Fields(s) {
		low := strings.ToLower(strings.Trim(word, `"'()[]{}.,;!?`))
		if strings.ContainsAny(low, ":/") && !seen[low] {
			seen[low] = true
			out = append(out, low)
		}
		for _, tok := range tokenize(word) {
			if !seen[tok] {
				seen[tok] = true
				out = append(out, tok)
			}
		}
	}
	return out
}

func buildDocSnippet(body, fmText string, terms []string, re *regexp.Regexp) string {
	if hasSnippetMatch(body, terms, re) {
		return buildSnippet(body, terms, re)
	}
	if fmText != "" && hasSnippetMatch(fmText, terms, re) {
		return buildSnippet(fmText, terms, re)
	}
	if s := buildSnippet(body, terms, re); s != "" {
		return s
	}
	return buildSnippet(fmText, terms, re)
}

func hasSnippetMatch(text string, terms []string, re *regexp.Regexp) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if re != nil {
		return re.MatchString(text)
	}
	if len(terms) == 0 {
		return false
	}
	low := strings.ToLower(text)
	for _, t := range terms {
		if t != "" && strings.Contains(low, t) {
			return true
		}
	}
	return false
}

func buildSnippet(body string, terms []string, re *regexp.Regexp) string {
	flat := strings.Join(strings.Fields(body), " ")
	if flat == "" {
		return ""
	}
	const maxLen = 160
	if len(flat) <= maxLen {
		return flat
	}

	pos := -1
	if re != nil {
		if loc := re.FindStringIndex(flat); loc != nil {
			pos = loc[0]
		}
	} else if len(terms) > 0 {
		low := strings.ToLower(flat)
		for _, t := range terms {
			if idx := strings.Index(low, t); idx != -1 && (pos == -1 || idx < pos) {
				pos = idx
			}
		}
	}
	if pos < 0 {
		return trimToUTF8(flat, maxLen) + "..."
	}

	start := pos - 40
	if start < 0 {
		start = 0
	}
	for start > 0 && start < len(flat) && !isASCIIBoundary(flat[start]) {
		start++
	}
	if start > pos {
		start = 0
	}
	end := start + maxLen
	if end > len(flat) {
		end = len(flat)
	} else {
		for end > pos && end < len(flat) && !isASCIIBoundary(flat[end]) {
			end--
		}
	}
	if end <= start {
		return trimToUTF8(flat, maxLen) + "..."
	}

	prefix := ""
	suffix := ""
	if start > 0 {
		prefix = "..."
	}
	if end < len(flat) {
		suffix = "..."
	}
	return prefix + strings.TrimSpace(flat[start:end]) + suffix
}

func isASCIIBoundary(b byte) bool {
	return b == ' ' || b == '\t'
}

func trimToUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

func roundScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}
