# AGENTS.md — Meninx Repository Guide

Authoritative design philosophy and reference: [MANIFESTO.md](MANIFESTO.md) and [docs/configuration.md](docs/configuration.md).

## 1. Product Invariants

1. **Generic & reusable:** Zero cortex-specific assumptions in Go code. Every collection, rule, layout, template, and stylesheet path comes from YAML config or built-in zero-config defaults.
2. **Minimalist dependency budget:** Go standard library plus ONLY:
   - `github.com/yuin/goldmark`
   - `github.com/alecthomas/chroma/v2` (`html.WithClasses(true)`)
   - `go.yaml.in/yaml/v3`
   - `github.com/fsnotify/fsnotify`
   Do not add any other external Go module without explicit approval (enforced by [arch_test.go](arch_test.go)).
3. **Strictly non-extensible:** Closed typed YAML rule catalog and fixed built-in site HTML only—no plugins, user HTML templates, shortcodes, scripting, webhooks, or custom rule DSLs.
4. **Strictly non-mutating on existing cortex files:** `serve`, `search`, `list`, `stats`, `check`, `inspect`, `config`, `graph`, and `tag` are read-only (`tag` emits unified diffs / JSON plans for `git apply` without modifying disk). `new` uses `O_CREATE|O_EXCL` and never overwrites or appends to existing files. `build` writes exclusively inside its validated `out_dir` target while keeping all cortex source files read-only.
5. **Ephemeral, offline HTML workspace (`serve` & `serve --site`):** Loopback `127.0.0.1` default, `GET`/`HEAD` (+ SSE in workspace mode) only, strict offline CSP (`default-src 'self'`, `script-src 'self'`), `filepath.EvalSymlinks` confinement to cortex root, vendored `//go:embed` frontend assets, zero generated HTML on disk.
6. **Synthetic fixtures only:** All tests, fixtures, and documentation must use synthetic RFC 5737 / `example.com` / dummy slugs. Never copy private cortex content or workstation paths into this repository (enforced by [hygiene_test.go](hygiene_test.go)).

---

## 2. Package Map & Inward Layer Boundaries

Mechanically enforced by [arch_test.go](arch_test.go). Dependencies point strictly inward; no core package may import `net/http` or `internal/server`, and `internal/server` may never import `internal/scaffold` or `internal/tagops`.

