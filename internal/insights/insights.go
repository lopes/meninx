package insights

import (
	"math"
	"sort"
	"strings"

	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
)

// Summary aggregates cortex-wide or collection-scoped operational metrics.
type Summary struct {
	Docs         int     `json:"docs"`
	Entries      int     `json:"entries"`
	QueueItems   int     `json:"queue_items"`
	Drafts       int     `json:"drafts"`
	Connected    int     `json:"connected"`
	ConnectedPct float64 `json:"connected_pct"`
	Orphans      int     `json:"orphans"`
	Isolated     int     `json:"isolated"`
	Clusters     int     `json:"clusters"`
	Edges        int     `json:"edges"`
	AvgDegree    float64 `json:"avg_degree"`
	Words        int     `json:"words"`
	AvgWords     int     `json:"avg_words"`
	MedianWords  int     `json:"median_words"`
	Errors       int     `json:"errors"`
	Warnings     int     `json:"warnings"`
	Markers      int     `json:"markers"`
}

// CollectionSummary reports per-collection rollup metrics.
type CollectionSummary struct {
	Name       string  `json:"name"`
	Docs       int     `json:"docs"`
	Entries    int     `json:"entries"`
	QueueItems int     `json:"queue_items"`
	Drafts     int     `json:"drafts"`
	Orphans    int     `json:"orphans"`
	Words      int     `json:"words"`
	AvgWords   int     `json:"avg_words"`
	AvgDegree  float64 `json:"avg_degree"`
	Errors     int     `json:"errors"`
	Warnings   int     `json:"warnings"`
	Markers    int     `json:"markers"`
}

// TagCount pairs a topic tag (or top-level domain) with its document count.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// HistBucket is a labeled count bucket for word-count or link-density distributions.
type HistBucket struct {
	Bucket string `json:"bucket"`
	Count  int    `json:"count"`
}

