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
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/gitmeta"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/insights"
	"github.com/lopes/meninx/internal/rules"
	"github.com/lopes/meninx/internal/scaffold"
	"github.com/lopes/meninx/internal/search"
	"github.com/lopes/meninx/internal/server"
	"github.com/lopes/meninx/internal/site"
)

func runCheck(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	var staged bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&staged, "staged", false, "validate only staged cortex files against full graph")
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

	var stagedCortexPaths []string
	if staged {
		rawStaged, err := gitmeta.StagedFiles(cfg.CortexRoot)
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
			stagedCortexPaths = append(stagedCortexPaths, p)
		}
		if len(stagedCortexPaths) == 0 {
			if asJSON {
				_ = writeJSON(stdout, map[string]any{
					"ok":            true,
					"staged":        true,
					"checked_files": 0,
					"errors":        []rules.Diagnostic{},
					"warnings":      []rules.Diagnostic{},
				})
			} else {
				fmt.Fprintln(stdout, "OK (0 staged cortex files)")
			}
			return 0
		}
	}

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "check", err.Error())
		return 2
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	if staged {
		rep = rep.FilterStaged(stagedCortexPaths, v)
	}
	if collection != "" {
		rep = rep.FilterCollection(collection)
	}

	checkedCount := len(v.Docs)
	if staged {
		checkedCount = countStagedTargets(stagedCortexPaths, v)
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

func countStagedTargets(stagedRelPaths []string, v *cortex.Cortex) int {
	seen := make(map[string]bool, len(stagedRelPaths))
	for _, p := range stagedRelPaths {
		rel := strings.TrimPrefix(path.Clean(strings.TrimSpace(p)), "/")
		if rel == "" || rel == "." {
			continue
		}
		mapped := rel
		for _, doc := range v.Docs {
			if doc.BundleDir != "" && (rel == doc.BundleDir || strings.HasPrefix(rel, doc.BundleDir+"/")) {
				mapped = doc.RelPath
				break
			}
		}
		seen[mapped] = true
	}
	return len(seen)
}

func printDiagnostic(w io.Writer, d rules.Diagnostic) {
	loc := d.File
	if d.Line > 0 {
		loc = fmt.Sprintf("%s:%d", d.File, d.Line)
	}
	fmt.Fprintf(w, "%s [%s] %s: %s\n", strings.ToUpper(string(d.Severity)), d.Rule, loc, d.Message)
}

type listDocRow struct {
	Collection  string   `json:"collection"`
	File        string   `json:"file"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Date        string   `json:"date,omitempty"`
	Tags        []string `json:"tags"`
	Draft       bool     `json:"draft"`
	Orphan      bool     `json:"orphan"`
	Words       int      `json:"words"`
	Inbound     int      `json:"inbound"`
	Outbound    int      `json:"outbound"`
	Links       int      `json:"links"`
	Errors      int      `json:"errors"`
	Warnings    int      `json:"warnings"`
	Markers     int      `json:"markers"`
	Modified    string   `json:"modified"`
}

func runList(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection, since, until, tagFilter, sortBy string
	var entriesMode, draftOnly, orphanOnly, hasErrors, hasWarnings, hasMarkers bool
	var limit, minLinks, maxLinks int
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&entriesMode, "entries", false, "list dated entries instead of documents")
	fs.StringVar(&since, "since", "", "filter items on or after ISO date (YYYY-MM-DD)")
	fs.StringVar(&until, "until", "", "filter items on or before ISO date (YYYY-MM-DD)")
	fs.StringVar(&tagFilter, "tag", "", "filter by tag or hierarchical prefix")
	fs.BoolVar(&draftOnly, "draft", false, "only draft documents")
	fs.BoolVar(&orphanOnly, "orphan", false, "only orphan documents (0 inbound & 0 outbound)")
	fs.BoolVar(&hasErrors, "has-errors", false, "only documents with rule errors")
	fs.BoolVar(&hasWarnings, "has-warnings", false, "only documents with rule warnings")
	fs.BoolVar(&hasMarkers, "has-markers", false, "only documents or entries with tracked markers")
	fs.IntVar(&minLinks, "min-links", -1, "minimum total links (inbound + outbound)")
	fs.IntVar(&maxLinks, "max-links", -1, "maximum total links (inbound + outbound)")
	fs.IntVar(&limit, "limit", 0, "maximum results (0 for unlimited)")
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
	if limit < 0 {
		emitCLIError(stdout, stderr, asJSON, "list", "--limit must be >= 0")
		return 2
	}
	if minLinks < -1 {
		emitCLIError(stdout, stderr, asJSON, "list", "--min-links must be >= 0")
		return 2
	}
	if maxLinks < -1 {
		emitCLIError(stdout, stderr, asJSON, "list", "--max-links must be >= 0")
		return 2
	}
	if minLinks >= 0 && maxLinks >= 0 && minLinks > maxLinks {
		emitCLIError(stdout, stderr, asJSON, "list", "--min-links cannot exceed --max-links")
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

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "list", err.Error())
		return 2
	}

	if entriesMode {
		entries := make([]cortex.Entry, 0)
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
		if limit > 0 && len(entries) > limit {
			entries = entries[:limit]
		}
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
		if hasWarnings && warnCount[doc.RelPath] == 0 {
			continue
		}
		if hasMarkers && len(doc.Markers) == 0 {
			continue
		}
		inC := g.InboundCount(doc.RelPath)
		outC := g.OutboundCount(doc.RelPath)
		totalLinks := inC + outC
		if minLinks >= 0 && totalLinks < minLinks {
			continue
		}
		if maxLinks >= 0 && totalLinks > maxLinks {
			continue
		}
		tags := doc.Tags
		if tags == nil {
			tags = []string{}
		}
		modTimes[doc.RelPath] = doc.ModTime
		rows = append(rows, listDocRow{
			Collection:  doc.Collection,
			File:        doc.RelPath,
			Slug:        doc.Slug,
			Title:       doc.Title,
			Description: doc.Description,
			Date:        doc.Date,
			Tags:        tags,
			Draft:       doc.IsDraft,
			Orphan:      isOrphan,
			Words:       doc.WordCount,
			Inbound:     inC,
			Outbound:    outC,
			Links:       totalLinks,
			Errors:      errCount[doc.RelPath],
			Warnings:    warnCount[doc.RelPath],
			Markers:     len(doc.Markers),
			Modified:    doc.ModTime.UTC().Format(time.RFC3339),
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

	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}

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
	Docs         int     `json:"docs"`
	Entries      int     `json:"entries"`
	QueueItems   int     `json:"queue_items"`
	Drafts       int     `json:"drafts"`
	Connected    int     `json:"connected"`
	ConnectedPct float64 `json:"connected_pct"`
	Orphans      int     `json:"orphans"`
	Isolated     int     `json:"isolated"`
	Clusters     int     `json:"clusters"`
	Words        int     `json:"words"`
	AvgWords     int     `json:"avg_words"`
	MedianWords  int     `json:"median_words"`
	Edges        int     `json:"edges"`
	AvgLinks     float64 `json:"avg_links"`
	Errors       int     `json:"errors"`
	Warnings     int     `json:"warnings"`
	Markers      int     `json:"markers"`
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
	Summary        statsSummary                 `json:"summary"`
	Collections    []insights.CollectionSummary `json:"collections"`
	Tags           []insights.TagCount          `json:"tags,omitempty"`
	Links          []linkStat                   `json:"links,omitempty"`
	Domains        []insights.TagCount          `json:"domains,omitempty"`
	LinkHistogram  []insights.HistBucket        `json:"link_histogram,omitempty"`
	WordHistogram  []insights.HistBucket        `json:"word_histogram,omitempty"`
	TopHubs        []insights.DocRow            `json:"top_hubs,omitempty"`
	Orphans        []insights.DocRow            `json:"orphans,omitempty"`
	OrphansTotal   int                          `json:"orphans_total,omitempty"`
	WeakLinks      []insights.DocRow            `json:"weak_links,omitempty"`
	WeakLinksTotal int                          `json:"weak_links_total,omitempty"`
	AttentionDocs  []insights.DocRow            `json:"attention_docs,omitempty"`
	AttentionTotal int                          `json:"attention_total,omitempty"`
	ShortestDocs   []insights.DocRow            `json:"shortest_docs,omitempty"`
	LongestDocs    []insights.DocRow            `json:"longest_docs,omitempty"`
	EntryActivity  []insights.ActivityRow       `json:"entry_activity,omitempty"`
}

func runStats(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	var showTags, showLinks, showInsights bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&showTags, "tags", false, "include tag breakdown (excludes workflow_tags)")
	fs.BoolVar(&showLinks, "links", false, "include link density breakdown")
	fs.BoolVar(&showInsights, "insights", false, "include dashboard insights (hubs, weak links, outliers, histograms, domains)")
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

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "stats", err.Error())
		return 2
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)
	ins := insights.Compute(v, g, rep, collection)

	// Keep edges backward-compatible (outgoing edges from scoped collection when filtered),
	// while avg_links uses insights.AvgDegree (mean total inbound+outbound links per doc)
	// so `meninx stats -c <col>` matches `/api/stats?c=<col>` and `links[].total`.
	includedPaths := make(map[string]bool)
	var linkStats []linkStat
	for _, colName := range cfg.CollectionOrder {
		if collection != "" && colName != collection {
			continue
		}
		for _, doc := range v.ByCollection[colName] {
			includedPaths[doc.RelPath] = true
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
	}
	edgeCount := 0
	for _, e := range g.Edges {
		if collection == "" || includedPaths[e.Source] {
			edgeCount++
		}
	}
	avgLinks := ins.Summary.AvgDegree

	out := statsOutput{
		Summary: statsSummary{
			Docs:         ins.Summary.Docs,
			Entries:      ins.Summary.Entries,
			QueueItems:   ins.Summary.QueueItems,
			Drafts:       ins.Summary.Drafts,
			Connected:    ins.Summary.Connected,
			ConnectedPct: ins.Summary.ConnectedPct,
			Orphans:      ins.Summary.Orphans,
			Isolated:     ins.Summary.Isolated,
			Clusters:     ins.Summary.Clusters,
			Words:        ins.Summary.Words,
			AvgWords:     ins.Summary.AvgWords,
			MedianWords:  ins.Summary.MedianWords,
			Edges:        edgeCount,
			AvgLinks:     avgLinks,
			Errors:       ins.Summary.Errors,
			Warnings:     ins.Summary.Warnings,
			Markers:      ins.Summary.Markers,
		},
		Collections: ins.Collections,
	}

	if showTags {
		out.Tags = ins.Tags
	}
	if showLinks {
		sort.Slice(linkStats, func(i, j int) bool {
			if linkStats[i].Total != linkStats[j].Total {
				return linkStats[i].Total > linkStats[j].Total
			}
			return linkStats[i].File < linkStats[j].File
		})
		out.Links = linkStats
	}
	if showInsights {
		out.Domains = ins.Domains
		out.LinkHistogram = ins.LinkHistogram
		out.WordHistogram = ins.WordHistogram
		out.TopHubs = ins.TopHubs
		out.Orphans = ins.Orphans
		out.OrphansTotal = ins.OrphansTotal
		out.WeakLinks = ins.WeakLinks
		out.WeakLinksTotal = ins.WeakLinksTotal
		out.AttentionDocs = ins.AttentionDocs
		out.AttentionTotal = ins.AttentionTotal
		out.ShortestDocs = ins.ShortestDocs
		out.LongestDocs = ins.LongestDocs
		out.EntryActivity = ins.EntryActivity
	}

	if asJSON {
		_ = writeJSON(stdout, out)
		return 0
	}

	fmt.Fprintf(stdout, "Cortex: %d docs (%d connected, %.1f%%), %d entries, %d queue items, %d drafts, %d orphans, %d words (med %dw / avg %dw), %d edges (avg %.2f links/doc), %d errors, %d warnings, %d markers\n\n",
		out.Summary.Docs, out.Summary.Connected, out.Summary.ConnectedPct,
		out.Summary.Entries, out.Summary.QueueItems, out.Summary.Drafts,
		out.Summary.Orphans, out.Summary.Words, out.Summary.MedianWords, out.Summary.AvgWords,
		out.Summary.Edges, out.Summary.AvgLinks,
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
	if showInsights {
		fmt.Fprintln(stdout, "\nTop Connected Hubs:")
		if len(out.TopHubs) == 0 {
			fmt.Fprintln(stdout, "  (none)")
		}
		for _, h := range out.TopHubs {
			fmt.Fprintf(stdout, "  %-42s deg=%-3d (in=%d out=%d)  %s\n", h.File, h.Degree, h.Inbound, h.Outbound, h.Title)
		}
		if out.OrphansTotal > 0 || out.WeakLinksTotal > 0 || out.AttentionTotal > 0 {
			fmt.Fprintln(stdout, "\nNeeds Attention:")
			if out.OrphansTotal > 0 {
				fmt.Fprintf(stdout, "  Tracked Orphans (%d):\n", out.OrphansTotal)
				for _, d := range out.Orphans {
					fmt.Fprintf(stdout, "    %-42s %dw  %s\n", d.File, d.Words, d.Title)
				}
			}
			if out.WeakLinksTotal > 0 {
				fmt.Fprintf(stdout, "  Weakly Linked — 1 link (%d):\n", out.WeakLinksTotal)
				for _, d := range out.WeakLinks {
					fmt.Fprintf(stdout, "    %-42s (in=%d out=%d)  %s\n", d.File, d.Inbound, d.Outbound, d.Title)
				}
			}
			if out.AttentionTotal > 0 {
				fmt.Fprintf(stdout, "  Diagnostics / Markers (%d):\n", out.AttentionTotal)
				for _, d := range out.AttentionDocs {
					fmt.Fprintf(stdout, "    %-42s err=%d warn=%d markers=%d  %s\n", d.File, d.Errors, d.Warnings, d.Markers, d.Title)
				}
			}
		}
		if len(out.Domains) > 0 {
			fmt.Fprintln(stdout, "\nTag Domains:")
			for _, dom := range out.Domains {
				fmt.Fprintf(stdout, "  %-24s %d\n", dom.Tag, dom.Count)
			}
		}
		if len(out.LongestDocs) > 0 {
			fmt.Fprintln(stdout, "\nWord Count Outliers:")
			fmt.Fprintln(stdout, "  Longest:")
			for _, d := range out.LongestDocs[:min(3, len(out.LongestDocs))] {
				fmt.Fprintf(stdout, "    %-42s %dw  %s\n", d.File, d.Words, d.Title)
			}
			fmt.Fprintln(stdout, "  Shortest:")
			for _, d := range out.ShortestDocs[:min(3, len(out.ShortestDocs))] {
				fmt.Fprintf(stdout, "    %-42s %dw  %s\n", d.File, d.Words, d.Title)
			}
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
	cortex.Entry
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

	v, err := cortex.Load(cfg)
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

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, jsonMode, "graph", err.Error())
		return 2
	}
	g := graph.Build(v)

	var nodes []*cortex.Document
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
	if err := validateCollectionFlag(cfg, colName); err != nil {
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

type buildJSONOutput struct {
	OK                bool   `json:"ok"`
	OutDir            string `json:"out_dir"`
	BaseURL           string `json:"base_url"`
	Posts             int    `json:"posts"`
	Pages             int    `json:"pages"`
	Tags              int    `json:"tags"`
	Assets            int    `json:"assets"`
	FilesWritten      int    `json:"files_written"`
	HasMath           bool   `json:"has_math"`
	HasMermaid        bool   `json:"has_mermaid"`
	DraftsIncluded    bool   `json:"drafts_included"`
	AnalyticsDisabled bool   `json:"analytics_disabled"`
	DurationMs        int64  `json:"duration_ms"`
}

func runBuild(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)

	cfgPath := globalCfg
	var outFlag, baseURLFlag string
	var clean, drafts, noAnalytics bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, nil)
	fs.StringVar(&outFlag, "out", "", "override build.out_dir (cwd-relative or absolute directory)")
	fs.BoolVar(&clean, "clean", false, "prune stale files inside out_dir after writing fresh files")
	fs.BoolVar(&drafts, "drafts", false, "include draft documents in output")
	fs.BoolVar(&noAnalytics, "no-analytics", false, "suppress external analytics beacons in built HTML")
	fs.StringVar(&baseURLFlag, "base-url", "", "override build.base_url (origin-only http:// or https://)")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON summary")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "build")
	if !ok {
		return code
	}
	if len(posArgs) > 0 {
		emitCLIError(stdout, stderr, asJSON, "build", "usage: meninx build [--out <dir>] [--clean] [--drafts] [--no-analytics] [--base-url <url>] [--json]")
		return 2
	}

	if strings.TrimSpace(baseURLFlag) != "" {
		normBase, err := config.ValidateBaseURL(baseURLFlag)
		if err != nil {
			emitCLIError(stdout, stderr, asJSON, "build", fmt.Sprintf("--base-url: %v", err))
			return 2
		}
		baseURLFlag = normBase
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "build", err.Error())
		return 2
	}
	if cfg.Build == nil || len(cfg.Build.Collections) == 0 {
		emitCLIError(stdout, stderr, asJSON, "build", "build configuration is required: declare build.collections and build.base_url in config.yaml")
		return 2
	}

	displayOut := cfg.Build.OutDir
	absOut := filepath.Join(cfg.CortexRoot, filepath.FromSlash(cfg.Build.OutDir))
	if strings.TrimSpace(outFlag) != "" {
		displayOut = outFlag
		if filepath.IsAbs(outFlag) {
			absOut = filepath.Clean(outFlag)
		} else {
			absOut = filepath.Clean(filepath.Join(workDir, outFlag))
		}
	}

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "build", err.Error())
		return 2
	}
	g := graph.Build(v)

	t0 := time.Now()
	art, err := site.Build(cfg, v, g, site.Options{
		IncludeDrafts:    drafts,
		BaseURL:          baseURLFlag,
		DisableAnalytics: noAnalytics,
	})
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "build", err.Error())
		return 1
	}

	if err := site.Write(absOut, cfg.CortexRoot, cfg, art, clean); err != nil {
		emitCLIError(stdout, stderr, asJSON, "build", err.Error())
		return 1
	}
	durationMs := time.Since(t0).Milliseconds()

	if asJSON {
		_ = writeJSON(stdout, buildJSONOutput{
			OK:                true,
			OutDir:            displayOut,
			BaseURL:           art.Stats.BaseURL,
			Posts:             art.Stats.Posts,
			Pages:             art.Stats.Pages,
			Tags:              art.Stats.Tags,
			Assets:            art.Stats.Assets,
			FilesWritten:      art.Stats.FilesWritten,
			HasMath:           art.Stats.HasMath,
			HasMermaid:        art.Stats.HasMermaid,
			DraftsIncluded:    art.Stats.DraftsIncluded,
			AnalyticsDisabled: art.Stats.AnalyticsDisabled,
			DurationMs:        durationMs,
		})
		return 0
	}

	var modeTags []string
	if drafts {
		modeTags = append(modeTags, "drafts")
	}
	if noAnalytics {
		modeTags = append(modeTags, "no-analytics")
	}
	modeSuffix := ""
	if len(modeTags) > 0 {
		modeSuffix = " [" + strings.Join(modeTags, ", ") + "]"
	}
	fmt.Fprintf(stdout, "built %d files -> %s (%d posts, %d pages, %d tags, %d assets, %dms)%s\n",
		art.Stats.FilesWritten, displayOut, art.Stats.Posts, art.Stats.Pages, art.Stats.Tags, art.Stats.Assets, durationMs, modeSuffix)
	return 0
}

type serveDryRunJSON struct {
	OK     bool   `json:"ok"`
	Mode   string `json:"mode"`
	URL    string `json:"url"`
	Cortex string `json:"cortex"`
	Config string `json:"config"`
	Theme  string `json:"theme"`
	Docs   int    `json:"docs"`
}

type serveSiteDryRunJSON struct {
	OK     bool   `json:"ok"`
	Mode   string `json:"mode"`
	URL    string `json:"url"`
	Cortex string `json:"cortex"`
	Config string `json:"config"`
	Theme  string `json:"theme"`
	Posts  int    `json:"posts"`
	Pages  int    `json:"pages"`
	Files  int    `json:"files"`
	Drafts bool   `json:"drafts"`
}

func runServe(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)

	cfgPath := globalCfg
	var host string
	var port int
	var openBrowser, dryRun, siteMode, drafts bool
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, nil)
	fs.StringVar(&host, "host", "127.0.0.1", "bind host (loopback 127.0.0.1 by default)")
	fs.IntVar(&port, "port", 0, "HTTP listen port (defaults to config serve.port or 1313)")
	fs.BoolVar(&openBrowser, "open", false, "open workspace URL in local browser")
	fs.BoolVar(&dryRun, "dry-run", false, "resolve config, target URL, and index cortex without binding socket")
	fs.BoolVar(&siteMode, "site", false, "serve exact static site output from RAM (zero disk writes)")
	fs.BoolVar(&drafts, "drafts", false, "include draft documents (only valid with --site)")
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output (with --dry-run)")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "serve")
	if !ok {
		return code
	}
	if asJSON && !dryRun {
		emitCLIError(stdout, stderr, true, "serve", "--json is only supported with --dry-run")
		return 2
	}
	if drafts && !siteMode {
		emitCLIError(stdout, stderr, asJSON, "serve", "--drafts requires --site")
		return 2
	}
	if siteMode {
		if len(posArgs) > 0 {
			emitCLIError(stdout, stderr, asJSON, "serve", "usage: meninx serve --site [--drafts] [--port 1313] [--host 127.0.0.1] [--open] [--dry-run] [--json]")
			return 2
		}
		return runServeSite(cfgPath, host, port, openBrowser, dryRun, drafts, asJSON, stdout, stderr, workDir)
	}
	if len(posArgs) > 1 {
		emitCLIError(stdout, stderr, asJSON, "serve", "usage: meninx serve [file|dir] [--port 1313] [--open] [--dry-run] [--json]")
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
			emitCLIError(stdout, stderr, asJSON, "serve", statErr.Error())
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
		emitCLIError(stdout, stderr, asJSON, "serve", err.Error())
		return 2
	}
	// If target was inside workDir (e.g. `meninx serve notes/foo.md` in a non-git cortex),
	// check workDir for a cortex config before falling back to zero-config on the subdirectory.
	if cfgPath == "" && targetInsideWorkDir && cfg.Source == config.SourceDefaults && startDir != workDir {
		if wdCfg, wdErr := loadConfig("", workDir); wdErr == nil && wdCfg.Source != config.SourceDefaults {
			cfg = wdCfg
		}
	}
	if port == 0 {
		port = cfg.Serve.Port
	}
	if port < 1 || port > 65535 {
		emitCLIError(stdout, stderr, asJSON, "serve", fmt.Sprintf("invalid port %d", port))
		return 2
	}

	srv, err := server.New(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "serve", err.Error())
		return 1
	}

	initialPath, err := srv.ResolveTargetURL(targetArg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "serve", err.Error())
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
		if asJSON {
			_ = writeJSON(stdout, serveDryRunJSON{
				OK:     true,
				Mode:   "workspace",
				URL:    url,
				Cortex: cfg.CortexRoot,
				Config: string(cfg.Source),
				Theme:  themeDesc,
				Docs:   srv.DocCount(),
			})
			return 0
		}
		fmt.Fprintf(stdout, "url: %s\ncortex: %s\nconfig: %s\ntheme: %s\ndocs: %d\n",
			url, cfg.CortexRoot, cfg.Source, themeDesc, srv.DocCount())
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

func runServeSite(cfgPath, host string, port int, openBrowser, dryRun, drafts, asJSON bool, stdout, stderr io.Writer, workDir string) int {
	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "serve", err.Error())
		return 2
	}
	if cfg.Build == nil || len(cfg.Build.Collections) == 0 {
		emitCLIError(stdout, stderr, asJSON, "serve", "build configuration is required: declare build.collections and build.base_url in config.yaml")
		return 2
	}
	if port == 0 {
		port = cfg.Serve.Port
	}
	if port < 1 || port > 65535 {
		emitCLIError(stdout, stderr, asJSON, "serve", fmt.Sprintf("invalid port %d", port))
		return 2
	}

	previewHost := host
	if previewHost == "" {
		previewHost = "127.0.0.1"
	}
	baseURL := fmt.Sprintf("http://%s/", net.JoinHostPort(previewHost, strconv.Itoa(port)))

	siteSrv, err := server.NewSite(cfg, server.SiteOptions{
		IncludeDrafts: drafts,
		BaseURL:       baseURL,
	})
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "serve", err.Error())
		return 1
	}

	themeDesc := "default"
	if !cfg.Build.UsesDefaultTheme() {
		sheets := cfg.Build.StylesheetPaths()
		if len(sheets) == 0 {
			themeDesc = "bare"
		} else {
			themeDesc = strings.Join(sheets, ", ")
		}
	}
	st := siteSrv.Stats()

	if dryRun {
		if asJSON {
			_ = writeJSON(stdout, serveSiteDryRunJSON{
				OK:     true,
				Mode:   "site",
				URL:    baseURL,
				Cortex: cfg.CortexRoot,
				Config: string(cfg.Source),
				Theme:  themeDesc,
				Posts:  st.Posts,
				Pages:  st.Pages,
				Files:  st.FilesWritten,
				Drafts: drafts,
			})
			return 0
		}
		fmt.Fprintf(stdout, "mode: site\nurl: %s\ncortex: %s\nconfig: %s\ntheme: %s\nposts: %d\npages: %d\nfiles: %d\ndrafts: %v\n",
			baseURL, cfg.CortexRoot, cfg.Source, themeDesc, st.Posts, st.Pages, st.FilesWritten, drafts)
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := siteSrv.StartWatcher(ctx, func(rerr error) {
		fmt.Fprintf(stderr, "meninx serve --site: rebuild failed (keeping previous build): %v\n", rerr)
	}); err != nil {
		fmt.Fprintf(stderr, "meninx serve --site: file watcher disabled: %v\n", err)
	}

	onReady := func() {
		fmt.Fprintf(stdout, "meninx serving site %s (%d posts, %d pages, %d files, theme: %s)\n",
			baseURL, st.Posts, st.Pages, st.FilesWritten, themeDesc)
		if openBrowser {
			go openLocalBrowser(baseURL)
		}
	}

	if err := siteSrv.ListenAndServeWithReady(ctx, host, port, onReady); err != nil {
		fmt.Fprintf(stderr, "meninx serve --site: %v\n", err)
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
