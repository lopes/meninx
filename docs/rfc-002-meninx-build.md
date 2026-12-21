# RFC-002: `meninx build` & `meninx serve --site` — Minimalist Public Site Publishing

- **Status:** Implemented (targeting `v0.2.0`)
- **Amends:** [RFC-001](rfc-001-meninx.md) (§2 Responsibility Contract & §7 Ephemeral Workspace)
- **Project:** `meninx` (`github.com/lopes/meninx`)
- **Date:** 2026-12-21
- **Target Release:** `v0.2.0`
- **Dependency Budget Impact:** **0 new Go dependencies** (preserves the locked 4-module budget: `goldmark`, `chroma/v2`, `go.yaml.in/yaml/v3`, `fsnotify`)

---

## 1. Summary & Positioning

`meninx` already owns ~70% of a static publication pipeline: YAML frontmatter and collection loading (`internal/vault`), bundle assets, cross-collection link resolution (`internal/graph`), and Hugo-compatible Markdown rendering (`internal/render`: Goldmark, GFM, Footnotes, Typographer, Chroma CSS classes, GitHub alerts, Mermaid, and currency-safe KaTeX math passthrough).

This RFC adds a **narrowly scoped, opinionated static publishing mode** — `meninx build` and `meninx serve --site` — so users who already manage a Markdown vault with `meninx` can publish a designated public subset (one or more collections plus optional standalone pages like `/about/`) to any static host without maintaining a second Markdown compiler.

### Product Thesis

> Mark your public collection(s) in `config.yaml`, optionally point to standalone page collection(s), external nav links, and a custom stylesheet, and run `meninx build`. You get a fast, self-contained, zero-CDN static site out of the box — zero template language to learn, zero shortcodes, zero plugins. Need custom HTML structures, asset pipelines, BibTeX/citation engines, or multilingual bundles? Graduate to Hugo.

### Amended Responsibility Contract (Hard Boundaries)

| Dimension | **IN SCOPE (`meninx build` / `serve --site`)** | **EXPLICIT NON-GOALS (Hard Cap)** |
| :--- | :--- | :--- |
| **HTML & Theming** | **Fixed built-in semantic HTML (~20 generic classes + HTML5 landmarks)** + **BYO CSS (`build.stylesheets`)**, matching `serve.stylesheets` tri-state semantics (omitted → embedded default site CSS; `[]` → bare HTML; paths → user CSS + sibling fonts). | **Zero user HTML templates**, zero template engine/DSL, zero shortcodes, zero theme packages, zero raw `<head>`/`<footer>` HTML injection, zero hardcoded brand SVG icon registries, zero BibTeX/citation generators, zero reading-progress bars. |
| **Asset Pipeline** | Verbatim copy of collection/bundle assets, configured `static_dir` (e.g., `robots.txt`, `images/`, host `_redirects`), configured stylesheets + relative `.woff2/.woff/.ttf/.otf` fonts, `?v=<sha256[:8]>` cache-busting on CSS/JS/vendor assets, and **conditional self-hosted** KaTeX + Mermaid emitted from `web.FS`. | Zero Sass/PostCSS/Tailwind compilation, zero JS bundling/minification, zero image resizing or binary dimension decoding (use CSS `aspect-ratio`), zero font preload config, zero HTML meta-refresh alias generators, zero external CDN fetches. |
| **Public Selection** | **Strictly opt-in allowlist** via one centralized `build:` block (`collections: [...]` + optional `pages: [...]` referencing existing collections so `meninx check` and `graph` cover them). Zero-config `meninx build` is forbidden. | Never auto-publish an unconfigured vault, never scatter `public: true` flags across collections, never load out-of-scope Markdown files outside `internal/vault`, never expose private collections or drafts by default. |
| **Network & Deploy** | **100% offline local compiler.** Writes deterministic static files to `out_dir`, or serves the exact in-memory build on `127.0.0.1` via `meninx serve --site`. | Never call Cloudflare, GitHub, Netlify, S3, DNS, or WAF APIs; never deploy over the network. |
| **Vault Mutation** | Vault source files remain **100% read-only**. Disk writes happen exclusively inside the validated `out_dir` target. | Never mutate Markdown, frontmatter, or tracked vault files. |

---

## 2. Configuration Schema (`build:` in `config.yaml`)

