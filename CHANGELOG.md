# Changelog

All notable changes to **meninx** are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Collapsible Sidebar Tag Navigator (`internal/server`, `web/`):**
  - Made the Explorer/Collection right-sidebar **Tags** card and nested hierarchical tag groups collapsible via native `<details>`/`<summary>` (all collapsed by default, auto-expanding when a tag filter is active).
- **CLI ↔ Web UI & AI-Agent Parity (`internal/{config,insights,server}`, `cmd/meninx`, `AGENTS.md`):**
  - Added `meninx inspect <path|slug> [--json]` for surgical single-document inspection (frontmatter, metadata, word bounds, headings, inbound/outbound/unresolved links, markers, entries, bundle assets, and diagnostics) resolving by vault path, bundle dir, `<collection>/<slug>`, or unique bare slug.
  - Added `meninx config [-c <col>] [--json]` to introspect active config source, vault root, scope, serve theme mode, collections, overrides, templates, and rules in one deterministic call.
  - Extracted pure shared `internal/insights` package consumed identically by `/api/stats` and `meninx stats [--insights] [--json]` (exposing connected ratio, median/avg words, top hubs, tracked orphans, 1-link weak docs, attention docs, word/link histograms, tag domains, and outliers).
  - Extended `meninx list` with `--limit N`, `--min-links N`, `--max-links N`, `--has-warnings`, and `description` in `--json` output.
  - Strengthened `AGENTS.md` with the **Web UI ↔ CLI `--json` Parity** Golden Rule, a **New Web View / API Endpoint** checklist, and branching/parallel-agent safety rules.
- **Dashboard Homepage, Pinned Home Collections & Collection Navigation (`internal/{config,server}`, `web/`):**
  - Promoted the Vault Health & Knowledge Graph dashboard directly to `/` (via the `meninx` brand link), moved the full-vault Explorer to `/all`, and redirected legacy `/charts` routes cleanly to `/` and `/c/<collection>`.
  - Added `serve.home_collections` in YAML config to render pinned collections (e.g., an inbox or capture queue) inline below a divider on `/` with full Markdown rendering and automatic omission from the top navigation bar.
  - Listed every non-home collection directly in YAML order in the top navigation bar (after `All`), dropping the redundant `Charts` tab.
  - Aligned HTML workspace geometry and editorial elements with Hugo themes: centered `1200px` topbar inner container matching `.meninx-main`, Explorer hairline listing on the left (showing descriptions and verified local `16:9` frontmatter `image` thumbnails when present) with sticky **Summary** + **Tags** sidebar on the right, Document Reader left sticky **Contents** TOC (capped at H2–H3 with collapsible subsections and `toc: false` support), editorial reader header (`<h1>` → italic description → tags → labeled metadata bar → verified local frontmatter `image` hero `<figure>`), Goldmark `Typographer` smart punctuation, collapsible 2-column **Collection Overview**, consistent **Summary** card widgets across all pages, multi-select collection filter chips on the Homepage Knowledge Graph, dynamic `Show isolated (N)` counts, `▼` / `▲` link glyphs, and a scoped `"In <collection>"` toggle inside `⌘K` search.
- **Declarative Rule Ignores & Consistent Orphan Exemptions (`internal/{config,vault,graph,rules}`, `cmd/meninx`, `internal/server`):**
  - Added typed `rules.ignore: [<rule>, ...]` (supporting the closed rule catalog and `"*"`) at collection level and per-path/folder glob via `overrides`, plus opt-in `frontmatter.ignore_field` for per-document rule opt-outs with strict validation against unknown rule IDs.
  - Made orphan exemptions (`rules.ignore: ["orphans"]` and `orphans.exempt_tags`) consistent across `check`, `stats`, `list --orphan`, `graph --json`, Explorer counters/badges/filters, and `/charts` insights while keeping raw zero-edge topology available as `IsIsolated` / `isolated`.
