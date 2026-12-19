package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/gitmeta"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
	"github.com/lopes/meninx/internal/scaffold"
	"github.com/lopes/meninx/internal/search"
	"github.com/lopes/meninx/internal/server"
	"github.com/lopes/meninx/internal/vault"
)

func runCheck(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	var staged bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&staged, "staged", false, "validate only staged vault files against full graph")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	if _, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "check"); !ok {
		return code
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "check", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "check", err.Error())
		return 2
	}

	var stagedVaultPaths []string
	if staged {
		rawStaged, err := gitmeta.StagedFiles(cfg.VaultRoot)
		if err != nil {
			emitCLIError(stdout, stderr, asJSON, "check", fmt.Sprintf("--staged: %v", err))
			return 2
		}
		for _, p := range rawStaged {
			if !cfg.ScopeAdmits(p) {
				continue
			}
			owner := cfg.OwnerCollection(p)
			if owner == nil {
				continue
			}
			if collection != "" && owner.Name != collection {
				continue
			}
			stagedVaultPaths = append(stagedVaultPaths, p)
		}
		if len(stagedVaultPaths) == 0 {
			if asJSON {
				_ = writeJSON(stdout, map[string]any{
					"ok":            true,
					"staged":        true,
					"checked_files": 0,
					"errors":        []rules.Diagnostic{},
					"warnings":      []rules.Diagnostic{},
				})
			} else {
				fmt.Fprintln(stdout, "OK (0 staged vault files)")
			}
			return 0
		}
	}

	v, err := vault.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "check", err.Error())
		return 2
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	if staged {
		rep = rep.FilterStaged(stagedVaultPaths, v)
	}
	if collection != "" {
		rep = rep.FilterCollection(collection)
	}

	checkedCount := len(v.Docs)
	if staged {
		checkedCount = len(stagedVaultPaths)
	} else if collection != "" {
		checkedCount = len(v.ByCollection[collection])
	}

	if asJSON {
		_ = writeJSON(stdout, map[string]any{
			"ok":            !rep.HasErrors(),
			"staged":        staged,
			"checked_files": checkedCount,
			"errors":        rep.Errors,
			"warnings":      rep.Warnings,
		})
	} else {
		for _, d := range rep.Errors {
			printDiagnostic(stdout, d)
		}
		for _, d := range rep.Warnings {
			printDiagnostic(stdout, d)
		}
		if !rep.HasErrors() {
			fmt.Fprintf(stdout, "OK (%d files checked, 0 errors, %d warnings)\n", checkedCount, len(rep.Warnings))
		} else {
			fmt.Fprintf(stdout, "FAIL (%d files checked, %d errors, %d warnings)\n", checkedCount, len(rep.Errors), len(rep.Warnings))
		}
	}

	if rep.HasErrors() {
		return 1
	}
	return 0
}

func printDiagnostic(w io.Writer, d rules.Diagnostic) {
	loc := d.File
	if d.Line > 0 {
		loc = fmt.Sprintf("%s:%d", d.File, d.Line)
	}
	fmt.Fprintf(w, "%s [%s] %s: %s\n", strings.ToUpper(string(d.Severity)), d.Rule, loc, d.Message)
}

type listDocRow struct {
	Collection string   `json:"collection"`
	File       string   `json:"file"`
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Date       string   `json:"date,omitempty"`
	Tags       []string `json:"tags"`
	Draft      bool     `json:"draft"`
	Orphan     bool     `json:"orphan"`
	Words      int      `json:"words"`
	Inbound    int      `json:"inbound"`
	Outbound   int      `json:"outbound"`
	Links      int      `json:"links"`
	Errors     int      `json:"errors"`
	Warnings   int      `json:"warnings"`
	Markers    int      `json:"markers"`
	Modified   string   `json:"modified"`
}

