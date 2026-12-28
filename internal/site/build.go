package site

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/render"
)

// Build compiles the configured public subset of v into an in-memory Artifact.
// Build is 100% read-only on cortex source files and deterministic across runs.
func Build(cfg *config.Config, v *cortex.Cortex, g *graph.Graph, opts Options) (*Artifact, error) {
	if cfg == nil || cfg.Build == nil || len(cfg.Build.Collections) == 0 {
		return nil, &Error{Err: fmt.Errorf("build configuration is required: declare build.collections and build.base_url in config.yaml")}
	}
	if v == nil || g == nil {
		return nil, &Error{Err: fmt.Errorf("cortex and graph are required")}
	}

	baseURL := cfg.Build.BaseURL
	if strings.TrimSpace(opts.BaseURL) != "" {
		norm, err := config.ValidateBaseURL(opts.BaseURL)
		if err != nil {
			return nil, &Error{Err: err}
		}
		baseURL = norm
	}

	canonRoot, err := canonicalizeRoot(cfg.CortexRoot)
	if err != nil {
		return nil, err
	}

	title := cfg.Build.Title
	if title == "" {
		base := filepath.Base(canonRoot)
		if base != "" && base != "." && base != string(filepath.Separator) {
			title = base
		} else {
			title = "Site"
		}
	}

	var cfBeaconToken, cfBeaconEndpoint string
	if !opts.DisableAnalytics {
		cfBeaconToken = cfg.Build.CloudflareBeaconToken()
		cfBeaconEndpoint = cfg.Build.CloudflareBeaconEndpoint()
	}

	plan := &sitePlan{
		Title:            title,
		Description:      cfg.Build.Description,
		Author:           cfg.Build.Author,
		Language:         cfg.Build.Language,
		BaseURL:          baseURL,
		Image:            cfg.Build.Image,
		Favicon:          normalizeSiteAssetHref(cfg.Build.Favicon),
		Logo:             normalizeSiteAssetHref(cfg.Build.Logo),
		Footer:           cfg.Build.Footer,
		CFBeaconToken:    cfBeaconToken,
		CFBeaconEndpoint: cfBeaconEndpoint,
		PageSize:         cfg.Build.EffectivePageSize(),
	}

	// 1. Collect feed posts from allowlisted collections (excluding drafts unless IncludeDrafts).
	publishedURLs := make(map[string]string)
	excludedURLs := make(map[string]string)
	pubColSet := make(map[string]bool, len(cfg.Build.Collections))
	for _, colName := range cfg.Build.Collections {
		pubColSet[colName] = true
		col := cfg.Collections[colName]
		if col == nil {
			return nil, &Error{Err: fmt.Errorf("build.collections references unknown collection %q", colName)}
		}
		if col.Layout == config.LayoutSingleFile {
			return nil, &Error{Err: fmt.Errorf("build.collections cannot include single_file collection %q", colName)}
		}
		for _, doc := range v.ByCollection[colName] {
			pubURL, outFile, outDir := computeFeedDocPaths(col, doc)
			if doc.IsDraft && !opts.IncludeDrafts {
				excludedURLs[normalizeRouteLookup(pubURL)] = doc.RelPath
				continue
			}
			parsedDate, hasDate := parseFrontmatterDate(doc.Date)
			var lastMod string
			if hasDate {
				lastMod = parsedDate.UTC().Format("2006-01-02")
			}
			bp := &builtPost{
				Doc:        doc,
				URL:        pubURL,
				OutFile:    outFile,
				OutDir:     outDir,
				ParsedDate: parsedDate,
				HasDate:    hasDate,
				LastMod:    lastMod,
			}
			plan.Posts = append(plan.Posts, bp)
			publishedURLs[doc.RelPath] = pubURL
		}
	}

	// Deterministic feed ordering: parsed date desc, undated last, RelPath asc.
	sort.Slice(plan.Posts, func(i, j int) bool {
		a, b := plan.Posts[i], plan.Posts[j]
		if a.HasDate != b.HasDate {
			return a.HasDate
		}
		if a.HasDate && !a.ParsedDate.Equal(b.ParsedDate) {
			return a.ParsedDate.After(b.ParsedDate)
		}
		return a.Doc.RelPath < b.Doc.RelPath
	})

	// Wire Prev (older) and Next (newer) across merged chronological feed.
	for i, p := range plan.Posts {
		if i > 0 {
			p.Next = plan.Posts[i-1]
		}
		if i+1 < len(plan.Posts) {
			p.Prev = plan.Posts[i+1]
		}
	}

	// 2. Resolve standalone build.pages referencing existing collections.
	for i, pgCfg := range cfg.Build.Pages {
		col := cfg.Collections[pgCfg.Collection]
		if col == nil {
			return nil, &Error{Err: fmt.Errorf("build.pages[%d] references unknown collection %q", i, pgCfg.Collection)}
		}
		doc, err := findStandalonePageDoc(v, col, pgCfg)
		if err != nil {
			return nil, &Error{Err: fmt.Errorf("build.pages[%d]: %w", i, err)}
		}
		if doc.IsDraft && !opts.IncludeDrafts {
			excludedURLs[normalizeRouteLookup(pgCfg.URL)] = doc.RelPath
			continue
		}
		outFile, outDir := computePageOutPaths(pgCfg.URL)
		parsedDate, hasDate := parseFrontmatterDate(doc.Date)
		var lastMod string
		if hasDate {
			lastMod = parsedDate.UTC().Format("2006-01-02")
		}
		bp := &builtPage{
			Doc:        doc,
			URL:        pgCfg.URL,
			OutFile:    outFile,
			OutDir:     outDir,
			Nav:        pgCfg.Nav,
			ParsedDate: parsedDate,
			HasDate:    hasDate,
			LastMod:    lastMod,
		}
		plan.Pages = append(plan.Pages, bp)
		publishedURLs[doc.RelPath] = pgCfg.URL
	}

	// Record url_prefix routes of non-published collections so links cannot target them either.
	for _, colName := range cfg.CollectionOrder {
		if pubColSet[colName] {
			continue
		}
		col := cfg.Collections[colName]
		if col == nil || col.URLPrefix == "" {
			continue
		}
		for _, doc := range v.ByCollection[colName] {
			if _, pub := publishedURLs[doc.RelPath]; pub {
				continue
			}
			privURL, _, _ := computeFeedDocPaths(col, doc)
			excludedURLs[normalizeRouteLookup(privURL)] = doc.RelPath
		}
	}

	// 3. Enforce unconditional private-collection and excluded-draft link isolation.
	lc := &linkContext{
		graph:         g,
		publishedURLs: publishedURLs,
		excludedURLs:  excludedURLs,
		includeDrafts: opts.IncludeDrafts,
	}
	for _, p := range plan.Posts {
		if err := lc.validateDocLinks(p.Doc, p.URL); err != nil {
			return nil, err
		}
	}
	for _, pg := range plan.Pages {
		if err := lc.validateDocLinks(pg.Doc, pg.URL); err != nil {
			return nil, err
		}
	}

	// 4. Normalize tags, reject slug collisions, and build tag archives.
	tags, err := buildTagArchives(plan.Posts)
	if err != nil {
		return nil, err
	}
	plan.Tags = tags

	// 5. Render Markdown for all published posts & pages, rewriting links and collecting relative images.
	relativeDocImages := make(map[string][]byte)
	renderOne := func(doc *cortex.Document, pubURL, outDir string) (render.Result, string, string, error) {
		col := cfg.Collections[doc.Collection]
		var linkErr error
		var imgErr error
		res, err := render.Render(doc.Body, render.Options{
			AllowUnsafeHTML: cfg.EffectiveAllowUnsafeHTML(col),
			ResolveLink:     lc.makeRenderResolver(doc, pubURL, &linkErr),
			ResolveImage: func(rawTarget string) (string, bool) {
				relOut, rerr := resolveAndCollectDocImage(canonRoot, cfg, col, doc, outDir, rawTarget, relativeDocImages)
				if rerr != nil {
					if imgErr == nil {
						imgErr = rerr
					}
					return "", false
				}
				if relOut != "" {
					return relOut, true
				}
				return "", false
			},
		})
		if err != nil {
			return render.Result{}, "", "", &Error{Path: doc.RelPath, Err: fmt.Errorf("render markdown: %w", err)}
		}
		if linkErr != nil {
			return render.Result{}, "", "", linkErr
		}
		if imgErr != nil {
			return render.Result{}, "", "", imgErr
		}

		// Collect frontmatter image for flat/tree/single_file docs if relative.
		var thumbURL string
		if imgRaw := strings.TrimSpace(doc.Image); imgRaw != "" {
			if err := validateFrontmatterImage(doc.RelPath, imgRaw); err != nil {
				return render.Result{}, "", "", err
			}
			relOut, rerr := resolveAndCollectDocImage(canonRoot, cfg, col, doc, outDir, imgRaw, relativeDocImages)
			if rerr != nil {
				return render.Result{}, "", "", rerr
			}
			thumbURL = resolveDocImageHref(pubURL, imgRaw, relOut)
		}
		ogImg := resolveOGImageURL(plan.BaseURL, pubURL, doc.Image, plan.Image)
		return res, thumbURL, ogImg, nil
	}

	for _, p := range plan.Posts {
		res, thumbURL, ogImg, err := renderOne(p.Doc, p.URL, p.OutDir)
		if err != nil {
			return nil, err
		}
		p.Rendered = res
		p.ThumbURL = thumbURL
		p.OGImage = ogImg
		if res.HasMath {
			plan.HasMath = true
		}
		if res.HasMermaid {
			plan.HasMermaid = true
		}
	}
	for _, pg := range plan.Pages {
		res, _, ogImg, err := renderOne(pg.Doc, pg.URL, pg.OutDir)
		if err != nil {
			return nil, err
		}
		pg.Rendered = res
		pg.OGImage = ogImg
		if res.HasMath {
			plan.HasMath = true
		}
		if res.HasMermaid {
			plan.HasMermaid = true
		}
	}

	// 6. Assemble Artifact.Files with strict route collision detection.
	files := make(map[string][]byte)
	addFile := func(relOut string, data []byte) error {
		norm, ok := cleanArtifactRelPath(relOut)
		if !ok {
			return &Error{Path: relOut, Err: fmt.Errorf("invalid output route %q", relOut)}
		}
		if _, exists := files[norm]; exists {
			return &Error{Path: norm, Err: fmt.Errorf("route collision: multiple outputs target %q", norm)}
		}
		cp := make([]byte, len(data))
		copy(cp, data)
		files[norm] = cp
		return nil
	}

	assetCount := 0

	// 6a. Bundle companion assets.
	for _, p := range plan.Posts {
		col := cfg.Collections[p.Doc.Collection]
		n, err := collectBundleAssets(canonRoot, cfg, col, p.Doc, p.OutDir, addFile)
		if err != nil {
			return nil, err
		}
		assetCount += n
	}
	for _, pg := range plan.Pages {
		col := cfg.Collections[pg.Doc.Collection]
		n, err := collectBundleAssets(canonRoot, cfg, col, pg.Doc, pg.OutDir, addFile)
		if err != nil {
			return nil, err
		}
		assetCount += n
	}

	// 6b. Relative images collected from flat/tree/single_file docs.
	relImgKeys := make([]string, 0, len(relativeDocImages))
	for k := range relativeDocImages {
		relImgKeys = append(relImgKeys, k)
	}
	sort.Strings(relImgKeys)
	for _, k := range relImgKeys {
		if err := addFile(k, relativeDocImages[k]); err != nil {
			return nil, err
		}
		assetCount++
	}

	// 6c. static_dir verbatim copy.
	nStatic, err := collectStaticDir(canonRoot, cfg, addFile)
	if err != nil {
		return nil, err
	}
	assetCount += nStatic

	// 6d. Stylesheets & sibling fonts.
	cssURLs, bareMode, nCSS, err := collectStylesheets(canonRoot, cfg, addFile)
	if err != nil {
		return nil, err
	}
	plan.Assets.StylesheetURLs = cssURLs
	plan.Assets.BareMode = bareMode
	assetCount += nCSS

	// 6e. Embedded site scripts & conditional KaTeX / Mermaid vendor assets.
	nEmbedded, err := collectEmbeddedSiteAssets(plan.HasMath, plan.HasMermaid, &plan.Assets, addFile)
	if err != nil {
		return nil, err
	}
	assetCount += nEmbedded

	// 6f. RSS 2.0 (/index.xml) & Sitemap (/sitemap.xml).
	rssBytes, err := renderRSS(plan)
	if err != nil {
		return nil, err
	}
	if err := addFile("index.xml", rssBytes); err != nil {
		return nil, err
	}
	sitemapBytes, err := renderSitemap(plan)
	if err != nil {
		return nil, err
	}
	if err := addFile("sitemap.xml", sitemapBytes); err != nil {
		return nil, err
	}

	// 6g. Render all HTML pages (home + pagination, tag archives + pagination, feed posts, standalone pages, 404).
	if err := renderAllHTML(cfg, plan, addFile); err != nil {
		return nil, err
	}

	return &Artifact{
		Files: files,
		Stats: BuildStats{
			BaseURL:           plan.BaseURL,
			Posts:             len(plan.Posts),
			Pages:             len(plan.Pages),
			Tags:              len(plan.Tags),
			Assets:            assetCount,
			FilesWritten:      len(files),
			HasMath:           plan.HasMath,
			HasMermaid:        plan.HasMermaid,
			DraftsIncluded:    opts.IncludeDrafts,
			AnalyticsDisabled: opts.DisableAnalytics,
		},
	}, nil
}