- **Scoped Insights Dashboard & Settled Knowledge Graph (`internal/server`, `web/`):**
  - Added `?c=<collection>` scoping to `/charts`, `/api/stats`, and `/api/graph`, with top-of-page collection pills, Explorer `Edges` deep-links (`/charts?c=<col>`), and automatic `Tag Domain` graph coloring when scoped to a single collection.
  - Upgraded `/charts` with a summary KPI strip (connected %, tracked orphans, clusters, median/average words), **Top Connected Hubs**, **Needs Attention** (tracked orphans, 1-link weakly-connected docs, diagnostics/markers), **Tag Domains / Top Tags** toggle, **Word Count Outliers** (longest/shortest), finer link-density buckets, and a **Collections Overview** table.
- **Visual Identity & Documentation (`assets/`, `README.md`):**
  - Added minimalist geometric monochrome logo (`assets/meninx-logo.svg`) and dark-card offline architecture diagram (`assets/architecture-overview.svg`).
  - Upgraded `README.md` with hero branding, badge strip, etymology and philosophy, concrete CLI sample output, explicit non-goals, and governance links.
- **Mechanical Guardrails (`arch_test.go`, `hygiene_test.go`, `cmd/meninx/adversarial_test.go`):**
  - Added AST-based dependency-budget and inward layer-boundary tests enforcing the 6-module budget in `go.mod` and package isolation across `internal/*` and `cmd/meninx`.
  - Added repository hygiene and Markdown link integrity tests scanning `git ls-files -z` for generic workstation path and local file-URI leaks and validating all relative links in `README.md` and `docs/`.
  - Added table-driven adversarial tests covering hostile YAML, invalid UTF-8, symlink escapes, broken paths, typed domain errors, and `--json` CLI error envelopes.
- **Typed Domain Errors & CLI `--json` Error Envelope (`internal/{config,vault,scaffold}`, `cmd/meninx`):**
  - Added exported typed errors and sentinels (`config.Error`, `vault.Error`, `scaffold.Error`) with explicit UTF-8 and YAML mapping validation.
  - Added deterministic JSON error output (`{"ok": false, "command": "...", "error": "..."}`) on `stdout` across all `--json` / `--format json` failure paths, leading `--json` support, and clean exit `0` for subcommand `--help`.
- **Developer Hooks & Reusable Security CI (`.githooks/pre-commit`, `.github/workflows/security.yml`):**
  - Added executable offline pre-commit hook (`gofmt`, `go mod tidy -diff`, `go vet`, `go test -race`).
  - Added reusable security workflow calling `lopes/.github/.github/workflows/security.yml@main` (`gitleaks`, `opengrep`, `zizmor`, `trivy`).

### Changed

- **Dependency Budget Hardening (`go.mod`, `internal/{config,rules,render}`, `arch_test.go`):**
  - Replaced `github.com/bmatcuk/doublestar/v4` with a linear-time stdlib `path.Match` glob matcher (`config.MatchGlob`), removing all third-party imports from `internal/rules`.
  - Replaced `github.com/yuin/goldmark-highlighting/v2` (untagged pseudo-version) with a direct `chroma/v2` Goldmark `NodeRenderer` (`internal/render/highlight.go`).
  - Migrated from archived `gopkg.in/yaml.v3` to the actively maintained `go.yaml.in/yaml/v3`, reducing the locked direct dependency budget from 6 to 4 modules (`goldmark`, `chroma/v2`, `go.yaml.in/yaml/v3`, `fsnotify`).
- **CI, Dependabot & Release Alignment (`.github/`):**
  - Removed the duplicated `gitleaks` job from `ci.yml` while keeping `govulncheck` and SHA-pinned GitHub Actions.
  - Added a 7-day supply-chain cooldown (`cooldown.default-days: 7`) and Scoped Commit prefixes (`deps` / `ci`) in `.github/dependabot.yml`.
  - Stripped the leading `v` prefix from release archive filenames in `.github/workflows/release.yml` (`meninx_<VERSION>_<os>_<arch>.tar.gz`).
- **Governance (`AGENTS.md`, `CONTRIBUTING.md`, `LICENSE`):**
  - Added package **Allowed Imports**, **Golden Rules**, and **"How to Add X"** checklists to `AGENTS.md`, documented `.githooks/pre-commit` in `CONTRIBUTING.md`, populated copyright notice in `LICENSE`, and cleaned external RFC references in `docs/rfc-001-meninx.md`.

