package graph

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
)

var externalSchemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

// Edge represents a unique directed link from Source RelPath to Target RelPath.
type Edge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

// ResolvedLink captures full resolution metadata for an internal link found in a document.
type ResolvedLink struct {
	Raw                cortex.RawLink
	TargetDoc          *cortex.Document
	Resolved           bool
	IsSelf             bool
	IsWikilink         bool
	HasParentTraversal bool
	IsMDTarget         bool
	MatchedURLPrefix   bool
	Line               int
}

type prefixEntry struct {
	prefix string
	col    *config.CollectionConfig
}

// Graph holds the resolved cross-collection document graph and link metadata.
type Graph struct {
	Cortex        *cortex.Cortex
	Outbound      map[string][]string
	Inbound       map[string][]string
	Edges         []Edge
	ResolvedLinks map[string][]ResolvedLink

	byColRelSlug map[string]map[string]*cortex.Document
	byColSlug    map[string]map[string]*cortex.Document
	bySlug       map[string][]*cortex.Document
	byLowerSlug  map[string][]*cortex.Document
	urlPrefixes  []prefixEntry
}

// Build constructs the cross-collection graph from a loaded Cortex.
func Build(v *cortex.Cortex) *Graph {
	g := &Graph{
		Cortex:        v,
		Outbound:      make(map[string][]string, len(v.Docs)),
		Inbound:       make(map[string][]string, len(v.Docs)),
		ResolvedLinks: make(map[string][]ResolvedLink, len(v.Docs)),
		byColRelSlug:  make(map[string]map[string]*cortex.Document),
		byColSlug:     make(map[string]map[string]*cortex.Document),
		bySlug:        make(map[string][]*cortex.Document),
		byLowerSlug:   make(map[string][]*cortex.Document),
	}

	for _, colName := range v.Config.CollectionOrder {
		col := v.Config.Collections[colName]
		if col.URLPrefix != "" {
			g.urlPrefixes = append(g.urlPrefixes, prefixEntry{
				prefix: col.URLPrefix,
				col:    col,
			})
		}
	}
	sort.Slice(g.urlPrefixes, func(i, j int) bool {
		return len(g.urlPrefixes[i].prefix) > len(g.urlPrefixes[j].prefix)
	})

	for _, doc := range v.Docs {
		if g.byColRelSlug[doc.Collection] == nil {
			g.byColRelSlug[doc.Collection] = make(map[string]*cortex.Document)
		}
		g.byColRelSlug[doc.Collection][doc.RelSlug] = doc

		if g.byColSlug[doc.Collection] == nil {
			g.byColSlug[doc.Collection] = make(map[string]*cortex.Document)
		}
		if _, exists := g.byColSlug[doc.Collection][doc.Slug]; !exists {
			g.byColSlug[doc.Collection][doc.Slug] = doc
		}
		g.bySlug[doc.Slug] = append(g.bySlug[doc.Slug], doc)
		low := strings.ToLower(doc.Slug)
		g.byLowerSlug[low] = append(g.byLowerSlug[low], doc)
	}

	for _, doc := range v.Docs {
		seenTargets := make(map[string]bool)
		for _, raw := range doc.Links {
			if isIgnoredLink(raw, doc.EffectiveRules.Links.IgnorePrefixes) {
				continue
			}
			rl := g.ResolveLink(doc, raw)
			g.ResolvedLinks[doc.RelPath] = append(g.ResolvedLinks[doc.RelPath], rl)

			if rl.Resolved && !rl.IsSelf && rl.TargetDoc != nil {
				dst := rl.TargetDoc.RelPath
				if !seenTargets[dst] {
					seenTargets[dst] = true
					g.Outbound[doc.RelPath] = append(g.Outbound[doc.RelPath], dst)
					g.Inbound[dst] = append(g.Inbound[dst], doc.RelPath)
				}
			}
		}
	}

	for src, targets := range g.Outbound {
		sort.Strings(targets)
		g.Outbound[src] = targets
		for _, dst := range targets {
			g.Edges = append(g.Edges, Edge{Source: src, Target: dst})
		}
	}
	for dst, sources := range g.Inbound {
		sort.Strings(sources)
		g.Inbound[dst] = sources
	}
	sort.Slice(g.Edges, func(i, j int) bool {
		if g.Edges[i].Source != g.Edges[j].Source {
			return g.Edges[i].Source < g.Edges[j].Source
		}
		return g.Edges[i].Target < g.Edges[j].Target
	})

	return g
}

