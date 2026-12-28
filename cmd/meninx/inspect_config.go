package main

import (
	"flag"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
)

type inspectLinkRef struct {
	File       string `json:"file"`
	Collection string `json:"collection"`
	Title      string `json:"title"`
}

type inspectUnresolvedLink struct {
	RawTarget  string `json:"raw_target"`
	Target     string `json:"target"`
	Line       int    `json:"line"`
	IsWikilink bool   `json:"is_wikilink"`
}

type inspectHeading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

type inspectMarker struct {
	Text string `json:"text"`
	Line int    `json:"line"`
}

type inspectEntrySummary struct {
	Date    string   `json:"date"`
	Title   string   `json:"title,omitempty"`
	Line    int      `json:"line"`
	Tags    []string `json:"tags"`
	Markers []string `json:"markers"`
}

type inspectWordBounds struct {
	Min       *int `json:"min,omitempty"`
	TargetMax *int `json:"target_max,omitempty"`
	Max       *int `json:"max,omitempty"`
	Ignored   bool `json:"ignored,omitempty"`
}

type inspectOutput struct {
	Collection      string                  `json:"collection"`
	File            string                  `json:"file"`
	Slug            string                  `json:"slug"`
	RelSlug         string                  `json:"rel_slug"`
	Title           string                  `json:"title"`
	Description     string                  `json:"description,omitempty"`
	Date            string                  `json:"date,omitempty"`
	Image           string                  `json:"image,omitempty"`
	Draft           bool                    `json:"draft"`
	HideTOC         bool                    `json:"hide_toc,omitempty"`
	Orphan          bool                    `json:"orphan"`
	Isolated        bool                    `json:"isolated"`
	OrphanExempt    bool                    `json:"orphan_exempt,omitempty"`
	IgnoredRules    []string                `json:"ignored_rules,omitempty"`
	Tags            []string                `json:"tags"`
	TopicTags       []string                `json:"topic_tags"`
	WorkflowTags    []string                `json:"workflow_tags,omitempty"`
	Words           int                     `json:"words"`
	WordBounds      *inspectWordBounds      `json:"word_bounds,omitempty"`
	QueueItems      int                     `json:"queue_items,omitempty"`
	Headings        []inspectHeading        `json:"headings"`
	Inbound         []inspectLinkRef        `json:"inbound"`
	Outbound        []inspectLinkRef        `json:"outbound"`
	UnresolvedLinks []inspectUnresolvedLink `json:"unresolved_links"`
	Markers         []inspectMarker         `json:"markers"`
	Entries         []inspectEntrySummary   `json:"entries,omitempty"`
	BundleFiles     []cortex.BundleFile     `json:"bundle_files,omitempty"`
	Errors          []rules.Diagnostic      `json:"errors"`
	Warnings        []rules.Diagnostic      `json:"warnings"`
	Frontmatter     map[string]any          `json:"frontmatter,omitempty"`
	Modified        string                  `json:"modified"`
}