func computeFeedDocPaths(col *config.CollectionConfig, doc *cortex.Document) (pubURL, outFile, outDir string) {
	prefix := col.URLPrefix
	if prefix == "" {
		prefix = "/" + col.Name + "/"
	}
	relSlug := strings.Trim(doc.RelSlug, "/")
	pubURL = prefix + relSlug + "/"
	outDir = strings.Trim(pubURL, "/")
	outFile = outDir + "/index.html"
	return pubURL, outFile, outDir
}

func computePageOutPaths(normURL string) (outFile, outDir string) {
	trimmed := strings.TrimPrefix(normURL, "/")
	if strings.HasSuffix(normURL, "/") {
		outDir = strings.TrimSuffix(trimmed, "/")
		return outDir + "/index.html", outDir
	}
	outFile = trimmed
	outDir = path.Dir(trimmed)
	return outFile, outDir
}

func findStandalonePageDoc(v *cortex.Cortex, col *config.CollectionConfig, pgCfg config.BuildPageConfig) (*cortex.Document, error) {
	docs := v.ByCollection[col.Name]
	if col.Layout == config.LayoutSingleFile {
		if len(docs) == 0 {
			return nil, fmt.Errorf("single_file collection %q has no loaded document", col.Name)
		}
		if pgCfg.Slug != "" && docs[0].RelSlug != pgCfg.Slug && docs[0].Slug != pgCfg.Slug {
			return nil, fmt.Errorf("slug %q does not match single_file document %q", pgCfg.Slug, docs[0].RelSlug)
		}
		return docs[0], nil
	}
	for _, doc := range docs {
		if doc.RelSlug == pgCfg.Slug {
			return doc, nil
		}
	}
	return nil, fmt.Errorf("document with slug %q not found in collection %q", pgCfg.Slug, col.Name)
}

func parseFrontmatterDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func normalizeTagSlug(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.TrimSpace(raw) {
		r = unicode.ToLower(r)
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			prevDash = false
		} else if r == '-' || r == '_' || r == ':' || r == '/' || unicode.IsSpace(r) {
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func buildTagArchives(posts []*builtPost) ([]*tagArchive, error) {
	bySlug := make(map[string]*tagArchive)
	canonicalBySlug := make(map[string]string)

	for _, p := range posts {
		seenOnPost := make(map[string]bool)
		var refs []builtTagRef
		for _, rawTag := range p.Doc.TopicTags {
			trimmed := strings.TrimSpace(rawTag)
			if trimmed == "" {
				continue
			}
			lowerTag := strings.ToLower(trimmed)
			slug := normalizeTagSlug(trimmed)
			if slug == "" {
				return nil, &Error{
					Path: p.Doc.RelPath,
					Err:  fmt.Errorf("tag %q normalizes to an empty URL slug", rawTag),
				}
			}
			if prevCanon, exists := canonicalBySlug[slug]; exists && prevCanon != lowerTag {
				return nil, &Error{
					Path: p.Doc.RelPath,
					Err:  fmt.Errorf("tag slug collision: %q and %q both normalize to %q", prevCanon, lowerTag, slug),
				}
			}
			canonicalBySlug[slug] = lowerTag
			if seenOnPost[slug] {
				continue
			}
			seenOnPost[slug] = true

			arch := bySlug[slug]
			if arch == nil {
				arch = &tagArchive{
					Label: lowerTag,
					Slug:  slug,
					URL:   "/tags/" + slug + "/",
				}
				bySlug[slug] = arch
			}
			arch.Posts = append(arch.Posts, p)
			if p.HasDate && p.LastMod != "" && (arch.LastMod == "" || p.LastMod > arch.LastMod) {
				arch.LastMod = p.LastMod
			}
			refs = append(refs, builtTagRef{
				Label: lowerTag,
				Slug:  slug,
				URL:   arch.URL,
			})
		}
		p.Tags = refs
	}

	out := make([]*tagArchive, 0, len(bySlug))
	for _, a := range bySlug {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Posts) != len(out[j].Posts) {
			return len(out[i].Posts) > len(out[j].Posts)
		}
		return out[i].Slug < out[j].Slug
	})
	return out, nil
}

