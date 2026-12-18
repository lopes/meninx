# AGENTS.md — Meninx Repository Guide

Authoritative product specification: [docs/rfc-001-meninx.md](docs/rfc-001-meninx.md).

## 1. Product Invariants

1. **Generic & reusable:** Zero vault-specific assumptions in Go code. Every collection, rule, layout, template, and stylesheet path comes from YAML config or built-in zero-config defaults.
2. **Minimalist dependency budget:** Go standard library plus ONLY:
   - `github.com/yuin/goldmark`
   - `github.com/yuin/goldmark-highlighting/v2` (+ `github.com/alecthomas/chroma/v2` with `html.WithClasses(true)`)
   - `gopkg.in/yaml.v3`
   - `github.com/fsnotify/fsnotify`
   - `github.com/bmatcuk/doublestar/v4`
   Do not add any other external Go module without explicit approval (enforced by [arch_test.go](arch_test.go)).
3. **Strictly non-extensible:** Closed typed YAML rule catalog only—no plugins, scripting, webhooks, or custom rule DSLs.
4. **Strictly non-mutating on existing files:** `serve`, `search`, `list`, `stats`, `check`, and `graph` are read-only. `new` uses `O_CREATE|O_EXCL` and never overwrites or appends to existing files.
5. **Ephemeral, offline HTML workspace (`serve`):** Loopback `127.0.0.1` default, `GET`/`HEAD` + SSE only, strict offline CSP (`default-src 'self'`), `filepath.EvalSymlinks` confinement to vault root, vendored `//go:embed` frontend assets, zero generated HTML on disk.
6. **Synthetic fixtures only:** All tests, fixtures, and documentation must use synthetic RFC 5737 / `example.com` / dummy slugs. Never copy private vault content or workstation paths into this repository (enforced by [hygiene_test.go](hygiene_test.go)).

---

## 2. Package Map & Inward Layer Boundaries

Mechanically enforced by [arch_test.go](arch_test.go). Dependencies point strictly inward; no core package may import `net/http` or `internal/server`, and `internal/server` may never import `internal/scaffold`.