func runList(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection, since, until, tagFilter, sortBy string
	var entriesMode, draftOnly, orphanOnly, hasErrors, hasMarkers bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&entriesMode, "entries", false, "list dated entries instead of documents")
	fs.StringVar(&since, "since", "", "filter items on or after ISO date (YYYY-MM-DD)")
	fs.StringVar(&until, "until", "", "filter items on or before ISO date (YYYY-MM-DD)")
	fs.StringVar(&tagFilter, "tag", "", "filter by tag or hierarchical prefix")
	fs.BoolVar(&draftOnly, "draft", false, "only draft documents")
	fs.BoolVar(&orphanOnly, "orphan", false, "only orphan documents (0 inbound & 0 outbound)")
	fs.BoolVar(&hasErrors, "has-errors", false, "only documents with rule errors")
	fs.BoolVar(&hasMarkers, "has-markers", false, "only documents or entries with tracked markers")
	fs.StringVar(&sortBy, "sort", "", "sort key: inbound|outbound|links|words|modified|date|title")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	if _, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "list"); !ok {
		return code
	}

	switch sortBy {
	case "", "inbound", "outbound", "links", "words", "modified", "date", "title":
	default:
		emitCLIError(stdout, stderr, asJSON, "list", fmt.Sprintf("invalid --sort %q", sortBy))
		return 2
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "list", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "list", err.Error())
		return 2
	}

	v, err := vault.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "list", err.Error())
		return 2
	}

	if entriesMode {
		entries := make([]vault.Entry, 0)
		for _, doc := range v.Docs {
			if collection != "" && doc.Collection != collection {
				continue
			}
			for _, e := range doc.Entries {
				if tagFilter != "" && !search.MatchTag(e.Tags, tagFilter, cfg.Tags.Delimiter) {
					continue
				}
				if !search.MatchDateRange(e.Date, since, until) {
					continue
				}
				if hasMarkers && len(e.Markers) == 0 {
					continue
				}
				entries = append(entries, e)
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			if sortBy == "title" {
				li, lj := strings.ToLower(entries[i].Title), strings.ToLower(entries[j].Title)
				if li != lj {
					return li < lj
				}
			}
			if entries[i].Date != entries[j].Date {
				if sortBy == "date" {
					return entries[i].Date > entries[j].Date
				}
				return entries[i].Date < entries[j].Date
			}
			if entries[i].File != entries[j].File {
				return entries[i].File < entries[j].File
			}
			return entries[i].Line < entries[j].Line
		})
		if asJSON {
			_ = writeJSON(stdout, entries)
			return 0
		}
		for _, e := range entries {
			titlePart := ""
			if e.Title != "" {
				titlePart = " — " + e.Title
			}
			fmt.Fprintf(stdout, "%s  %s%s", e.Date, e.File, titlePart)
			if len(e.Tags) > 0 {
				fmt.Fprintf(stdout, "  [%s]", strings.Join(e.Tags, ", "))
			}
			if len(e.Markers) > 0 {
				fmt.Fprintf(stdout, "  markers=%d", len(e.Markers))
			}
			fmt.Fprintln(stdout)
		}
		return 0
	}

	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	errCount := make(map[string]int)
	warnCount := make(map[string]int)
	for _, d := range rep.Errors {
		errCount[d.File]++
	}
	for _, d := range rep.Warnings {
		warnCount[d.File]++
	}

	rows := make([]listDocRow, 0, len(v.Docs))
	modTimes := make(map[string]time.Time, len(v.Docs))

	for _, doc := range v.Docs {
		if collection != "" && doc.Collection != collection {
			continue
		}
		if tagFilter != "" && !search.MatchTag(doc.Tags, tagFilter, cfg.Tags.Delimiter) {
			continue
		}
		if !search.MatchDateRange(doc.Date, since, until) {
			continue
		}
		isOrphan := g.IsOrphan(doc.RelPath)
		if draftOnly && !doc.IsDraft {
			continue
		}
		if orphanOnly && !isOrphan {
			continue
		}
		if hasErrors && errCount[doc.RelPath] == 0 {
			continue
		}
		if hasMarkers && len(doc.Markers) == 0 {
			continue
		}
		tags := doc.Tags
		if tags == nil {
			tags = []string{}
		}
		inC := g.InboundCount(doc.RelPath)
		outC := g.OutboundCount(doc.RelPath)
		modTimes[doc.RelPath] = doc.ModTime
		rows = append(rows, listDocRow{
			Collection: doc.Collection,
			File:       doc.RelPath,
			Slug:       doc.Slug,
			Title:      doc.Title,
			Date:       doc.Date,
			Tags:       tags,
			Draft:      doc.IsDraft,
			Orphan:     isOrphan,
			Words:      doc.WordCount,
			Inbound:    inC,
			Outbound:   outC,
			Links:      inC + outC,
			Errors:     errCount[doc.RelPath],
			Warnings:   warnCount[doc.RelPath],
			Markers:    len(doc.Markers),
			Modified:   doc.ModTime.UTC().Format(time.RFC3339),
		})
	}

	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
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
		case "modified":
			ti, tj := modTimes[a.File], modTimes[b.File]
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
		case "date":
			if a.Date != b.Date {
				return a.Date > b.Date
			}
		case "title":
			la, lb := strings.ToLower(a.Title), strings.ToLower(b.Title)
			if la != lb {
				return la < lb
			}
		}
		return a.File < b.File
	})

	if asJSON {
		_ = writeJSON(stdout, rows)
		return 0
	}
	for _, r := range rows {
		var flags []string
		if r.Draft {
			flags = append(flags, "draft")
		}
		if r.Orphan {
			flags = append(flags, "orphan")
		}
		if r.Errors > 0 {
			flags = append(flags, fmt.Sprintf("err:%d", r.Errors))
		}
		if r.Markers > 0 {
			flags = append(flags, fmt.Sprintf("markers:%d", r.Markers))
		}
		flagStr := ""
		if len(flags) > 0 {
			flagStr = "  (" + strings.Join(flags, ", ") + ")"
		}
		fmt.Fprintf(stdout, "%-12s %-42s  words=%-4d links=%d(%d/%d)  %s%s\n",
			r.Collection, r.File, r.Words, r.Links, r.Inbound, r.Outbound, r.Title, flagStr)
	}
	return 0
}