All publishing settings live in **one compact, centralized top-level `build:` section** (15 flat keys, decoded strictly with `dec.KnownFields(true)`). Keeping the public allowlist in a single block ensures one auditable security boundary for everything leaving the vault.

### Reference Schema

```yaml
build:
  # Required: explicit allowlist of 1..N existing non-single_file collections to publish into the feed.
  # Each collection's existing url_prefix (e.g. posts -> "/log/") controls its public URL path.
  # Build refuses to run if build: is omitted or collections is empty.
  collections: ["posts"]

  # Required: canonical site origin (http:// or https://, root path only; trailing slash normalized).
  base_url: "https://example.com/"

  # Output directory relative to vault root (overridable via CLI --out). Default: ".cache/site".
  out_dir: ".cache/site"

  # Site identity & metadata (all optional with clean defaults)
  title: "example.log"                      # Default: vault directory basename
  description: "Notes and essays on systems and security."
  author: "Author Name"                     # Plain string (<meta name="author"> + post byline)
  language: "en-us"                         # Default: "en"
  image: "/images/og-home.webp"             # Default OpenGraph/Twitter card image
  favicon: "/images/favicon.ico"
  footer: "© 2020—2026 Author Name · CC BY-SA 4.0"

  # Feed pagination (default: 15; 0 disables pagination)
  page_size: 15

  # Tri-state stylesheet replacement (identical semantics to serve.stylesheets):
  #   omitted -> embedded site-default.css
  #   []      -> bare browser HTML
  #   [paths] -> user CSS + sibling fonts (.woff2/.woff/.ttf/.otf) copied under /styles/
  stylesheets:
    - ".config/meninx/site/styles/site.css"

  # Optional vault-relative directory copied verbatim to output root (robots.txt, images/, _redirects)
  static_dir: ".config/meninx/site/static"

  # Optional standalone pages referencing an existing meninx collection (so meninx check + graph cover them)
  # Not included in feed/tags/RSS/Prev-Next; inherits collection's allow_unsafe_html and lint rules.
  pages:
    - collection: "pages"                   # Collection containing the document
      slug: "about"                         # RelSlug inside that collection (omittable for single_file collections)
      url: "/about/"                        # Public URL (normalized to trailing / unless .html)
      nav: "About"                          # Optional; when set, adds link to header nav and footer

  # Optional ordered external links rendered in header nav (plain text links; zero hardcoded brand SVGs)
  links:
    - label: "GitHub"
      url: "https://github.com/example"
    - label: "LinkedIn"
      url: "https://www.linkedin.com/in/example"
```

*(Note: RSS `/index.xml` and `/sitemap.xml` are always emitted — zero toggle booleans needed.)*

### Go Structs (`internal/config/config.go`)

Add `Build *BuildConfig` (`yaml:"build"`) to `Config`:

```go
type BuildConfig struct {
	Collections []string          `yaml:"collections"`
	BaseURL     string            `yaml:"base_url"`
	OutDir      string            `yaml:"out_dir"`
	Title       string            `yaml:"title"`
	Description string            `yaml:"description"`
	Author      string            `yaml:"author"`
	Language    string            `yaml:"language"`
	Image       string            `yaml:"image"`
	Favicon     string            `yaml:"favicon"`
	Footer      string            `yaml:"footer"`
	PageSize    *int              `yaml:"page_size"`
	Stylesheets *[]string         `yaml:"stylesheets"`
	StaticDir   string            `yaml:"static_dir"`
	Pages       []BuildPageConfig `yaml:"pages"`
	Links       []BuildNavLink    `yaml:"links"`
}

type BuildPageConfig struct {
	Collection string `yaml:"collection"`
	Slug       string `yaml:"slug"`
	URL        string `yaml:"url"`
	Nav        string `yaml:"nav"`
}

type BuildNavLink struct {
	Label string `yaml:"label"`
	URL   string `yaml:"url"`
}
```

### Config Validation Rules (`finalizeAndValidate`)