func runInspect(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)

	cfgPath := globalCfg
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, nil)
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	posArgs, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "inspect")
	if !ok {
		return code
	}
	if len(posArgs) != 1 {
		emitCLIError(stdout, stderr, asJSON, "inspect", "usage: meninx inspect <path|slug> [--json]")
		return 2
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "inspect", err.Error())
		return 2
	}

	v, err := cortex.Load(cfg)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "inspect", err.Error())
		return 2
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	doc, err := resolveInspectTarget(cfg, v, posArgs[0], workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "inspect", err.Error())
		return 1
	}

	inbound := make([]inspectLinkRef, 0, len(g.Inbound[doc.RelPath]))
	for _, srcPath := range g.Inbound[doc.RelPath] {
		if srcDoc := v.ByRelPath[srcPath]; srcDoc != nil {
			inbound = append(inbound, inspectLinkRef{
				File:       srcDoc.RelPath,
				Collection: srcDoc.Collection,
				Title:      srcDoc.Title,
			})
		}
	}
	outbound := make([]inspectLinkRef, 0, len(g.Outbound[doc.RelPath]))
	for _, dstPath := range g.Outbound[doc.RelPath] {
		if dstDoc := v.ByRelPath[dstPath]; dstDoc != nil {
			outbound = append(outbound, inspectLinkRef{
				File:       dstDoc.RelPath,
				Collection: dstDoc.Collection,
				Title:      dstDoc.Title,
			})
		}
	}

	unresolved := make([]inspectUnresolvedLink, 0)
	for _, rl := range g.ResolvedLinks[doc.RelPath] {
		if !rl.Resolved {
			unresolved = append(unresolved, inspectUnresolvedLink{
				RawTarget:  rl.Raw.RawTarget,
				Target:     rl.Raw.Target,
				Line:       rl.Line,
				IsWikilink: rl.IsWikilink,
			})
		}
	}

	headings := make([]inspectHeading, 0, len(doc.Headings))
	for _, h := range doc.Headings {
		headings = append(headings, inspectHeading{
			Level: h.Level,
			Text:  h.Text,
			Line:  h.Line,
		})
	}

	markers := make([]inspectMarker, 0, len(doc.Markers))
	for _, m := range doc.Markers {
		markers = append(markers, inspectMarker{
			Text: m.Text,
			Line: m.Line,
		})
	}

	var entries []inspectEntrySummary
	if len(doc.Entries) > 0 {
		entries = make([]inspectEntrySummary, 0, len(doc.Entries))
		for _, e := range doc.Entries {
			etags := e.Tags
			if etags == nil {
				etags = []string{}
			}
			emarkers := e.Markers
			if emarkers == nil {
				emarkers = []string{}
			}
			entries = append(entries, inspectEntrySummary{
				Date:    e.Date,
				Title:   e.Title,
				Line:    e.Line,
				Tags:    etags,
				Markers: emarkers,
			})
		}
	}

	var wb *inspectWordBounds
	wc := doc.EffectiveRules.WordCount
	if wc.Min != nil || wc.TargetMax != nil || wc.Max != nil {
		wb = &inspectWordBounds{
			Min:       wc.Min,
			TargetMax: wc.TargetMax,
			Max:       wc.Max,
			Ignored:   doc.IgnoresRule("word_count"),
		}
	}

	tags := doc.Tags
	if tags == nil {
		tags = []string{}
	}
	topicTags := doc.TopicTags
	if topicTags == nil {
		topicTags = []string{}
	}
	errs := rep.ErrorsForPath(doc.RelPath)
	if errs == nil {
		errs = []rules.Diagnostic{}
	}
	warns := rep.WarningsForPath(doc.RelPath)
	if warns == nil {
		warns = []rules.Diagnostic{}
	}

	out := inspectOutput{
		Collection:      doc.Collection,
		File:            doc.RelPath,
		Slug:            doc.Slug,
		RelSlug:         doc.RelSlug,
		Title:           doc.Title,
		Description:     doc.Description,
		Date:            doc.Date,
		Image:           doc.Image,
		Draft:           doc.IsDraft,
		HideTOC:         doc.HideTOC,
		Orphan:          g.IsOrphan(doc.RelPath),
		Isolated:        g.IsIsolated(doc.RelPath),
		OrphanExempt:    doc.IsOrphanExempt(),
		IgnoredRules:    doc.IgnoredRules,
		Tags:            tags,
		TopicTags:       topicTags,
		WorkflowTags:    doc.WorkflowTags,
		Words:           doc.WordCount,
		WordBounds:      wb,
		QueueItems:      doc.ListSectionCount,
		Headings:        headings,
		Inbound:         inbound,
		Outbound:        outbound,
		UnresolvedLinks: unresolved,
		Markers:         markers,
		Entries:         entries,
		BundleFiles:     doc.BundleFiles,
		Errors:          errs,
		Warnings:        warns,
		Frontmatter:     doc.Frontmatter,
		Modified:        doc.ModTime.UTC().Format(time.RFC3339),
	}

	if asJSON {
		_ = writeJSON(stdout, out)
		return 0
	}

	fmt.Fprintf(stdout, "%s\n", out.Title)
	if out.Description != "" {
		fmt.Fprintf(stdout, "%s\n", out.Description)
	}
	fmt.Fprintf(stdout, "File:       %s (%s)\n", out.File, out.Collection)
	if out.Date != "" {
		fmt.Fprintf(stdout, "Date:       %s\n", out.Date)
	}
	if out.Image != "" {
		fmt.Fprintf(stdout, "Image:      %s\n", out.Image)
	}
	if len(out.Tags) > 0 {
		fmt.Fprintf(stdout, "Tags:       %s\n", strings.Join(out.Tags, ", "))
	}
	status := "published"
	if out.Draft {
		status = "draft"
	}
	fmt.Fprintf(stdout, "Status:     %s | words=%d | links=%d (in=%d out=%d) | errors=%d warnings=%d markers=%d\n",
		status, out.Words, len(out.Inbound)+len(out.Outbound), len(out.Inbound), len(out.Outbound),
		len(out.Errors), len(out.Warnings), len(out.Markers))

	fmt.Fprintf(stdout, "\nInbound (%d):\n", len(out.Inbound))
	for _, ref := range out.Inbound {
		fmt.Fprintf(stdout, "  <- %-42s [%s] %s\n", ref.File, ref.Collection, ref.Title)
	}
	fmt.Fprintf(stdout, "\nOutbound (%d):\n", len(out.Outbound))
	for _, ref := range out.Outbound {
		fmt.Fprintf(stdout, "  -> %-42s [%s] %s\n", ref.File, ref.Collection, ref.Title)
	}
	if len(out.UnresolvedLinks) > 0 {
		fmt.Fprintf(stdout, "\nUnresolved Links (%d):\n", len(out.UnresolvedLinks))
		for _, ul := range out.UnresolvedLinks {
			fmt.Fprintf(stdout, "  line %d: %s\n", ul.Line, ul.RawTarget)
		}
	}
	if len(out.Headings) > 0 {
		fmt.Fprintf(stdout, "\nHeadings (%d):\n", len(out.Headings))
		for _, h := range out.Headings {
			fmt.Fprintf(stdout, "  %s %s (L%d)\n", strings.Repeat("#", h.Level), h.Text, h.Line)
		}
	}
	if len(out.BundleFiles) > 0 {
		fmt.Fprintf(stdout, "\nBundle Assets (%d):\n", len(out.BundleFiles))
		for _, bf := range out.BundleFiles {
			fmt.Fprintf(stdout, "  %s (%d bytes)\n", bf.Name, bf.Size)
		}
	}
	if len(out.Errors) > 0 || len(out.Warnings) > 0 {
		fmt.Fprintln(stdout, "\nDiagnostics:")
		for _, d := range out.Errors {
			printDiagnostic(stdout, d)
		}
		for _, d := range out.Warnings {
			printDiagnostic(stdout, d)
		}
	}
	return 0
}

