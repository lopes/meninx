package rules

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
)

// Severity distinguishes failing errors from advisory warnings.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Diagnostic represents a single rule violation or advisory warning.
type Diagnostic struct {
	File       string   `json:"file"`
	Collection string   `json:"collection"`
	Rule       string   `json:"rule"`
	Severity   Severity `json:"severity"`
	Line       int      `json:"line,omitempty"`
	Message    string   `json:"message"`
}

// Report aggregates all errors and warnings produced by rule evaluation.
type Report struct {
	Errors   []Diagnostic `json:"errors"`
	Warnings []Diagnostic `json:"warnings"`
}

// HasErrors reports whether any error-severity diagnostics exist.
func (r *Report) HasErrors() bool {
	return len(r.Errors) > 0
}

// ErrorsForPath returns all error diagnostics for a specific cortex-relative POSIX path.
func (r *Report) ErrorsForPath(relPath string) []Diagnostic {
	var out []Diagnostic
	for _, d := range r.Errors {
		if d.File == relPath {
			out = append(out, d)
		}
	}
	return out
}

// WarningsForPath returns all warning diagnostics for a specific cortex-relative POSIX path.
func (r *Report) WarningsForPath(relPath string) []Diagnostic {
	var out []Diagnostic
	for _, d := range r.Warnings {
		if d.File == relPath {
			out = append(out, d)
		}
	}
	return out
}

// FilterCollection returns a new Report containing only diagnostics for the named collection.
func (r *Report) FilterCollection(collection string) *Report {
	if collection == "" {
		return r
	}
	out := &Report{
		Errors:   []Diagnostic{},
		Warnings: []Diagnostic{},
	}
	for _, d := range r.Errors {
		if d.Collection == collection {
			out.Errors = append(out.Errors, d)
		}
	}
	for _, d := range r.Warnings {
		if d.Collection == collection {
			out.Warnings = append(out.Warnings, d)
		}
	}
	return out
}

// FilterStaged filters a full-cortex Report strictly to staged paths, mapping staged bundle
// companion files (e.g. posts/<slug>/og.webp) to their owning bundle document.
func (r *Report) FilterStaged(stagedRelPaths []string, v *cortex.Cortex) *Report {
	targets := make(map[string]bool, len(stagedRelPaths)*2)
	for _, p := range stagedRelPaths {
		rel := strings.TrimPrefix(path.Clean(strings.TrimSpace(p)), "/")
		if rel == "" || rel == "." {
			continue
		}
		targets[rel] = true
		// Map any file inside a bundle directory to its owning bundle index document.
		for _, doc := range v.Docs {
			if doc.BundleDir != "" && (rel == doc.BundleDir || strings.HasPrefix(rel, doc.BundleDir+"/")) {
				targets[doc.RelPath] = true
			}
		}
	}

	matchesStaged := func(file string) bool {
		if targets[file] {
			return true
		}
		// Catch directory-level layout issues (e.g. illegal subdir in flat collection)
		// when a file inside that directory is staged.
		prefix := file + "/"
		for staged := range targets {
			if strings.HasPrefix(staged, prefix) {
				return true
			}
		}
		return false
	}

	out := &Report{
		Errors:   []Diagnostic{},
		Warnings: []Diagnostic{},
	}
	for _, d := range r.Errors {
		if matchesStaged(d.File) {
			out.Errors = append(out.Errors, d)
		}
	}
	for _, d := range r.Warnings {
		if matchesStaged(d.File) {
			out.Warnings = append(out.Warnings, d)
		}
	}
	return out
}

type evaluator struct {
	v       *cortex.Cortex
	g       *graph.Graph
	reCache map[string]*regexp.Regexp
	report  *Report
}

func (e *evaluator) compile(pat string) *regexp.Regexp {
	if re, ok := e.reCache[pat]; ok {
		return re
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil
	}
	e.reCache[pat] = re
	return re
}

func (e *evaluator) addError(file, col, rule string, line int, msg string) {
	e.report.Errors = append(e.report.Errors, Diagnostic{
		File:       file,
		Collection: col,
		Rule:       rule,
		Severity:   SeverityError,
		Line:       line,
		Message:    msg,
	})
}