type statsSummary struct {
	Docs       int     `json:"docs"`
	Entries    int     `json:"entries"`
	QueueItems int     `json:"queue_items"`
	Drafts     int     `json:"drafts"`
	Orphans    int     `json:"orphans"`
	Words      int     `json:"words"`
	Edges      int     `json:"edges"`
	AvgLinks   float64 `json:"avg_links"`
	Errors     int     `json:"errors"`
	Warnings   int     `json:"warnings"`
	Markers    int     `json:"markers"`
}

type collectionStats struct {
	Name       string `json:"name"`
	Docs       int    `json:"docs"`
	Entries    int    `json:"entries"`
	QueueItems int    `json:"queue_items"`
	Drafts     int    `json:"drafts"`
	Orphans    int    `json:"orphans"`
	Words      int    `json:"words"`
	Errors     int    `json:"errors"`
	Warnings   int    `json:"warnings"`
	Markers    int    `json:"markers"`
}

type tagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type linkStat struct {
	File       string `json:"file"`
	Collection string `json:"collection"`
	Title      string `json:"title"`
	Inbound    int    `json:"inbound"`
	Outbound   int    `json:"outbound"`
	Total      int    `json:"total"`
}

type statsOutput struct {
	Summary     statsSummary      `json:"summary"`
	Collections []collectionStats `json:"collections"`
	Tags        []tagCount        `json:"tags,omitempty"`
	Links       []linkStat        `json:"links,omitempty"`
}