func resolveInspectTarget(cfg *config.Config, v *cortex.Cortex, rawTarget, workDir string) (*cortex.Document, error) {
	t := strings.TrimSpace(rawTarget)
	if t == "" {
		return nil, fmt.Errorf("empty target")
	}

	// Normalize filesystem path relative to CortexRoot when absolute or starting with ./
	norm := strings.TrimPrefix(path.Clean(filepath.ToSlash(t)), "/")
	if filepath.IsAbs(t) {
		if rel, err := filepath.Rel(cfg.CortexRoot, t); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			norm = filepath.ToSlash(rel)
		}
	} else if workDir != "" && workDir != cfg.CortexRoot {
		absCand := filepath.Join(workDir, filepath.FromSlash(t))
		if rel, err := filepath.Rel(cfg.CortexRoot, absCand); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			norm = filepath.ToSlash(rel)
		}
	}
	norm = strings.TrimSuffix(norm, "/")

	// 1. Exact cortex-relative file path.
	if doc := v.ByRelPath[norm]; doc != nil {
		return doc, nil
	}
	// 2. Exact bundle directory path (e.g. posts/demo-post).
	for _, doc := range v.Docs {
		if doc.BundleDir != "" && doc.BundleDir == norm {
			return doc, nil
		}
	}
	// 3. <collection>/<rel-slug> or <path>.md shorthand.
	if doc := v.ByRelPath[norm+".md"]; doc != nil {
		return doc, nil
	}
	if slash := strings.IndexByte(norm, '/'); slash > 0 {
		colName := norm[:slash]
		relSlug := strings.TrimSuffix(norm[slash+1:], ".md")
		for _, doc := range v.ByCollection[colName] {
			if doc.RelSlug == relSlug {
				return doc, nil
			}
		}
	}
	// 4. Bare slug match across cortex (require uniqueness).
	bare := strings.TrimSuffix(norm, ".md")
	var matches []*cortex.Document
	for _, doc := range v.Docs {
		if doc.Slug == bare {
			matches = append(matches, doc)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		paths := make([]string, len(matches))
		for i, d := range matches {
			paths[i] = d.RelPath
		}
		sort.Strings(paths)
		return nil, fmt.Errorf("ambiguous target %q matches multiple documents: %s", rawTarget, strings.Join(paths, ", "))
	}

	return nil, fmt.Errorf("document %q not found in cortex", rawTarget)
}