### Fixed

- **Knowledge Graph Layout & Performance (`web/static/charts.js`, `web/templates/charts.html`):**
  - Replaced the unstable live startup force simulation (which slammed nodes against canvas borders and spun an idle 60fps `requestAnimationFrame` loop) with a deterministic synchronous component-aware Fruchterman-Reingold layout, 2D shelf packing, auto-fit viewport scaling, isolated-node bottom band (unchecked by default), pan/zoom/fit controls, inline color legend, non-overlapping hub labels, hover neighborhood focus with directed arrowheads, and on-demand rendering with live theme redraw.
- **BYO-CSS Dark Mode, Chrome Isolation & Hugo HTML Parity (`web/`, `internal/server`, `internal/render`):**
  - Fixed unreadable white topbar, `⌘K` search dialog, scrollbars, and form controls when using dark BYO stylesheets (such as Vigil) by inheriting `body` backgrounds (`var(--mx-bg, inherit)`), setting `color-scheme: light|dark`, adding dark-safe error/warning badge tokens, and loading `shell.css` before user stylesheets.
  - Added synchronous `/static/theme-init.js` in `<head>` (preserving strict `script-src 'self'` CSP) to eliminate white flash (FOUC) on dark-mode loads and SSE live-reloads, plus theme state labels and dark-mode graph node palettes.
  - Made upper vault statistics counters (`Docs`, `Entries`, `Queue`, `Drafts`, `Orphans`, `Edges`, `Errors`, `Warnings`, `Markers`) clickable navigation/filter links and added distinct `filter=errors`, `filter=warnings`, `filter=violations`, and `filter=queue` explorer facets.
  - Hardened `.meninx-*` chrome against host heading/button/badge bleed, collapsed the empty TOC column when a document has no headings, wrapped Chroma blocks in Hugo-compatible `<div class="highlight">` with `language-*`/`data-lang` attributes, and added custom GitHub Alert title support (`> [!TIP] Custom Title`).
- **Dated Entries Line Number Reporting (`internal/vault`):**
  - Passed `bodyLineOffset` into `ParseEntries` so entry and `check` diagnostic line numbers accurately reflect 1-based file lines including YAML frontmatter.
- **Symlink & Scope Confinement (`internal/{config,vault,scaffold}`):**
  - Blocked `.git/**` paths across config validation, vault scanning, and scaffolding, re-checked `scope` rules on canonicalized symlink targets (documents and bundle companion assets), and safely skipped `.md` symlinks resolving to directories.

## [0.1.0] - 2026-12-17

### Added

- **Core Configuration, Vault & Rules (`internal/{config,vault,graph,rules,render,search,scaffold,gitmeta}`):**
  - 5-tier first-match configuration precedence (`--config` > `$MENINX_CONFIG` > repo-local > XDG > zero-config defaults), `allow`/`block` scope filtering, and longest-path collection ownership with per-file overrides.
  - Goldmark AST extraction for links, headings, markers, dated entries, frontmatter, and bundle companion assets with `filepath.EvalSymlinks` confinement.
  - Closed declarative rule engine, cross-collection graph with backlinks/orphans/clusters, field-weighted BM25 + `--regex` search, and `O_CREATE|O_EXCL` template scaffolding.
- **Unified Offline CLI (`cmd/meninx`):**
  - Implemented `check` (including `--staged` Git pre-commit mode with UTF-8 filename handling), `list`, `stats`, `search`, `graph`, `new`, `serve`, and `version`.
- **Ephemeral Offline HTML Workspace (`internal/server`, `web/`):**
  - Loopback `127.0.0.1` server (`GET`/`HEAD` + SSE only), strict offline CSP, vendored `//go:embed` frontend assets (Mermaid, KaTeX, Chroma CSS classes), zero-collision tri-state `serve.stylesheets` contract, and `fsnotify` live-reload.
- **CI, Release & Governance (`.github/`, `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`):**
  - Multi-OS CI (`ubuntu-latest`, `macos-latest`), static `CGO_ENABLED=0` cross-platform release workflow, Dependabot, issue/PR templates, and `docs/rfc-001-meninx.md`.
