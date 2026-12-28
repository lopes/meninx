# Changelog

All notable changes to **meninx** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.5.0] - 2026-12-28

### Added

- **Explicit Draft Tags (`rules.tags.draft_tags`) (`internal/config`, `internal/cortex`, `internal/tagops`):** Added typed `rules.tags.draft_tags` (union-merged across overrides and checked for `config_drift` in `meninx tag`) so tag-based draft status is explicitly configured per collection instead of coupled to `workflow_tags` or hardcoded strings.
- **Analytics Opt-Out Flag & Config Surfacing (`cmd/meninx`, `internal/site`):** Exposed `--no-analytics` on `meninx build` (wiring `site.Options.DisableAnalytics` and surfacing `analytics_disabled` in `--json` output) for staging/PR preview builds, and surfaced `endpoint=<ep>` in `meninx config` plain-text output.
- **CLI & Build Ergonomics (`cmd/meninx`, `internal/cortex`, `Makefile`):**
  - Added `runtime/debug.ReadBuildInfo()` fallback (module version and VCS revision) to `meninx version` and injected `-X main.version=...` via `git describe` in `Makefile` so `go install` and `make install` report accurate versions instead of `0.1.0-dev`.
  - Added `--json` support to `meninx serve --dry-run` (workspace and `--site`, with strict JSON error envelopes).
  - Exposed `line` on `cortex.Entry` JSON (`meninx list --entries --json` and `meninx search --entries --json`).
- **Glob Directory-Prefix Matcher (`internal/config`):** Added linear `config.MatchGlobDirPrefix` and `Config.ScopeMayAdmitDir` to determine accurately whether a directory can contain scope-admitted descendants under `scope.mode: allow`.

### Changed

- **Decoupled `workflow_tags` from Draft Detection [Breaking Pre-1.0 Config]:** `rules.tags.workflow_tags` now solely excludes tags from topic-tag rules, `stats --tags`, and public tag archives without marking documents as drafts, and the hardcoded `"status:draft"` fallback in `internal/cortex` has been removed. Existing configs that rely on tag-based draft detection must explicitly configure `rules.tags.draft_tags` (for example, `draft_tags: ["status:draft"]` alongside `workflow_tags`).
- **Preserved YAML Timestamp Time-of-Day (`internal/cortex`):** `CoerceScalar` now preserves non-zero time-of-day and non-UTC timezone offsets on unquoted YAML `time.Time` values as RFC3339 (`time.RFC3339Nano`) while keeping date-only values formatted as `YYYY-MM-DD`, preserving same-day post ordering and RSS `<pubDate>` precision.
- **Analytics & Production CSP Documentation (`docs/publishing.md`, `docs/configuration.md`, `README.md`, `MANIFESTO.md`):** Documented required production `Content-Security-Policy` headers (`script-src` and `connect-src`) for `beacon.min.js` with `/cdn-cgi/rum` vs default endpoints, disabling Cloudflare dashboard auto-injection, and clarified opt-in static analytics in `README.md` and `MANIFESTO.md`.

### Fixed

- **Cloudflare Web Analytics Static MPA Tracking & Endpoint Validation (`web/site_templates/base.html`, `internal/config`):** Emitted `"spa":false` inside `data-cf-beacon` so Chromium's Navigation API does not double-count in-page `#heading` TOC anchor clicks, and tightened `validateCFBeaconEndpoint` to reject Unicode whitespace/control characters and empty or out-of-range IPv4/IPv6 ports.
- **Nested-Route `build.favicon` & `build.logo` 404s (`internal/site`):** Normalized clean relative `build.favicon` and `build.logo` references (preserving query/fragment suffixes, `/`-rooted paths, and `http(s)://` URLs) to root-relative paths so nested routes (`/posts/<slug>/`, `/tags/<tag>/`, `/page/<N>/`) resolve cleanly.
- **`fsnotify` Live-Reload Watchers (`internal/server`, `internal/config`):**
  - Evicted removed/renamed directories (and watched children) from `watchedDirs` and added recursive directory watching for nested `mkdir -p` creation in both `Server` and `SiteServer`.
  - Fixed `shouldWatchDir` glob prefix matching via `ScopeMayAdmitDir` (and `LayoutTree` allow-scope coverage) so `scope.mode: allow` patterns with non-leading wildcards or filename constraints (such as `posts/**/index.md`, `posts/*/index.md`, and `docs/*/sub/**`) remain live-reloaded while out-of-scope directories (`.cache/site`, `node_modules`) are skipped.
  - Re-watched deleted-and-recreated `flat` collection roots, `single_file` parent directories, and `serve.stylesheets` directories under watched parents.