| Path | Layer & Responsibility | Allowed Imports |
| :--- | :--- | :--- |
| [`web/`](web/) | **Embedded Assets:** Workspace templates (`templates/`), fixed public site templates (`site_templates/`), default workspace & site CSS (`default.css`, `shell.css`, `site-default.css`), vanilla JS (`theme-init.js`, `app.js`, `charts.js`, `site.js`), vendored Mermaid/KaTeX (`//go:embed`). | Stdlib (`embed`) only. Zero internal or third-party imports. |
| [`internal/config/`](internal/config/) | **Configuration & Schema:** 5-tier precedence loader, strict YAML schema (including opt-in `build:` block & origin-only `ValidateBaseURL`), stdlib `**` glob matcher, scope (`allow`/`block`), ownership, overrides, validation, typed `*config.Error`. | Stdlib (no `net/http`, `os/exec`), `go.yaml.in/yaml/v3`. Zero internal imports. |
| [`internal/gitmeta/`](internal/gitmeta/) | **Git Metadata:** Read-only `git diff --cached -z` and `git log` inspection. | Stdlib (no `net/http`). Zero internal or third-party imports. |
| [`internal/cortex/`](internal/cortex/) | **Cortex Scanner & AST:** `EvalSymlinks` confinement, UTF-8 validation, YAML frontmatter, Goldmark AST extraction, dated entries, bundle assets, typed `*cortex.Error`. | `internal/config`, stdlib (no `net/http`, `os/exec`), `goldmark`, `go.yaml.in/yaml/v3`. |
| [`internal/scaffold/`](internal/scaffold/) | **Exclusive Scaffolder:** `O_CREATE\|O_EXCL` template rendering with target-derived vars and symlink confinement, typed `*scaffold.Error`. | `internal/config`, stdlib (no `net/http`, `os/exec`). Zero third-party imports. |
| [`internal/graph/`](internal/graph/) | **Knowledge Graph:** Cross-collection AST link resolver, `url_prefix`, backlinks, orphans, clusters. | `internal/config`, `internal/cortex`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/search/`](internal/search/) | **Search Engine:** Field-weighted BM25 + `--regex` search over documents and dated entries. | `internal/cortex`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/render/`](internal/render/) | **Markdown Renderer:** Goldmark pipeline (GFM, Unicode GitHub-style heading IDs, Typographer-aware alerts, TOC, direct Chroma CSS-class renderer, Mermaid, KaTeX passthrough, conditional `HasMath`/`HasMermaid`, `allow_unsafe_html`). | `internal/cortex`, pure stdlib (no `os`, `os/exec`, `net/http`), `goldmark`, `chroma/v2`. |
| [`internal/rules/`](internal/rules/) | **Rule Engine:** Closed declarative rule evaluator, `--staged` / collection filtering, diagnostics. | `internal/config`, `internal/cortex`, `internal/graph`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/insights/`](internal/insights/) | **Cortex Insights:** Pure shared analytics (hubs, orphans, weak links, attention docs, word/link histograms, tag domains, collection summaries) consumed identically by CLI and HTTP server. | `internal/config`, `internal/cortex`, `internal/graph`, `internal/rules`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/tagops/`](internal/tagops/) | **Read-Only Tag Refactor Planner:** Byte-preserving YAML frontmatter `tags:` and journal `entries.inline_tags_prefix` diff planner (`rename`/`remove`, `--prefix`, merge-dedup), in-memory pre-flight rule gating, `config.yaml` drift advisories, manual prose `#hashtag` warnings, Myers unified diff, typed `*tagops.Error`. | `internal/{config,cortex,graph,rules}`, `go.yaml.in/yaml/v3`, pure stdlib (no `os`, `os/exec`, `net/http`). |
| [`internal/site/`](internal/site/) | **Static Site Builder:** Opt-in allowlist assembly, unconditional private/draft link isolation, route/tag collision detection, asset & BYO stylesheet/font copying, conditional self-hosted KaTeX/Mermaid, deterministic RSS 2.0 & sitemap, fixed semantic HTML templates, safe write-then-prune disk writer, typed `*site.Error`. | `internal/{config,cortex,graph,render}`, `web`, stdlib (no `net/http`, `os/exec`). Zero third-party imports. |
| [`internal/server/`](internal/server/) | **Offline HTTP Workspace & Site Preview:** Loopback HTTP workspace (`Server`), lightweight RAM-only static site preview (`SiteServer` for `serve --site`), JSON APIs, confined user CSS & local image serving, `fsnotify` reload. | `internal/{config,cortex,gitmeta,graph,insights,render,rules,search,site}`, `web`, stdlib (no `os/exec`), `fsnotify`. **Never imports `internal/scaffold` or `internal/tagops`.** |
| [`cmd/meninx/`](cmd/meninx/) | **CLI Entrypoint:** Flag parsing, command dispatch, deterministic exit codes, `--json` error envelope (`{"ok": false, ...}`). | `internal/{config,cortex,gitmeta,graph,insights,rules,scaffold,search,server,site,tagops}`, stdlib (no `net/http`). Zero third-party imports. |

---

## 3. Golden Rules

1. **Never Crash on Hostile Input + Strict `--json` Error Contract:**
   - Malformed/non-mapping YAML, invalid UTF-8 bytes, symlink escapes, private link leaks, route collisions, and missing paths must return typed domain errors (`*config.Error`, `*cortex.Error`, `*scaffold.Error`, `*site.Error`, `*tagops.Error`)—never unhandled panics.
   - Whenever `--json` (or `graph --format json`) is active, every failure exit path must emit valid JSON on `stdout` (`{"ok": false, "command": "...", "error": "..."}`) before exiting deterministically (`1` for rule/scaffold/build/runtime failures, `2` for flag/config/usage/load errors).
   - Prove every parser or CLI hardening fix with a table-driven test in [cmd/meninx/adversarial_test.go](cmd/meninx/adversarial_test.go).
2. **Strict Test-Driven Development (`Red -> Green -> Refactor`):**
   - Write a failing unit or adversarial test first, implement the minimal change to turn it green, then refactor while keeping all verification gates at 0 errors.