When `cfg.Build != nil`:
1. `collections`: required, non-empty; every entry must exist in `cfg.Collections`, have no duplicates, and **not** use `layout: "single_file"` (use `build.pages` for single-file standalone pages).
2. `base_url`: required; parsed via `net/url.Parse`; must have scheme `http` or `https`, non-empty `Host`, **no subpath** (`u.Path == "" || u.Path == "/"`), and no query/fragment; normalized with trailing `/`. *(Origin-only constraint ensures all root-relative `/styles/...`, `/assets/...`, `/tags/...`, `/index.xml` URLs work identically everywhere.)*
3. `out_dir`: if set, validated via `validateVaultRelPath(ctx, outDir, false)` (cannot be `.` or escape vault root); defaults to `".cache/site"`.
4. `page_size`: defaults to `15`; negative values rejected (`0` disables pagination).
5. `stylesheets`: each path validated via `validateVaultRelPath(ctx, p, false)`.
6. `static_dir`: if set, validated via `validateVaultRelPath(ctx, staticDir, false)`.
7. `pages`: each `collection` must exist in `cfg.Collections` and must not appear in `build.collections`; `slug` is required unless the collection uses `layout: "single_file"`; `url` must start with `/`, contain no `..`, normalize to trailing `/` (unless `.html`), and not collide with reserved routes (`/`, `/tags/`, `/page/`, `/styles/`, `/assets/`, `/index.xml`, `/sitemap.xml`, `/404.html`); duplicate page URLs rejected.
8. `links`: each entry requires non-empty `label` and valid `http://`, `https://`, or `mailto:` URL (rejects `javascript:` / `data:`).
9. `language`: defaults to `"en"` when empty.

---

## 3. CLI Contract

### 3.1 `meninx build`

```text
meninx build [--config <path>] [--out <dir>] [--clean] [--drafts] [--base-url <url>] [--json]
```

- `--out <dir>`: overrides `build.out_dir`. Accepts either a cwd-relative path or an explicit absolute/external directory (e.g., `/tmp/site` in CI/local testing), subject to §7 safety checks.
- `--clean`: removes stale files inside `out_dir` after writing fresh files (write-then-prune), gated by strict output-path safety checks (§7).
- `--drafts`: includes documents with `IsDraft == true` (excluded by default).
- `--base-url <url>`: overrides `build.base_url` (validated with the same origin-only rule).
- `--json`: emits a deterministic JSON summary (or structured `{"ok": false, "command": "build", "error": ...}` envelope on error):
  ```json
  {
    "ok": true,
    "out_dir": ".cache/site",
    "base_url": "https://example.com/",
    "posts": 103,
    "pages": 1,
    "tags": 10,
    "assets": 131,
    "files_written": 263,
    "has_math": true,
    "has_mermaid": true,
    "drafts_included": false,
    "duration_ms": 160
  }
  ```
- **Exit codes:** `0` success; `1` runtime/build/isolation/collision/IO error; `2` flag/config/schema error.

### 3.2 `meninx serve --site`

```text
meninx serve --site [--drafts] [--port <port>] [--host <host>] [--config <path>]
```

- Launches a lightweight dedicated `SiteServer` (does **not** reuse `Server.Reload()`, avoiding `git log`, BM25 indexing, and `rules.Evaluate` overhead on save).
- Assembles `internal/site.Artifact` directly in RAM with `BaseURL` set to `http://<host>:<port>/` and **zero files written to disk**.
- **Zero HTML byte-splicing / zero SSE injection:** serves the exact untouched bytes `meninx build` emits. Watches public collections, `build.pages` collections, `build.stylesheets` dirs, and `build.static_dir` via `fsnotify` and swaps the in-memory `Artifact` atomically on save (refresh browser with F5; use `meninx serve` for live-reloading single-doc drafting).
- Routing: `/foo/` → `foo/index.html`; `/foo` → HTTP `301` to `/foo/` when `foo/index.html` exists; missing paths → `404.html` with HTTP `404`.
- Reuses existing loopback default (`127.0.0.1`), DNS-rebinding host allowlist, `GET`/`HEAD`-only middleware, and strict offline CSP (`script-src 'self'` — zero `'unsafe-inline'`, verified because `theme-init.js` is external!).
- Passing `--drafts` without `--site` returns usage error exit `2`.

---

## 4. `internal/render` Parity Fixes (Shared Win for `serve` & `build`)

Three concrete gaps in `internal/render` must be fixed in Phase 1; all three improve both `meninx serve` and `meninx build`:

### 4.1 Unicode GitHub-Style Heading IDs (`internal/render/heading_ids.go`)
- **Problem:** Goldmark v1.8.8's default `(*ids).Generate` drops all multi-byte UTF-8 runes (`if l != 1 { continue }`), turning `## Notas e Certificações` into `#notas-e-certificaes` and breaking non-ASCII anchors.
- **Fix:** Implement a ~45-line stdlib `unicode` `parser.IDs` passed via `parser.NewContext(parser.WithIDs(newGitHubIDs()))`:
  - Iterates runes (`unicode.ToLower`): keeps `unicode.IsLetter(r)`, `unicode.IsNumber(r)`, `-`, and `_`; maps `unicode.IsSpace(r)` to `-`; drops punctuation (e.g., `Appendix A: Architecture Overview` → `appendix-a-architecture-overview`, `Hi, I'm Example Author` → `hi-im-example-author`, `Notas e Certificações` → `notas-e-certificações`).
  - Deduplicates repeated IDs in the same document with `-1`, `-2`, …; falls back to `heading` if empty.

### 4.2 Alert Custom Titles with Typographer & Nested Blocks (`internal/render/alerts.go`)
- **Problem:** `alerts.go:62-67` requires every child on line 1 of `firstPara` to be `*ast.Text`. Because `extension.Typographer` emits `*ast.String` nodes for `'`, `"`, `--`, `...`, custom titles containing those sequences break callout detection.
- **Fix:** Update line-1 header scanning to accept `*ast.String` alongside `*ast.Text`, carefully preserving the line-1 boundary check (since `*ast.String` does not expose `SoftLineBreak()`, test titles ending with `...` or `--` followed by a newline body line). Document that custom titles are plain-text (inline code/emphasis unsupported). Add regression tests for apostrophes/dashes in custom titles and nested fenced code / Mermaid blocks inside alerts.

### 4.3 Conditional Math & Mermaid Detection (`render.Result`)
- **Problem:** `render.Result` returns only `HTML` and `TOC`; `internal/server/handlers.go` unconditionally sets `IncludeKaTeX = true` and `IncludeMermaid = true` on every doc.
- **Fix:** Add `HasMath bool` and `HasMermaid bool` to `render.Result`, populated during `render.go`'s existing `ast.Walk` when `*MathBlock`, `*MathInline`, or `*MermaidBlock` is visited. Wire both `internal/server/handlers.go` and `internal/site` to load KaTeX/Mermaid strictly conditionally.

---

## 5. Package Architecture & `arch_test.go` Policy

### New Package: `internal/site/`

Because standalone pages come from regular `internal/vault` collections (no parallel `pages.go`), `internal/site/` stays compact and strictly layered:

```text
internal/site/
├── site.go         # Options, Artifact{Files map[string][]byte, Stats}, BuildStats
├── build.go        # Build(cfg, v, g, opts): allowlist filter, draft filter, deterministic date/RelPath sort, Prev/Next, tag archives, route table
├── links.go        # Public link rewriter + unconditional private-collection & unpublished-draft leak detection (iterates doc.Links directly)
├── assets.go       # Collection/bundle assets, static_dir, BYO stylesheets + sibling fonts (isolated per stylesheet), ?v=<sha256[:8]>, conditional web.FS KaTeX/Mermaid
├── feeds.go        # RSS 2.0 (/index.xml via encoding/xml) + /sitemap.xml (via encoding/xml)
├── render.go       # Embedded web/site_templates/*.html execution, H2-H3 TOC tree, pagination, SEO/OG/Twitter meta
├── writer.go       # Write(outDir, vaultRoot, cfg, art, clean) with symlink/ancestor/collection guards + write-then-prune
└── site_test.go    # Table-driven unit, E2E, and adversarial security tests
```

### Embedded Web Assets (`web/`)

Update `web/embed.go` to embed `site_templates/*.html` and shared/site static files:

```text
web/
├── embed.go
├── templates/                  # Existing private workspace templates (serve)
├── site_templates/             # Fixed built-in public site templates (build & serve --site)
│   ├── base.html               # Shell, SEO/OG/Twitter meta, external theme-init.js, navbar, footer, conditional KaTeX/Mermaid + site.js
│   ├── listing.html            # Homepage feed & Tag archive (post cards, pagination, Topics sidebar)
│   ├── single.html             # Feed post & standalone page (desktop/mobile TOC, header, hero, body, Prev/Next)
│   └── 404.html                # Clean 404 page
└── static/
    ├── ...                     # Existing workspace static assets + vendor/{katex,mermaid}
    ├── theme-init.js           # Reused by build (parameterized or shared FOUC-free theme init under strict CSP)
    ├── site-default.css        # Clean, responsive, light/dark default site stylesheet (used when build.stylesheets is omitted)
    └── site.js                 # Tiny vanilla JS: theme toggle, Copy button (.highlight + pre:not(.mermaid)), TOC scroll-spy, conditional KaTeX & Mermaid init
```