- **Scoped `stats` `avg_links` & Dated-Entry Tags (`cmd/meninx`, `internal/insights`, `internal/server`):** Aligned collection-scoped `meninx stats -c <col>` `avg_links` with `insights.AvgDegree` (matching `/api/stats?c=<col>`), and included dated-entry tags (excluding `workflow_tags`) consistently across `insights` and the Explorer sidebar.
- **Confined Symlinked `tree` Collections (`internal/cortex`):** Passed `colCanon` in `scanTree` while enforcing canonical-path `ScopeAdmits` checks so in-cortex symlinked `tree` collections index properly without leaking layout issues for scope-blocked targets.
- **Workspace JS Storage Resilience (`web/static/app.js`):** Guarded `meninx-autofollow` `localStorage` calls with `try/catch` and an in-memory fallback for blocked or read-only storage so restricted browsers do not abort `app.js`.

### Removed

- **Hardcoded Personal Quarterly Calendar (`TemplateVars.TargetWindow`) [Breaking Pre-1.0 Template]:** Removed `TargetWindow` and `quarterlyTargetWindow` from `internal/scaffold` (and `docs/configuration.md`) to uphold zero personal/cortex-specific assumptions in Go code. Templates needing quarter-specific text should use Go `text/template` conditionals on `{{.Quarter}}` and `{{.Year}}`.

## [0.4.1] - 2026-12-27

### Added

- **Cloudflare Web Analytics Custom Endpoint (`build.analytics.cloudflare.endpoint`):**
  - Added optional `build.analytics.cloudflare.endpoint` (strictly validated root-relative path such as `"/cdn-cgi/rum"` or `https://` URL) emitting `"send":{"to":"..."}` inside `data-cf-beacon`. Required for Cloudflare-proxied (orange-cloud) zones whose RUM tokens are bound to same-origin `/cdn-cgi/rum` rather than `https://cloudflareinsights.com/cdn-cgi/rum`.

## [0.4.0] - 2026-12-27

### Added

- **Cloudflare Web Analytics Build Option (`internal/config`, `internal/site`, `web/site_templates/base.html`, `internal/server`):**
  - Added optional typed `build.analytics.cloudflare.token` configuration (`KnownFields(true)` + strict `[A-Za-z0-9_-]{8,128}` validation, surfaced in `meninx config` / `--json`).
  - Emits Cloudflare Web Analytics' deferred `beacon.min.js` script on all published HTML pages during `meninx build` while strictly omitting it from `/404.html` (preventing crawler 404 traffic from polluting RUM) and suppressing it in offline `meninx serve --site` (preserving strict `script-src 'self'` CSP).

## [0.3.0] - 2026-12-23

### Added

- **Read-Only Bulk Tag Refactoring (`internal/tagops`, `internal/cortex`, `cmd/meninx`):**
  - Added `meninx tag rename <old> <new>` and `meninx tag remove <tag>` (with `--prefix`, `-c/--collection`, `--diff`, `--force`, and `--json`) as a strictly read-only patch planner preserving Tenet 4 (*Never mutate existing notes*) and delegating patching to `git apply` or `patch -p1`.
  - Implemented pure `internal/tagops` (enforced via `arch_test.go` with zero `os`/`os/exec`/`net/http` imports, zero new external Go modules, and excluded from `internal/server`) supporting surgical byte-preserving YAML frontmatter `tags:` rewrites (block sequences, single-line and multiline flow sequences, scalar `tags:`) and configured journal `entries.inline_tags_prefix` lines while preserving comments, key ordering, quote styles, indentation, UTF-8 BOM, CRLF/LF, and missing trailing newlines, backed by mandatory post-edit parse & invariance self-verification.
  - Added in-memory pre-flight rule simulation (`cortex.ReindexDocument` + `graph.Build` + `rules.Evaluate`) diffed against baseline diagnostics (line-shift resilient) that gates newly introduced rule errors unless `--force` is passed, alongside scoped `config.yaml` drift advisories (`allowed_values`, `workflow_tags`, `pattern`, `orphans.exempt_tags`), `file:line` manual-review warnings for prose `#hashtags` (never auto-patched) and unsafe YAML constructs, and a pure stdlib Myers unified diff formatter with Git C-style octal path quoting.