func (e *evaluator) addWarning(file, col, rule string, line int, msg string) {
	e.report.Warnings = append(e.report.Warnings, Diagnostic{
		File:       file,
		Collection: col,
		Rule:       rule,
		Severity:   SeverityWarning,
		Line:       line,
		Message:    msg,
	})
}

// Evaluate runs the closed declarative rule engine across all indexed documents and layout issues.
func Evaluate(v *cortex.Cortex, g *graph.Graph) *Report {
	ev := &evaluator{
		v:       v,
		g:       g,
		reCache: make(map[string]*regexp.Regexp),
		report: &Report{
			Errors:   []Diagnostic{},
			Warnings: []Diagnostic{},
		},
	}

	// 1. Structural layout & required_files issues from cortex scan.
	for _, li := range v.LayoutIssues {
		if col := v.Config.Collections[li.Collection]; col != nil && col.Rules.Ignores(li.Rule) {
			continue
		}
		ev.addError(li.Path, li.Collection, li.Rule, 0, li.Message)
	}

	// 2. Per-document rules.
	for _, doc := range v.Docs {
		col := v.Config.Collections[doc.Collection]
		ev.evalDocument(col, doc)
	}

	sortDiagnostics(ev.report.Errors)
	sortDiagnostics(ev.report.Warnings)
	return ev.report
}

func (e *evaluator) evalDocument(col *config.CollectionConfig, doc *cortex.Document) {
	r := doc.EffectiveRules

	// strict_overrides
	if !doc.IgnoresRule("strict_overrides") && col != nil && col.StrictOverrides && !doc.MatchesOverride {
		e.addError(doc.RelPath, doc.Collection, "strict_overrides", 0,
			fmt.Sprintf("file %q does not match any declared override in collection %q", doc.RelToCollection, doc.Collection))
	}

	// slug (compute submatches even when slug rule is ignored so frontmatter match_slug_groups still works).
	var slugSubmatches []string
	if r.Slug.Pattern != "" {
		if re := e.compile(r.Slug.Pattern); re != nil {
			slugSubmatches = re.FindStringSubmatch(doc.Slug)
			if slugSubmatches == nil && !doc.IgnoresRule("slug") {
				e.addError(doc.RelPath, doc.Collection, "slug", 0,
					fmt.Sprintf("slug %q does not match pattern %q", doc.Slug, r.Slug.Pattern))
			}
		}
	}
	if !doc.IgnoresRule("slug") && r.Slug.MaxLength != nil {
		if n := utf8.RuneCountInString(doc.Slug); n > *r.Slug.MaxLength {
			e.addError(doc.RelPath, doc.Collection, "slug", 0,
				fmt.Sprintf("slug %q length %d exceeds max_length %d", doc.Slug, n, *r.Slug.MaxLength))
		}
	}

	// frontmatter
	if !doc.IgnoresRule("frontmatter") {
		e.evalFrontmatter(doc, r.Frontmatter, slugSubmatches)
	}

	// tags
	if !doc.IgnoresRule("tags") {
		e.evalTags(doc, r.Tags)
	}

	// word_count
	if !doc.IgnoresRule("word_count") {
		e.evalWordCount(doc, r.WordCount)
	}

	// headings
	if !doc.IgnoresRule("headings") {
		e.evalHeadings(doc, r.Headings)
	}

	// entries
	if !doc.IgnoresRule("entries") {
		for _, ei := range doc.EntryIssues {
			e.addError(doc.RelPath, doc.Collection, "entries", ei.Line, ei.Message)
		}
	}

	// links
	if !doc.IgnoresRule("links") {
		e.evalLinks(doc, r.Links)
	}

	// assets (bundle companion files)
	if !doc.IgnoresRule("assets") && r.Assets.Enabled() {
		e.evalAssets(doc, r.Assets)
	}

	// orphans
	if !doc.IgnoresRule("orphans") {
		e.evalOrphans(doc, r.Orphans)
	}
}

