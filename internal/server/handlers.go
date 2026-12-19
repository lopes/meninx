package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/render"
	"github.com/lopes/meninx/internal/rules"
	"github.com/lopes/meninx/internal/search"
	"github.com/lopes/meninx/internal/vault"
)

type navCollection struct {
	Name  string
	Count int
}

type layoutData struct {
	PageTitle        string
	ActiveNav        string
	ActiveCollection string
	TotalDocs        int
	UseDefaultTheme  bool
	BareMode         bool
	UserStylesheets  []string
	Collections      []navCollection
	IncludeKaTeX     bool
	IncludeMermaid   bool
	IncludeCharts    bool
}

type explorerStats struct {
	Docs       int
	Entries    int
	QueueItems int
	Drafts     int
	Orphans    int
	Edges      int
	Errors     int
	Warnings   int
	Markers    int
}

type tagTreeNode struct {
	Label    string
	FullTag  string
	Count    int
	URL      string
	Children []tagTreeNode
}

type filterChip struct {
	Label  string
	URL    string
	Active bool
}

type explorerDocView struct {
	Collection  string
	File        string
	URL         string
	Title       string
	Description string
	ThumbURL    string
	Date        string
	Words       int
	Inbound     int
	Outbound    int
	Links       int
	Draft       bool
	Orphan      bool
	Errors      int
	Warnings    int
	Markers     int
	Tags        []string
	modTime     time.Time
}

type explorerEntryView struct {
	Date    string
	Title   string
	File    string
	DocURL  string
	Tags    []string
	Markers []string
	Body    string
	line    int
}

type statLink struct {
	Label  string
	Value  string
	URL    string
	Active bool
	Tone   string
}

type explorerPageData struct {
	layoutData
	BasePath               string
	SelectedTag            string
	ClearTagURL            string
	Stats                  explorerStats
	StatItems              []statLink
	ShowCollectionOverview bool
	OverviewCollection     string
	TagTree                []tagTreeNode
	FilterChips            []filterChip
	SortChips              []filterChip
	CanToggleEntries       bool
	EntriesView            bool
	ToggleEntriesURL       string
	Docs                   []explorerDocView
	Entries                []explorerEntryView
}

type linkRef struct {
	Title      string
	Collection string
	URL        string
}

type tocSection struct {
	ID       string
	Level    int
	Text     string
	Children []render.TOCItem
}

type docPageData struct {
	layoutData
	Doc            *vault.Document
	HeroImageURL   string
	RenderedHTML   template.HTML
	TOC            []tocSection
	CollapseTOCSub bool
	Inbound        []linkRef
	Outbound       []linkRef
	Errors         []rules.Diagnostic
	Warnings       []rules.Diagnostic
	WordBoundLabel string
}

type homeDocView struct {
	Collection   string
	Title        string
	File         string
	URL          string
	Words        int
	QueueItems   int
	RenderedHTML template.HTML
}

type homePageData struct {
	layoutData
	HomeDocs []homeDocView
}

func (s *Server) buildLayoutData(snap *snapshot, title, activeNav string) layoutData {
	cols := make([]navCollection, 0, len(s.cfg.CollectionOrder))
	for _, name := range s.cfg.CollectionOrder {
		if s.cfg.IsHomeCollection(name) {
			continue
		}
		cols = append(cols, navCollection{
			Name:  name,
			Count: len(snap.vault.ByCollection[name]),
		})
	}
	var userCSS []string
	if !s.cfg.Serve.UsesDefaultTheme() {
		paths := s.cfg.Serve.StylesheetPaths()
		for i := range paths {
			userCSS = append(userCSS, fmt.Sprintf("/assets/css/%d.css", i))
		}
	}
	useDefault := s.cfg.Serve.UsesDefaultTheme()
	return layoutData{
		PageTitle:       title,
		ActiveNav:       activeNav,
		TotalDocs:       len(snap.vault.Docs),
		UseDefaultTheme: useDefault,
		BareMode:        !useDefault && len(userCSS) == 0,
		UserStylesheets: userCSS,
		Collections:     cols,
	}
}

func (s *Server) renderDocMarkdown(snap *snapshot, col *config.CollectionConfig, doc *vault.Document) (render.Result, error) {
	allowUnsafe := s.cfg.EffectiveAllowUnsafeHTML(col)
	return render.Render(doc.Body, render.Options{
		AllowUnsafeHTML: allowUnsafe,
		ResolveLink: func(rawTarget string, isWiki bool) (string, bool) {
			target, frag := splitFragment(rawTarget)
			rl := snap.graph.ResolveLink(doc, vault.RawLink{
				RawTarget:  rawTarget,
				Target:     target,
				Fragment:   frag,
				IsWikilink: isWiki,
			})
			if rl.Resolved && rl.TargetDoc != nil {
				href := docURL(rl.TargetDoc)
				if frag != "" {
					href += "#" + frag
				}
				return href, true
			}
			return "", false
		},
		ResolveImage: func(rawTarget string) (string, bool) {
			t := strings.TrimSpace(rawTarget)
			if t == "" || strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "data:") || strings.HasPrefix(t, "/") {
				return "", false
			}
			relDir := path.Dir(doc.RelToCollection)
			var joined string
			if relDir == "." || relDir == "" {
				joined = path.Clean(t)
			} else {
				joined = path.Clean(relDir + "/" + t)
			}
			if joined == ".." || strings.HasPrefix(joined, "../") {
				return "", false
			}
			return "/assets/doc/" + doc.Collection + "/" + joined, true
		},
	})
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, key := range []string{"filter", "tag", "sort", "view", "since", "until"} {
		if strings.TrimSpace(q.Get(key)) != "" {
			http.Redirect(w, r, "/all?"+r.URL.RawQuery, http.StatusFound)
			return
		}
	}

	snap := s.current()
	var homeDocs []homeDocView
	for _, colName := range s.cfg.Serve.HomeCollections {
		col := s.cfg.Collections[colName]
		if col == nil {
			continue
		}
		for _, doc := range snap.vault.ByCollection[colName] {
			rendered, err := s.renderDocMarkdown(snap, col, doc)
			if err != nil {
				continue
			}
			homeDocs = append(homeDocs, homeDocView{
				Collection:   doc.Collection,
				Title:        doc.Title,
				File:         doc.RelPath,
				URL:          docURL(doc),
				Words:        doc.WordCount,
				QueueItems:   doc.ListSectionCount,
				RenderedHTML: template.HTML(rendered.HTML),
			})
		}
	}

	layout := s.buildLayoutData(snap, "Overview", "home")
	layout.IncludeCharts = true
	if len(homeDocs) > 0 {
		layout.IncludeKaTeX = true
		layout.IncludeMermaid = true
	}
	s.renderHTML(w, s.homeTmpl, homePageData{
		layoutData: layout,
		HomeDocs:   homeDocs,
	})
}