func runStats(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	var showTags, showLinks bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&showTags, "tags", false, "include tag breakdown (excludes workflow_tags)")
	fs.BoolVar(&showLinks, "links", false, "include link density breakdown")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	if _, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "stats"); !ok {
		return code
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "stats", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "stats", err.Error())
		return 2
	}

	v, err := vault.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "stats", err.Error())
		return 2
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	colErrs := make(map[string]int)
	colWarns := make(map[string]int)
	for _, d := range rep.Errors {
		colErrs[d.Collection]++
	}
	for _, d := range rep.Warnings {
		colWarns[d.Collection]++
	}

	out := statsOutput{}
	tagCounts := make(map[string]int)
	var linkStats []linkStat
	includedPaths := make(map[string]bool)

	for _, colName := range cfg.CollectionOrder {
		if collection != "" && colName != collection {
			continue
		}
		cs := collectionStats{
			Name:     colName,
			Errors:   colErrs[colName],
			Warnings: colWarns[colName],
		}
		for _, doc := range v.ByCollection[colName] {
			includedPaths[doc.RelPath] = true
			cs.Docs++
			cs.Entries += len(doc.Entries)
			cs.QueueItems += doc.ListSectionCount
			cs.Words += doc.WordCount
			cs.Markers += len(doc.Markers)
			if doc.IsDraft {
				cs.Drafts++
			}
			if g.IsOrphan(doc.RelPath) {
				cs.Orphans++
			}
			// Exclude workflow_tags (use TopicTags).
			for _, t := range doc.TopicTags {
				tagCounts[t]++
			}
			inC := g.InboundCount(doc.RelPath)
			outC := g.OutboundCount(doc.RelPath)
			linkStats = append(linkStats, linkStat{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Title:      doc.Title,
				Inbound:    inC,
				Outbound:   outC,
				Total:      inC + outC,
			})
		}
		out.Collections = append(out.Collections, cs)
		out.Summary.Docs += cs.Docs
		out.Summary.Entries += cs.Entries
		out.Summary.QueueItems += cs.QueueItems
		out.Summary.Drafts += cs.Drafts
		out.Summary.Orphans += cs.Orphans
		out.Summary.Words += cs.Words
		out.Summary.Errors += cs.Errors
		out.Summary.Warnings += cs.Warnings
		out.Summary.Markers += cs.Markers
	}

	edgeCount := 0
	for _, e := range g.Edges {
		if collection == "" || includedPaths[e.Source] {
			edgeCount++
		}
	}
	out.Summary.Edges = edgeCount
	if out.Summary.Docs > 0 {
		out.Summary.AvgLinks = float64(edgeCount*2) / float64(out.Summary.Docs)
		out.Summary.AvgLinks = float64(int(out.Summary.AvgLinks*100+0.5)) / 100
	}

	if showTags {
		tags := make([]tagCount, 0, len(tagCounts))
		for t, c := range tagCounts {
			tags = append(tags, tagCount{Tag: t, Count: c})
		}
		// Deterministic tie-breaker: (-count, tag_asc).
		sort.Slice(tags, func(i, j int) bool {
			if tags[i].Count != tags[j].Count {
				return tags[i].Count > tags[j].Count
			}
			return tags[i].Tag < tags[j].Tag
		})
		out.Tags = tags
	}

	if showLinks {
		// Deterministic tie-breaker: (-total_links, path_asc).
		sort.Slice(linkStats, func(i, j int) bool {
			if linkStats[i].Total != linkStats[j].Total {
				return linkStats[i].Total > linkStats[j].Total
			}
			return linkStats[i].File < linkStats[j].File
		})
		out.Links = linkStats
	}

	if asJSON {
		_ = writeJSON(stdout, out)
		return 0
	}

	fmt.Fprintf(stdout, "Vault: %d docs, %d entries, %d queue items, %d drafts, %d orphans, %d words, %d edges (avg %.2f links/doc), %d errors, %d warnings, %d markers\n\n",
		out.Summary.Docs, out.Summary.Entries, out.Summary.QueueItems, out.Summary.Drafts,
		out.Summary.Orphans, out.Summary.Words, out.Summary.Edges, out.Summary.AvgLinks,
		out.Summary.Errors, out.Summary.Warnings, out.Summary.Markers)

	fmt.Fprintf(stdout, "%-14s %5s %7s %5s %6s %7s %7s %6s %7s\n",
		"COLLECTION", "DOCS", "ENTRIES", "QUEUE", "DRAFTS", "ORPHANS", "WORDS", "ERRORS", "MARKERS")
	for _, cs := range out.Collections {
		fmt.Fprintf(stdout, "%-14s %5d %7d %5d %6d %7d %7d %6d %7d\n",
			cs.Name, cs.Docs, cs.Entries, cs.QueueItems, cs.Drafts, cs.Orphans, cs.Words, cs.Errors, cs.Markers)
	}

	if showTags {
		fmt.Fprintln(stdout, "\nTags:")
		for _, tc := range out.Tags {
			fmt.Fprintf(stdout, "  %-32s %d\n", tc.Tag, tc.Count)
		}
	}
	if showLinks {
		fmt.Fprintln(stdout, "\nLinks:")
		for _, ls := range out.Links {
			fmt.Fprintf(stdout, "  %-42s total=%-3d in=%-3d out=%-3d\n", ls.File, ls.Total, ls.Inbound, ls.Outbound)
		}
	}
	return 0
}

type searchDocJSON struct {
	Collection string   `json:"collection"`
	File       string   `json:"file"`
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Date       string   `json:"date,omitempty"`
	Tags       []string `json:"tags"`
	Score      float64  `json:"score"`
	Snippet    string   `json:"snippet"`
}

type searchEntryJSON struct {
	vault.Entry
	Score   float64 `json:"score"`
	Snippet string  `json:"snippet"`
}