3. **Every Capability Is CLI + `--json` Drivable (Web UI ↔ CLI Parity):**
   - Everything rendered in the browser workspace must have an equivalent deterministic CLI + `--json` path—never leave cortex analytics, schema metadata, or backlink views exclusively inside `internal/server`:
     - `meninx config [-c <col>] --json` — Introspect active config source, scope, serve/build settings, collections, templates, and rules.
     - `meninx inspect <path|slug> --json` — Deep single-document inspection (frontmatter, bounds, headings, inbound/outbound/unresolved links, diagnostics, markers, bundle assets).
     - `meninx stats [-c <col>] [--tags] [--links] [--insights] --json` — Cortex health summary, hubs, orphans, weak links, outliers, histograms, and tag domains (shared via `internal/insights`).
     - `meninx list [-c <col>] [--tag ...] [--min-links N] [--max-links N] [--limit N] [--draft|--orphan|--has-errors|--has-warnings|--has-markers] [--entries] --json` — Filterable, sortable inventory.
     - `meninx build [--out <dir>] [--clean] [--drafts] [--no-analytics] [--base-url <url>] --json` — Build configured public collections & standalone pages into a deterministic static site.
     - `meninx tag <rename <old> <new>|remove <tag>> [--prefix] [-c <col>] [--diff] [--force] [--json]` — Read-only bulk tag refactoring planner emitting unified diffs (`| git apply`) or JSON plans with pre-flight rule validation and `config.yaml` drift advisories.
     - `meninx search <query> [--entries] [--regex] --json` · `meninx graph --format json` · `meninx check [--staged] --json` · `meninx new <col> [target] [--dry-run] --json`.
4. **Minimalist Dependency Gate:**
   - Solve problems with the Go standard library first. Never add a module to `go.mod` without explicit maintainer approval; [arch_test.go](arch_test.go) fails `go test` on any unapproved direct dependency or third-party import.
5. **Repo Hygiene & Link Integrity:**
   - Never commit workstation paths, local file-URI links, personal identifiers, or broken relative Markdown links; [hygiene_test.go](hygiene_test.go) scans `git ls-files -z`, `README.md`, `MANIFESTO.md`, and `docs/` on every test run.

---

## 4. Checklists ("How to Add X")

- **New Rule:** Add typed field + merge/validation in [`internal/config/config.go`](internal/config/config.go) -> implement evaluation in [`internal/rules/rules.go`](internal/rules/rules.go) -> add config & rule unit tests (`config_test.go`, `rules_test.go`) -> document semantics in [`docs/configuration.md`](docs/configuration.md) and [`README.md`](README.md).
- **New CLI Command:** Wire dispatch in [`cmd/meninx/main.go`](cmd/meninx/main.go) -> implement handler in [`cmd/meninx/`](cmd/meninx/) using `parseSubcommandFlags` and `emitCLIError` (supporting `--config`, `--json` success + `{"ok": false, ...}` error envelope, and `--help` exit `0`) -> add E2E & adversarial tests in [`cmd/meninx/cli_test.go`](cmd/meninx/cli_test.go) and [`cmd/meninx/adversarial_test.go`](cmd/meninx/adversarial_test.go) -> update [`README.md`](README.md), [`docs/ai-workflows.md`](docs/ai-workflows.md), and [`AGENTS.md`](AGENTS.md).
- **New Web View / API Endpoint:** Keep shared computation in pure core packages (`internal/{insights,graph,search,rules}`) so CLI parity stays 1:1 -> wire read-only `GET`/`HEAD` route in [`internal/server/server.go`](internal/server/server.go) with strict CSP & `EvalSymlinks` confinement -> scope CSS strictly to `.meninx-*` (dark & light BYO-CSS safe) -> add tests in [`internal/server/server_test.go`](internal/server/server_test.go).

---

## 5. Verification Gates, Branching & Parallel Safety

Run all gates (0 errors) before committing—or enable the tracked pre-commit hook once via `git config core.hooksPath .githooks`:

```bash
gofmt -l .                 # must produce empty output
go mod tidy -diff          # must exit 0
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/meninx ./cmd/meninx
```

- **Branching & Scoped Commits:** Never commit directly to `main` (`git checkout -b <branch-name>`). Follow [Scoped Commits](https://scopedcommits.com/) (`<scope>: <imperative description>`, lowercase scope, no trailing period, zero AI trailers, cryptographically signed).
- **Parallel Agents & Shared Files:** Isolate concurrent agents in separate worktrees/branches (`share` / `branch`). Keep edits to shared routing/config files (`main.go`, `commands.go`, `config.go`, `handlers.go`) small and surgical, re-reading target lines immediately before editing.