type configServeJSON struct {
	Title           string   `json:"title,omitempty"`
	Logo            string   `json:"logo,omitempty"`
	Port            int      `json:"port"`
	ThemeMode       string   `json:"theme_mode"`
	Stylesheets     []string `json:"stylesheets,omitempty"`
	HomeCollections []string `json:"home_collections,omitempty"`
	AllowUnsafeHTML bool     `json:"allow_unsafe_html"`
}

type configCollectionJSON struct {
	Name                string                  `json:"name"`
	Path                string                  `json:"path"`
	Layout              config.LayoutType       `json:"layout"`
	MaxDepth            int                     `json:"max_depth,omitempty"`
	IndexFile           string                  `json:"index_file,omitempty"`
	URLPrefix           string                  `json:"url_prefix,omitempty"`
	Template            string                  `json:"template,omitempty"`
	DefaultSlug         string                  `json:"default_slug,omitempty"`
	CountListSection    string                  `json:"count_list_section,omitempty"`
	StrictOverrides     bool                    `json:"strict_overrides,omitempty"`
	RequiredFiles       []string                `json:"required_files,omitempty"`
	ForbiddenExtensions []string                `json:"forbidden_extensions,omitempty"`
	AllowUnsafeHTML     bool                    `json:"allow_unsafe_html"`
	IsHome              bool                    `json:"is_home,omitempty"`
	Rules               config.RulesConfig      `json:"rules"`
	Overrides           []config.OverrideConfig `json:"overrides,omitempty"`
}

type configOutput struct {
	Version     int                    `json:"version"`
	Source      config.Source          `json:"source"`
	ConfigPath  string                 `json:"config_path,omitempty"`
	CortexRoot  string                 `json:"cortex_root"`
	Scope       config.ScopeConfig     `json:"scope"`
	Tags        config.TagsConfig      `json:"tags"`
	Serve       configServeJSON        `json:"serve"`
	Build       *config.BuildConfig    `json:"build,omitempty"`
	Collections []configCollectionJSON `json:"collections"`
}