func (e *evaluator) evalFrontmatter(doc *cortex.Document, fmRules config.FrontmatterRules, slugSubmatches []string) {
	if doc.FrontmatterErr != nil {
		e.addError(doc.RelPath, doc.Collection, "frontmatter", 1, doc.FrontmatterErr.Error())
		return
	}
	for _, badRule := range doc.InvalidIgnoredRules {
		e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
			fmt.Sprintf("frontmatter field %q contains unknown rule %q", fmRules.IgnoreField, badRule))
	}

	// required
	for _, field := range fmRules.Required {
		if !doc.HasFrontmatter {
			e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
				fmt.Sprintf("missing required frontmatter field %q (no frontmatter block)", field))
			continue
		}
		val, exists := doc.Frontmatter[field]
		if !exists || val == nil {
			e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
				fmt.Sprintf("missing required frontmatter field %q", field))
			continue
		}
		switch s := val.(type) {
		case []any:
			if len(s) == 0 {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("required frontmatter list field %q is empty", field))
			}
		case []string:
			if len(s) == 0 {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("required frontmatter list field %q is empty", field))
			}
		default:
			if _, ok := cortex.CoerceScalar(val); !ok {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("required frontmatter field %q must be a non-empty scalar", field))
			}
		}
	}

	// max_length
	maxKeys := sortedMapKeys(fmRules.MaxLength)
	for _, field := range maxKeys {
		limit := fmRules.MaxLength[field]
		if doc.Frontmatter == nil {
			continue
		}
		if s, ok := cortex.CoerceScalar(doc.Frontmatter[field]); ok {
			if n := utf8.RuneCountInString(s); n > limit {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("frontmatter field %q length %d exceeds max_length %d", field, n, limit))
			}
		}
	}

	// equals
	eqKeys := sortedMapKeys(fmRules.Equals)
	for _, field := range eqKeys {
		expected := fmRules.Equals[field]
		var val any
		var exists bool
		if doc.Frontmatter != nil {
			val, exists = doc.Frontmatter[field]
		}
		if !exists || val == nil {
			if !slices.Contains(fmRules.Required, field) {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("frontmatter field %q must equal %q (missing)", field, expected))
			}
			continue
		}
		got, ok := cortex.CoerceScalar(val)
		if !ok || got != expected {
			e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
				fmt.Sprintf("frontmatter field %q = %q, expected %q", field, got, expected))
		}
	}

	// match_slug
	if fmRules.MatchSlug != "" {
		var val any
		var exists bool
		if doc.Frontmatter != nil {
			val, exists = doc.Frontmatter[fmRules.MatchSlug]
		}
		if !exists || val == nil {
			if !slices.Contains(fmRules.Required, fmRules.MatchSlug) {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("frontmatter field %q must match slug %q (missing)", fmRules.MatchSlug, doc.Slug))
			}
		} else {
			got, ok := cortex.CoerceScalar(val)
			if !ok || got != doc.Slug {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("frontmatter field %q = %q does not match slug %q", fmRules.MatchSlug, got, doc.Slug))
			}
		}
	}

	// match_slug_groups
	if len(fmRules.MatchSlugGroups) > 0 && len(slugSubmatches) > 0 {
		grpKeys := sortedMapKeys(fmRules.MatchSlugGroups)
		for _, field := range grpKeys {
			grpIdx := fmRules.MatchSlugGroups[field]
			if grpIdx <= 0 || grpIdx >= len(slugSubmatches) || slugSubmatches[grpIdx] == "" {
				continue
			}
			expected := slugSubmatches[grpIdx]
			var val any
			var exists bool
			if doc.Frontmatter != nil {
				val, exists = doc.Frontmatter[field]
			}
			if !exists || val == nil {
				if !slices.Contains(fmRules.Required, field) {
					e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
						fmt.Sprintf("frontmatter field %q must match slug group %d (%q)", field, grpIdx, expected))
				}
				continue
			}
			got, ok := cortex.CoerceScalar(val)
			if !ok || got != expected {
				e.addError(doc.RelPath, doc.Collection, "frontmatter", 1,
					fmt.Sprintf("frontmatter field %q = %q does not match slug group %d (%q)", field, got, grpIdx, expected))
			}
		}
	}
}