func validateFrontmatterImage(docPath, raw string) error {
	if _, err := config.ValidateAssetRef("frontmatter image", raw); err != nil {
		return &Error{Path: docPath, Err: err}
	}
	return nil
}

func hasHTTPScheme(s string) bool {
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// normalizeSiteAssetHref normalizes clean relative site-wide asset references (build.favicon,
// build.logo) to root-relative paths so nested routes (/posts/foo/, /tags/bar/) resolve cleanly,
// while leaving empty, already root-relative, and http(s):// references unchanged.
func normalizeSiteAssetHref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasHTTPScheme(trimmed) || strings.HasPrefix(trimmed, "/") {
		return trimmed
	}
	pathPart := trimmed
	suffix := ""
	if idx := strings.IndexAny(trimmed, "?#"); idx != -1 {
		pathPart = trimmed[:idx]
		suffix = trimmed[idx:]
	}
	cleaned := strings.TrimPrefix(path.Clean(pathPart), "./")
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." {
		return "/" + suffix
	}
	return "/" + cleaned + suffix
}

func resolveDocImageHref(pubURL, raw, resolvedRel string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if hasHTTPScheme(trimmed) || strings.HasPrefix(trimmed, "/") {
		return trimmed
	}
	rel := resolvedRel
	if rel == "" {
		rel = strings.TrimPrefix(path.Clean(trimmed), "./")
	}
	return urlDirPrefix(pubURL) + strings.TrimPrefix(rel, "/")
}