func runSearch(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection, tagFilter, since, until string
	var entriesMode, regexMode bool
	asJSON := globalJSON
	var limit int
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.StringVar(&tagFilter, "tag", "", "filter by tag or prefix")
	fs.BoolVar(&entriesMode, "entries", false, "search dated entries instead of documents")
	fs.StringVar(&since, "since", "", "filter on or after ISO date")
	fs.StringVar(&until, "until", "", "filter on or before ISO date")
	fs.BoolVar(&regexMode, "regex", false, "use Go regular expression matching")
	fs.IntVar(&limit, "limit", 20, "maximum results (0 for unlimited)")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "search")
	if !ok {
		return code
	}
	query := strings.TrimSpace(strings.Join(posArgs, " "))
	if query == "" && tagFilter == "" && collection == "" && since == "" && until == "" {
		emitCLIError(stdout, stderr, asJSON, "search", "query required")
		return 2
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "search", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "search", err.Error())
		return 2
	}

	v, err := vault.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "search", err.Error())
		return 2
	}
	idx := search.Build(v)
	opts := search.Options{
		Collection: collection,
		Tag:        tagFilter,
		Since:      since,
		Until:      until,
		Regex:      regexMode,
		Limit:      limit,
	}

	if entriesMode {
		hits, err := idx.SearchEntries(query, opts)
		if err != nil {
			emitCLIError(stdout, stderr, asJSON, "search", err.Error())
			return 2
		}
		if asJSON {
			out := make([]searchEntryJSON, 0, len(hits))
			for _, h := range hits {
				out = append(out, searchEntryJSON{
					Entry:   h.Entry,
					Score:   h.Score,
					Snippet: h.Snippet,
				})
			}
			_ = writeJSON(stdout, out)
			return 0
		}
		for _, h := range hits {
			fmt.Fprintf(stdout, "%.2f  %s  %s — %s\n", h.Score, h.Entry.Date, h.Entry.File, h.Entry.Title)
			if h.Snippet != "" {
				fmt.Fprintf(stdout, "      %s\n", h.Snippet)
			}
		}
		return 0
	}

	hits, err := idx.SearchDocs(query, opts)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "search", err.Error())
		return 2
	}
	if asJSON {
		out := make([]searchDocJSON, 0, len(hits))
		for _, h := range hits {
			tags := h.Doc.Tags
			if tags == nil {
				tags = []string{}
			}
			out = append(out, searchDocJSON{
				Collection: h.Doc.Collection,
				File:       h.Doc.RelPath,
				Slug:       h.Doc.Slug,
				Title:      h.Doc.Title,
				Date:       h.Doc.Date,
				Tags:       tags,
				Score:      h.Score,
				Snippet:    h.Snippet,
			})
		}
		_ = writeJSON(stdout, out)
		return 0
	}
	for _, h := range hits {
		fmt.Fprintf(stdout, "%.2f  %-42s  %s\n", h.Score, h.Doc.RelPath, h.Doc.Title)
		if h.Snippet != "" {
			fmt.Fprintf(stdout, "      %s\n", h.Snippet)
		}
	}
	return 0
}

type graphNodeJSON struct {
	ID         string   `json:"id"`
	Collection string   `json:"collection"`
	Title      string   `json:"title"`
	Slug       string   `json:"slug"`
	Tags       []string `json:"tags"`
	Inbound    int      `json:"inbound"`
	Outbound   int      `json:"outbound"`
	Degree     int      `json:"degree"`
	Orphan     bool     `json:"orphan"`
	Isolated   bool     `json:"isolated"`
}