func runConfig(args []string, globalCfg string, globalJSON bool, stdout, stderr io.Writer, workDir string) int {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)

	cfgPath := globalCfg
	var collection string
	asJSON := globalJSON
	bindCommonFlags(fs, &cfgPath, &collection)
	fs.BoolVar(&asJSON, "json", globalJSON, "emit deterministic JSON output")

	if _, code, ok := parseSubcommandFlags(fs, args, stdout, stderr, globalJSON || hasJSONFlag(args), "config"); !ok {
		return code
	}

	cfg, err := loadConfig(cfgPath, workDir)
	if err != nil {
		emitCLIError(stdout, stderr, asJSON, "config", err.Error())
		return 2
	}
	if err := validateCollectionFlag(cfg, collection); err != nil {
		emitCLIError(stdout, stderr, asJSON, "config", err.Error())
		return 2
	}

	themeMode := "default"
	var sheets []string
	if !cfg.Serve.UsesDefaultTheme() {
		sheets = cfg.Serve.StylesheetPaths()
		if len(sheets) == 0 {
			themeMode = "bare"
		} else {
			themeMode = "custom"
		}
	}

	cols := make([]configCollectionJSON, 0, len(cfg.CollectionOrder))
	for _, name := range cfg.CollectionOrder {
		if collection != "" && name != collection {
			continue
		}
		col := cfg.Collections[name]
		cols = append(cols, configCollectionJSON{
			Name:                col.Name,
			Path:                col.Path,
			Layout:              col.Layout,
			MaxDepth:            col.MaxDepth,
			IndexFile:           col.IndexFile,
			URLPrefix:           col.URLPrefix,
			Template:            col.Template,
			DefaultSlug:         col.DefaultSlug,
			CountListSection:    col.CountListSection,
			StrictOverrides:     col.StrictOverrides,
			RequiredFiles:       col.RequiredFiles,
			ForbiddenExtensions: col.ForbiddenExtensions,
			AllowUnsafeHTML:     cfg.EffectiveAllowUnsafeHTML(col),
			IsHome:              cfg.IsHomeCollection(col.Name),
			Rules:               col.Rules,
			Overrides:           col.Overrides,
		})
	}

	out := configOutput{
		Version:    cfg.Version,
		Source:     cfg.Source,
		ConfigPath: cfg.ConfigPath,
		CortexRoot: cfg.CortexRoot,
		Scope:      cfg.Scope,
		Tags:       cfg.Tags,
		Serve: configServeJSON{
			Title:           cfg.EffectiveServeTitle(),
			Logo:            cfg.Serve.Logo,
			Port:            cfg.Serve.Port,
			ThemeMode:       themeMode,
			Stylesheets:     sheets,
			HomeCollections: cfg.Serve.HomeCollections,
			AllowUnsafeHTML: cfg.Serve.AllowUnsafeHTML,
		},
		Build:       cfg.Build,
		Collections: cols,
	}

	if asJSON {
		_ = writeJSON(stdout, out)
		return 0
	}

	fmt.Fprintf(stdout, "Config: %s", out.Source)
	if out.ConfigPath != "" {
		fmt.Fprintf(stdout, " (%s)", out.ConfigPath)
	}
	fmt.Fprintf(stdout, "\nCortex: %s\n", out.CortexRoot)
	fmt.Fprintf(stdout, "Scope:  %s (%s)\n", out.Scope.Mode, strings.Join(out.Scope.Patterns, ", "))
	fmt.Fprintf(stdout, "Serve:  port=%d theme=%s", out.Serve.Port, out.Serve.ThemeMode)
	if len(out.Serve.HomeCollections) > 0 {
		fmt.Fprintf(stdout, " home=%s", strings.Join(out.Serve.HomeCollections, ","))
	}
	fmt.Fprintln(stdout)
	if out.Build != nil {
		fmt.Fprintf(stdout, "Build:  collections=%s base_url=%s out_dir=%s",
			strings.Join(out.Build.Collections, ","), out.Build.BaseURL, out.Build.OutDir)
		if out.Build.CloudflareBeaconToken() != "" {
			fmt.Fprint(stdout, " analytics=cloudflare")
			if ep := out.Build.CloudflareBeaconEndpoint(); ep != "" {
				fmt.Fprintf(stdout, " endpoint=%s", ep)
			}
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stdout, "\n%-14s %-12s %-20s %-30s %s\n", "COLLECTION", "LAYOUT", "PATH", "REQUIRED FRONTMATTER", "FLAGS")
	for _, c := range out.Collections {
		reqFM := strings.Join(c.Rules.Frontmatter.Required, ",")
		if reqFM == "" {
			reqFM = "-"
		}
		var flags []string
		if c.IsHome {
			flags = append(flags, "home")
		}
		if c.Template != "" {
			flags = append(flags, "template")
		}
		if len(c.Overrides) > 0 {
			flags = append(flags, fmt.Sprintf("overrides=%d", len(c.Overrides)))
		}
		if len(c.Rules.Ignore) > 0 {
			flags = append(flags, "ignore="+strings.Join(c.Rules.Ignore, ","))
		}
		if c.Rules.Orphans.Warn != nil && *c.Rules.Orphans.Warn && !c.Rules.Ignores("orphans") {
			flags = append(flags, "orphans:warn")
		}
		fmt.Fprintf(stdout, "%-14s %-12s %-20s %-30s %s\n", c.Name, c.Layout, c.Path, reqFM, strings.Join(flags, " "))
	}
	return 0
}