// DocRow summarizes a single document for hub, orphan, weak-link, attention, or outlier lists.
type DocRow struct {
	File       string `json:"file"`
	URL        string `json:"url,omitempty"`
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

// ActivityRow aggregates dated entry counts by YYYY-MM period.
type ActivityRow struct {
	Period string `json:"period"`
	Count  int    `json:"count"`
}

// Report holds deterministic cortex insights shared by both the CLI and the HTTP workspace.
type Report struct {
	Collection     string              `json:"collection,omitempty"`
	Summary        Summary             `json:"summary"`
	Collections    []CollectionSummary `json:"collections"`
	Domains        []TagCount          `json:"domains"`
	Tags           []TagCount          `json:"tags"`
	LinkHistogram  []HistBucket        `json:"link_histogram"`
	WordHistogram  []HistBucket        `json:"word_histogram"`
	TopHubs        []DocRow            `json:"top_hubs"`
	Orphans        []DocRow            `json:"orphans"`
	OrphansTotal   int                 `json:"orphans_total"`
	WeakLinks      []DocRow            `json:"weak_links"`
	WeakLinksTotal int                 `json:"weak_links_total"`
	AttentionDocs  []DocRow            `json:"attention_docs"`
	AttentionTotal int                 `json:"attention_total"`
	ShortestDocs   []DocRow            `json:"shortest_docs"`
	LongestDocs    []DocRow            `json:"longest_docs"`
	EntryActivity  []ActivityRow       `json:"entry_activity"`
	QueueAnchor    string              `json:"-"`
}

// Compute builds deterministic cortex-wide or collection-scoped insights from the loaded
// cortex, graph, and rule evaluation report.
func Compute(v *cortex.Cortex, g *graph.Graph, rep *rules.Report, colFilter string) Report {
	inScope := func(c string) bool {
		return colFilter == "" || c == colFilter
	}

	errByFile := make(map[string]int)
	warnByFile := make(map[string]int)
	errByCol := make(map[string]int)
	warnByCol := make(map[string]int)
	if rep != nil {
		for _, d := range rep.Errors {
			errByFile[d.File]++
			errByCol[d.Collection]++
		}
		for _, d := range rep.Warnings {
			warnByFile[d.File]++
			warnByCol[d.Collection]++
		}
	}

	delim := ""
	if v.Config != nil {
		delim = v.Config.Tags.Delimiter
	}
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

	includedPaths := make(map[string]bool)
	var scopedIDs []string
	var wordCounts []int
	var allHubs []DocRow
	var allOrphans []DocRow
	var allWeak []DocRow
	var allAttention []DocRow
	var allDocs []DocRow

	var sum Summary
	var totalDegree int
	queueAnchor := ""

	for _, doc := range v.Docs {
		if !inScope(doc.Collection) {
			continue
		}
		includedPaths[doc.RelPath] = true
		scopedIDs = append(scopedIDs, doc.RelPath)
		sum.Docs++
		sum.Entries += len(doc.Entries)
		sum.Words += doc.WordCount
		wordCounts = append(wordCounts, doc.WordCount)
		if doc.ListSectionCount > 0 {
			sum.QueueItems += doc.ListSectionCount
			if queueAnchor == "" && v.Config != nil && v.Config.IsHomeCollection(doc.Collection) {
				queueAnchor = "#home-" + doc.Collection
			}
		}
		if doc.IsDraft {
			sum.Drafts++
		}
		sum.Markers += len(doc.Markers)

		inC := g.InboundCount(doc.RelPath)
		outC := g.OutboundCount(doc.RelPath)
		deg := inC + outC
		totalDegree += deg
		if deg > 0 {
			sum.Connected++
		} else {
			sum.Isolated++
		}
		isOrphan := g.IsOrphan(doc.RelPath)
		if isOrphan {
			sum.Orphans++
		}

		row := DocRow{
			File:       doc.RelPath,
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

		tallyTag := func(t string) {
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
		for _, t := range doc.TopicTags {
			tallyTag(t)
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
		var wfSet map[string]bool
		if len(doc.Entries) > 0 && len(doc.EffectiveRules.Tags.WorkflowTags) > 0 {
			wfSet = make(map[string]bool, len(doc.EffectiveRules.Tags.WorkflowTags))
			for _, wt := range doc.EffectiveRules.Tags.WorkflowTags {
				wfSet[wt] = true
			}
		}
		for _, e := range doc.Entries {
			if len(e.Date) >= 7 {
				entryMonths[e.Date[:7]]++
			}
			for _, t := range e.Tags {
				if wfSet[t] {
					continue
				}
				tallyTag(t)
			}
		}
	}

	if rep != nil {
		for _, d := range rep.Errors {
			if inScope(d.Collection) {
				sum.Errors++
			}
		}
		for _, d := range rep.Warnings {
			if inScope(d.Collection) {
				sum.Warnings++
			}
		}
	}

	var scopedEdges []graph.Edge
	for _, e := range g.Edges {
		if includedPaths[e.Source] && includedPaths[e.Target] {
			scopedEdges = append(scopedEdges, e)
		}
	}
	sum.Edges = len(scopedEdges)

	subClusters := computeSubgraphClusters(scopedIDs, scopedEdges)
	for _, c := range subClusters {
		if len(c) >= 2 {
			sum.Clusters++
		}
	}

	if sum.Docs > 0 {
		sum.AvgWords = int(math.Round(float64(sum.Words) / float64(sum.Docs)))
		sort.Ints(wordCounts)
		mid := len(wordCounts) / 2
		if len(wordCounts)%2 == 1 {
			sum.MedianWords = wordCounts[mid]
		} else {
			sum.MedianWords = (wordCounts[mid-1] + wordCounts[mid]) / 2
		}
		sum.AvgDegree = math.Round((float64(totalDegree)/float64(sum.Docs))*100) / 100
		sum.ConnectedPct = math.Round((float64(sum.Connected)*100/float64(sum.Docs))*10) / 10
	}

	sortTagMap := func(m map[string]int) []TagCount {
		out := make([]TagCount, 0, len(m))
		for t, c := range m {
			out = append(out, TagCount{Tag: t, Count: c})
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
	domains := []TagCount{}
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

	longest := make([]DocRow, len(allDocs))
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

	shortest := make([]DocRow, len(allDocs))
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

	colSummaries := make([]CollectionSummary, 0)
	if v.Config != nil {
		for _, name := range v.Config.CollectionOrder {
			if colFilter != "" && name != colFilter {
				continue
			}
			docs := v.ByCollection[name]
			cs := CollectionSummary{
				Name:     name,
				Docs:     len(docs),
				Errors:   errByCol[name],
				Warnings: warnByCol[name],
			}
			var cdeg int
			for _, d := range docs {
				cs.Entries += len(d.Entries)
				cs.QueueItems += d.ListSectionCount
				cs.Words += d.WordCount
				cs.Markers += len(d.Markers)
				if d.IsDraft {
					cs.Drafts++
				}
				if g.IsOrphan(d.RelPath) {
					cs.Orphans++
				}
				cdeg += g.TotalLinks(d.RelPath)
			}
			if len(docs) > 0 {
				cs.AvgWords = int(math.Round(float64(cs.Words) / float64(len(docs))))
				cs.AvgDegree = math.Round((float64(cdeg)/float64(len(docs)))*100) / 100
			}
			colSummaries = append(colSummaries, cs)
		}
	}

	linkHist := make([]HistBucket, 0, len(linkBuckets))
	for _, b := range linkBuckets {
		linkHist = append(linkHist, HistBucket{Bucket: b.label, Count: b.count})
	}
	wordHist := make([]HistBucket, 0, len(wordBuckets))
	for _, b := range wordBuckets {
		wordHist = append(wordHist, HistBucket{Bucket: b.label, Count: b.count})
	}

	entryAct := make([]ActivityRow, 0, len(entryMonths))
	for p, c := range entryMonths {
		entryAct = append(entryAct, ActivityRow{Period: p, Count: c})
	}
	sort.Slice(entryAct, func(i, j int) bool {
		return entryAct[i].Period < entryAct[j].Period
	})

	if topHubs == nil {
		topHubs = []DocRow{}
	}
	if allOrphans == nil {
		allOrphans = []DocRow{}
	}
	if allWeak == nil {
		allWeak = []DocRow{}
	}
	if allAttention == nil {
		allAttention = []DocRow{}
	}
	if shortest == nil {
		shortest = []DocRow{}
	}
	if longest == nil {
		longest = []DocRow{}
	}

	return Report{
		Collection:     colFilter,
		Summary:        sum,
		Collections:    colSummaries,
		Domains:        domains,
		Tags:           tags,
		LinkHistogram:  linkHist,
		WordHistogram:  wordHist,
		TopHubs:        topHubs,
		Orphans:        allOrphans,
		OrphansTotal:   orphansTotal,
		WeakLinks:      allWeak,
		WeakLinksTotal: weakTotal,
		AttentionDocs:  allAttention,
		AttentionTotal: attentionTotal,
		ShortestDocs:   shortest,
		LongestDocs:    longest,
		EntryActivity:  entryAct,
		QueueAnchor:    queueAnchor,
	}
}

func computeSubgraphClusters(ids []string, edges []graph.Edge) [][]string {
	adj := make(map[string][]string, len(ids))
	for _, id := range ids {
		adj[id] = nil
	}
	for _, e := range edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}
	sortedIDs := append([]string(nil), ids...)
	sort.Strings(sortedIDs)

	visited := make(map[string]bool, len(sortedIDs))
	var clusters [][]string
	for _, start := range sortedIDs {
		if visited[start] {
			continue
		}
		var comp []string
		queue := []string{start}
		visited[start] = true
		for len(queue) > 0 {
			curr := queue[0]
			queue = queue[1:]
			comp = append(comp, curr)
			for _, nb := range adj[curr] {
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		sort.Strings(comp)
		clusters = append(clusters, comp)
	}
	return clusters
}