func (s *Server) handleChartsRedirect(w http.ResponseWriter, r *http.Request) {
	colFilter := strings.TrimSpace(r.URL.Query().Get("c"))
	if colFilter != "" {
		if _, ok := s.cfg.Collections[colFilter]; !ok {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/c/"+url.PathEscape(colFilter), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleExplorerAll(w http.ResponseWriter, r *http.Request) {
	s.renderExplorer(w, r, "")
}

func (s *Server) handleExplorerCollection(w http.ResponseWriter, r *http.Request) {
	colName := r.PathValue("collection")
	if _, ok := s.cfg.Collections[colName]; !ok {
		http.NotFound(w, r)
		return
	}
	s.renderExplorer(w, r, colName)
}

func (s *Server) renderExplorer(w http.ResponseWriter, r *http.Request, colFilter string) {
	snap := s.current()
	q := r.URL.Query()
	selectedTag := strings.TrimSpace(q.Get("tag"))
	facet := strings.TrimSpace(q.Get("filter"))
	sortBy := strings.TrimSpace(q.Get("sort"))
	viewMode := strings.TrimSpace(q.Get("view"))
	since := strings.TrimSpace(q.Get("since"))
	until := strings.TrimSpace(q.Get("until"))

	basePath := "/all"
	activeNav := "all"
	pageTitle := "All Documents"

	if colFilter != "" {
		basePath = "/c/" + colFilter
		activeNav = colFilter
		pageTitle = colFilter
	}

	inScopeCol := func(c string) bool {
		return colFilter == "" || c == colFilter
	}

	// Count diagnostics per file.
	errCount := make(map[string]int)
	warnCount := make(map[string]int)
	for _, d := range snap.report.Errors {
		errCount[d.File]++
	}
	for _, d := range snap.report.Warnings {
		warnCount[d.File]++
	}

	// Compute stats + tag counts over the selected scope (collection/subtree or all).
	stats := explorerStats{}
	tagCounts := make(map[string]int)
	includedPaths := make(map[string]bool)
	var wordCounts []int
	var connectedCount, totalWords int
	hasAnyEntries := false
	var queueDocs []*vault.Document

	for _, doc := range snap.vault.Docs {
		if !inScopeCol(doc.Collection) {
			continue
		}
		includedPaths[doc.RelPath] = true
		stats.Docs++
		totalWords += doc.WordCount
		wordCounts = append(wordCounts, doc.WordCount)
		if snap.graph.TotalLinks(doc.RelPath) > 0 {
			connectedCount++
		}
		stats.Entries += len(doc.Entries)
		if len(doc.Entries) > 0 || doc.EffectiveRules.Entries.Enabled() {
			hasAnyEntries = true
		}
		stats.QueueItems += doc.ListSectionCount
		if doc.ListSectionCount > 0 {
			queueDocs = append(queueDocs, doc)
		}
		if doc.IsDraft {
			stats.Drafts++
		}
		if snap.graph.IsOrphan(doc.RelPath) {
			stats.Orphans++
		}
		stats.Markers += len(doc.Markers)
		for _, t := range doc.TopicTags {
			tagCounts[t]++
		}
		for _, e := range doc.Entries {
			for _, t := range e.Tags {
				tagCounts[t]++
			}
		}
	}
	for _, d := range snap.report.Errors {
		if inScopeCol(d.Collection) {
			stats.Errors++
		}
	}
	for _, d := range snap.report.Warnings {
		if inScopeCol(d.Collection) {
			stats.Warnings++
		}
	}
	var intraEdges []graph.Edge
	for _, e := range snap.graph.Edges {
		if includedPaths[e.Source] && includedPaths[e.Target] {
			intraEdges = append(intraEdges, e)
		}
		if colFilter == "" || includedPaths[e.Source] {
			stats.Edges++
		}
	}

	entriesView := viewMode == "entries"
	// Build query URL helper preserving active parameters.
	buildURL := func(overrides map[string]string) string {
		vals := url.Values{}
		if selectedTag != "" {
			vals.Set("tag", selectedTag)
		}
		if facet != "" {
			vals.Set("filter", facet)
		}
		if sortBy != "" {
			vals.Set("sort", sortBy)
		}
		if viewMode != "" {
			vals.Set("view", viewMode)
		}
		if since != "" {
			vals.Set("since", since)
		}
		if until != "" {
			vals.Set("until", until)
		}
		for k, v := range overrides {
			if v == "" {
				vals.Del(k)
			} else {
				vals.Set(k, v)
			}
		}
		if enc := vals.Encode(); enc != "" {
			return basePath + "?" + enc
		}
		return basePath
	}

	tagTree := buildHierarchicalTagTree(tagCounts, s.cfg.Tags.Delimiter, func(tag string) string {
		return buildURL(map[string]string{"tag": tag})
	})

	filterChips := []filterChip{
		{Label: "All", URL: buildURL(map[string]string{"filter": "", "view": ""}), Active: !entriesView && facet == ""},
		{Label: "Draft", URL: buildURL(map[string]string{"filter": "draft", "view": ""}), Active: !entriesView && facet == "draft"},
		{Label: "Orphan", URL: buildURL(map[string]string{"filter": "orphan", "view": ""}), Active: !entriesView && facet == "orphan"},
		{Label: "Violations", URL: buildURL(map[string]string{"filter": "violations", "view": ""}), Active: !entriesView && facet == "violations"},
		{Label: "Markers", URL: buildURL(map[string]string{"filter": "markers", "view": ""}), Active: !entriesView && facet == "markers"},
	}

	statItems := []statLink{
		{
			Label:  "Docs",
			Value:  strconv.Itoa(stats.Docs),
			URL:    buildURL(map[string]string{"filter": "", "view": "", "tag": ""}),
			Active: !entriesView && facet == "" && selectedTag == "",
		},
	}
	if colFilter != "" && stats.Docs > 0 {
		connPct := math.Round((float64(connectedCount)*100/float64(stats.Docs))*10) / 10
		statItems = append(statItems, statLink{
			Label: "Connected",
			Value: fmt.Sprintf("%d (%.1f%%)", connectedCount, connPct),
		})
	}
	if stats.Entries > 0 {
		statItems = append(statItems, statLink{
			Label:  "Entries",
			Value:  strconv.Itoa(stats.Entries),
			URL:    buildURL(map[string]string{"view": "entries", "filter": ""}),
			Active: entriesView,
		})
	}
	if stats.QueueItems > 0 {
		queueURL := buildURL(map[string]string{"filter": "queue", "view": ""})
		if len(queueDocs) == 1 {
			if s.cfg.IsHomeCollection(queueDocs[0].Collection) && colFilter == "" {
				queueURL = "/#home-" + queueDocs[0].Collection
			} else {
				queueURL = docURL(queueDocs[0])
			}
		}
		statItems = append(statItems, statLink{
			Label:  "Queue",
			Value:  strconv.Itoa(stats.QueueItems),
			URL:    queueURL,
			Active: !entriesView && facet == "queue",
		})
	}
	errTone := ""
	if stats.Errors > 0 {
		errTone = "err"
	}
	warnTone := ""
	if stats.Warnings > 0 {
		warnTone = "warn"
	}
	orphanTone := ""
	if stats.Orphans > 0 {
		orphanTone = "warn"
	}
	edgesURL := "/"
	if colFilter != "" {
		edgesURL = ""
	}
	if colFilter == "" || stats.Drafts > 0 {
		statItems = append(statItems, statLink{Label: "Drafts", Value: strconv.Itoa(stats.Drafts), URL: buildURL(map[string]string{"filter": "draft", "view": ""}), Active: !entriesView && facet == "draft"})
	}
	statItems = append(statItems,
		statLink{Label: "Orphans", Value: strconv.Itoa(stats.Orphans), URL: buildURL(map[string]string{"filter": "orphan", "view": ""}), Active: !entriesView && facet == "orphan", Tone: orphanTone},
		statLink{Label: "Edges", Value: strconv.Itoa(len(intraEdges)), URL: edgesURL},
	)
	if colFilter != "" && stats.Docs > 0 {
		sort.Ints(wordCounts)
		mid := len(wordCounts) / 2
		med := wordCounts[mid]
		if len(wordCounts)%2 == 0 {
			med = (wordCounts[mid-1] + wordCounts[mid]) / 2
		}
		avgW := int(math.Round(float64(totalWords) / float64(stats.Docs)))
		statItems = append(statItems,
			statLink{Label: "Words", Value: formatCommaInt(totalWords)},
			statLink{Label: "Median / Avg", Value: fmt.Sprintf("%s / %sw", formatCommaInt(med), formatCommaInt(avgW))},
		)
	}
	if colFilter == "" || stats.Errors > 0 {
		statItems = append(statItems, statLink{Label: "Errors", Value: strconv.Itoa(stats.Errors), URL: buildURL(map[string]string{"filter": "errors", "view": ""}), Active: !entriesView && facet == "errors", Tone: errTone})
	}
	if colFilter == "" || stats.Warnings > 0 {
		statItems = append(statItems, statLink{Label: "Warnings", Value: strconv.Itoa(stats.Warnings), URL: buildURL(map[string]string{"filter": "warnings", "view": ""}), Active: !entriesView && facet == "warnings", Tone: warnTone})
	}
	if colFilter == "" || stats.Markers > 0 {
		statItems = append(statItems, statLink{Label: "Markers", Value: strconv.Itoa(stats.Markers), URL: buildURL(map[string]string{"filter": "markers", "view": ""}), Active: !entriesView && facet == "markers"})
	}

	sortSpecs := []struct{ key, label string }{
		{"links", "Total Links"},
		{"inbound", "Inbound"},
		{"outbound", "Outbound"},
		{"words", "Words"},
		{"date", "Date"},
		{"modified", "Modified"},
		{"title", "A–Z"},
	}
	sortChips := make([]filterChip, 0, len(sortSpecs))
	for _, sp := range sortSpecs {
		sortChips = append(sortChips, filterChip{
			Label:  sp.label,
			URL:    buildURL(map[string]string{"sort": sp.key}),
			Active: sortBy == sp.key,
		})
	}

	showCollectionOverview := colFilter != "" && len(intraEdges) > 0
	layout := s.buildLayoutData(snap, pageTitle, activeNav)
	layout.IncludeCharts = showCollectionOverview
	if colFilter != "" {
		layout.ActiveCollection = colFilter
	}

	data := explorerPageData{
		layoutData:             layout,
		BasePath:               basePath,
		SelectedTag:            selectedTag,
		ClearTagURL:            buildURL(map[string]string{"tag": ""}),
		Stats:                  stats,
		StatItems:              statItems,
		ShowCollectionOverview: showCollectionOverview,
		OverviewCollection:     colFilter,
		TagTree:                tagTree,
		FilterChips:            filterChips,
		SortChips:              sortChips,
		CanToggleEntries:       hasAnyEntries,
		EntriesView:            entriesView,
		ToggleEntriesURL:       buildURL(map[string]string{"view": ternary(entriesView, "", "entries")}),
	}

	if entriesView {
		for _, doc := range snap.vault.Docs {
			if !inScopeCol(doc.Collection) {
				continue
			}
			for _, e := range doc.Entries {
				if selectedTag != "" && !search.MatchTag(e.Tags, selectedTag, s.cfg.Tags.Delimiter) {
					continue
				}
				if !search.MatchDateRange(e.Date, since, until) {
					continue
				}
				if facet == "markers" && len(e.Markers) == 0 {
					continue
				}
				data.Entries = append(data.Entries, explorerEntryView{
					Date:    e.Date,
					Title:   e.Title,
					File:    e.File,
					DocURL:  docURL(doc),
					Tags:    e.Tags,
					Markers: e.Markers,
					Body:    e.Body,
					line:    e.Line,
				})
			}
		}
		sort.Slice(data.Entries, func(i, j int) bool {
			if data.Entries[i].Date != data.Entries[j].Date {
				return data.Entries[i].Date > data.Entries[j].Date
			}
			if data.Entries[i].File != data.Entries[j].File {
				return data.Entries[i].File < data.Entries[j].File
			}
			return data.Entries[i].line < data.Entries[j].line
		})
	} else {
		for _, doc := range snap.vault.Docs {
			if !inScopeCol(doc.Collection) {
				continue
			}
			if selectedTag != "" && !search.MatchTag(doc.Tags, selectedTag, s.cfg.Tags.Delimiter) {
				continue
			}
			if !search.MatchDateRange(doc.Date, since, until) {
				continue
			}
			isOrphan := snap.graph.IsOrphan(doc.RelPath)
			switch facet {
			case "draft":
				if !doc.IsDraft {
					continue
				}
			case "orphan":
				if !isOrphan {
					continue
				}
			case "violations":
				if errCount[doc.RelPath] == 0 && warnCount[doc.RelPath] == 0 {
					continue
				}
			case "errors":
				if errCount[doc.RelPath] == 0 {
					continue
				}
			case "warnings":
				if warnCount[doc.RelPath] == 0 {
					continue
				}
			case "queue":
				if doc.ListSectionCount == 0 {
					continue
				}
			case "markers":
				if len(doc.Markers) == 0 {
					continue
				}
			}
			inC := snap.graph.InboundCount(doc.RelPath)
			outC := snap.graph.OutboundCount(doc.RelPath)
			data.Docs = append(data.Docs, explorerDocView{
				Collection:  doc.Collection,
				File:        doc.RelPath,
				URL:         docURL(doc),
				Title:       doc.Title,
				Description: doc.Description,
				ThumbURL:    s.resolveDocImageURL(doc),
				Date:        doc.Date,
				Words:       doc.WordCount,
				Inbound:     inC,
				Outbound:    outC,
				Links:       inC + outC,
				Draft:       doc.IsDraft,
				Orphan:      isOrphan,
				Errors:      errCount[doc.RelPath],
				Warnings:    warnCount[doc.RelPath],
				Markers:     len(doc.Markers),
				Tags:        doc.Tags,
				modTime:     doc.ModTime,
			})
		}

		sort.Slice(data.Docs, func(i, j int) bool {
			a, b := data.Docs[i], data.Docs[j]
			switch sortBy {
			case "inbound":
				if a.Inbound != b.Inbound {
					return a.Inbound > b.Inbound
				}
			case "outbound":
				if a.Outbound != b.Outbound {
					return a.Outbound > b.Outbound
				}
			case "links":
				if a.Links != b.Links {
					return a.Links > b.Links
				}
			case "words":
				if a.Words != b.Words {
					return a.Words > b.Words
				}
			case "date":
				if a.Date != b.Date {
					return a.Date > b.Date
				}
			case "modified":
				if !a.modTime.Equal(b.modTime) {
					return a.modTime.After(b.modTime)
				}
			case "title":
				la, lb := strings.ToLower(a.Title), strings.ToLower(b.Title)
				if la != lb {
					return la < lb
				}
			}
			return a.File < b.File
		})
	}

	s.renderHTML(w, s.explorerTmpl, data)
}

func (s *Server) handleDocument(w http.ResponseWriter, r *http.Request) {
	snap := s.current()
	colName := r.PathValue("collection")
	relSlug := strings.Trim(r.PathValue("slug"), "/")

	col, ok := s.cfg.Collections[colName]
	if !ok {
		http.NotFound(w, r)
		return
	}

	var doc *vault.Document
	for _, cand := range snap.vault.ByCollection[colName] {
		if cand.RelSlug == relSlug {
			doc = cand
			break
		}
	}
	if doc == nil {
		http.NotFound(w, r)
		return
	}

	rendered, err := s.renderDocMarkdown(snap, col, doc)
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}

	var inbound, outbound []linkRef
	for _, srcPath := range snap.graph.Inbound[doc.RelPath] {
		if srcDoc := snap.vault.ByRelPath[srcPath]; srcDoc != nil {
			inbound = append(inbound, linkRef{
				Title:      srcDoc.Title,
				Collection: srcDoc.Collection,
				URL:        docURL(srcDoc),
			})
		}
	}
	for _, dstPath := range snap.graph.Outbound[doc.RelPath] {
		if dstDoc := snap.vault.ByRelPath[dstPath]; dstDoc != nil {
			outbound = append(outbound, linkRef{
				Title:      dstDoc.Title,
				Collection: dstDoc.Collection,
				URL:        docURL(dstDoc),
			})
		}
	}

	layout := s.buildLayoutData(snap, doc.Title, doc.Collection)
	layout.IncludeKaTeX = true
	layout.IncludeMermaid = true

	var tocSections []tocSection
	var collapseTOC bool
	if !doc.HideTOC {
		tocSections, collapseTOC = buildReaderTOC(rendered.TOC)
	}

	data := docPageData{
		layoutData:     layout,
		Doc:            doc,
		HeroImageURL:   s.resolveDocImageURL(doc),
		RenderedHTML:   template.HTML(rendered.HTML),
		TOC:            tocSections,
		CollapseTOCSub: collapseTOC,
		Inbound:        inbound,
		Outbound:       outbound,
		Errors:         snap.report.ErrorsForPath(doc.RelPath),
		Warnings:       snap.report.WarningsForPath(doc.RelPath),
		WordBoundLabel: formatWordBounds(doc.WordCount, doc.EffectiveRules.WordCount, doc.IgnoresRule("word_count")),
	}

	s.renderHTML(w, s.docTmpl, data)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := s.addSSEClient()
	defer s.removeSSEClient(ch)

	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	keepAlive := time.NewTicker(25 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			_, _ = w.Write(msg)
			flusher.Flush()
		case <-keepAlive.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}

func (s *Server) handleAPISearch(w http.ResponseWriter, r *http.Request) {
	snap := s.current()
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	limit := 30
	if lStr := q.Get("limit"); lStr != "" {
		if parsed, err := strconv.Atoi(lStr); err == nil && parsed >= 0 {
			limit = parsed
		}
	}
	opts := search.Options{
		Collection: strings.TrimSpace(q.Get("c")),
		Tag:        strings.TrimSpace(q.Get("tag")),
		Since:      strings.TrimSpace(q.Get("since")),
		Until:      strings.TrimSpace(q.Get("until")),
		Regex:      q.Get("regex") == "1" || q.Get("regex") == "true",
		Limit:      limit,
	}
	entriesMode := q.Get("entries") == "1" || q.Get("entries") == "true"

	type apiResult struct {
		Collection string   `json:"collection"`
		File       string   `json:"file"`
		URL        string   `json:"url"`
		Title      string   `json:"title"`
		Date       string   `json:"date,omitempty"`
		Tags       []string `json:"tags"`
		Score      float64  `json:"score"`
		Snippet    string   `json:"snippet"`
	}

	if entriesMode {
		hits, err := snap.searchIdx.SearchEntries(query, opts)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		res := make([]apiResult, 0, len(hits))
		for _, h := range hits {
			u := "/"
			if doc := snap.vault.ByRelPath[h.Entry.File]; doc != nil {
				u = docURL(doc)
			}
			res = append(res, apiResult{
				Collection: h.Entry.Collection,
				File:       h.Entry.File,
				URL:        u,
				Title:      h.Entry.Date + ternary(h.Entry.Title != "", " — "+h.Entry.Title, ""),
				Date:       h.Entry.Date,
				Tags:       h.Entry.Tags,
				Score:      h.Score,
				Snippet:    h.Snippet,
			})
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"results": res})
		return
	}

	hits, err := snap.searchIdx.SearchDocs(query, opts)
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	res := make([]apiResult, 0, len(hits))
	for _, h := range hits {
		tags := h.Doc.Tags
		if tags == nil {
			tags = []string{}
		}
		res = append(res, apiResult{
			Collection: h.Doc.Collection,
			File:       h.Doc.RelPath,
			URL:        docURL(h.Doc),
			Title:      h.Doc.Title,
			Date:       h.Doc.Date,
			Tags:       tags,
			Score:      h.Score,
			Snippet:    h.Snippet,
		})
	}
	writeJSONResponse(w, http.StatusOK, map[string]any{"results": res})
}

func (s *Server) handleAPIStats(w http.ResponseWriter, r *http.Request) {
	snap := s.current()
	colFilter := strings.TrimSpace(r.URL.Query().Get("c"))
	if colFilter != "" {
		if _, ok := s.cfg.Collections[colFilter]; !ok {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unknown collection %q", colFilter)})
			return
		}
	}
	inScope := func(c string) bool {
		return colFilter == "" || c == colFilter
	}

	errByFile := make(map[string]int)
	warnByFile := make(map[string]int)
	errByCol := make(map[string]int)
	warnByCol := make(map[string]int)
	for _, d := range snap.report.Errors {
		errByFile[d.File]++
		errByCol[d.Collection]++
	}
	for _, d := range snap.report.Warnings {
		warnByFile[d.File]++
		warnByCol[d.Collection]++
	}

	delim := s.cfg.Tags.Delimiter
	tagCounts := make(map[string]int)
	domainCounts := make(map[string]int)
	hasHierarchicalTags := false
	entryMonths := make(map[string]int)

	linkBuckets := []struct {
		label string
		min   int
		max   int
		count int
	}{
		{"0 (isolated)", 0, 0, 0},
		{"1 link", 1, 1, 0},
		{"2–3 links", 2, 3, 0},
		{"4–6 links", 4, 6, 0},
		{"7+ links", 7, 1 << 30, 0},
	}
	wordBuckets := []struct {
		label string
		min   int
		max   int
		count int
	}{
		{"0–63w", 0, 63, 0},
		{"64–256w", 64, 256, 0},
		{"257–512w", 257, 512, 0},
		{"513–1500w", 513, 1500, 0},
		{"1501+w", 1501, 1 << 30, 0},
	}

	type docInsightRow struct {
		File       string `json:"file"`
		URL        string `json:"url"`
		Collection string `json:"collection"`
		Title      string `json:"title"`
		Inbound    int    `json:"inbound"`
		Outbound   int    `json:"outbound"`
		Degree     int    `json:"degree"`
		Words      int    `json:"words"`
		Errors     int    `json:"errors,omitempty"`
		Warnings   int    `json:"warnings,omitempty"`
		Markers    int    `json:"markers,omitempty"`
	}

	includedPaths := make(map[string]bool)
	var scopedIDs []string
	var wordCounts []int
	var allHubs []docInsightRow
	var allOrphans []docInsightRow
	var allWeak []docInsightRow
	var allAttention []docInsightRow
	var allDocs []docInsightRow

	var docsCount, connectedCount, orphansCount, isolatedCount, totalWords, totalDegree, draftsCount, markersCount, queueItemsCount int
	var errsCount, warnsCount int
	queueAnchor := ""

	for _, doc := range snap.vault.Docs {
		if !inScope(doc.Collection) {
			continue
		}
		includedPaths[doc.RelPath] = true
		scopedIDs = append(scopedIDs, doc.RelPath)
		docsCount++
		totalWords += doc.WordCount
		wordCounts = append(wordCounts, doc.WordCount)
		if doc.ListSectionCount > 0 {
			queueItemsCount += doc.ListSectionCount
			if queueAnchor == "" && s.cfg.IsHomeCollection(doc.Collection) {
				queueAnchor = "#home-" + doc.Collection
			}
		}
		if doc.IsDraft {
			draftsCount++
		}
		markersCount += len(doc.Markers)

		inC := snap.graph.InboundCount(doc.RelPath)
		outC := snap.graph.OutboundCount(doc.RelPath)
		deg := inC + outC
		totalDegree += deg
		if deg > 0 {
			connectedCount++
		} else {
			isolatedCount++
		}
		isOrphan := snap.graph.IsOrphan(doc.RelPath)
		if isOrphan {
			orphansCount++
		}

		row := docInsightRow{
			File:       doc.RelPath,
			URL:        docURL(doc),
			Collection: doc.Collection,
			Title:      doc.Title,
			Inbound:    inC,
			Outbound:   outC,
			Degree:     deg,
			Words:      doc.WordCount,
			Errors:     errByFile[doc.RelPath],
			Warnings:   warnByFile[doc.RelPath],
			Markers:    len(doc.Markers),
		}
		allDocs = append(allDocs, row)
		if deg > 0 {
			allHubs = append(allHubs, row)
		}
		if isOrphan {
			allOrphans = append(allOrphans, row)
		}
		if deg == 1 && !doc.IsOrphanExempt() {
			allWeak = append(allWeak, row)
		}
		if row.Errors > 0 || row.Warnings > 0 || row.Markers > 0 {
			allAttention = append(allAttention, row)
		}

		for _, t := range doc.TopicTags {
			tagCounts[t]++
			if delim != "" {
				if idx := strings.Index(t, delim); idx > 0 {
					hasHierarchicalTags = true
					domainCounts[t[:idx]]++
				} else {
					domainCounts[t]++
				}
			}
		}
		for i := range linkBuckets {
			if deg >= linkBuckets[i].min && deg <= linkBuckets[i].max {
				linkBuckets[i].count++
				break
			}
		}
		for i := range wordBuckets {
			if doc.WordCount >= wordBuckets[i].min && doc.WordCount <= wordBuckets[i].max {
				wordBuckets[i].count++
				break
			}
		}
		for _, e := range doc.Entries {
			if len(e.Date) >= 7 {
				entryMonths[e.Date[:7]]++
			}
		}
	}

	for _, d := range snap.report.Errors {
		if inScope(d.Collection) {
			errsCount++
		}
	}
	for _, d := range snap.report.Warnings {
		if inScope(d.Collection) {
			warnsCount++
		}
	}

	var scopedEdges []graph.Edge
	for _, e := range snap.graph.Edges {
		if includedPaths[e.Source] && includedPaths[e.Target] {
			scopedEdges = append(scopedEdges, e)
		}
	}
	subClusters := computeSubgraphClusters(scopedIDs, scopedEdges)
	multiClusters := 0
	for _, c := range subClusters {
		if len(c) >= 2 {
			multiClusters++
		}
	}

	avgWords := 0
	medianWords := 0
	avgDegree := 0.0
	connectedPct := 0.0
	if docsCount > 0 {
		avgWords = int(math.Round(float64(totalWords) / float64(docsCount)))
		sort.Ints(wordCounts)
		mid := len(wordCounts) / 2
		if len(wordCounts)%2 == 1 {
			medianWords = wordCounts[mid]
		} else {
			medianWords = (wordCounts[mid-1] + wordCounts[mid]) / 2
		}
		avgDegree = math.Round((float64(totalDegree)/float64(docsCount))*100) / 100
		connectedPct = math.Round((float64(connectedCount)*100/float64(docsCount))*10) / 10
	}

	type tagRow struct {
		Tag   string `json:"tag"`
		Count int    `json:"count"`
	}
	sortTagMap := func(m map[string]int) []tagRow {
		out := make([]tagRow, 0, len(m))
		for t, c := range m {
			out = append(out, tagRow{Tag: t, Count: c})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Count != out[j].Count {
				return out[i].Count > out[j].Count
			}
			return out[i].Tag < out[j].Tag
		})
		return out
	}
	tags := sortTagMap(tagCounts)
	domains := []tagRow{}
	if hasHierarchicalTags {
		domains = sortTagMap(domainCounts)
	}

	sort.Slice(allHubs, func(i, j int) bool {
		if allHubs[i].Degree != allHubs[j].Degree {
			return allHubs[i].Degree > allHubs[j].Degree
		}
		if allHubs[i].Inbound != allHubs[j].Inbound {
			return allHubs[i].Inbound > allHubs[j].Inbound
		}
		return allHubs[i].File < allHubs[j].File
	})
	topHubs := allHubs
	if len(topHubs) > 10 {
		topHubs = topHubs[:10]
	}

	sort.Slice(allOrphans, func(i, j int) bool { return allOrphans[i].File < allOrphans[j].File })
	orphansTotal := len(allOrphans)
	if len(allOrphans) > 12 {
		allOrphans = allOrphans[:12]
	}

	sort.Slice(allWeak, func(i, j int) bool { return allWeak[i].File < allWeak[j].File })
	weakTotal := len(allWeak)
	if len(allWeak) > 12 {
		allWeak = allWeak[:12]
	}

	sort.Slice(allAttention, func(i, j int) bool {
		if allAttention[i].Errors != allAttention[j].Errors {
			return allAttention[i].Errors > allAttention[j].Errors
		}
		if allAttention[i].Warnings != allAttention[j].Warnings {
			return allAttention[i].Warnings > allAttention[j].Warnings
		}
		if allAttention[i].Markers != allAttention[j].Markers {
			return allAttention[i].Markers > allAttention[j].Markers
		}
		return allAttention[i].File < allAttention[j].File
	})
	attentionTotal := len(allAttention)
	if len(allAttention) > 12 {
		allAttention = allAttention[:12]
	}

	longest := make([]docInsightRow, len(allDocs))
	copy(longest, allDocs)
	sort.Slice(longest, func(i, j int) bool {
		if longest[i].Words != longest[j].Words {
			return longest[i].Words > longest[j].Words
		}
		return longest[i].File < longest[j].File
	})
	if len(longest) > 5 {
		longest = longest[:5]
	}

	shortest := make([]docInsightRow, len(allDocs))
	copy(shortest, allDocs)
	sort.Slice(shortest, func(i, j int) bool {
		if shortest[i].Words != shortest[j].Words {
			return shortest[i].Words < shortest[j].Words
		}
		return shortest[i].File < shortest[j].File
	})
	if len(shortest) > 5 {
		shortest = shortest[:5]
	}

	type colOverviewRow struct {
		Name      string  `json:"name"`
		Docs      int     `json:"docs"`
		Words     int     `json:"words"`
		AvgWords  int     `json:"avg_words"`
		Orphans   int     `json:"orphans"`
		AvgDegree float64 `json:"avg_degree"`
		Errors    int     `json:"errors"`
		Warnings  int     `json:"warnings"`
	}
	colOverview := make([]colOverviewRow, 0, len(s.cfg.CollectionOrder))
	if colFilter == "" {
		for _, name := range s.cfg.CollectionOrder {
			docs := snap.vault.ByCollection[name]
			var cw, co, cdeg int
			for _, d := range docs {
				cw += d.WordCount
				if snap.graph.IsOrphan(d.RelPath) {
					co++
				}
				cdeg += snap.graph.TotalLinks(d.RelPath)
			}
			cAvgW := 0
			cAvgD := 0.0
			if len(docs) > 0 {
				cAvgW = int(math.Round(float64(cw) / float64(len(docs))))
				cAvgD = math.Round((float64(cdeg)/float64(len(docs)))*100) / 100
			}
			colOverview = append(colOverview, colOverviewRow{
				Name:      name,
				Docs:      len(docs),
				Words:     cw,
				AvgWords:  cAvgW,
				Orphans:   co,
				AvgDegree: cAvgD,
				Errors:    errByCol[name],
				Warnings:  warnByCol[name],
			})
		}
	}

	type histRow struct {
		Bucket string `json:"bucket"`
		Count  int    `json:"count"`
	}
	linkHist := make([]histRow, 0, len(linkBuckets))
	for _, b := range linkBuckets {
		linkHist = append(linkHist, histRow{Bucket: b.label, Count: b.count})
	}
	wordHist := make([]histRow, 0, len(wordBuckets))
	for _, b := range wordBuckets {
		wordHist = append(wordHist, histRow{Bucket: b.label, Count: b.count})
	}

	type entryActRow struct {
		Period string `json:"period"`
		Count  int    `json:"count"`
	}
	entryAct := make([]entryActRow, 0, len(entryMonths))
	for p, c := range entryMonths {
		entryAct = append(entryAct, entryActRow{Period: p, Count: c})
	}
	sort.Slice(entryAct, func(i, j int) bool {
		return entryAct[i].Period < entryAct[j].Period
	})

	if topHubs == nil {
		topHubs = []docInsightRow{}
	}
	if allOrphans == nil {
		allOrphans = []docInsightRow{}
	}
	if allWeak == nil {
		allWeak = []docInsightRow{}
	}
	if allAttention == nil {
		allAttention = []docInsightRow{}
	}

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"collection": colFilter,
		"summary": map[string]any{
			"docs":          docsCount,
			"connected":     connectedCount,
			"connected_pct": connectedPct,
			"orphans":       orphansCount,
			"isolated":      isolatedCount,
			"clusters":      multiClusters,
			"edges":         len(scopedEdges),
			"avg_degree":    avgDegree,
			"total_words":   totalWords,
			"avg_words":     avgWords,
			"median_words":  medianWords,
			"queue_items":   queueItemsCount,
			"queue_anchor":  queueAnchor,
			"drafts":        draftsCount,
			"errors":        errsCount,
			"warnings":      warnsCount,
			"markers":       markersCount,
		},
		"domains":          domains,
		"tags":             tags,
		"link_histogram":   linkHist,
		"word_histogram":   wordHist,
		"top_hubs":         topHubs,
		"orphans":          allOrphans,
		"orphans_total":    orphansTotal,
		"weak_links":       allWeak,
		"weak_links_total": weakTotal,
		"attention_docs":   allAttention,
		"attention_total":  attentionTotal,
		"shortest_docs":    shortest,
		"longest_docs":     longest,
		"collections":      colOverview,
		"git_activity":     snap.gitActivity,
		"entry_activity":   entryAct,
	})
}