func (e *evaluator) evalTags(doc *cortex.Document, tagRules config.TagRules) {
	// TopicTags already excludes workflow_tags.
	topicTags := doc.TopicTags

	if tagRules.Min != nil && len(topicTags) < *tagRules.Min {
		e.addError(doc.RelPath, doc.Collection, "tags", 1,
			fmt.Sprintf("found %d non-workflow tag(s), minimum required is %d", len(topicTags), *tagRules.Min))
	}
	if tagRules.Max != nil && len(topicTags) > *tagRules.Max {
		e.addError(doc.RelPath, doc.Collection, "tags", 1,
			fmt.Sprintf("found %d non-workflow tag(s), maximum allowed is %d", len(topicTags), *tagRules.Max))
	}

	var patRe *regexp.Regexp
	if tagRules.Pattern != "" {
		patRe = e.compile(tagRules.Pattern)
	}
	for _, tag := range topicTags {
		if patRe != nil && !patRe.MatchString(tag) {
			e.addError(doc.RelPath, doc.Collection, "tags", 1,
				fmt.Sprintf("tag %q does not match pattern %q", tag, tagRules.Pattern))
		}
		if len(tagRules.AllowedValues) > 0 && !slices.Contains(tagRules.AllowedValues, tag) {
			e.addError(doc.RelPath, doc.Collection, "tags", 1,
				fmt.Sprintf("tag %q is not in allowed_values", tag))
		}
	}
}

func (e *evaluator) evalWordCount(doc *cortex.Document, wcRules config.WordCountRules) {
	if wcRules.Min != nil && doc.WordCount < *wcRules.Min {
		e.addError(doc.RelPath, doc.Collection, "word_count", 0,
			fmt.Sprintf("prose word count %d is below minimum %d", doc.WordCount, *wcRules.Min))
	}
	if wcRules.Max != nil && doc.WordCount > *wcRules.Max {
		e.addError(doc.RelPath, doc.Collection, "word_count", 0,
			fmt.Sprintf("prose word count %d exceeds maximum %d", doc.WordCount, *wcRules.Max))
	}
	if wcRules.TargetMax != nil && doc.WordCount > *wcRules.TargetMax {
		e.addWarning(doc.RelPath, doc.Collection, "word_count", 0,
			fmt.Sprintf("prose word count %d exceeds target_max %d", doc.WordCount, *wcRules.TargetMax))
	}
}

func (e *evaluator) evalHeadings(doc *cortex.Document, hRules config.HeadingRules) {
	present := make(map[string]bool, len(doc.Headings))
	for _, h := range doc.Headings {
		present[h.Raw] = true
	}

	for _, req := range hRules.Required {
		if !present[req] {
			e.addError(doc.RelPath, doc.Collection, "headings", 0,
				fmt.Sprintf("missing required heading %q", req))
		}
	}
	for _, pat := range hRules.RequiredPatterns {
		re := e.compile(pat)
		if re == nil {
			continue
		}
		found := false
		for _, h := range doc.Headings {
			if re.MatchString(h.Raw) {
				found = true
				break
			}
		}
		if !found {
			e.addError(doc.RelPath, doc.Collection, "headings", 0,
				fmt.Sprintf("missing required heading matching pattern %q", pat))
		}
	}

	for _, forb := range hRules.Forbidden {
		for _, h := range doc.Headings {
			if h.Raw == forb {
				e.addError(doc.RelPath, doc.Collection, "headings", h.Line,
					fmt.Sprintf("forbidden heading %q", h.Raw))
			}
		}
	}
	for _, pat := range hRules.ForbiddenPatterns {
		re := e.compile(pat)
		if re == nil {
			continue
		}
		for _, h := range doc.Headings {
			if re.MatchString(h.Raw) {
				e.addError(doc.RelPath, doc.Collection, "headings", h.Line,
					fmt.Sprintf("heading %q matches forbidden pattern %q", h.Raw, pat))
			}
		}
	}
}