### `arch_test.go` Layer Policy Updates

Add `"internal/site"` to `packageLayerPolicies` and add `"internal/site"` to `allowedInternal` of `"cmd/meninx"` and `"internal/server"`. **`allowedDirectModules` stays locked at 4 modules.**

```go
"internal/site": {
    allowedInternal: []string{
        "internal/config",
        "internal/graph",
        "internal/render",
        "internal/vault",
        "web",
    },
    allowedThirdParty: nil,
    forbiddenStdlib:   []string{"net/http", "os/exec"},
},
```

---

## 6. Built-In Semantic HTML, CSS Contract & Routing Rules

### Clean Semantic HTML/CSS Contract (~20 Generic Classes)

Instead of freezing legacy Hugo/Quarto IDs (`#TableOfContents`, `#TOC`, `#post-appendix`), `meninx build` emits clean, minimal HTML5 landmarks and semantic classes styled by `site-default.css` (and targetable by any BYO stylesheet):

| Area | Elements & Classes | Notes |
| :--- | :--- | :--- |
| **Root & Theme** | `<html lang="..." data-theme="light\|dark">` | External `<script src="/assets/theme-init.js?v=<hash8>">` in `<head>` (strict CSP compliant, FOUC-free, `localStorage` key `meninx-site-theme`). Mermaid reads `--mermaid-*` CSS vars on `<html>`. |
| **Header & Footer** | `<header class="site-header">` (`.site-brand`, `<nav class="site-nav">`, `.nav-link`, `.site-links`, `.theme-toggle`), `<main class="site-main">`, `<footer class="site-footer">` (`.footer-links`) | Plain `.site-brand` text. Nav includes `Home` (`/`), configured `pages` with non-empty `nav`, configured `links`, RSS link (`/index.xml`), and light/dark toggle. |
| **Listing (Home & Tag)** | `<header class="feed-header">` (`.feed-title`, `.feed-meta`), `.feed-layout`, `<section class="post-list">`, `<article class="post-card">` (`.post-card-body`, `.post-card-date`, `.post-card-title`, `.post-card-desc`, `.post-tags`, `.post-tag`, `.post-card-thumb`), `<nav class="pagination">` (`.page-link`, `.is-active`, `.is-disabled`), `<aside class="tag-sidebar">` (`.tag-nav`, `.tag-link`, `.tag-count`) | Home page 1 shows site `description` in `.feed-header` (hidden on `/page/2+`). First 4 thumbnails `loading="eager"`, rest `loading="lazy"`. No `/page/1/` stubs. |
| **Single Post & Page** | `.article-layout` (`.no-toc`), `<aside class="article-toc">` (`<nav class="toc-nav">` with H2–H3 nested `<ul>`, `.is-active`, `.is-expanded`), `<details class="toc-mobile">`, `<article class="article-main">`, `<header class="article-header">` (`.article-title`, `.article-desc`, `.post-tags`, `.article-meta`, `<figure class="article-hero">`), `<div class="article-body">`, `<nav class="post-nav">` (`.post-nav-prev`, `.post-nav-next`) | `.article-meta` (date, word count, author), `.article-hero` (CSS `aspect-ratio` handles CLS without a Go image decoder), and `.post-nav` emit on feed posts only (omitted on standalone `pages`). Respects frontmatter `toc: false` and sets `.no-toc` when 0 H2–H3 headings exist. |
| **Body Primitives** | `.highlight`, `.chroma`, `.code-block-wrap`, `.code-copy-btn` (`.is-copied`), `.callout`, `.callout-<type>`, `.callout-header`, `.callout-body`, `.mermaid-container`, `pre.mermaid`, `.math.math-display`, `.math.math-inline` | Matches `internal/render` verbatim (`math.go` emits `.math.math-display` / `.math.math-inline`; `site.js` attaches Copy buttons to both `.highlight` and `.article-body pre:not(.mermaid)`). |
| **404 Page** | `.not-found` (`.not-found-code`, `.not-found-title`, `.not-found-links`) | Emitted at `/404.html`. |