func isIgnoredLink(raw cortex.RawLink, ignorePrefixes []string) bool {
	target := strings.TrimSpace(raw.Target)
	if target == "" {
		// Pure #anchor or empty link.
		return true
	}
	if !raw.IsWikilink && externalSchemeRe.MatchString(target) {
		return true
	}
	for _, pref := range ignorePrefixes {
		if pref != "" && strings.HasPrefix(target, pref) {
			return true
		}
	}
	return false
}

// ResolveLink resolves a single RawLink from src against the indexed Cortex.
func (g *Graph) ResolveLink(src *cortex.Document, raw cortex.RawLink) ResolvedLink {
	target := strings.TrimSpace(raw.Target)
	// Strip query string BEFORE PathUnescape so malformed % sequences in query params
	// cannot abort path unescaping, then strip again in case %3f decoded into a query.
	if q := strings.IndexByte(target, '?'); q != -1 {
		target = target[:q]
	}
	if unescaped, err := url.PathUnescape(target); err == nil {
		target = unescaped
	}
	if q := strings.IndexByte(target, '?'); q != -1 {
		target = target[:q]
	}

	rl := ResolvedLink{
		Raw:                raw,
		IsWikilink:         raw.IsWikilink,
		HasParentTraversal: hasParentTraversal(target),
		IsMDTarget:         strings.HasSuffix(strings.ToLower(target), ".md"),
		Line:               raw.Line,
	}

	var dst *cortex.Document
	var matchedPrefix bool

	if raw.IsWikilink {
		dst = g.resolveWikilink(src, target)
	} else if strings.HasPrefix(target, "/") {
		dst, matchedPrefix = g.resolveCortexRootLink(target)
	} else {
		dst = g.resolveRelativeLink(src, target)
	}

	rl.MatchedURLPrefix = matchedPrefix
	if dst != nil {
		rl.TargetDoc = dst
		rl.Resolved = true
		rl.IsSelf = dst.RelPath == src.RelPath
	}
	return rl
}

func (g *Graph) resolveCortexRootLink(target string) (*cortex.Document, bool) {
	cleanedRoot := path.Clean(target)
	if !strings.HasPrefix(cleanedRoot, "/") {
		cleanedRoot = "/" + cleanedRoot
	}
	// Normalize trailing /index.html so /log/slug/index.html resolves identically to /log/slug/.
	if strings.HasSuffix(strings.ToLower(cleanedRoot), "/index.html") {
		cleanedRoot = cleanedRoot[:len(cleanedRoot)-len("index.html")]
	}

	// 1. Check collection url_prefix mappings (e.g., /log/<slug>/ -> posts/<slug>/index.md).
	for _, pe := range g.urlPrefixes {
		trimmedTarget := cleanedRoot
		if !strings.HasSuffix(trimmedTarget, "/") {
			trimmedTarget += "/"
		}
		if strings.HasPrefix(trimmedTarget, pe.prefix) {
			rest := strings.Trim(strings.TrimPrefix(trimmedTarget, pe.prefix), "/")
			if rest != "" {
				if doc := g.byColRelSlug[pe.col.Name][rest]; doc != nil {
					return doc, true
				}
				if doc := g.byColSlug[pe.col.Name][rest]; doc != nil {
					return doc, true
				}
			}
		}
	}

	// 2. Direct cortex-relative path lookup.
	cleaned := strings.TrimPrefix(cleanedRoot, "/")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return nil, false
	}
	return g.lookupDocPath(cleaned), false
}

func (g *Graph) resolveRelativeLink(src *cortex.Document, target string) *cortex.Document {
	baseDir := path.Dir(src.RelPath)
	var joined string
	if baseDir == "." {
		joined = path.Clean(target)
	} else {
		joined = path.Clean(baseDir + "/" + target)
	}
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return nil
	}
	return g.lookupDocPath(joined)
}