func runGraph(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)

	cfgPath := globalCfg
	defaultFormat := "mermaid"
	if globalJSON {
		defaultFormat = "json"
	}
	var collection, format string
	var minDegree int
	var asJSON bool
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.StringVar(&format, "format", defaultFormat, "output format: mermaid|dot|json")
	fs.IntVar(&minDegree, "min-degree", 0, "minimum total degree (inbound + outbound)")
	fs.BoolVar(&asJSON, "json", globalJSON, "shorthand for --format json")

	preJSON := globalJSON || hasJSONFlag(args) || hasGraphJSONFormat(args)
	if _, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, preJSON, "graph"); !ok {
		return code
	}
	if asJSON {
		format = "json"
	}
	jsonMode := format == "json" || asJSON
	switch format {
	case "mermaid", "dot", "json":
	default:
		emitCLIError(stdout, stderr, jsonMode, "graph", fmt.Sprintf("invalid --format %q (use mermaid, dot, or json)", format))
		return 2
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, jsonMode, "graph", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, jsonMode, "graph", err.Error())
		return 2
	}

	v, err := vault.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, jsonMode, "graph", err.Error())
		return 2
	}
	g := graph.Build(v)

	var nodes []*vault.Document
	included := make(map[string]bool)
	for _, doc := range v.Docs {
		if collection != "" && doc.Collection != collection {
			continue
		}
		if g.TotalLinks(doc.RelPath) < minDegree {
			continue
		}
		nodes = append(nodes, doc)
		included[doc.RelPath] = true
	}

	var edges []graph.Edge
	for _, e := range g.Edges {
		if included[e.Source] && included[e.Target] {
			edges = append(edges, e)
		}
	}

	switch format {
	case "mermaid":
		fmt.Fprintln(stdout, "flowchart LR")
		idMap := make(map[string]string, len(nodes))
		for i, doc := range nodes {
			id := fmt.Sprintf("n%d", i)
			idMap[doc.RelPath] = id
			label := sanitizeMermaidLabel(doc.Title)
			fmt.Fprintf(stdout, "  %s[\"%s\"]\n", id, label)
		}
		for _, e := range edges {
			fmt.Fprintf(stdout, "  %s --> %s\n", idMap[e.Source], idMap[e.Target])
		}
	case "dot":
		fmt.Fprintln(stdout, "digraph meninx {")
		for _, doc := range nodes {
			fmt.Fprintf(stdout, "  %q [label=%q];\n", doc.RelPath, doc.Title)
		}
		for _, e := range edges {
			fmt.Fprintf(stdout, "  %q -> %q;\n", e.Source, e.Target)
		}
		fmt.Fprintln(stdout, "}")
	case "json":
		jsonNodes := make([]graphNodeJSON, 0, len(nodes))
		for _, doc := range nodes {
			tags := doc.TopicTags
			if tags == nil {
				tags = []string{}
			}
			inC := g.InboundCount(doc.RelPath)
			outC := g.OutboundCount(doc.RelPath)
			jsonNodes = append(jsonNodes, graphNodeJSON{
				ID:         doc.RelPath,
				Collection: doc.Collection,
				Title:      doc.Title,
				Slug:       doc.Slug,
				Tags:       tags,
				Inbound:    inC,
				Outbound:   outC,
				Degree:     inC + outC,
				Orphan:     g.IsOrphan(doc.RelPath),
				Isolated:   g.IsIsolated(doc.RelPath),
			})
		}
		var clusters [][]string
		for _, c := range g.Clusters() {
			var filtered []string
			for _, p := range c {
				if included[p] {
					filtered = append(filtered, p)
				}
			}
			if len(filtered) > 0 {
				clusters = append(clusters, filtered)
			}
		}
		if edges == nil {
			edges = []graph.Edge{}
		}
		if clusters == nil {
			clusters = [][]string{}
		}
		_ = writeJSON(stdout, map[string]any{
			"nodes":    jsonNodes,
			"edges":    edges,
			"clusters": clusters,
		})
	}
	return 0
}

func sanitizeMermaidLabel(s string) string {
	r := strings.NewReplacer(`"`, `'`, `<`, "&lt;", `>`, "&gt;", "\n", " ", "\r", "")
	return r.Replace(s)
}

func runNew(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)

	cfgPath := globalCfg
	var dryRun bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, nil)
	fs.BoolVar(&dryRun, "dry-run", false, "preview target path and rendered template without writing to disk")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "new")
	if !ok {
		return code
	}
	if len(posArgs) < 1 || len(posArgs) > 2 {
		emitCLIError(stdout, stderr, asJSON, "new", "usage: meninx new <collection> [target] [--dry-run]")
		return 2
	}
	colName := posArgs[0]
	target := ""
	if len(posArgs) == 2 {
		target = posArgs[1]
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "new", err.Error())
		return 2
	}

	res, err := scaffold.Create(cfg, scaffold.Options{
		Collection: colName,
		Target:     target,
		DryRun:     dryRun,
	})
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "new", err.Error())
		return 1
	}

	if asJSON {
		_ = writeJSON(stdout, res)
		return 0
	}
	if dryRun {
		fmt.Fprintf(stdout, "# dry-run: %s\n", res.RelPath)
		fmt.Fprint(stdout, res.Content)
		if !strings.HasSuffix(res.Content, "\n") {
			fmt.Fprintln(stdout)
		}
		return 0
	}
	fmt.Fprintln(stdout, res.RelPath)
	return 0
}