### URL, Collection, Asset & Determinism Rules

1. **Collection `url_prefix` mapping (e.g., `posts/` → `/log/`):**
   - Feed documents emit at `<col.URLPrefix><doc.RelSlug>/index.html`. When `url_prefix` is configured on a collection (such as `posts` with `url_prefix: "/log/"`), `posts/<slug>/index.md` builds to `/log/<slug>/index.html`, preserving all existing permalinks verbatim.
   - If `url_prefix` is empty on a collection, defaults to `/<col.Name>/<doc.RelSlug>/index.html`.
2. **Collection & bundle asset copying:**
   - For `bundle` collections: copies all non-Markdown sibling files (`doc.BundleFiles`, excluding `index.md` and auxiliary `_*.md`) alongside `index.html` (e.g., `posts/<slug>/og.webp` → `/log/<slug>/og.webp`).
   - For `flat` / `tree` collections: relative local image destinations referenced in Markdown (`render.Options.ResolveImage`) are resolved inside the collection directory (symlink-confined) and copied alongside the generated output page so relative `./diagram.webp` links never 404.
3. **Standalone `pages`:** Emit at `<page.URL>index.html` (or exact path if `.html`), copying any relative images if in a bundle or collection dir.
4. **Stylesheets & sibling fonts:**
   - Single stylesheet → `/styles/<basename>?v=<sha256[:8]>` with sibling fonts under `/styles/<relpath>` (preserving relative `url("fonts/...")` paths inside CSS!).
   - Multiple stylesheets → isolated under `/styles/<idx>/<basename>?v=<sha256[:8]>` with each stylesheet's sibling fonts under `/styles/<idx>/<relpath>` so duplicate filenames or font paths can never collide.
5. **Conditional self-hosted vendor assets (all content-hashed):**
   - KaTeX (`web/static/vendor/katex/`): emitted under `/assets/katex/` **only if** any built document has `HasMath == true`; `<link>`/`<script defer>` tags with `?v=<hash8>` emitted **only on pages with `HasMath == true`**.
   - Mermaid (`web/static/vendor/mermaid/mermaid.min.js`): emitted under `/assets/mermaid/` **only if** any built document has `HasMermaid == true`; `<script defer>` with `?v=<hash8>` emitted **only on pages with `HasMermaid == true`**.
   - Script order guarantee: `<script defer src="/assets/site.js?v=<hash8>">` is always emitted **after** conditional KaTeX and Mermaid `<script defer>` tags so `window.renderMathInElement` and `window.mermaid` are initialized before `site.js` executes.
6. **Date parsing, sorting & CI determinism:**
   - Parse `doc.Date` strictly (`2006-01-02`, RFC3339, or `2006-01`); undated posts sort last.
   - Feed order: parsed date descending, deterministic tie-break on `doc.RelPath` ascending (never `doc.Slug`, which can collide across multi-collection builds).
   - **Prev/Next across multiple collections:** walks the merged chronological feed (Prev = older post, Next = newer post).
   - **RSS `/index.xml`:** `<pubDate>` formatted as RFC 1123Z (`00:00:00 +0000` for date-only values); `<lastBuildDate>` derived from the newest post's parsed date (omitted if no dated posts exist — **never** `time.Now()`).
   - **Sitemap `/sitemap.xml`:** `<lastmod>` derived strictly from frontmatter date (`YYYY-MM-DD`; latest post date on `/` and `/tags/<tag>/`, omitted on undated pages — **never** `doc.ModTime`, which changes on fresh CI clones).
7. **Tag normalization & collisions:**
   - Uses `doc.TopicTags`, lowercased and `urlize`-normalized (ASCII/Unicode letters & digits kept, separators like `:` and spaces mapped to `-`, consecutive `-` collapsed, trimmed).
   - Tags sort by post count desc, then normalized slug asc.
   - If two distinct tags collapse to the same tag URL slug (e.g., `foo:bar` and `foo-bar`), build fails cleanly with a collision error; case-only variants (`AI` and `ai`) fold cleanly into one archive.
8. **OpenGraph & Twitter Card images:**
   - Resolves per-page `doc.Image` (bundle-relative `og.webp` → `<base_url><page_rel_url>og.webp`; root-relative `/images/og-about.webp` → `<base_url>images/og-about.webp`) falling back to `build.image`.