func (s *Server) handleAPIGraph(w http.ResponseWriter, r *http.Request) {
	snap := s.current()
	colFilter := strings.TrimSpace(r.URL.Query().Get("c"))
	if colFilter != "" {
		if _, ok := s.cfg.Collections[colFilter]; !ok {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("unknown collection %q", colFilter)})
			return
		}
	}
	delim := s.cfg.Tags.Delimiter

	type nodeJSON struct {
		ID         string   `json:"id"`
		URL        string   `json:"url"`
		Collection string   `json:"collection"`
		Title      string   `json:"title"`
		Domain     string   `json:"domain"`
		Tags       []string `json:"tags"`
		Words      int      `json:"words"`
		Inbound    int      `json:"inbound"`
		Outbound   int      `json:"outbound"`
		Degree     int      `json:"degree"`
		Orphan     bool     `json:"orphan"`
		Isolated   bool     `json:"isolated"`
	}

	nodes := make([]nodeJSON, 0, len(snap.vault.Docs))
	included := make(map[string]bool, len(snap.vault.Docs))
	nodeIDs := make([]string, 0, len(snap.vault.Docs))

	for _, doc := range snap.vault.Docs {
		if colFilter != "" && doc.Collection != colFilter {
			continue
		}
		domain := ""
		if len(doc.TopicTags) > 0 {
			domain = doc.TopicTags[0]
			if delim != "" {
				if idx := strings.Index(domain, delim); idx != -1 {
					domain = domain[:idx]
				}
			}
		}
		inC := snap.graph.InboundCount(doc.RelPath)
		outC := snap.graph.OutboundCount(doc.RelPath)
		tags := doc.TopicTags
		if tags == nil {
			tags = []string{}
		}
		included[doc.RelPath] = true
		nodeIDs = append(nodeIDs, doc.RelPath)
		nodes = append(nodes, nodeJSON{
			ID:         doc.RelPath,
			URL:        docURL(doc),
			Collection: doc.Collection,
			Title:      doc.Title,
			Domain:     domain,
			Tags:       tags,
			Words:      doc.WordCount,
			Inbound:    inC,
			Outbound:   outC,
			Degree:     inC + outC,
			Orphan:     snap.graph.IsOrphan(doc.RelPath),
			Isolated:   snap.graph.IsIsolated(doc.RelPath),
		})
	}

	edges := make([]graph.Edge, 0, len(snap.graph.Edges))
	for _, e := range snap.graph.Edges {
		if included[e.Source] && included[e.Target] {
			edges = append(edges, e)
		}
	}
	clusters := computeSubgraphClusters(nodeIDs, edges)

	writeJSONResponse(w, http.StatusOK, map[string]any{
		"collection": colFilter,
		"nodes":      nodes,
		"edges":      edges,
		"clusters":   clusters,
	})
}