func resolveOGImageURL(baseURL, pubURL, docImage, siteImage string) string {
	raw := strings.TrimSpace(docImage)
	fromDoc := raw != ""
	if raw == "" {
		raw = strings.TrimSpace(siteImage)
	}
	if raw == "" {
		return ""
	}
	if hasHTTPScheme(raw) {
		return raw
	}
	if strings.HasPrefix(raw, "/") {
		return joinBaseURL(baseURL, raw)
	}
	clean := strings.TrimPrefix(path.Clean(raw), "./")
	if fromDoc {
		return joinBaseURL(baseURL, urlDirPrefix(pubURL)+strings.TrimPrefix(clean, "/"))
	}
	return joinBaseURL(baseURL, "/"+strings.TrimPrefix(clean, "/"))
}

func urlDirPrefix(pubURL string) string {
	if strings.HasSuffix(pubURL, "/") {
		return pubURL
	}
	d := path.Dir(pubURL)
	if d == "/" || d == "." {
		return "/"
	}
	return d + "/"
}

type paginationChunk struct {
	PageNum    int
	TotalPages int
	URL        string
	OutFile    string
	PrevURL    string
	NextURL    string
	Posts      []*builtPost
}

func paginatePosts(basePrefix string, posts []*builtPost, pageSize int) []paginationChunk {
	if pageSize <= 0 || len(posts) <= pageSize {
		outFile := "index.html"
		if basePrefix != "/" {
			outFile = strings.Trim(basePrefix, "/") + "/index.html"
		}
		return []paginationChunk{{
			PageNum:    1,
			TotalPages: 1,
			URL:        basePrefix,
			OutFile:    outFile,
			Posts:      posts,
		}}
	}

	totalPages := (len(posts) + pageSize - 1) / pageSize
	pageURL := func(n int) string {
		if n == 1 {
			return basePrefix
		}
		if basePrefix == "/" {
			return "/page/" + strconv.Itoa(n) + "/"
		}
		return strings.TrimSuffix(basePrefix, "/") + "/page/" + strconv.Itoa(n) + "/"
	}
	pageOut := func(n int) string {
		u := pageURL(n)
		if u == "/" {
			return "index.html"
		}
		return strings.Trim(u, "/") + "/index.html"
	}

	chunks := make([]paginationChunk, 0, totalPages)
	for n := 1; n <= totalPages; n++ {
		start := (n - 1) * pageSize
		end := start + pageSize
		if end > len(posts) {
			end = len(posts)
		}
		c := paginationChunk{
			PageNum:    n,
			TotalPages: totalPages,
			URL:        pageURL(n),
			OutFile:    pageOut(n),
			Posts:      slices.Clone(posts[start:end]),
		}
		if n > 1 {
			c.PrevURL = pageURL(n - 1)
		}
		if n < totalPages {
			c.NextURL = pageURL(n + 1)
		}
		chunks = append(chunks, c)
	}
	return chunks
}