func (e *evaluator) evalLinks(doc *cortex.Document, lRules config.LinkRules) {
	allowSelf := lRules.AllowSelf != nil && *lRules.AllowSelf
	disallowParent := lRules.AllowParentTraversal != nil && !*lRules.AllowParentTraversal
	requireMD := lRules.RequireMDTarget != nil && *lRules.RequireMDTarget
	markdownOnly := lRules.Style == "markdown_only"

	for _, rl := range e.g.ResolvedLinks[doc.RelPath] {
		if markdownOnly && rl.IsWikilink {
			e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
				fmt.Sprintf("wikilink [[%s]] is forbidden by links.style: markdown_only", rl.Raw.RawTarget))
		}
		if disallowParent && rl.HasParentTraversal {
			e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
				fmt.Sprintf("link %q uses forbidden parent traversal (..)", rl.Raw.RawTarget))
		}
		if requireMD && !rl.IsWikilink && !rl.IsMDTarget {
			e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
				fmt.Sprintf("link %q must target a .md file", rl.Raw.RawTarget))
		}
		if !rl.Resolved {
			e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
				fmt.Sprintf("broken internal link %q", rl.Raw.RawTarget))
			continue
		}
		if rl.IsSelf && !allowSelf {
			e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
				fmt.Sprintf("self-link %q is not allowed", rl.Raw.RawTarget))
			continue
		}
		if !rl.IsSelf && len(lRules.AllowedTargets) > 0 && rl.TargetDoc != nil {
			if !slices.Contains(lRules.AllowedTargets, rl.TargetDoc.Collection) {
				e.addError(doc.RelPath, doc.Collection, "links", rl.Line,
					fmt.Sprintf("link %q targets collection %q, which is not in allowed_targets %v",
						rl.Raw.RawTarget, rl.TargetDoc.Collection, lRules.AllowedTargets))
			}
		}
	}
}

func (e *evaluator) evalAssets(doc *cortex.Document, aRules config.AssetRules) {
	skip := func(check string) bool {
		return doc.IsDraft && slices.Contains(aRules.DraftSkip, check)
	}

	// Required companion filenames.
	if !skip("required") {
		presentNames := make(map[string]bool, len(doc.BundleFiles))
		for _, bf := range doc.BundleFiles {
			presentNames[bf.Name] = true
		}
		for _, req := range aRules.Required {
			if !presentNames[req] {
				e.addError(doc.RelPath, doc.Collection, "assets", 0,
					fmt.Sprintf("missing required bundle asset %q", req))
			}
		}
	}

	matchExts := normalizeExts(aRules.MatchExtensions)
	allowedExts := normalizeExts(aRules.AllowedExtensions)

	for _, bf := range doc.BundleFiles {
		if len(matchExts) > 0 && !slices.Contains(matchExts, bf.Ext) {
			continue
		}
		if len(allowedExts) > 0 && !skip("allowed_extensions") && !slices.Contains(allowedExts, bf.Ext) {
			e.addError(doc.RelPath, doc.Collection, "assets", 0,
				fmt.Sprintf("bundle asset %q uses disallowed extension %q (allowed: %v)", bf.Name, bf.Ext, allowedExts))
		}
		if aRules.MaxBytes != nil && !skip("max_bytes") && bf.Size > *aRules.MaxBytes {
			e.addError(doc.RelPath, doc.Collection, "assets", 0,
				fmt.Sprintf("bundle asset %q size %d bytes exceeds max_bytes %d", bf.Name, bf.Size, *aRules.MaxBytes))
		}
		if aRules.MaxNameLength != nil && !skip("max_name_length") {
			if n := utf8.RuneCountInString(bf.Name); n > *aRules.MaxNameLength {
				e.addError(doc.RelPath, doc.Collection, "assets", 0,
					fmt.Sprintf("bundle asset %q name length %d exceeds max_name_length %d", bf.Name, n, *aRules.MaxNameLength))
			}
		}
	}
}

func (e *evaluator) evalOrphans(doc *cortex.Document, oRules config.OrphanRules) {
	if oRules.Warn == nil || !*oRules.Warn {
		return
	}
	if !e.g.IsOrphan(doc.RelPath) {
		return
	}
	e.addWarning(doc.RelPath, doc.Collection, "orphans", 0,
		"document is an orphan (zero inbound and zero outbound links)")
}

func normalizeExts(exts []string) []string {
	if len(exts) == 0 {
		return nil
	}
	out := make([]string, 0, len(exts))
	for _, ext := range exts {
		s := strings.ToLower(strings.TrimSpace(ext))
		if s == "" {
			continue
		}
		if !strings.HasPrefix(s, ".") {
			s = "." + s
		}
		out = append(out, s)
	}
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortDiagnostics(diags []Diagnostic) {
	sort.Slice(diags, func(i, j int) bool {
		if diags[i].File != diags[j].File {
			return diags[i].File < diags[j].File
		}
		if diags[i].Line != diags[j].Line {
			return diags[i].Line < diags[j].Line
		}
		if diags[i].Rule != diags[j].Rule {
			return diags[i].Rule < diags[j].Rule
		}
		return diags[i].Message < diags[j].Message
	})
}
