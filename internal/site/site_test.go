package site

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
)

func writeFixture(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func buildCortex(t *testing.T, root, cfgYAML string, opts Options) (*config.Config, *Artifact, error) {
	t.Helper()
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	g := graph.Build(v)
	art, err := Build(cfg, v, g, opts)
	return cfg, art, err
}

func TestBuildRefusesMissingBuildConfig(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/hello.md", "---\ntitle: Hello\n---\nBody.\n")
	_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts: { path: "posts", layout: "flat" }
`, Options{})
	if err == nil {
		t.Fatalf("expected error when build: config is omitted")
	}
}

func TestBuildMultiCollectionOrderPrevNextPaginationAndURLPrefix(t *testing.T) {
	root := t.TempDir()
	// Two published collections: posts (bundle, url_prefix: /log/) and essays (flat, default /essays/).
	writeFixture(t, root, "posts/alpha/index.md", `---
title: Alpha Post
date: 2026-01-10
tags: [AI, security]
description: Alpha summary
image: og.webp
---
Read [Beta](/posts/beta/index.md#details) and [About](/pages/about.md#bio) and [Deck](/decks/talk/).
`)
	writeFixture(t, root, "posts/alpha/og.webp", "SYNTHETIC_WEBP_ALPHA")
	writeFixture(t, root, "posts/alpha/_scratch.md", "private scratch notes must not copy")

	writeFixture(t, root, "posts/beta/index.md", `---
title: Beta Post
date: 2026-02-01
tags: [ai]
description: Beta summary
---
## Details

Link back to [Alpha](/log/alpha/).
`)
	writeFixture(t, root, "posts/draft-post/index.md", `---
title: Draft Post
date: 2026-03-01
draft: true
tags: [security]
---
Unpublished draft content.
`)
	// Same date as beta to test deterministic RelPath tie-breaking: essays/gamma.md < posts/beta/index.md.
	writeFixture(t, root, "essays/gamma.md", `---
title: Gamma Essay
date: 2026-02-01
tags: [engineering]
image: hero.webp
---
![Diagram](./diagram.webp)
`)
	writeFixture(t, root, "essays/hero.webp", "SYNTHETIC_HERO_GAMMA")
	writeFixture(t, root, "essays/diagram.webp", "SYNTHETIC_DIAGRAM_GAMMA")

	writeFixture(t, root, "essays/undated.md", `---
title: Undated Essay
tags: [security]
---
No frontmatter date.
`)
	writeFixture(t, root, "pages/about.md", `---
title: About
description: Author bio
---
## Bio

See [Alpha](/log/alpha/).
`)

	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**", "essays/**", "pages/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    allow_auxiliary_md_pattern: "^_.*\\.md$"
    rules:
      frontmatter:
        draft_field: "draft"
  essays:
    path: "essays"
    layout: "flat"
  pages:
    path: "pages"
    layout: "flat"
build:
  collections: ["posts", "essays"]
  base_url: "https://example.com/"
  title: "example.log"
  description: "Synthetic engineering log"
  author: "Example Author"
  page_size: 2
  pages:
    - collection: "pages"
      slug: "about"
      url: "/about/"
      nav: "About"
`

	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Draft post excluded by default: 4 posts (gamma, beta, alpha, undated), 1 standalone page, 3 tags (ai, security, engineering).
	if art.Stats.Posts != 4 || art.Stats.Pages != 1 || art.Stats.Tags != 3 || art.Stats.DraftsIncluded {
		t.Fatalf("unexpected stats: %+v", art.Stats)
	}
	if _, leaked := art.Files["log/draft-post/index.html"]; leaked {
		t.Fatalf("draft post must not be emitted without --drafts")
	}
	if _, leaked := art.Files["log/alpha/_scratch.md"]; leaked {
		t.Fatalf("auxiliary markdown file must not be copied into bundle output")
	}

	// Verify url_prefix, bundle asset, flat relative images, pagination (4 posts / page_size 2 = 2 pages, no /page/1/).
	for _, wantKey := range []string{
		"index.html",
		"page/2/index.html",
		"log/alpha/index.html",
		"log/alpha/og.webp",
		"log/beta/index.html",
		"essays/gamma/index.html",
		"essays/gamma/hero.webp",
		"essays/gamma/diagram.webp",
		"essays/undated/index.html",
		"about/index.html",
		"tags/ai/index.html",
		"tags/security/index.html",
		"tags/engineering/index.html",
		"404.html",
		"index.xml",
		"sitemap.xml",
	} {
		if _, ok := art.Files[wantKey]; !ok {
			t.Errorf("missing expected output file %q", wantKey)
		}
	}
	if _, bad := art.Files["page/1/index.html"]; bad {
		t.Fatalf("must never emit /page/1/ stub")
	}

	// Feed order: gamma (2026-02-01, essays/gamma.md) -> beta (2026-02-01, posts/beta/index.md) -> alpha (2026-01-10) -> undated.
	page1 := string(art.Files["index.html"])
	gammaIdx := strings.Index(page1, `/essays/gamma/`)
	betaIdx := strings.Index(page1, `/log/beta/`)
	if gammaIdx == -1 || betaIdx == -1 || gammaIdx > betaIdx {
		t.Fatalf("expected gamma before beta on page 1 (RelPath tie-break), got:\n%s", page1)
	}
	if strings.Contains(page1, `/log/alpha/`) || strings.Contains(page1, `/essays/undated/`) {
		t.Fatalf("page 1 must only hold first 2 posts")
	}
	page2 := string(art.Files["page/2/index.html"])
	if !strings.Contains(page2, `/log/alpha/`) || !strings.Contains(page2, `/essays/undated/`) || !strings.Contains(page2, `href="/"`) {
		t.Fatalf("page 2 missing remaining posts or prev link to '/':\n%s", page2)
	}
	if !strings.Contains(page1, `<header class="feed-header">`) {
		t.Fatalf("page 1 missing feed-header")
	}
	if strings.Contains(page2, `<header class="feed-header">`) {
		t.Fatalf("page 2 must omit homepage feed-header")
	}

	// Prev/Next on beta: Next (newer) = gamma, Prev (older) = alpha.
	betaHTML := string(art.Files["log/beta/index.html"])
	if !strings.Contains(betaHTML, `class="post-nav-next" rel="next" href="/essays/gamma/"`) ||
		!strings.Contains(betaHTML, `class="post-nav-prev" rel="prev" href="/log/alpha/"`) {
		t.Fatalf("unexpected Prev/Next on beta:\n%s", betaHTML)
	}

	// Link rewriting & pass-through on alpha.
	alphaHTML := string(art.Files["log/alpha/index.html"])
	for _, want := range []string{
		`href="/log/beta/#details"`,
		`href="/about/#bio"`,
		`href="/decks/talk/"`,
	} {
		if !strings.Contains(alphaHTML, want) {
			t.Errorf("alpha HTML missing %q:\n%s", want, alphaHTML)
		}
	}

	// Draft inclusion via Options{IncludeDrafts: true}.
	_, draftArt, err := buildCortex(t, root, cfgYAML, Options{IncludeDrafts: true})
	if err != nil {
		t.Fatalf("Build(--drafts) failed: %v", err)
	}
	if draftArt.Stats.Posts != 5 || !draftArt.Stats.DraftsIncluded {
		t.Fatalf("expected 5 posts with --drafts, got %+v", draftArt.Stats)
	}
	if _, ok := draftArt.Files["log/draft-post/index.html"]; !ok {
		t.Fatalf("expected draft post emitted with --drafts")
	}
	// Remainder pagination check: 5 posts / page_size 2 = 3 pages.
	if _, ok := draftArt.Files["page/3/index.html"]; !ok {
		t.Fatalf("expected page/3/index.html for 5 posts with page_size=2")
	}

	// page_size: 0 disables pagination completely.
	noPagYAML := strings.Replace(cfgYAML, "page_size: 2", "page_size: 0", 1)
	_, noPagArt, err := buildCortex(t, root, noPagYAML, Options{})
	if err != nil {
		t.Fatalf("Build(page_size=0) failed: %v", err)
	}
	if _, ok := noPagArt.Files["page/2/index.html"]; ok {
		t.Fatalf("page_size=0 must not emit /page/2/")
	}

	// page_size: 1 creates 4 home pages.
	onePerPageYAML := strings.Replace(cfgYAML, "page_size: 2", "page_size: 1", 1)
	_, oneArt, err := buildCortex(t, root, onePerPageYAML, Options{})
	if err != nil {
		t.Fatalf("Build(page_size=1) failed: %v", err)
	}
	if _, ok := oneArt.Files["page/4/index.html"]; !ok {
		t.Fatalf("page_size=1 with 4 posts must emit page/4/index.html")
	}
}

func TestBuildPrivateLinkIsolationAndIgnorePrefixesBypass(t *testing.T) {
	baseCfg := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**", "notes/**", "pages/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    url_prefix: "/log/"
    rules:
      frontmatter: { draft_field: "draft" }
      links:
        ignore_prefixes: ["/notes/", "/log/", "../"]
  notes:
    path: "notes"
    layout: "flat"
  pages:
    path: "pages"
    layout: "flat"
    rules:
      frontmatter: { draft_field: "draft" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  pages:
    - collection: "pages"
      slug: "secret-page"
      url: "/secret-page/"
`

	cases := []struct {
		name      string
		postBody  string
		wantError string
	}{
		{
			name:      "private collection link ignored by ignore_prefixes still fails hard",
			postBody:  "See [Secret](/notes/private-note.md).\n",
			wantError: "private link leak",
		},
		{
			name:      "bare private collection link without .md fails hard",
			postBody:  "See [Secret](/notes/private-note).\n",
			wantError: "private link leak",
		},
		{
			name:      "relative parent traversal to private collection fails hard",
			postBody:  "See [Secret](../../notes/private-note.md).\n",
			wantError: "private link leak",
		},
		{
			name:      "wikilink to private collection fails hard",
			postBody:  "See [[private-note]].\n",
			wantError: "private link leak",
		},
		{
			name:      "link to excluded draft post via url_prefix fails hard",
			postBody:  "See [Draft](/log/wip-draft/).\n",
			wantError: "excluded draft",
		},
		{
			name:      "link to excluded draft standalone page via public URL fails hard",
			postBody:  "See [Draft Page](/secret-page/).\n",
			wantError: "excluded draft",
		},
		{
			name:      "link inside footnote to private note fails hard",
			postBody:  "Ref[^1].\n\n[^1]: See [Private](/notes/private-note.md).\n",
			wantError: "private link leak",
		},
		{
			name:      "unresolved markdown link fails hard",
			postBody:  "Broken [Missing](/posts/nope.md).\n",
			wantError: "unresolved markdown link",
		},
		{
			name:      "unresolved wikilink fails hard",
			postBody:  "Broken [[nonexistent-target]].\n",
			wantError: "unresolved wikilink",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, "notes/private-note.md", "---\ntitle: Private\n---\nSecret.\n")
			writeFixture(t, root, "posts/wip-draft/index.md", "---\ntitle: WIP\ndraft: true\n---\nDraft.\n")
			writeFixture(t, root, "pages/secret-page.md", "---\ntitle: Draft Page\ndraft: true\n---\nDraft page.\n")
			writeFixture(t, root, "posts/pub/index.md", "---\ntitle: Public\n---\n"+tc.postBody)

			_, _, err := buildCortex(t, root, baseCfg, Options{})
			if err == nil {
				t.Fatalf("expected build failure (%q), got nil", tc.wantError)
			}
			if !strings.Contains(strings.ToLower(err.Error()), tc.wantError) {
				t.Fatalf("error %q did not contain %q", err.Error(), tc.wantError)
			}
		})
	}
}

func TestBuildTagSlugCollisionAndCaseFolding(t *testing.T) {
	t.Run("distinct tags colliding to same slug fail build", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/a.md", "---\ntitle: A\ntags: [\"foo:bar\"]\n---\nBody.\n")
		writeFixture(t, root, "posts/b.md", "---\ntitle: B\ntags: [\"foo-bar\"]\n---\nBody.\n")

		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "tag slug collision") {
			t.Fatalf("expected tag slug collision error, got %v", err)
		}
	})

	t.Run("case-only tag variants fold cleanly into one archive", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/a.md", "---\ntitle: A\ntags: [AI, ai]\n---\nBody.\n")
		writeFixture(t, root, "posts/b.md", "---\ntitle: B\ntags: [ai]\n---\nBody.\n")

		_, art, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
`, Options{})
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if art.Stats.Tags != 1 {
			t.Fatalf("expected 1 folded tag archive, got %d", art.Stats.Tags)
		}
		if _, ok := art.Files["tags/ai/index.html"]; !ok {
			t.Fatalf("expected tags/ai/index.html")
		}
	})
}

func TestBuildMultiStylesheetIsolationAndConditionalVendors(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/plain.md", "---\ntitle: Plain\ndate: 2026-01-01\n---\nCosts $50/month.\n")
	writeFixture(t, root, "css-a/theme.css", "body { font-family: A; }\n")
	writeFixture(t, root, "css-a/fonts/a.woff2", "FONT_A_BYTES")
	writeFixture(t, root, "css-b/theme.css", "body { font-family: B; }\n")
	writeFixture(t, root, "css-b/fonts/b.woff2", "FONT_B_BYTES")
	writeFixture(t, root, "static/robots.txt", "User-agent: *\nAllow: /\n")
	writeFixture(t, root, "static/_redirects", "/old/ /new/ 301\n")

	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  static_dir: "static"
  stylesheets:
    - "css-a/theme.css"
    - "css-b/theme.css"
`

	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Multi-stylesheet isolation: styles/0/theme.css + styles/0/fonts/a.woff2 and styles/1/theme.css + styles/1/fonts/b.woff2.
	for _, want := range []string{
		"styles/0/theme.css",
		"styles/0/fonts/a.woff2",
		"styles/1/theme.css",
		"styles/1/fonts/b.woff2",
		"robots.txt",
		"_redirects",
		"assets/theme-init.js",
		"assets/site.js",
	} {
		if _, ok := art.Files[want]; !ok {
			t.Errorf("missing expected asset %q", want)
		}
	}

	// Zero math/mermaid docs -> KaTeX and Mermaid must NOT be emitted at all.
	if art.Stats.HasMath || art.Stats.HasMermaid {
		t.Fatalf("expected HasMath=false, HasMermaid=false, got %+v", art.Stats)
	}
	for k := range art.Files {
		if strings.HasPrefix(k, "assets/katex/") || strings.HasPrefix(k, "assets/mermaid/") {
			t.Fatalf("unexpected vendor asset emitted on plain site: %q", k)
		}
	}

	// Add one math + mermaid post -> vendor assets emitted with ?v=<hash8>, loaded ONLY on that post, ordered before site.js.
	writeFixture(t, root, "posts/rich.md", "---\ntitle: Rich\ndate: 2026-02-01\n---\nInline \\(x+1\\).\n\n```mermaid\ngraph LR\n  A --> B\n```\n")
	_, richArt, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build(rich) failed: %v", err)
	}
	if !richArt.Stats.HasMath || !richArt.Stats.HasMermaid {
		t.Fatalf("expected HasMath=true and HasMermaid=true")
	}
	for _, want := range []string{
		"assets/katex/katex.min.css",
		"assets/katex/katex.min.js",
		"assets/katex/auto-render.min.js",
		"assets/mermaid/mermaid.min.js",
	} {
		if _, ok := richArt.Files[want]; !ok {
			t.Errorf("missing conditional vendor asset %q", want)
		}
	}

	plainHTML := string(richArt.Files["posts/plain/index.html"])
	if strings.Contains(plainHTML, "/assets/katex/") || strings.Contains(plainHTML, "/assets/mermaid/") {
		t.Fatalf("plain post must not load KaTeX or Mermaid scripts:\n%s", plainHTML)
	}

	richHTML := string(richArt.Files["posts/rich/index.html"])
	katexIdx := strings.Index(richHTML, "/assets/katex/katex.min.js?v=")
	autoIdx := strings.Index(richHTML, "/assets/katex/auto-render.min.js?v=")
	mermaidIdx := strings.Index(richHTML, "/assets/mermaid/mermaid.min.js?v=")
	siteJSIdx := strings.Index(richHTML, "/assets/site.js?v=")
	if katexIdx == -1 || autoIdx == -1 || mermaidIdx == -1 || siteJSIdx == -1 {
		t.Fatalf("rich post missing versioned vendor or site scripts:\n%s", richHTML)
	}
	if !(katexIdx < autoIdx && autoIdx < siteJSIdx && mermaidIdx < siteJSIdx) {
		t.Fatalf("vendor scripts must be ordered before site.js")
	}
}

func TestBuildDeterministicFeedsAndByteIdenticalRuns(t *testing.T) {
	root := t.TempDir()
	postFile := writeFixture(t, root, "posts/dated/index.md", `---
title: "Post & <Escape>"
date: 2026-05-15
description: "Summary with <tags> & quotes"
tags: [sec]
---
Hello.
`)
	writeFixture(t, root, "posts/undated/index.md", "---\ntitle: Undated\n---\nNo date.\n")
	writeFixture(t, root, "pages/about.md", "---\ntitle: About\n---\nAbout page.\n")

	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["posts/**", "pages/**"] }
collections:
  posts: { path: "posts", layout: "bundle", url_prefix: "/log/" }
  pages: { path: "pages", layout: "flat" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  title: "example.log"
  description: "Deterministic feed test"
  language: "en-us"
  pages:
    - { collection: "pages", slug: "about", url: "/about/" }
`

	_, art1, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build #1 failed: %v", err)
	}

	// Mutate file mtime to prove ModTime NEVER leaks into sitemap.xml or index.xml.
	future := time.Date(2031, 7, 4, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(postFile, future, future); err != nil {
		t.Fatal(err)
	}

	_, art2, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build #2 failed: %v", err)
	}

	if len(art1.Files) != len(art2.Files) {
		t.Fatalf("file count differed across runs: %d vs %d", len(art1.Files), len(art2.Files))
	}
	for k, b1 := range art1.Files {
		b2, ok := art2.Files[k]
		if !ok || !bytes.Equal(b1, b2) {
			t.Fatalf("non-deterministic output on %q across runs", k)
		}
	}

	// Validate RSS 2.0 XML structure and deterministic dates.
	var parsedRSS rssFeed
	if err := xml.Unmarshal(art1.Files["index.xml"], &parsedRSS); err != nil {
		t.Fatalf("unmarshal index.xml: %v\n%s", err, art1.Files["index.xml"])
	}
	if parsedRSS.Channel.LastBuildDate != "Fri, 15 May 2026 00:00:00 +0000" {
		t.Fatalf("lastBuildDate = %q, want Fri, 15 May 2026 00:00:00 +0000", parsedRSS.Channel.LastBuildDate)
	}
	if len(parsedRSS.Channel.Items) != 2 {
		t.Fatalf("RSS items = %d, want 2 (standalone pages must be excluded)", len(parsedRSS.Channel.Items))
	}
	if parsedRSS.Channel.Items[0].PubDate != "Fri, 15 May 2026 00:00:00 +0000" {
		t.Fatalf("item[0] pubDate = %q", parsedRSS.Channel.Items[0].PubDate)
	}
	if parsedRSS.Channel.Items[1].PubDate != "" {
		t.Fatalf("undated item should omit pubDate, got %q", parsedRSS.Channel.Items[1].PubDate)
	}

	// Validate sitemap.xml uses frontmatter date only (never 2031 mtime).
	sitemapStr := string(art1.Files["sitemap.xml"])
	if strings.Contains(sitemapStr, "2031") {
		t.Fatalf("sitemap.xml leaked filesystem ModTime:\n%s", sitemapStr)
	}
	var parsedSM sitemapURLSet
	if err := xml.Unmarshal(art1.Files["sitemap.xml"], &parsedSM); err != nil {
		t.Fatalf("unmarshal sitemap.xml: %v", err)
	}
	lastmodByLoc := make(map[string]string)
	for _, u := range parsedSM.URLs {
		lastmodByLoc[u.Loc] = u.LastMod
	}
	if lastmodByLoc["https://example.com/"] != "2026-05-15" ||
		lastmodByLoc["https://example.com/log/dated/"] != "2026-05-15" ||
		lastmodByLoc["https://example.com/tags/sec/"] != "2026-05-15" ||
		lastmodByLoc["https://example.com/log/undated/"] != "" ||
		lastmodByLoc["https://example.com/about/"] != "" {
		t.Fatalf("unexpected sitemap lastmod map: %+v", lastmodByLoc)
	}

	// Site with zero dated posts must omit <lastBuildDate> completely (never time.Now()).
	rootUndated := t.TempDir()
	writeFixture(t, rootUndated, "posts/only.md", "---\ntitle: Only\n---\nBody.\n")
	_, artUndated, err := buildCortex(t, rootUndated, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
	if err != nil {
		t.Fatalf("Build undated site failed: %v", err)
	}
	if strings.Contains(string(artUndated.Files["index.xml"]), "lastBuildDate") {
		t.Fatalf("undated site RSS must omit lastBuildDate:\n%s", artUndated.Files["index.xml"])
	}
}

func TestBuildRouteCollisionsAndSymlinkEscapes(t *testing.T) {
	t.Run("static_dir route collision fails build", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\nHi.\n")
		writeFixture(t, root, "static/index.xml", "<conflict/>")
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  static_dir: "static"
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "route collision") {
			t.Fatalf("expected route collision error, got %v", err)
		}
	})

	t.Run("duplicate url_prefix slug collision across collections fails build", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "a/same.md", "---\ntitle: A\n---\nHi.\n")
		writeFixture(t, root, "b/same.md", "---\ntitle: B\n---\nHi.\n")
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["a/**", "b/**"] }
collections:
  a: { path: "a", layout: "flat", url_prefix: "/log/" }
  b: { path: "b", layout: "flat", url_prefix: "/log/" }
build:
  collections: ["a", "b"]
  base_url: "https://example.com/"
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "route collision") {
			t.Fatalf("expected route collision error, got %v", err)
		}
	})

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("SYNTHETIC_OUTSIDE_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretCSS := filepath.Join(outside, "evil.css")
	if err := os.WriteFile(secretCSS, []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretFont := filepath.Join(outside, "evil.woff2")
	if err := os.WriteFile(secretFont, []byte("FONT"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("symlink escape in bundle directory rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo/index.md", "---\ntitle: Demo\n---\nHi.\n")
		if err := os.Symlink(secret, filepath.Join(root, "posts", "demo", "leak.webp")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "bundle" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error in bundle, got %v", err)
		}
	})

	t.Run("symlink escape in static_dir rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\nHi.\n")
		if err := os.MkdirAll(filepath.Join(root, "static"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, filepath.Join(root, "static", "leak.txt")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/", static_dir: "static" }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error in static_dir, got %v", err)
		}
	})

	t.Run("symlink escape in stylesheet rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\nHi.\n")
		if err := os.MkdirAll(filepath.Join(root, "styles"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretCSS, filepath.Join(root, "styles", "site.css")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/", stylesheets: ["styles/site.css"] }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error in stylesheet, got %v", err)
		}
	})

	t.Run("symlink escape in sibling font rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\nHi.\n")
		writeFixture(t, root, "styles/site.css", "body{}\n")
		if err := os.MkdirAll(filepath.Join(root, "styles", "fonts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretFont, filepath.Join(root, "styles", "fonts", "escape.woff2")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/", stylesheets: ["styles/site.css"] }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error in sibling font, got %v", err)
		}
	})

	t.Run("symlink escape in flat collection relative image rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\n![Leak](leak.webp)\n")
		if err := os.Symlink(secret, filepath.Join(root, "posts", "leak.webp")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected symlink escape error for flat relative image, got %v", err)
		}
	})
}

func TestWriteSafetyGuardsAndWriteThenPrune(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "cortex")
	writeFixture(t, root, ".git/HEAD", "ref: refs/heads/main\n")
	writeFixture(t, root, "posts/hello.md", "---\ntitle: Hello\n---\nBody.\n")
	writeFixture(t, root, "notes/private.md", "---\ntitle: Private\n---\nSecret.\n")
	writeFixture(t, root, "static/robots.txt", "User-agent: *\n")
	writeFixture(t, root, "styles/site.css", "body{}\n")

	cfg, art, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**", "notes/**"] }
collections:
  posts: { path: "posts", layout: "flat" }
  notes: { path: "notes", layout: "flat" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  static_dir: "static"
  stylesheets: ["styles/site.css"]
`, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// 1. Symlink out_dir must be rejected.
	realTarget := t.TempDir()
	symOut := filepath.Join(root, ".cache", "sym-out")
	if err := os.MkdirAll(filepath.Dir(symOut), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, symOut); err != nil {
		t.Fatal(err)
	}
	if err := Write(symOut, root, cfg, art, true); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink out_dir rejection, got %v", err)
	}

	// 2. Unsafe targets: cortexRoot, ancestor of cortexRoot, .git, collection dirs, static_dir, stylesheet dir.
	unsafeTargets := []string{
		root,
		parent,
		filepath.Join(root, ".git"),
		filepath.Join(root, ".git", "site"),
		filepath.Join(root, "posts"),
		filepath.Join(root, "posts", "sub"),
		filepath.Join(root, "notes"),
		filepath.Join(root, "static"),
		filepath.Join(root, "styles"),
	}
	for _, badOut := range unsafeTargets {
		if err := Write(badOut, root, cfg, art, true); err == nil {
			t.Errorf("Write(%q) unexpectedly succeeded", badOut)
		}
	}

	// 3. Valid cortex-relative out_dir with --clean prunes stale files & empty dirs.
	outDir := filepath.Join(root, ".cache", "site")
	staleFile := writeFixture(t, outDir, "old/stale.html", "stale")
	if err := Write(outDir, root, cfg, art, true); err != nil {
		t.Fatalf("Write clean failed: %v", err)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale file pruned with clean=true")
	}
	if _, err := os.Stat(filepath.Join(outDir, "old")); !os.IsNotExist(err) {
		t.Fatalf("expected empty stale directory pruned with clean=true")
	}
	if _, err := os.Stat(filepath.Join(outDir, "index.html")); err != nil {
		t.Fatalf("expected index.html written: %v", err)
	}

	// 4. Write-then-prune guarantee: if writing fails mid-build (e.g., destination file is a symlink),
	// stale files are NOT deleted prematurely.
	failOut := filepath.Join(t.TempDir(), "write-then-prune")
	keepStale := writeFixture(t, failOut, "keep-stale.txt", "still-here")
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(failOut, "index.html")); err != nil {
		t.Fatal(err)
	}
	if err := Write(failOut, root, cfg, art, true); err == nil {
		t.Fatalf("expected Write to refuse overwriting symlink target file")
	}
	if data, err := os.ReadFile(keepStale); err != nil || string(data) != "still-here" {
		t.Fatalf("write-then-prune violated: stale file was deleted despite write failure (err=%v)", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "original" {
		t.Fatalf("symlink target outside outDir was modified!")
	}

	// 5. External out_dir outside cortex works cleanly.
	extOut := filepath.Join(t.TempDir(), "external-site")
	if err := Write(extOut, root, cfg, art, true); err != nil {
		t.Fatalf("Write to external dir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(extOut, "sitemap.xml")); err != nil {
		t.Fatalf("expected sitemap.xml in external out_dir: %v", err)
	}
}

func TestNormalizeTagSlug(t *testing.T) {
	cases := map[string]string{
		"AI":             "ai",
		"eng:go":         "eng-go",
		"Cloud Security": "cloud-security",
		"foo__bar--baz":  "foo-bar-baz",
		"  Sec / Ops  ":  "sec-ops",
		"Certificações":  "certificações",
		"---":            "",
	}
	keys := make([]string, 0, len(cases))
	for k := range cases {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, in := range keys {
		want := cases[in]
		if got := normalizeTagSlug(in); got != want {
			t.Errorf("normalizeTagSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildBaseURLOverride(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/one.md", "---\ntitle: One\n---\nBody.\n")
	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`
	_, art, err := buildCortex(t, root, cfgYAML, Options{BaseURL: "http://127.0.0.1:1313"})
	if err != nil {
		t.Fatalf("Build with BaseURL override failed: %v", err)
	}
	if art.Stats.BaseURL != "http://127.0.0.1:1313/" {
		t.Fatalf("BaseURL = %q, want http://127.0.0.1:1313/", art.Stats.BaseURL)
	}
	if !strings.Contains(string(art.Files["sitemap.xml"]), "<loc>http://127.0.0.1:1313/</loc>") {
		t.Fatalf("sitemap did not use overridden base URL:\n%s", art.Files["sitemap.xml"])
	}

	// Non-origin override rejected.
	if _, _, err := buildCortex(t, root, cfgYAML, Options{BaseURL: "https://example.com/subpath/"}); err == nil {
		t.Fatalf("expected error for non-origin BaseURL override")
	}
}

func TestBuildTriStateStylesheetsSemanticHTMLTOCAndCSP(t *testing.T) {
	setupCortex := func(t *testing.T, stylesheetsYAML string) (*Artifact, string) {
		t.Helper()
		root := t.TempDir()
		// 5 posts with thumbnails to test first 4 eager + 5th lazy.
		for i := 1; i <= 5; i++ {
			slug := fmt.Sprintf("post-%d", i)
			extra := ""
			if i == 5 {
				extra = "lang: pt-BR\n"
			}
			if i == 4 {
				extra = "toc: false\n"
			}
			body := "## Section One\n\n### Subsection A\n\n#### Deep Heading Ignored In TOC\n\nBody text.\n"
			if i == 3 {
				body = "# Only H1\n\nPlain paragraph without H2 or H3 headings.\n"
			}
			if i == 5 {
				body = "## Notas e Certificações\n\nInline \\(x+y\\) and:\n\n```go\npackage main\n```\n\n```\nplain pre\n```\n\n```mermaid\nflowchart LR\n  A --> B\n```\n"
			}
			content := fmt.Sprintf("---\ntitle: \"Post %d\"\ndate: 2026-01-%02d\ndescription: \"Desc %d\"\ntags: [security]\nimage: og.webp\n%s---\n%s", i, i, i, extra, body)
			writeFixture(t, root, "posts/"+slug+"/index.md", content)
			writeFixture(t, root, "posts/"+slug+"/og.webp", "SYNTHETIC_WEBP")
		}
		writeFixture(t, root, "pages/about.md", `---
title: About
description: Author profile
image: /images/og-about.webp
---
## Background

Hello world.
`)
		writeFixture(t, root, "static/images/og-home.webp", "HOME_OG")
		writeFixture(t, root, "static/images/og-about.webp", "ABOUT_OG")
		writeFixture(t, root, "static/images/favicon.ico", "ICO")
		writeFixture(t, root, ".config/site/custom.css", `@font-face { src: url("fonts/sans.woff2"); } body { color: #222; }`)
		writeFixture(t, root, ".config/site/fonts/sans.woff2", "SYNTHETIC_FONT_BYTES")

		cfgYAML := fmt.Sprintf(`
version: 1
scope: { mode: allow, patterns: ["posts/**", "pages/**"] }
collections:
  posts: { path: "posts", layout: "bundle", url_prefix: "/log/" }
  pages: { path: "pages", layout: "flat" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  title: "example.log"
  description: "Site tagline"
  author: "Example Author"
  language: "en-us"
  image: "/images/og-home.webp"
  favicon: "/images/favicon.ico"
  footer: "© 2026 Example Author"
  page_size: 5
  static_dir: "static"
%s
  pages:
    - collection: "pages"
      slug: "about"
      url: "/about/"
      nav: "About"
  links:
    - label: "GitHub"
      url: "https://github.com/example"
`, stylesheetsYAML)

		_, art, err := buildCortex(t, root, cfgYAML, Options{})
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		return art, root
	}

	t.Run("default CSS mode emits site-default.css and full semantic contract", func(t *testing.T) {
		art, _ := setupCortex(t, "")
		if _, ok := art.Files["styles/site-default.css"]; !ok {
			t.Fatalf("expected styles/site-default.css when build.stylesheets omitted")
		}
		home := string(art.Files["index.html"])
		for _, want := range []string{
			`<html lang="en-us">`,
			`<link rel="stylesheet" href="/styles/site-default.css?v=`,
			`<link rel="canonical" href="https://example.com/">`,
			`<link rel="alternate" type="application/rss+xml"`,
			`<link rel="icon" href="/images/favicon.ico">`,
			`<meta property="og:image" content="https://example.com/images/og-home.webp">`,
			`<meta name="twitter:card" content="summary_large_image">`,
			`<script src="/assets/theme-init.js?v=`,
			`data-storage-key="meninx-site-theme"`,
			`<header class="site-header">`,
			`<a class="site-brand" href="/"><span>example.log</span></a>`,
			`<button class="menu-toggle" type="button" aria-label="Toggle menu" aria-expanded="false">Menu</button>`,
			`<nav class="site-nav"`,
			`href="/about/"`,
			`href="https://github.com/example" data-link="github" title="GitHub"`,
			`href="/index.xml" data-link="rss" title="RSS"`,
			`<button class="theme-toggle"`,
			`title="Toggle light/dark mode"`,
			`<header class="feed-header">`,
			`<h1 class="feed-title">Site tagline</h1>`,
			`<div class="feed-layout">`,
			`<section class="post-list"`,
			`<article class="post-card">`,
			`<aside class="tag-sidebar"`,
			`<a class="tag-link is-active" href="/" aria-current="page">`,
			`<span>All</span>`,
			`<span class="tag-count">5</span>`,
			`<footer class="site-footer">`,
			`© 2026 Example Author`,
		} {
			if !strings.Contains(home, want) {
				t.Errorf("home HTML missing %q", want)
			}
		}

		if !strings.Contains(home, `<a class="site-brand" href="/"><span>example.log</span></a>`) ||
			strings.Contains(home, `class="site-brand-logo"`) {
			t.Errorf("home HTML with unset build.logo should omit site-brand-logo")
		}

		// Explicit build.logo renders safe <img> inside .site-brand.
		artLogo, _ := setupCortex(t, "  logo: \"/images/logo.svg\"\n")
		homeLogo := string(artLogo.Files["index.html"])
		wantBrandLogo := `<a class="site-brand" href="/"><img class="site-brand-logo" src="/images/logo.svg" alt="" aria-hidden="true"><span>example.log</span></a>`
		if !strings.Contains(homeLogo, wantBrandLogo) {
			t.Errorf("home HTML with build.logo missing %q", wantBrandLogo)
		}

		// Tag archive includes reset link and un-highlights All row.
		tagPage := string(art.Files["tags/security/index.html"])
		for _, want := range []string{
			`<h1 class="feed-title">#security</h1>`,
			`<a class="feed-reset" href="/">← All posts</a>`,
			`<a class="tag-link" href="/">`,
			`<a class="tag-link is-active" href="/tags/security/" aria-current="page">`,
		} {
			if !strings.Contains(tagPage, want) {
				t.Errorf("tag HTML missing %q", want)
			}
		}

		// Verify first 4 thumbnails loading="eager" and 5th loading="lazy".
		if got := strings.Count(home, `loading="eager"`); got != 4 {
			t.Errorf("home eager thumbnails = %d, want 4", got)
		}
		if got := strings.Count(home, `loading="lazy"`); got != 1 {
			t.Errorf("home lazy thumbnails = %d, want 1", got)
		}

		// Post 5 (pt-BR, math, mermaid, H2 Unicode heading, OG bundle image, Chroma + plain pre).
		post5 := string(art.Files["log/post-5/index.html"])
		for _, want := range []string{
			`<html lang="pt-BR">`,
			`<meta property="og:type" content="article">`,
			`<meta property="og:image" content="https://example.com/log/post-5/og.webp">`,
			`<meta property="article:published_time" content="2026-01-05">`,
			`<aside class="article-toc"`,
			`<details class="toc-mobile">`,
			`<h2 id="notas-e-certificações">`,
			`href="#notas-e-certifica%c3%a7%c3%b5es"`,
			`<div class="article-meta">`,
			`<figure class="article-hero">`,
			`<nav class="post-nav"`,
			`<span class="math math-inline">`,
			`<div class="highlight">`,
			`<pre class="mermaid">`,
			`/assets/katex/katex.min.css?v=`,
			`/assets/katex/katex.min.js?v=`,
			`/assets/katex/auto-render.min.js?v=`,
			`/assets/mermaid/mermaid.min.js?v=`,
			`/assets/site.js?v=`,
		} {
			if !strings.Contains(post5, want) {
				t.Errorf("post-5 HTML missing %q", want)
			}
		}

		// Post 1 has H2 + H3 nested TOC and ignores H4.
		post1 := string(art.Files["log/post-1/index.html"])
		if !strings.Contains(post1, `href="#section-one"`) || !strings.Contains(post1, `href="#subsection-a"`) {
			t.Errorf("post-1 missing H2/H3 TOC links")
		}
		if strings.Contains(post1, `href="#deep-heading-ignored-in-toc"`) {
			t.Errorf("post-1 TOC must cap at H3 and exclude H4")
		}

		// Post 4 has toc: false -> .no-toc, no .article-toc or .toc-mobile.
		post4 := string(art.Files["log/post-4/index.html"])
		if !strings.Contains(post4, `<div class="article-layout no-toc">`) ||
			strings.Contains(post4, `class="article-toc"`) ||
			strings.Contains(post4, `class="toc-mobile"`) {
			t.Errorf("post-4 with toc: false must render .no-toc without TOC widgets")
		}

		// Post 3 has zero H2-H3 headings -> .no-toc.
		post3 := string(art.Files["log/post-3/index.html"])
		if !strings.Contains(post3, `<div class="article-layout no-toc">`) {
			t.Errorf("post-3 with 0 H2-H3 headings must render .no-toc")
		}

		// Standalone /about/ page omits .article-meta, .article-hero, and .post-nav.
		about := string(art.Files["about/index.html"])
		if strings.Contains(about, `class="article-meta"`) ||
			strings.Contains(about, `class="article-hero"`) ||
			strings.Contains(about, `class="post-nav"`) {
			t.Errorf("standalone page must omit .article-meta, .article-hero, and .post-nav")
		}
		if !strings.Contains(about, `<meta property="og:image" content="https://example.com/images/og-about.webp">`) {
			t.Errorf("standalone page missing resolved root-relative og:image")
		}

		// 404 page has semantic classes and omits canonical/OG tags.
		notFound := string(art.Files["404.html"])
		if !strings.Contains(notFound, `class="not-found"`) ||
			!strings.Contains(notFound, `class="not-found-code"`) ||
			strings.Contains(notFound, `rel="canonical"`) {
			t.Errorf("unexpected 404.html:\n%s", notFound)
		}

		// Verify mobile hamburger menu, has-js hook, and scrollable table-wrap in embedded assets.
		if !strings.Contains(string(art.Files["assets/theme-init.js"]), "has-js") {
			t.Errorf("theme-init.js missing has-js class hook")
		}
		defaultCSS := string(art.Files["styles/site-default.css"])
		for _, tok := range []string{".menu-toggle", ".table-wrap", "overflow-wrap: break-word"} {
			if !strings.Contains(defaultCSS, tok) {
				t.Errorf("site-default.css missing expected rule %q", tok)
			}
		}

		// Strict CSP: zero inline <script> tags across EVERY generated HTML file.
		for rel, raw := range art.Files {
			if !strings.HasSuffix(rel, ".html") {
				continue
			}
			htmlStr := string(raw)
			rest := htmlStr
			for {
				idx := strings.Index(strings.ToLower(rest), "<script")
				if idx == -1 {
					break
				}
				rest = rest[idx+len("<script"):]
				end := strings.IndexByte(rest, '>')
				if end == -1 {
					t.Fatalf("%s: malformed <script> tag", rel)
				}
				tagAttrs := rest[:end]
				if !strings.Contains(tagAttrs, `src="/assets/`) {
					t.Fatalf("CSP violation in %s: inline or non-local script tag <script%s>", rel, tagAttrs)
				}
				rest = rest[end+1:]
			}
		}

		// Verify site.js supports both .highlight and .article-body pre:not(.mermaid) copy buttons and meninx-site-theme.
		siteJS := string(art.Files["assets/site.js"])
		for _, want := range []string{
			`meninx-site-theme`,
			`menu-toggle`,
			`is-menu-open`,
			`table-wrap`,
			`.article-body .highlight`,
			`.article-body pre:not(.mermaid)`,
			`.math.math-display`,
			`.math.math-inline`,
			`--mermaid-font-family`,
		} {
			if !strings.Contains(siteJS, want) {
				t.Errorf("assets/site.js missing %q", want)
			}
		}
	})

	t.Run("bare mode (stylesheets: []) omits all site stylesheets", func(t *testing.T) {
		art, _ := setupCortex(t, `  stylesheets: []`)
		if _, exists := art.Files["styles/site-default.css"]; exists {
			t.Fatalf("bare mode must not emit site-default.css")
		}
		home := string(art.Files["index.html"])
		if strings.Contains(home, `rel="stylesheet"`) {
			t.Fatalf("bare mode home page must emit zero stylesheets:\n%s", home)
		}
	})

	t.Run("BYO CSS mode emits user stylesheet and sibling fonts without site-default.css", func(t *testing.T) {
		art, _ := setupCortex(t, `  stylesheets: [".config/site/custom.css"]`)
		if _, exists := art.Files["styles/site-default.css"]; exists {
			t.Fatalf("BYO CSS mode must not emit site-default.css")
		}
		if _, ok := art.Files["styles/custom.css"]; !ok {
			t.Fatalf("expected styles/custom.css")
		}
		if _, ok := art.Files["styles/fonts/sans.woff2"]; !ok {
			t.Fatalf("expected sibling font styles/fonts/sans.woff2")
		}
		home := string(art.Files["index.html"])
		if !strings.Contains(home, `<link rel="stylesheet" href="/styles/custom.css?v=`) {
			t.Fatalf("home HTML missing versioned BYO stylesheet link")
		}
	})
}

func TestBuildHTMLEscapingOfHostileMetadata(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/xss/index.md", `---
title: "<script>alert(1)</script>"
date: 2026-01-01
description: "\"quoted\" & <img onerror=x>"
tags: ["sec"]
---
Safe body.
`)
	_, art, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "bundle", url_prefix: "/log/" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  title: "Site <b>Title</b>"
  author: "Author <script>"
  footer: "Footer <img src=x>"
`, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	for _, key := range []string{"index.html", "log/xss/index.html", "index.xml"} {
		body := string(art.Files[key])
		if strings.Contains(body, "<script>alert(1)</script>") ||
			strings.Contains(body, "<b>Title</b>") ||
			strings.Contains(body, "<img src=x>") {
			t.Fatalf("unescaped hostile metadata found in %s:\n%s", key, body)
		}
	}
}

func TestAdversarialSecurityReviewRegressions(t *testing.T) {
	t.Run("non-bundle image resolution blocks markdown drafts, dotfiles, and cross-collection assets", func(t *testing.T) {
		cases := []struct {
			name     string
			body     string
			filePath string
			cfgYAML  string
		}{
			{
				name:     "flat doc markdown image exfiltration of draft",
				filePath: "posts/pub.md",
				body:     "![Leak](draft.md)\n",
				cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts:
    path: "posts"
    layout: "flat"
    rules: { frontmatter: { draft_field: "draft" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`,
			},
			{
				name:     "cortex-root single_file page cannot pull .env or private collection image",
				filePath: "about.md",
				body:     "![Leak](notes/secret.png)\n",
				cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["posts/**", "notes/**", "about.md"] }
collections:
  posts: { path: "posts", layout: "flat" }
  notes: { path: "notes", layout: "flat" }
  about: { path: "about.md", layout: "single_file" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  pages:
    - { collection: "about", url: "/about/" }
`,
			},
			{
				name:     "cortex-root single_file page cannot pull hidden .env file",
				filePath: "about.md",
				body:     "![Leak](.env)\n",
				cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["posts/**", "about.md"] }
collections:
  posts: { path: "posts", layout: "flat" }
  about: { path: "about.md", layout: "single_file" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  pages:
    - { collection: "about", url: "/about/" }
`,
			},
			{
				name:     "tree collection cannot pull image from nested private child collection",
				filePath: "docs/pub.md",
				body:     "![Leak](private/chart.png)\n",
				cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["docs/**"] }
collections:
  docs: { path: "docs", layout: "tree" }
  private: { path: "docs/private", layout: "flat" }
build: { collections: ["docs"], base_url: "https://example.com/" }
`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				writeFixture(t, root, "posts/pub.md", "---\ntitle: Pub\n---\nOK.\n")
				writeFixture(t, root, "posts/draft.md", "---\ntitle: Draft\ndraft: true\n---\nSECRET_DRAFT\n")
				writeFixture(t, root, "notes/secret.png", "SECRET_PNG")
				writeFixture(t, root, "docs/private/chart.png", "CHILD_PNG")
				writeFixture(t, root, ".env", "SECRET=SYNTHETIC_000000")
				writeFixture(t, root, tc.filePath, "---\ntitle: Target\n---\n"+tc.body)

				_, _, err := buildCortex(t, root, tc.cfgYAML, Options{})
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
			})
		}
	})

	t.Run("link isolation blocks encoded, normalized, index.html, query-poisoned, and relative draft/private routes", func(t *testing.T) {
		cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["posts/**", "content/**", "pages/**", "notes/**"] }
collections:
  posts:
    path: "posts"
    layout: "bundle"
    url_prefix: "/log/"
    rules: { frontmatter: { draft_field: "draft" } }
  articles:
    path: "content/articles"
    layout: "flat"
    rules: { frontmatter: { draft_field: "draft" } }
  pages:
    path: "pages"
    layout: "flat"
    rules: { frontmatter: { draft_field: "draft" } }
  notes:
    path: "notes"
    layout: "flat"
build:
  collections: ["posts", "articles"]
  base_url: "https://example.com/"
  pages:
    - { collection: "pages", slug: "secret-page", url: "/secret-page/" }
`
		bypasses := []string{
			"See [Dot](/log/./wip-draft/).\n",
			"See [DotDot](/foo/../log/wip-draft/).\n",
			"See [Index](/log/wip-draft/index.html).\n",
			"See [EncQuery](/log/wip-dr%61ft/?x=%ZZ).\n",
			"See [EncPrivate](/notes/priv%61te-note?x=%ZZ).\n",
			"See [EncQPage](/secret-page%3fx=1).\n",
			"See [PageIdx](/secret-page/index.html).\n",
			"See [RelPage](../../secret-page/).\n",
			"See [RelDraft](../wip-draft/).\n",
			"See [ArticleDraft](/articles/draft-art/).\n",
		}
		for _, body := range bypasses {
			t.Run(strings.TrimSpace(body), func(t *testing.T) {
				root := t.TempDir()
				writeFixture(t, root, "notes/private-note.md", "---\ntitle: Private\n---\nSecret.\n")
				writeFixture(t, root, "posts/wip-draft/index.md", "---\ntitle: WIP\ndraft: true\n---\nDraft.\n")
				writeFixture(t, root, "content/articles/draft-art.md", "---\ntitle: Draft Art\ndraft: true\n---\nDraft.\n")
				writeFixture(t, root, "pages/secret-page.md", "---\ntitle: Secret Page\ndraft: true\n---\nDraft.\n")
				writeFixture(t, root, "posts/pub/index.md", "---\ntitle: Public\n---\n"+body)

				_, _, err := buildCortex(t, root, cfgYAML, Options{})
				if err == nil {
					t.Fatalf("bypass succeeded unexpectedly for %q", body)
				}
			})
		}
	})

	t.Run("bundle symlink targeting excluded markdown file is rejected", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo/index.md", "---\ntitle: Demo\n---\nHi.\n")
		writeFixture(t, root, "posts/demo/_scratch.md", "PRIVATE_SCRATCH\n")
		if err := os.Symlink(filepath.Join(root, "posts", "demo", "_scratch.md"), filepath.Join(root, "posts", "demo", "notes.txt")); err != nil {
			t.Fatal(err)
		}
		_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts: { path: "posts", layout: "bundle", allow_auxiliary_md_pattern: "^_.*\\.md$" }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
		if err == nil || !strings.Contains(err.Error(), "markdown") {
			t.Fatalf("expected bundle symlink-to-markdown rejection, got %v", err)
		}
	})

	t.Run("cortex-root stylesheet does not leak fonts from private collection dirs", func(t *testing.T) {
		root := t.TempDir()
		writeFixture(t, root, "posts/demo.md", "---\ntitle: Demo\n---\nHi.\n")
		writeFixture(t, root, "notes/private.md", "---\ntitle: Private\n---\nSecret.\n")
		writeFixture(t, root, "notes/private-font.woff2", "PRIVATE_FONT")
		writeFixture(t, root, "fonts/public.woff2", "PUBLIC_FONT")
		writeFixture(t, root, "site.css", "body{}\n")

		_, art, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**", "notes/**"] }
collections:
  posts: { path: "posts", layout: "flat" }
  notes: { path: "notes", layout: "flat" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  stylesheets: ["site.css"]
`, Options{})
		if err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		if _, leaked := art.Files["styles/notes/private-font.woff2"]; leaked {
			t.Fatalf("cortex-root stylesheet leaked font from private collection")
		}
		if _, ok := art.Files["styles/fonts/public.woff2"]; !ok {
			t.Fatalf("expected public font styles/fonts/public.woff2")
		}
	})

	t.Run("root collection --clean guards, config/template/font-dir protection, and pre-scan atomicity", func(t *testing.T) {
		// 1. Root collection in allow mode with ["*.md", "content/posts/**"] must reject --out content --clean.
		rootAllow := t.TempDir()
		writeFixture(t, rootAllow, "content/posts/a.md", "---\ntitle: A\n---\nBody.\n")
		cfgAllow, artAllow, err := buildCortex(t, rootAllow, `
version: 1
scope: { mode: allow, patterns: ["*.md", "content/posts/**"] }
collections: { all: { path: ".", layout: "tree" } }
build: { collections: ["all"], base_url: "https://example.com/" }
`, Options{})
		if err != nil {
			t.Fatalf("Build allow failed: %v", err)
		}
		if err := Write(filepath.Join(rootAllow, "content"), rootAllow, cfgAllow, artAllow, true); err == nil {
			t.Fatalf("expected --out content --clean to be rejected under root collection allow scope")
		}

		// 2. Root collection in block mode with **/_*.md must still reject --out notes --clean.
		rootBlock := t.TempDir()
		writeFixture(t, rootBlock, "notes/a.md", "---\ntitle: A\n---\nBody.\n")
		cfgBlock, artBlock, err := buildCortex(t, rootBlock, `
version: 1
scope: { mode: block, patterns: [".cache/**", "**/_*.md"] }
collections: { all: { path: ".", layout: "tree" } }
build: { collections: ["all"], base_url: "https://example.com/" }
`, Options{})
		if err != nil {
			t.Fatalf("Build block failed: %v", err)
		}
		if err := Write(filepath.Join(rootBlock, "notes"), rootBlock, cfgBlock, artBlock, true); err == nil {
			t.Fatalf("expected --out notes --clean to be rejected under block **/_*.md")
		}
		// Valid .cache/site under block mode still succeeds!
		if err := Write(filepath.Join(rootBlock, ".cache", "site"), rootBlock, cfgBlock, artBlock, true); err != nil {
			t.Fatalf("expected .cache/site to succeed under block mode, got %v", err)
		}

		// 3. Config file, template path, and stylesheet font subdir protected from Write/--clean.
		rootProt := t.TempDir()
		cfgPath := writeFixture(t, rootProt, ".config/meninx/config.yaml", `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts: { path: "posts", layout: "flat", template: ".config/meninx/templates/post.md" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  stylesheets: ["styles/site.css"]
`)
		writeFixture(t, rootProt, ".config/meninx/templates/post.md", "---\ntitle: T\n---\n")
		writeFixture(t, rootProt, "posts/a.md", "---\ntitle: A\n---\nBody.\n")
		writeFixture(t, rootProt, "styles/site.css", "body{}\n")
		writeFixture(t, rootProt, "styles/fonts/sans.woff2", "FONT")
		cfgProt, err := config.Load(config.LoadOptions{StartDir: rootProt, ConfigPath: cfgPath})
		if err != nil {
			t.Fatal(err)
		}
		vProt, err := cortex.Load(cfgProt)
		if err != nil {
			t.Fatal(err)
		}
		artProt, err := Build(cfgProt, vProt, graph.Build(vProt), Options{})
		if err != nil {
			t.Fatal(err)
		}
		for _, protectedDir := range []string{
			filepath.Join(rootProt, ".config", "meninx"),
			filepath.Join(rootProt, ".config", "meninx", "templates"),
			filepath.Join(rootProt, "styles", "fonts"),
		} {
			if err := Write(protectedDir, rootProt, cfgProt, artProt, true); err == nil {
				t.Errorf("expected protected dir %q to be rejected by Write", protectedDir)
			}
		}

		// 4. Pre-scan atomicity: if a later file (sitemap.xml) is a symlink while an earlier
		//    target (404.html) is an existing directory, Write(clean=true) fails WITHOUT deleting 404.html dir.
		atomicOut := filepath.Join(t.TempDir(), "atomic-check")
		existingDir := filepath.Join(atomicOut, "404.html")
		keepInside := writeFixture(t, existingDir, "keep.txt", "untouched")
		outside := filepath.Join(t.TempDir(), "victim.xml")
		if err := os.WriteFile(outside, []byte("original"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(atomicOut, "sitemap.xml")); err != nil {
			t.Fatal(err)
		}
		if err := Write(atomicOut, rootProt, cfgProt, artProt, true); err == nil {
			t.Fatalf("expected Write to fail on symlink sitemap.xml")
		}
		if data, err := os.ReadFile(keepInside); err != nil || string(data) != "untouched" {
			t.Fatalf("pre-scan failed: earlier directory was removed before symlink check failed (err=%v)", err)
		}
	})

	t.Run("frontmatter image strict allowlist and uppercase HTTPS preservation", func(t *testing.T) {
		for _, badImg := range []string{"//evil.example/x.webp", "file:" + "//example.com/test.webp", "java\tscript:alert(1)"} {
			root := t.TempDir()
			writeFixture(t, root, "posts/a.md", fmt.Sprintf("---\ntitle: A\nimage: %q\n---\nBody.\n", badImg))
			_, _, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
			if err == nil {
				t.Fatalf("expected frontmatter image %q to be rejected", badImg)
			}
		}

		root := t.TempDir()
		writeFixture(t, root, "posts/a.md", "---\ntitle: A\nimage: \"HTTPS://cdn.example.com/hero.webp\"\n---\nBody.\n")
		_, art, err := buildCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections: { posts: { path: "posts", layout: "flat" } }
build: { collections: ["posts"], base_url: "https://example.com/" }
`, Options{})
		if err != nil {
			t.Fatalf("Build with uppercase HTTPS image failed: %v", err)
		}
		htmlStr := string(art.Files["posts/a/index.html"])
		if !strings.Contains(htmlStr, `content="HTTPS://cdn.example.com/hero.webp"`) {
			t.Fatalf("uppercase HTTPS image URL was mangled:\n%s", htmlStr)
		}
	})
}

func TestBuildAnalyticsCloudflareBeaconAnd404Exclusion(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/alpha/index.md", "---\ntitle: Alpha\ndate: 2026-01-10\ntags: [security]\n---\nAlpha body.\n")
	writeFixture(t, root, "posts/beta/index.md", "---\ntitle: Beta\ndate: 2026-01-11\ntags: [security]\n---\nBeta body.\n")
	writeFixture(t, root, "pages/about.md", "---\ntitle: About\n---\nAbout body.\n")

	const token = "SYNTHETIC_TEST_CF_TOKEN_000001"
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**", "pages/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    url_prefix: "/log/"
  pages:
    path: "pages"
    layout: "flat"
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  page_size: 1
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
  analytics:
    cloudflare:
      token: "` + token + `"
`

	wantTag := `<script defer src="https://static.cloudflareinsights.com/beacon.min.js" data-cf-beacon='{"token":"` + token + `","spa":false}'></script>`

	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	// Emitted on every normal HTML page (home, pagination, posts, standalone pages, tag archives).
	for _, key := range []string{
		"index.html",
		"page/2/index.html",
		"log/alpha/index.html",
		"log/beta/index.html",
		"about/index.html",
		"tags/security/index.html",
	} {
		htmlStr := string(art.Files[key])
		if !strings.Contains(htmlStr, wantTag) {
			t.Errorf("%s missing expected Cloudflare beacon tag %q:\n%s", key, wantTag, htmlStr)
		}
	}

	// Strictly omitted on 404.html to prevent crawler 404 noise from polluting RUM.
	notFoundHTML := string(art.Files["404.html"])
	if strings.Contains(notFoundHTML, "cloudflareinsights.com") || strings.Contains(notFoundHTML, "data-cf-beacon") {
		t.Fatalf("404.html must never include Cloudflare Web Analytics beacon:\n%s", notFoundHTML)
	}

	// Suppressed everywhere when Options.DisableAnalytics is true (used by offline `serve --site`).
	_, offlineArt, err := buildCortex(t, root, cfgYAML, Options{DisableAnalytics: true})
	if err != nil {
		t.Fatalf("Build(DisableAnalytics) failed: %v", err)
	}
	for key, body := range offlineArt.Files {
		if strings.HasSuffix(key, ".html") && (strings.Contains(string(body), "cloudflareinsights.com") || strings.Contains(string(body), "data-cf-beacon")) {
			t.Fatalf("%s unexpectedly included analytics beacon under DisableAnalytics=true", key)
		}
	}

	// Optional same-origin endpoint (e.g. /cdn-cgi/rum for Cloudflare-proxied zones) emits spa:false + send.to JSON cleanly.
	cfgWithEndpoint := cfgYAML + "      endpoint: \"/cdn-cgi/rum\"\n"
	wantEndpointTag := `<script defer src="https://static.cloudflareinsights.com/beacon.min.js" data-cf-beacon='{"token":"` + token + `","spa":false,"send":{"to":"/cdn-cgi/rum"}}'></script>`
	_, epArt, err := buildCortex(t, root, cfgWithEndpoint, Options{})
	if err != nil {
		t.Fatalf("Build(endpoint) failed: %v", err)
	}
	if !strings.Contains(string(epArt.Files["index.html"]), wantEndpointTag) {
		t.Fatalf("index.html missing expected send.to beacon tag %q:\n%s", wantEndpointTag, string(epArt.Files["index.html"]))
	}
	if strings.Contains(string(epArt.Files["404.html"]), "data-cf-beacon") {
		t.Fatalf("404.html leaked beacon when endpoint configured")
	}
}

func TestBuildNormalizesRelativeFaviconAndLogo(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/alpha/index.md", "---\ntitle: Alpha\ndate: 2026-01-10\ntags: [security]\n---\nAlpha body.\n")
	writeFixture(t, root, "posts/beta/index.md", "---\ntitle: Beta\ndate: 2026-01-11\ntags: [security]\n---\nBeta body.\n")
	writeFixture(t, root, "pages/about.md", "---\ntitle: About\n---\nAbout body.\n")

	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**", "pages/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    url_prefix: "/posts/"
  pages:
    path: "pages"
    layout: "flat"
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  page_size: 1
  favicon: "images/favicon.svg?v=2"
  logo: "./images/logo.svg"
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
`
	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	wantFavicon := `<link rel="icon" href="/images/favicon.svg?v=2">`
	wantLogo := `<img class="site-brand-logo" src="/images/logo.svg" alt="" aria-hidden="true">`
	for _, key := range []string{
		"index.html",
		"page/2/index.html",
		"posts/alpha/index.html",
		"tags/security/index.html",
		"about/index.html",
		"404.html",
	} {
		htmlStr := string(art.Files[key])
		if !strings.Contains(htmlStr, wantFavicon) {
			t.Errorf("%s missing root-relative favicon %q:\n%s", key, wantFavicon, htmlStr)
		}
		if !strings.Contains(htmlStr, wantLogo) {
			t.Errorf("%s missing root-relative logo %q:\n%s", key, wantLogo, htmlStr)
		}
	}

	// External http(s):// and already root-relative refs must remain untouched.
	cfgExt := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  favicon: "https://cdn.example.com/favicon.ico"
  logo: "/static/brand.svg"
`
	_, extArt, err := buildCortex(t, root, cfgExt, Options{})
	if err != nil {
		t.Fatalf("Build(external) failed: %v", err)
	}
	postHTML := string(extArt.Files["posts/alpha/index.html"])
	if !strings.Contains(postHTML, `<link rel="icon" href="https://cdn.example.com/favicon.ico">`) {
		t.Fatalf("external favicon mangled:\n%s", postHTML)
	}
	if !strings.Contains(postHTML, `<img class="site-brand-logo" src="/static/brand.svg"`) {
		t.Fatalf("root-relative logo mangled:\n%s", postHTML)
	}
}

func TestBuildWorkflowTagDoesNotUnpublishAndDraftTagExcludes(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "posts/evergreen/index.md", "---\ntitle: Evergreen\ndate: 2026-02-01\ntags: [security, status:evergreen]\n---\nPublished evergreen post.\n")
	writeFixture(t, root, "posts/wip/index.md", "---\ntitle: WIP\ndate: 2026-02-02\ntags: [security, status:wip]\n---\nDraft post.\n")

	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns: ["posts/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    rules:
      tags:
        workflow_tags: ["status:evergreen", "status:wip"]
        draft_tags: ["status:wip"]
build:
  collections: ["posts"]
  base_url: "https://example.com/"
`
	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if art.Stats.Posts != 1 {
		t.Fatalf("expected 1 published post (evergreen), got %d", art.Stats.Posts)
	}
	if _, ok := art.Files["posts/evergreen/index.html"]; !ok {
		t.Fatalf("evergreen post with non-draft workflow tag was unexpectedly unpublished")
	}
	if _, ok := art.Files["posts/wip/index.html"]; ok {
		t.Fatalf("wip post with draft_tags entry must be excluded without --drafts")
	}
	if _, ok := art.Files["tags/status-evergreen/index.html"]; ok {
		t.Fatalf("workflow tag must still be excluded from public tag archives")
	}
}

func TestBuildPreservesSameDayUnquotedYAMLTimestampOrderAndRSSPubDate(t *testing.T) {
	root := t.TempDir()
	// Unquoted YAML RFC3339 timestamps on the same day: "early" < "late" chronologically,
	// even though "early" sorts before "late" alphabetically.
	writeFixture(t, root, "posts/early/index.md", "---\ntitle: Morning Post\ndate: 2026-04-10T08:15:00Z\ntags: [eng]\n---\nMorning.\n")
	writeFixture(t, root, "posts/late/index.md", "---\ntitle: Evening Post\ndate: 2026-04-10T21:45:00Z\ntags: [eng]\n---\nEvening.\n")

	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts: { path: "posts", layout: "bundle" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
`
	_, art, err := buildCortex(t, root, cfgYAML, Options{})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}

	homeHTML := string(art.Files["index.html"])
	lateIdx := strings.Index(homeHTML, "Evening Post")
	earlyIdx := strings.Index(homeHTML, "Morning Post")
	if lateIdx < 0 || earlyIdx < 0 || lateIdx >= earlyIdx {
		t.Fatalf("expected Evening Post before Morning Post on home feed (lateIdx=%d earlyIdx=%d)", lateIdx, earlyIdx)
	}

	rss := string(art.Files["index.xml"])
	if !strings.Contains(rss, "<pubDate>Fri, 10 Apr 2026 21:45:00 +0000</pubDate>") ||
		!strings.Contains(rss, "<pubDate>Fri, 10 Apr 2026 08:15:00 +0000</pubDate>") {
		t.Fatalf("RSS pubDate lost time-of-day precision:\n%s", rss)
	}
}