---

## 7. Security, Isolation & Safety Invariants

Every invariant is **enforced unconditionally in Go** inside `internal/site`, independent of `meninx check` rules:

1. **Allowlist-only publishing:** `meninx build` and `meninx serve --site` refuse to run unless `build:` is configured with a non-empty `collections` allowlist.
2. **Draft isolation:** Documents with `IsDraft == true` are excluded from output, feeds, tags, RSS, sitemap, and Prev/Next unless `--drafts` is passed.
3. **Unconditional private-link isolation (`links.go`):**
   - Iterates `doc.Links` directly and calls `g.ResolveLink(doc, raw)` — **never** relies on `g.ResolvedLinks`, because `internal/graph` drops `ignore_prefixes` before populating `g.ResolvedLinks`.
   - If a link resolves to a document in a **non-published collection** or an **excluded draft**, the build **fails hard** (exit `1`) with source path, line number, and target.
   - If a link resolves to a published feed post or standalone page, `render.Options.ResolveLink` rewrites it to its public URL (e.g., `/log/<slug>/#frag` or `/about/#frag`).
   - Unresolved root-relative site paths (e.g., `/decks/talk/`, `/images/foo.webp`, external host routes) pass through verbatim; unresolved `.md` links or `[[wikilinks]]` fail the build.
   - *Documented boundary:* When a collection enables `allow_unsafe_html: true`, raw inline HTML `<a href="...">` tags are not in Goldmark's AST `doc.Links` and are outside AST link checking.
4. **Route collision detection:** Any two outputs targeting the same normalized path (across feed posts, pages, tags, pagination, `static_dir`, stylesheets, or vendor assets) fail the build with exit `1`.
5. **Vault path confinement:** All reads from `build.stylesheets`, sibling fonts, `build.static_dir`, and collection/bundle assets canonicalize via `filepath.EvalSymlinks` and reject any symlink or path escaping `VaultRoot` (fonts must also remain inside their stylesheet directory).
6. **Safe `--clean` & write-then-prune (`writer.go`):**
   - Checks `os.Lstat(outDir)` and **rejects if `outDir` itself is a symlink**.
   - Canonicalizes `outDir` (or its nearest existing ancestor when `outDir` does not yet exist) and **refuses** if it equals `VaultRoot`, is an ancestor of `VaultRoot` (including `/` or `$HOME`), equals/contains/sits inside `.git`, or overlaps any configured collection path, `static_dir`, or `stylesheets` path.
   - Writes/updates all generated files first, then (if `--clean`) prunes only leftover files/empty dirs not in `Artifact.Files` — avoiding half-empty directories on mid-build IO errors.
7. **Strict HTML & XML escaping + CSP:** All templates use Go `html/template` (`template.HTML` restricted to Goldmark body HTML and generated TOC HTML); RSS and sitemap serialize via `encoding/xml` structs; external `theme-init.js` + `site.js` require zero `'unsafe-inline'` scripts; `links` validate `http`/`https`/`mailto` schemes only.

---

## 8. Phased Implementation Plan & Verification Gates

Every phase finishes with `go test -race -count=1 ./...` and `go vet ./...` at **0 errors**.

### Phase 1 — `internal/render` Parity & `internal/config` (`build:` Schema)
- `internal/render/heading_ids.go` (new): GitHub-style Unicode `parser.IDs` + tests (`#notas-e-certificações`, `#appendix-a-architecture-overview`, dedup `-1`/`-2`).
- `internal/render/alerts.go`: accept `*ast.String` alongside `*ast.Text` on line 1 (with line-boundary tests for trailing `...`/`--`) + nested fenced code / Mermaid tests.
- `internal/render/render.go`: populate `Result.HasMath` and `Result.HasMermaid`; wire `internal/server/handlers.go` to use them.
- `internal/config/config.go` & `config_test.go`: add 12-field `BuildConfig`, origin-only `base_url` check, `single_file` rejection in `build.collections`, `build.pages` collection/route validation.

