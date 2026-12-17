# AGENTS.md — Meninx Repository Guide

## Product Spec & Invariants
Authoritative specification: `docs/rfc-001-meninx.md`.

1. **Generic & reusable:** Zero vault-specific assumptions in Go code. Every collection, rule, layout, template, and stylesheet path comes from YAML config or built-in zero-config defaults.
2. **Minimalist dependency budget:** Go standard library plus ONLY:
   - `github.com/yuin/goldmark`
   - `github.com/yuin/goldmark-highlighting/v2` (+ `github.com/alecthomas/chroma/v2` with `html.WithClasses(true)`)
   - `gopkg.in/yaml.v3`
   - `github.com/fsnotify/fsnotify`
   - `github.com/bmatcuk/doublestar/v4`
   Do not add any other external Go module without explicit approval.
3. **Strictly non-extensible:** Closed typed YAML rule catalog only—no plugins, scripting, webhooks, or custom rule DSLs.
4. **Strictly non-mutating on existing files:** `serve`, `search`, `list`, `stats`, `check`, and `graph` are read-only. `new` uses `O_CREATE|O_EXCL` and never overwrites or appends to existing files.
5. **Ephemeral, offline HTML workspace (`serve`):** Loopback `127.0.0.1` default, `GET` + SSE only, strict offline CSP (`default-src 'self'`), `filepath.EvalSymlinks` confinement to vault root, vendored `//go:embed` frontend assets, zero generated HTML on disk.
6. **Synthetic fixtures only:** All tests, fixtures, and documentation must use synthetic RFC 5737 / `example.com` / dummy slugs. Never copy private vault content into this repository.

## Package Layout
- `cmd/meninx` — CLI entrypoint and flag dispatch
- `internal/config` — 5-tier config precedence loader, strict YAML schema, validation, override resolution
- `internal/vault` — scope filtering (`allow` | `block`), longest-path collection ownership, frontmatter, Goldmark AST extraction, entry splitting, bundle asset discovery
- `internal/graph` — cross-collection AST link resolver, `url_prefix`, backlinks, orphans, clusters
- `internal/rules` — closed declarative rule engine and diagnostics
- `internal/search` — field-weighted BM25 + `--regex` search over docs and entries
- `internal/render` — Goldmark pipeline (GFM, alerts, TOC, Chroma CSS classes, Mermaid, KaTeX math passthrough, `allow_unsafe_html`)
- `internal/gitmeta` — read-only `git diff --cached` and `git log` metadata
- `internal/scaffold` — `O_CREATE|O_EXCL` template scaffolding with target-derived vars
- `internal/server` — loopback HTTP server, JSON APIs, user CSS & local image serving, `fsnotify` + SSE
- `web/` — embedded HTML templates, default theme + shell CSS, vanilla JS, vendored Mermaid/KaTeX

## Development Workflow
- Practice strict TDD (`Red -> Green -> Refactor`).
- Run `go vet ./...` and `go test -race ./...` before committing.
- Build static binaries with `CGO_ENABLED=0`.
- Follow Scoped Commits (`<scope>: <description>`, signed commits).