func (g *Graph) resolveWikilink(src *cortex.Document, target string) *cortex.Document {
	t := strings.TrimPrefix(strings.TrimSpace(target), "/")
	if t == "" {
		return nil
	}
	// If path-like, try direct lookup and collection-relative lookup.
	if strings.Contains(t, "/") {
		if doc := g.lookupDocPath(t); doc != nil {
			return doc
		}
		if doc := g.resolveRelativeLink(src, t); doc != nil {
			return doc
		}
	}

	// Sibling match in same directory.
	if doc := g.resolveRelativeLink(src, t); doc != nil {
		return doc
	}

	stem := strings.TrimSuffix(t, ".md")
	// Same collection slug match first.
	if doc := g.byColSlug[src.Collection][stem]; doc != nil {
		return doc
	}
	// Cross-collection exact slug match.
	if docs := g.bySlug[stem]; len(docs) > 0 {
		return docs[0]
	}
	// Case-insensitive slug fallback.
	if docs := g.byLowerSlug[strings.ToLower(stem)]; len(docs) > 0 {
		return docs[0]
	}
	return nil
}

func (g *Graph) lookupDocPath(rel string) *cortex.Document {
	rel = strings.TrimSuffix(rel, "/")
	if doc := g.Cortex.ByRelPath[rel]; doc != nil {
		return doc
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".md") {
		if doc := g.Cortex.ByRelPath[rel+".md"]; doc != nil {
			return doc
		}
		if owner := g.Cortex.Config.OwnerCollection(rel + "/index.md"); owner != nil && owner.Layout == config.LayoutBundle {
			idx := owner.IndexFile
			if idx == "" {
				idx = config.DefaultIndexFile
			}
			if doc := g.Cortex.ByRelPath[rel+"/"+idx]; doc != nil {
				return doc
			}
		}
		if doc := g.Cortex.ByRelPath[rel+"/index.md"]; doc != nil {
			return doc
		}
	}
	return nil
}

func hasParentTraversal(target string) bool {
	for _, seg := range strings.Split(target, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// InboundCount returns the number of unique documents linking into relPath.
func (g *Graph) InboundCount(relPath string) int {
	return len(g.Inbound[relPath])
}

// OutboundCount returns the number of unique documents linked from relPath.
func (g *Graph) OutboundCount(relPath string) int {
	return len(g.Outbound[relPath])
}

// TotalLinks returns inbound + outbound degree for relPath.
func (g *Graph) TotalLinks(relPath string) int {
	return len(g.Inbound[relPath]) + len(g.Outbound[relPath])
}

// IsIsolated reports true when relPath has zero inbound and zero outbound edges (raw topology).
func (g *Graph) IsIsolated(relPath string) bool {
	return len(g.Inbound[relPath]) == 0 && len(g.Outbound[relPath]) == 0
}

// IsOrphan reports true when relPath has zero inbound and zero outbound edges
// and is not exempted from orphan tracking via rules.ignore or orphans.exempt_tags.
func (g *Graph) IsOrphan(relPath string) bool {
	if !g.IsIsolated(relPath) {
		return false
	}
	if doc := g.Cortex.ByRelPath[relPath]; doc != nil && doc.IsOrphanExempt() {
		return false
	}
	return true
}

// Clusters computes undirected connected components across all indexed documents,
// deterministically sorted by descending size then ascending first document path.
func (g *Graph) Clusters() [][]string {
	visited := make(map[string]bool, len(g.Cortex.Docs))
	var clusters [][]string

	for _, doc := range g.Cortex.Docs {
		if visited[doc.RelPath] {
			continue
		}
		var comp []string
		queue := []string{doc.RelPath}
		visited[doc.RelPath] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nxt := range g.Outbound[cur] {
				if !visited[nxt] {
					visited[nxt] = true
					queue = append(queue, nxt)
				}
			}
			for _, prev := range g.Inbound[cur] {
				if !visited[prev] {
					visited[prev] = true
					queue = append(queue, prev)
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