func computeSubgraphClusters(nodeIDs []string, edges []graph.Edge) [][]string {
	adj := make(map[string][]string, len(nodeIDs))
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}
	visited := make(map[string]bool, len(nodeIDs))
	clusters := make([][]string, 0)
	for _, id := range nodeIDs {
		if visited[id] {
			continue
		}
		visited[id] = true
		queue := []string{id}
		var comp []string
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nxt := range adj[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		sort.Strings(comp)
		clusters = append(clusters, comp)
	}
	sort.Slice(clusters, func(i, j int) bool {
		if len(clusters[i]) != len(clusters[j]) {
			return len(clusters[i]) > len(clusters[j])
		}
		return clusters[i][0] < clusters[j][0]
	})
	return clusters
}

var allowedDocAssetExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".gif":  true,
	".webp": true,
	".avif": true,
	".ico":  true,
	".bmp":  true,
	".svg":  true,
}

func (s *Server) handleUserCSS(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Serve.UsesDefaultTheme() {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("name")
	if !strings.HasSuffix(name, ".css") {
		http.NotFound(w, r)
		return
	}
	idxStr := strings.TrimSuffix(name, ".css")
	idx, err := strconv.Atoi(idxStr)
	paths := s.cfg.Serve.StylesheetPaths()
	if err != nil || idx < 0 || idx >= len(paths) {
		http.NotFound(w, r)
		return
	}

	relCSS := paths[idx]
	if relCSS == ".git" || strings.HasPrefix(relCSS, ".git/") || !strings.EqualFold(path.Ext(relCSS), ".css") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	cand := filepath.Join(s.cfg.VaultRoot, filepath.FromSlash(relCSS))
	canon, info, err := s.confinePath(s.canonRoot, cand)
	if err != nil {
		if os.IsPermission(err) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.NotFound(w, r)
		return
	}
	if !strings.EqualFold(filepath.Ext(canon), ".css") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	f, err := os.Open(canon)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) handleDocAsset(w http.ResponseWriter, r *http.Request) {
	colName := r.PathValue("collection")
	col, ok := s.cfg.Collections[colName]
	if !ok {
		http.NotFound(w, r)
		return
	}
	rel, ok := cleanAssetRel(r.PathValue("rest"))
	if !ok {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Block hidden / dot-prefixed segments (.git, .env, .config, etc.).
	for _, seg := range strings.Split(rel, "/") {
		if strings.HasPrefix(seg, ".") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}

	// Only serve safe image assets (prevents serving HTML/JS/secrets on same origin).
	ext := strings.ToLower(path.Ext(rel))
	if !allowedDocAssetExts[ext] {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	// Confine strictly to vault scope, collection ownership, and EvalSymlinks bounds.
	colBase := col.Path
	if col.Layout == config.LayoutSingleFile {
		colBase = path.Dir(col.Path)
	}
	var relFromVault string
	if colBase == "." || colBase == "" {
		relFromVault = rel
	} else {
		relFromVault = colBase + "/" + rel
	}
	if !s.cfg.ScopeAdmits(relFromVault) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if col.Layout != config.LayoutSingleFile {
		if owner := s.cfg.OwnerCollection(relFromVault); owner == nil || owner.Name != col.Name {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}

	colAbs := filepath.Join(s.cfg.VaultRoot, filepath.FromSlash(colBase))
	colCanon, err := filepath.EvalSymlinks(colAbs)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	colCanon, err = filepath.Abs(colCanon)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	cand := filepath.Join(colAbs, filepath.FromSlash(rel))
	canon, info, err := s.confinePath(s.canonRoot, cand)
	if err != nil {
		if os.IsPermission(err) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.NotFound(w, r)
		return
	}
	if _, _, err := s.confinePath(colCanon, canon); err != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	canonExt := strings.ToLower(filepath.Ext(canon))
	if !allowedDocAssetExts[canonExt] {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	f, err := os.Open(canon)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	// Sandbox SVG responses to prevent active script execution on same origin.
	if canonExt == ".svg" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) renderHTML(w http.ResponseWriter, tmpl *template.Template, data any) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "layout", data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(buf.Bytes())
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func buildHierarchicalTagTree(counts map[string]int, delim string, urlFor func(string) string) []tagTreeNode {
	type group struct {
		domain   string
		total    int
		children map[string]int
	}
	groups := make(map[string]*group)

	for tag, c := range counts {
		if delim != "" {
			if idx := strings.Index(tag, delim); idx > 0 {
				dom := tag[:idx]
				sub := tag[idx+len(delim):]
				g := groups[dom]
				if g == nil {
					g = &group{domain: dom, children: make(map[string]int)}
					groups[dom] = g
				}
				g.total += c
				g.children[sub] += c
				continue
			}
		}
		g := groups[tag]
		if g == nil {
			g = &group{domain: tag, children: make(map[string]int)}
			groups[tag] = g
		}
		g.total += c
	}

	nodes := make([]tagTreeNode, 0, len(groups))
	for _, g := range groups {
		children := make([]tagTreeNode, 0, len(g.children))
		for sub, sc := range g.children {
			full := g.domain + delim + sub
			children = append(children, tagTreeNode{
				Label:   sub,
				FullTag: full,
				Count:   sc,
				URL:     urlFor(full),
			})
		}
		sort.Slice(children, func(i, j int) bool {
			if children[i].Count != children[j].Count {
				return children[i].Count > children[j].Count
			}
			return children[i].Label < children[j].Label
		})
		nodes = append(nodes, tagTreeNode{
			Label:    g.domain,
			FullTag:  g.domain,
			Count:    g.total,
			URL:      urlFor(g.domain),
			Children: children,
		})
	}

	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Count != nodes[j].Count {
			return nodes[i].Count > nodes[j].Count
		}
		return nodes[i].Label < nodes[j].Label
	})
	return nodes
}

func (s *Server) resolveDocImageURL(doc *vault.Document) string {
	if doc == nil {
		return ""
	}
	raw := strings.TrimSpace(doc.Image)
	if raw == "" ||
		strings.HasPrefix(raw, "http://") ||
		strings.HasPrefix(raw, "https://") ||
		strings.HasPrefix(raw, "data:") ||
		strings.HasPrefix(raw, "/") ||
		strings.Contains(raw, "\\") {
		return ""
	}
	col := s.cfg.Collections[doc.Collection]
	if col == nil {
		return ""
	}

	relDir := path.Dir(doc.RelToCollection)
	var joined string
	if relDir == "." || relDir == "" {
		joined = path.Clean(raw)
	} else {
		joined = path.Clean(relDir + "/" + raw)
	}
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return ""
	}
	ext := strings.ToLower(path.Ext(joined))
	if !allowedDocAssetExts[ext] {
		return ""
	}

	colBase := col.Path
	if col.Layout == config.LayoutSingleFile {
		colBase = path.Dir(col.Path)
	}
	relFromVault := joined
	if colBase != "." && colBase != "" {
		relFromVault = colBase + "/" + joined
	}
	if !s.cfg.ScopeAdmits(relFromVault) {
		return ""
	}
	if col.Layout != config.LayoutSingleFile {
		if owner := s.cfg.OwnerCollection(relFromVault); owner == nil || owner.Name != col.Name {
			return ""
		}
	}

	// Fast path for bundle collections: BundleFiles already checked disk existence & confinement.
	if doc.BundleDir != "" {
		for _, bf := range doc.BundleFiles {
			if bf.RelPath == relFromVault {
				return "/assets/doc/" + doc.Collection + "/" + joined
			}
		}
		return ""
	}

	// Non-bundle collections: verify file exists and stays strictly confined within vault & collection.
	colAbs := filepath.Join(s.cfg.VaultRoot, filepath.FromSlash(colBase))
	colCanon, err := filepath.EvalSymlinks(colAbs)
	if err != nil {
		return ""
	}
	colCanon, err = filepath.Abs(colCanon)
	if err != nil {
		return ""
	}
	cand := filepath.Join(colAbs, filepath.FromSlash(joined))
	canon, _, err := s.confinePath(s.canonRoot, cand)
	if err != nil {
		return ""
	}
	if _, _, err := s.confinePath(colCanon, canon); err != nil {
		return ""
	}
	if !allowedDocAssetExts[strings.ToLower(filepath.Ext(canon))] {
		return ""
	}
	return "/assets/doc/" + doc.Collection + "/" + joined
}

func buildReaderTOC(items []render.TOCItem) ([]tocSection, bool) {
	if len(items) == 0 {
		return nil, false
	}
	// Cap TOC depth at H3 (matching Hugo's startLevel=2, endLevel=3 convention)
	// unless a document only contains H4+ headings.
	filtered := make([]render.TOCItem, 0, len(items))
	for _, it := range items {
		if it.Level <= 3 {
			filtered = append(filtered, it)
		}
	}
	if len(filtered) == 0 {
		filtered = items
	}

	minLevel := filtered[0].Level
	for _, it := range filtered[1:] {
		if it.Level < minLevel {
			minLevel = it.Level
		}
	}

	var sections []tocSection
	for _, it := range filtered {
		if it.Level <= minLevel || len(sections) == 0 {
			sections = append(sections, tocSection{
				ID:    it.ID,
				Level: it.Level,
				Text:  it.Text,
			})
		} else {
			last := &sections[len(sections)-1]
			last.Children = append(last.Children, it)
		}
	}
	return sections, len(filtered) > 12
}

func formatWordBounds(words int, r config.WordCountRules, ignored bool) string {
	wStr := formatCommaInt(words)
	if ignored {
		return wStr
	}
	var parts []string
	if r.Min != nil {
		parts = append(parts, fmt.Sprintf("min %d", *r.Min))
	}
	if r.TargetMax != nil {
		parts = append(parts, fmt.Sprintf("target %d", *r.TargetMax))
	}
	if r.Max != nil {
		parts = append(parts, fmt.Sprintf("max %d", *r.Max))
	}
	if len(parts) == 0 {
		return wStr
	}
	return fmt.Sprintf("%s (%s)", wStr, strings.Join(parts, " · "))
}

func splitFragment(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '#'); idx != -1 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

func formatCommaInt(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var out strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
		if len(s) > rem {
			out.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			out.WriteByte(',')
		}
		out.WriteString(s[i : i+3])
	}
	return out.String()
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