| Path | Layer & Responsibility | Allowed Imports |
| :--- | :--- | :--- |
| [`web/`](web/) | **Embedded Assets:** HTML templates, default light/dark theme + `.meninx-shell` CSS, vanilla JS, vendored Mermaid/KaTeX (`//go:embed`). | Stdlib (`embed`) only. Zero internal or third-party imports. |
| [`internal/config/`](internal/config/) | **Configuration & Schema:** 5-tier precedence loader, strict YAML schema, scope (`allow`/`block`), ownership, overrides, validation, typed `*config.Error`. | Stdlib (no `net/http`, `os/exec`), `gopkg.in/yaml.v3`, `github.com/bmatcuk/doublestar/v4`. Zero internal imports. |
| [`internal/gitmeta/`](internal/gitmeta/) | **Git Metadata:** Read-only `git diff --cached -z` and `git log` inspection. | Stdlib (no `net/http`). Zero internal or third-party imports. |
| [`internal/vault/`](internal/vault/) | **Vault Scanner & AST:** `EvalSymlinks` confinement, UTF-8 validation, YAML frontmatter, Goldmark AST extraction, dated entries, bundle assets, typed `*vault.Error`. | `internal/config`, stdlib (no `net/http`, `os/exec`), `goldmark`, `yaml.v3`. |
| [`internal/scaffold/`](internal/scaffold/) | **Exclusive Scaffolder:** `O_CREATE\|O_EXCL` template rendering with target-derived vars and symlink confinement, typed `*scaffold.Error`. | `internal/config`, stdlib (no `net/http`, `os/exec`). Zero third-party imports. |
| [`internal/graph/`](internal/graph/) | **Knowledge Graph:** Cross-collection AST link resolver, `url_prefix`, backlinks, orphans, clusters. | `internal/config`, `internal/vault`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/search/`](internal/search/) | **Search Engine:** Field-weighted BM25 + `--regex` search over documents and dated entries. | `internal/vault`, pure stdlib (no `os`, `os/exec`, `net/http`). Zero third-party imports. |
| [`internal/render/`](internal/render/) | **Markdown Renderer:** Goldmark pipeline (GFM, alerts, TOC, Chroma CSS classes, Mermaid, KaTeX passthrough, `allow_unsafe_html`). | `internal/vault`, pure stdlib (no `os`, `os/exec`, `net/http`), `goldmark`, `goldmark-highlighting/v2`, `chroma/v2`. |
| [`internal/rules/`](internal/rules/) | **Rule Engine:** Closed declarative rule evaluator, `--staged` / collection filtering, diagnostics. | `internal/config`, `internal/vault`, `internal/graph`, pure stdlib (no `os`, `os/exec`, `net/http`), `doublestar/v4`. |
| [`internal/server/`](internal/server/) | **Offline HTTP Workspace:** Loopback HTTP server, JSON APIs, confined user CSS & local image serving, `fsnotify` + SSE live-reload. | `internal/{config,gitmeta,graph,render,rules,search,vault}`, `web`, stdlib (no `os/exec`), `fsnotify`. **Never imports `internal/scaffold`.** |
| [`cmd/meninx/`](cmd/meninx/) | **CLI Entrypoint:** Flag parsing, command dispatch, deterministic exit codes, `--json` error envelope (`{"ok": false, ...}`). | `internal/{config,gitmeta,graph,rules,scaffold,search,server,vault}`, stdlib (no `net/http`). Zero third-party imports. |

---

## 3. Golden Rules

1. **Never Crash on Hostile Input + Strict `--json` Error Contract:**
   - Malformed/non-mapping YAML, invalid UTF-8 bytes, symlink escapes, and missing paths must return typed domain errors (`*config.Error`, `*vault.Error`, `*scaffold.Error`)—never unhandled panics.
   - Whenever `--json` (or `graph --format json`) is active, every failure exit path must emit valid JSON on `stdout` (`{"ok": false, "command": "...", "error": "..."}`) before exiting deterministically (`1` for rule/scaffold/runtime failures, `2` for flag/config/usage/load errors).
   - Prove every parser or CLI hardening fix with a table-driven test in [cmd/meninx/adversarial_test.go](cmd/meninx/adversarial_test.go).
2. **Strict Test-Driven Development (`Red -> Green -> Refactor`):**
   - Write a failing unit or adversarial test first, implement the minimal change to turn it green, then refactor while keeping all verification gates at 0 errors.
3. **Minimalist Dependency Gate:**
   - Solve problems with the Go standard library first. Never add a module to `go.mod` without explicit maintainer approval; [arch_test.go](arch_test.go) fails `go test` on any unapproved direct dependency or third-party import.
4. **Repo Hygiene & Link Integrity:**
   - Never commit workstation paths, local file-URI links, personal identifiers, or broken relative Markdown links; [hygiene_test.go](hygiene_test.go) scans `git ls-files -z`, `README.md`, and `docs/` on every test run.

---

## 4. Checklists ("How to Add X")

- **New Rule:** Add typed field + merge/validation in [`internal/config/config.go`](internal/config/config.go) -> implement evaluation in [`internal/rules/rules.go`](internal/rules/rules.go) -> add config & rule unit tests (`config_test.go`, `rules_test.go`) -> document semantics in [`docs/rfc-001-meninx.md`](docs/rfc-001-meninx.md) and [`README.md`](README.md).
- **New CLI Command:** Wire dispatch in [`cmd/meninx/main.go`](cmd/meninx/main.go) -> implement handler in [`cmd/meninx/commands.go`](cmd/meninx/commands.go) using `parseSubcommandFlags` and `emitCLIError` (supporting `--config`, `--json` success + `{"ok": false, ...}` error envelope, and `--help` exit `0`) -> add E2E & adversarial tests in [`cmd/meninx/cli_test.go`](cmd/meninx/cli_test.go) and [`cmd/meninx/adversarial_test.go`](cmd/meninx/adversarial_test.go) -> update [`README.md`](README.md).

---

## 5. Verification Gates & Git Workflow

Run all gates (0 errors) before committing—or enable the tracked pre-commit hook once via `git config core.hooksPath .githooks`:

```bash
gofmt -l .                 # must produce empty output
go mod tidy -diff          # must exit 0
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/meninx ./cmd/meninx
```

- Follow [Scoped Commits](https://scopedcommits.com/) (`<scope>: <imperative description>`, lowercase scope, no trailing period, cryptographically signed).