func runServe(args []string, globalCfg string, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)

	cfgPath := globalCfg
	var host string
	var port int
	var openBrowser, dryRun bool
	bindCommonFlags(fs, &cfgPath, nil)
	fs.StringVar(&host, "host", "127.0.0.1", "bind host (loopback 127.0.0.1 by default)")
	fs.IntVar(&port, "port", 0, "HTTP listen port (defaults to config serve.port or 1313)")
	fs.BoolVar(&openBrowser, "open", false, "open workspace URL in local browser")
	fs.BoolVar(&dryRun, "dry-run", false, "resolve config, target URL, and index vault without binding socket")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, false, "serve")
	if !ok {
		return code
	}
	if len(posArgs) > 1 {
		fmt.Fprintln(stderr, "usage: meninx serve [file|dir] [--port 1313] [--open] [--dry-run]")
		return 2
	}

	startDir := workDir
	targetArg := ""
	targetInsideWorkDir := false
	if len(posArgs) == 1 {
		targetArg = posArgs[0]
		absTarget := targetArg
		if !filepath.IsAbs(absTarget) {
			absTarget = filepath.Join(workDir, absTarget)
		}
		absTarget = filepath.Clean(absTarget)
		info, statErr := os.Stat(absTarget)
		if statErr != nil {
			fmt.Fprintf(stderr, "meninx serve: %v\n", statErr)
			return 2
		}
		if info.IsDir() {
			startDir = absTarget
		} else {
			startDir = filepath.Dir(absTarget)
		}
		if rel, err := filepath.Rel(workDir, absTarget); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			targetInsideWorkDir = true
		}
		targetArg = absTarget
	}

	cfg, err := loadConfig(cfgPath, startDir)
	if err != nil {
		fmt.Fprintf(stderr, "meninx serve: %v\n", err)
		return 2
	}
	// If target was inside workDir (e.g. `meninx serve notes/foo.md` in a non-git vault),
	// check workDir for a vault config before falling back to zero-config on the subdirectory.
	if cfgPath == "" && targetInsideWorkDir && cfg.Source == config.SourceDefaults && startDir != workDir {
		if wdCfg, wdErr := loadConfig("", workDir); wdErr == nil && wdCfg.Source != config.SourceDefaults {
			cfg = wdCfg
		}
	}
	if port == 0 {
		port = cfg.Serve.Port
	}
	if port < 1 || port > 65535 {
		fmt.Fprintf(stderr, "meninx serve: invalid port %d\n", port)
		return 2
	}

	srv, err := server.New(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "meninx serve: %v\n", err)
		return 1
	}

	initialPath, err := srv.ResolveTargetURL(targetArg)
	if err != nil {
		fmt.Fprintf(stderr, "meninx serve: %v\n", err)
		return 1
	}

	url := fmt.Sprintf("http://%s%s", net.JoinHostPort(host, strconv.Itoa(port)), initialPath)
	themeDesc := "default"
	if !cfg.Serve.UsesDefaultTheme() {
		sheets := cfg.Serve.StylesheetPaths()
		if len(sheets) == 0 {
			themeDesc = "bare"
		} else {
			themeDesc = strings.Join(sheets, ", ")
		}
	}

	if dryRun {
		fmt.Fprintf(stdout, "url: %s\nvault: %s\nconfig: %s\ntheme: %s\ndocs: %d\n",
			url, cfg.VaultRoot, cfg.Source, themeDesc, srv.DocCount())
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.StartWatcher(ctx); err != nil {
		fmt.Fprintf(stderr, "meninx serve: live-reload watcher disabled: %v\n", err)
	}

	onReady := func() {
		fmt.Fprintf(stdout, "meninx serving %s (%d docs, theme: %s)\n", url, srv.DocCount(), themeDesc)
		if openBrowser {
			go openLocalBrowser(url)
		}
	}

	if err := srv.ListenAndServeWithReady(ctx, host, port, onReady); err != nil {
		fmt.Fprintf(stderr, "meninx serve: %v\n", err)
		return 1
	}
	return 0
}

func openLocalBrowser(url string) {
	// Skip auto-open over SSH sessions to avoid confusing errors on remote boxes.
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		return
	}
	_ = cmd.Start()
}