- **Manifesto & Progressive Documentation Suite (`MANIFESTO.md`, `docs/`):** Added top-level `MANIFESTO.md` articulating Meninx's origin, opinionated tenets, and minimal publishing philosophy, alongside five focused adoption and reference guides (`docs/getting-started.md`, `docs/configuration.md`, `docs/ai-workflows.md`, `docs/publishing.md`, `docs/comparisons.md`).

### Changed

- **Terminology Alignment (`vault` → `cortex`) [Breaking Pre-1.0 CLI/JSON]:** Adopted **cortex** as Meninx's canonical name for a user's plain-text Markdown repository across Go internals (`internal/vault` → `internal/cortex`, `Config.VaultRoot` → `Config.CortexRoot`), CLI output (`Vault:` / `vault:` → `Cortex:` / `cortex:`), `meninx config --json` (`vault_root` → `cortex_root`), web workspace ARIA labels, error messages, and governance docs.
- **README, CLI Help & Architecture Diagram (`README.md`, `cmd/meninx/main.go`, `assets/architecture-overview.svg`):** Reframed the front door around the new slogan (*"A thin membrane for plain-text notes."*), refreshed the CLI `--help` tagline, and updated `assets/architecture-overview.svg` to depict the cortex boundary alongside all three output surfaces (CLI & AI agents, Ephemeral Workspace, and Opt-In Static Site).

### Removed

- **Obsolete Personal RFC (`docs/rfc-001-meninx.md`):** Removed the historical pre-`v0.2.0` RFC in favor of `MANIFESTO.md` and `docs/configuration.md`.

## [0.2.1] - 2026-12-22

### Added

- **Collapsible Mobile Navigation (`web/site_templates/base.html`, `web/static/{theme-init.js,site.js,site-default.css}`):** Added an accessible `.menu-toggle` button (`aria-expanded`, `Escape` and outside-click dismiss, zero-FOUC `html.has-js` gate with graceful no-JS fallback) so mobile viewports (`<= 720px`) keep `.site-header` on a single line with navigation and theme controls tucked inside the collapsible drawer.

### Fixed

- **Responsive Tables & Mobile Readability (`web/static/{site.js,app.js,site-default.css,default.css}`):** Wrapped Markdown `.article-body table` elements in keyboard-focusable `<div class="table-wrap" tabindex="0">` scroll containers (preserving `display: table` semantics and full-width borders on narrow tables while preventing wide multi-column tables from overflowing viewports), added `overflow-wrap: break-word` across article prose/headings/inline code/callouts, tightened mobile code-block sizing, and suppressed vertical micro-scrollbars on `.math.math-display`.

## [0.2.0] - 2026-12-22

### Added

- **Minimalist Static Site Publishing (`internal/site`, `web/site_templates/`, `cmd/meninx`):**
  - Added opt-in top-level `build:` configuration (`collections`, `base_url`, `out_dir`, `title`, `description`, `author`, `language`, `image`, `favicon`, `logo`, `footer`, `page_size`, `stylesheets`, `static_dir`, `pages`, `links`) with strict `KnownFields(true)` decoding, origin-only `ValidateBaseURL`, `single_file` rejection in `build.collections`, reserved-route collision checks, and `meninx config --json` visibility.
  - Added `meninx build [--out <dir>] [--clean] [--drafts] [--base-url <url>] [--json]` generating deterministic static sites (paginated homepage with page-1 hero description, tag archives with `All` row and `← All posts` reset link, collection `url_prefix` permalinks, standalone pages from existing collections, RSS 2.0 `/index.xml`, `/sitemap.xml`, `/404.html`, `?v=<sha256[:8]>` cache-busted assets, bundle/relative image copying, `static_dir`, tri-state BYO CSS + per-stylesheet isolated sibling fonts, and conditional self-hosted KaTeX/Mermaid).
  - Added unconditional private-collection and excluded-draft link isolation iterating `doc.Links` directly via `graph.ResolveLink` (immune to `ignore_prefixes`), route and tag-slug collision rejection, `EvalSymlinks` vault confinement, `os.Lstat` symlink `out_dir` rejection, ancestor/`.git`/collection `--clean` guards, and write-then-prune output persistence.
  - Added fixed semantic HTML templates (`web/site_templates/{base,listing,single,404}.html`) with `data-link` hooks and safe `<img>` brand logo rendering, embedded light/dark default stylesheet (`web/static/site-default.css`), strict-CSP external `web/static/site.js` (theme toggle, Copy buttons on `.highlight` and `.article-body pre:not(.mermaid)`, TOC scroll-spy, conditional KaTeX & Mermaid with `--mermaid-*` CSS vars), and parameterized shared `web/static/theme-init.js`.
  - Added `meninx serve --site [--drafts]` backed by a lightweight RAM-only `internal/server.SiteServer` serving exact untouched build bytes with atomic `fsnotify` reload, zero disk writes, zero SSE/HTML injection, 301 trailing-slash redirects, 404 responses, and strict offline CSP.