### Phase 2 — `internal/site` Core Assembly, Isolation, Assets, Feeds & Writer
- `internal/site/{site,build,links,assets,feeds,writer}.go` (new).
- `arch_test.go`: add `"internal/site"` policy; confirm 4-module `TestDependencyBudget` unchanged.
- `internal/site/site_test.go`: unit + adversarial tests covering:
  - `url_prefix` (`/log/<slug>/`), multi-collection feed & Prev/Next, undated posts, `RelPath` tie-breaking, pagination (`page_size` 0/1/exact/remainder).
  - Private-collection link leak (including when `ignore_prefixes` is set on the collection), draft link leak, unresolved `.md` vs. `/decks/...` pass-through, public permalink rewriting.
  - Tag case-folding & slug collision rejection, multi-stylesheet `/styles/<idx>/` isolation, flat/tree relative image copying.
  - Route collision rejection, symlink escape rejection, symlink `out_dir` rejection, unsafe `--clean` target rejection, write-then-prune behavior.
  - Conditional KaTeX/Mermaid omission vs. emission, `?v=<hash8>` on vendor assets, deterministic RSS 2.0 & `sitemap.xml` (identical bytes across runs).

### Phase 3 — Embedded Site Templates, Default Theme & JS
- `web/site_templates/{base,listing,single,404}.html`, `web/static/site-default.css`, `web/static/site.js`, shared/reused `web/static/theme-init.js`, and `web/embed.go`.
- `internal/site/render.go`: template execution, H2–H3 TOC tree, SEO/OG/Twitter meta, strict CSP compatibility (zero inline `<script>`), Copy buttons on both `.highlight` and `.article-body pre:not(.mermaid)`, `defer` script ordering.
- E2E tests for default CSS (omitted `stylesheets`), bare HTML (`[]`), and BYO CSS + sibling fonts.

### Phase 4 — CLI `meninx build` & `meninx serve --site`
- `cmd/meninx/{main,commands}.go`: add `build` subcommand (`--out`, `--clean`, `--drafts`, `--base-url`, `--json`) and `--site` + `--drafts` flags on `serve`.
- `internal/server/site_server.go`: lightweight RAM-only `SiteServer` (reusing host/method/CSP middleware, watching public inputs, atomic `Artifact` swap, zero HTML mutation, 301 trailing-slash redirect, 404 status).
- `cmd/meninx/{cli_test,adversarial_test}.go`: E2E CLI + HTTP tests covering exit codes `0`/`1`/`2`, `--json`, `--out` outside vault, CSP compliance, and `--drafts` guardrails.

### Phase 5 — Docs, `v0.2.0` Release & Reference Vault Cutover
- **In `meninx`:** Update `AGENTS.md`, `README.md`, `docs/rfc-001-meninx.md` (amendment pointer), and `CHANGELOG.md`; run full `go test -race -count=1 ./...`, `go vet ./...`, and static `CGO_ENABLED=0` build; tag `v0.2.0`.
- **Side-by-side verification in a reference Hugo vault (before removing `.config/hugo/`):**
  - Compare `.cache/hugo-public/` vs. `.cache/meninx-public/` for complete URL parity (all `/log/<slug>/` posts, `/about/`, `/tags/<tag>/`, `/page/2..N/`, `/404.html`, `/index.xml`, `/sitemap.xml`, `/robots.txt`, bundle `.webp` assets, `/images/*`), identical `<title>` / `canonical` / `og:*` / `<html lang>` / in-page `#anchor` targets, and zero private leakage.
  - Visual check via `meninx serve --site` (light & dark modes) on home, tag page, Mermaid post, KaTeX math post, non-ASCII / localized post, `.no-toc` post, standalone `/about/`, and `404`.
- **Cutover checklist for downstream vaults:**
  - Move standalone pages (e.g., `about.md`) into a regular collection (e.g., `.config/meninx/site/pages/about.md`) covered by `scope.patterns` so `meninx check` validates all outbound links, move `static/` (including any host `_redirects` for legacy URLs such as `/about.html` or `/log/legacy-post-slug/`) and BYO stylesheet + `fonts/` into `.config/meninx/site/`.
  - Update BYO stylesheet selectors to target Meninx's clean ~20-class semantic contract (plus `aspect-ratio: 1200 / 630` on `.article-hero img`), and point both `serve.stylesheets` and `build.stylesheets` at `.config/meninx/site/styles/custom.css`.
  - Remove legacy static-site-generator config directories and update CI/CD workflows to run `meninx build --clean` and deploy `.cache/site` (keeping any independent private-isolation verification step as defense-in-depth, and verifying PR previews such as `preview.example.com` before merging).