- **Private Workspace & Topbar Parity (`internal/config`, `internal/server`, `web/`):**
  - Added `serve.title` (defaulting to the vault directory basename) and optional `serve.logo` (confined vault-relative `.svg`/`.webp`/`.png` served via `/assets/logo` with 256 KB cap and SVG sandbox CSP, falling back to the built-in Meninx SVG mark).
  - Aligned private `.meninx-topbar` and public `.site-header` pill branding, shared `.theme-toggle` styling, compact `Follow` status toggle, code-block Copy buttons (`web/static/app.js`), and collapsible mobile TOC drawer (`<details class="toc-mobile meninx-toc-mobile">`).

### Fixed

- **Unicode GitHub-Style Heading IDs (`internal/render/heading_ids.go`):** Preserved Unicode letters and numbers (e.g., `#primeiras-certificações`) plus `_` and `-` with deterministic `-1`/`-2` deduplication and Typographer-unescaped TOC heading labels across `serve` and `build`.
- **Alert Custom Titles with Typographer (`internal/render/alerts.go`):** Accepted Typographer-emitted `*ast.String` nodes alongside `*ast.Text` on alert line 1 with strict line-1 boundary preservation and entity unescaping, supporting apostrophes, quotes, dashes, ellipses, and nested code/Mermaid blocks inside alerts.
- **Consecutive & Indented Display Math Blocks (`internal/render/math.go`):** Moved per-block closing state onto `*MathBlock` and returned `parser.Close` immediately on closing `$$` delimiters so back-to-back and 4-space indented math blocks no longer clobber shared parser context.
- **Conditional Math & Mermaid Asset Loading (`internal/render`, `internal/server`, `internal/site`):** Populated `render.Result.HasMath` and `render.Result.HasMermaid` during AST traversal and wired both `meninx serve` and `meninx build` to load KaTeX and Mermaid strictly on pages that require them.
- **Dashboard Layout & Graph Theme Transitions (`web/static/{shell.css,charts.js}`):** Prevented the Collections Overview table from overflowing its card on narrow viewports, and resolved `--mx-bg` synchronously (plus `transitionend` fallback) so Knowledge Graph label pills never lag behind CSS `body` theme transitions.

## [0.1.0] - 2026-12-21

### Added

- **Core Configuration, Vault & Rule Engine (`internal/{config,vault,graph,rules,render,search,scaffold,gitmeta,insights}`):**
  - 5-tier first-match configuration precedence (`--config` > `$MENINX_CONFIG` > repo-local `.config/meninx/config.yaml`/`.meninx.yaml`/`meninx.yaml` > XDG > zero-config defaults), mutually exclusive `allow`/`block` scope filtering, linear stdlib `**` glob matcher (`config.MatchGlob`), and longest-path collection ownership with per-file `overrides` and `strict_overrides`.
  - Goldmark AST extraction for links, wikilinks, headings, markers, dated entries, YAML frontmatter (`go.yaml.in/yaml/v3`), and bundle companion assets with `filepath.EvalSymlinks` vault confinement and `.git/**` blocking.
  - Closed declarative rule catalog with typed `rules.ignore` (collection, override, and opt-in `frontmatter.ignore_field`), consistent orphan exemptions (`rules.ignore: ["orphans"]` and `orphans.exempt_tags`) alongside raw `isolated` topology, cross-collection knowledge graph (`backlinks`, `orphans`, `clusters`), and pure shared `internal/insights` analytics.
  - Field-weighted BM25 + `--regex` search indexing title, tags, slug, frontmatter (`description` and string scalars), headings, body, and dated entries.
  - Exclusive-create (`O_CREATE|O_EXCL`) Go `text/template` scaffolding with target-derived period variables and upfront `slug`, `strict_overrides`, and `layout: tree` `max_depth` validation.
  - Exported typed domain errors (`config.Error`, `vault.Error`, `scaffold.Error`) with explicit UTF-8 and YAML mapping validation.
- **Unified Offline CLI (`cmd/meninx`):**
  - Implemented `check` (including `--staged` Git pre-commit mode with UTF-8 filename handling and bundle-asset deduplication in `checked_files`), `list` (`--entries`, `--since`/`--until`, `--tag`, `--draft`, `--orphan`, `--has-errors`, `--has-warnings`, `--has-markers`, `--min-links`, `--max-links`, `--limit`, `--sort`), `stats` (`--tags`, `--links`, `--insights`), `search`, `graph` (`mermaid`, `dot`, `json`), `inspect`, `config`, `new`, `serve`, and `version`.
  - Deterministic `--json` output and structured JSON error envelopes (`{"ok": false, "command": "...", "error": "..."}`) across all failure paths, leading `--json` support, consistent exit code `2` on unknown collections/flags/config errors, and clean exit `0` for subcommand `--help`.
- **Ephemeral Offline HTML Workspace (`internal/server`, `web/`):**
  - Loopback `127.0.0.1` server (`GET`/`HEAD` + SSE only), strict offline CSP (`default-src 'self'`, `form-action 'none'`), vendored `//go:embed` frontend assets (Mermaid 13, KaTeX 0.19, direct `chroma/v2` CSS classes, embedded SVG favicon), zero-collision tri-state `serve.stylesheets` contract with FOUC-free `theme-init.js`, and concurrent `fsnotify` reload on 100ms debounce.
  - Unified `/` command-center homepage with settled component-aware Fruchterman-Reingold Knowledge Graph (collection filter pills, hover neighborhood focus, opt-in `Show isolated (N)` toggle, pan/zoom/fit), Insights dashboard, and optional `serve.home_collections` rendered inline with full Markdown, Mermaid, and KaTeX support.
  - Full-vault Explorer (`/all`) and Collection views (`/c/<collection>`) with collapsible framed Collection Overview, sticky **Summary** widget, collapsible hierarchical **Tags** navigator (`<details>`/`<summary>`), journal timeline mode with `since`/`until` date-filter inputs, `Cmd+K` instant search with collection scoping and XSS-safe DOM `<mark>` snippet highlighting, and Hugo-aligned Document Reader (left sticky scroll-spy TOC, verified hero/thumbnail images, GitHub alerts, Typographer smart punctuation, and backlinks footer).
- **Minimalist Dependency Budget, Guardrails & Governance (`go.mod`, `arch_test.go`, `hygiene_test.go`, `.github/`, `.githooks/`):**
  - Locked direct dependency budget to 4 Go modules (`goldmark`, `chroma/v2`, `go.yaml.in/yaml/v3`, `fsnotify`) with AST-enforced inward layer boundaries (`arch_test.go`), repository hygiene and Markdown link integrity checks (`hygiene_test.go`), and adversarial test suites (`cmd/meninx/adversarial_test.go`).
  - Added multi-OS CI, reusable security workflow (`gitleaks`, `opengrep`, `zizmor`, `trivy`), `CGO_ENABLED=0` cross-platform release workflow with `checksums.txt`, 7-day Dependabot cooldown, offline `.githooks/pre-commit`, SVG branding (`assets/`), `docs/rfc-001-meninx.md`, `AGENTS.md`, `CONTRIBUTING.md`, `SECURITY.md`, and `CODE_OF_CONDUCT.md`.

### Fixed

- **Mixed Dated + Topic H2 Entry Parsing (`internal/vault`):** Closed open dated entries cleanly whenever a non-entry H2 (or H1) appears in collections without `subheadings_min_level`, while preserving `subheadings_min_level: 3` validation errors, honoring `tags.inline_hashtags` and `links.ignore_prefixes`, enforcing `require_period_match` regardless of `validate_calendar_date`, and reporting 1-based file line numbers.
- **KaTeX Rendering on `serve.home_collections` (`web/static/app.js`):** Ran `renderMathInElement` across all `.article-body` containers so math renders identically in pinned homepage collections (`home.html`) and the Document Reader (`doc.html`).
- **Rule & CLI Consistency (`internal/rules`, `internal/scaffold`, `cmd/meninx`):** Made `frontmatter.match_slug` fail cleanly when absent, guarded `match_slug_groups` when `Frontmatter == nil`, validated `layout: tree` `max_depth` upfront in `new`, aligned `meninx new <unknown-collection>` to exit code `2`, and deduplicated staged bundle assets when counting `checked_files` in `check --staged`.
- **BYO-CSS Dark Mode & Confinement (`web/`, `internal/{config,vault,scaffold,server}`):** Fixed dark-mode BYO stylesheet inheritance, DNS rebinding host checks, canonical symlink resolution in `fsnotify` watcher, and `.git/**` / out-of-scope symlink confinement.
