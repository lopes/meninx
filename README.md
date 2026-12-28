<p align="center">
  <img src="assets/meninx-logo.svg" alt="meninx Logo" width="160" height="160">
</p>

<h1 align="center">meninx</h1>

<p align="center">
  <strong>A thin membrane for plain-text notes.</strong><br>
  <em>Order for your notes. JSON for your AI. Static HTML when you publish. One offline binary, zero plugins.</em>
</p>

<p align="center">
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-%3E%3D1.27-00ADD8.svg" alt="Go Version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License: Apache 2.0"></a>
  <a href="Makefile"><img src="https://img.shields.io/badge/CGO__ENABLED-0-057dbc.svg" alt="Static Binary: CGO_ENABLED=0"></a>
  <a href="https://github.com/lopes/meninx/actions/workflows/ci.yml"><img src="https://github.com/lopes/meninx/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/lopes/meninx/releases"><img src="https://img.shields.io/github/v/release/lopes/meninx?include_prereleases" alt="Release"></a>
</p>

---

## What Is Meninx?

In anatomy, a **meninx** is the thin protective membrane around the **cortex**. Here, your plain-text Markdown repository is your **cortex**, and **meninx** is the opinionated, 100% offline layer around it.

Keep your editor (`hx`, `nvim`, or anything that edits UTF-8 text), keep Git for history, and read in your browser. Meninx indexes your notes in RAM, enforces declarative YAML rules, maps backlinks and graphs, ranks BM25/regex search, exposes every view as deterministic `--json` for AI models, and — when you opt in — compiles designated public collections into a self-hosted static site (zero external CDNs unless you opt into `build.analytics`) with hard private-link isolation.

No plugins. No HTML template language. No mutating existing notes. Read the full philosophy and origin story in **[MANIFESTO.md](MANIFESTO.md)**.

---

## Architecture at a Glance

One offline, read-only Goldmark AST pass in RAM feeds three surfaces — CLI & AI agents, an ephemeral `127.0.0.1` workspace, and an optional static site build:

<p align="center">
  <img src="assets/architecture-overview.svg" alt="meninx Architecture: Read-Only Cortex Boundary, In-RAM Engines, and CLI / Ephemeral Workspace / Opt-In Static Site Outputs" width="820">
</p>

---

## 30-Second Quick Start

### Install

**Pre-built static binary (Linux & macOS):**

```bash
VERSION="0.5.0"
curl -fsSL "https://github.com/lopes/meninx/releases/download/v${VERSION}/meninx_${VERSION}_linux_amd64.tar.gz" \
  | tar -xz -C ~/.local/bin meninx
meninx --version
```

**From source (Go 1.27+, `CGO_ENABLED=0`):**

```bash
CGO_ENABLED=0 go install github.com/lopes/meninx/cmd/meninx@latest
```

### Run on Any Folder of Markdown (Zero Config)

No YAML required to start — point `meninx` at any directory of `.md` files:

```bash
cd my-notes
meninx serve .                       # ephemeral offline workspace on http://127.0.0.1:1313
meninx search "backpressure"         # field-weighted BM25 full-text search
meninx stats --tags --links --json   # quantitative cortex health for scripts or AI agents
```

Ready to add collections, validation rules, Git hooks, AI workflows, and static publishing? Follow **[docs/getting-started.md](docs/getting-started.md)**.

---

## One Cortex, Three Surfaces

### 1. Order for Your Notes & Browser (`check`, `serve`, `new`)
- **Closed declarative rules (`check`):** Validate slugs, YAML frontmatter, hierarchical tags, word-count bounds, required/forbidden headings, dated H2 journal entries, AST-parsed links, bundle assets, and orphans — offline or inside `.githooks/pre-commit` via `meninx check --staged`.
- **Ephemeral offline workspace (`serve`):** Loopback `127.0.0.1` browser view with interactive Knowledge Graph, Insights dashboard, hierarchical tag tree, `Cmd+K` instant search, GFM/Chroma/Mermaid/KaTeX reader, backlinks, and `fsnotify` live-reload — zero HTML written to disk.
- **Safe scaffolding (`new`):** Create new notes, bundles, or monthly journals via Go `text/template` with `O_CREATE|O_EXCL` (never overwrites or appends to existing files).

### 2. AI-First CLI & JSON (`--json`)
Every browser view and metric has an identical CLI + `--json` counterpart with deterministic sorting, predictable exit codes (`0` clean, `1` domain/rule failure, `2` flag/config error), and a strict error envelope on `stdout`:

```json
{"ok": false, "command": "search", "error": "invalid regex \"[unclosed\": error parsing regexp: missing closing ]: `[unclosed`"}
```

Any LLM or coding harness can orient itself via `meninx config --json`, inspect metadata and backlinks via `meninx inspect <slug> --json`, audit health via `meninx stats --insights --json`, and validate edits via `meninx check --staged --json`. See **[docs/ai-workflows.md](docs/ai-workflows.md)** for patterns and a drop-in `AGENTS.md` snippet for your cortex.

### 3. Optional Static Site Publishing (`build` & `serve --site`)
Add an opt-in `build:` allowlist to turn designated public collections and standalone pages into a deterministic, self-hosted static site (RSS 2.0, sitemap, tag archives, pagination, conditional self-hosted KaTeX/Mermaid, `?v=<hash8>` cache busting, Bring-Your-Own CSS + sibling fonts, and optional opt-in Cloudflare Web Analytics) while keeping private collections strictly isolated:

```yaml
version: 1

scope:
  mode: allow
  patterns: ["notes/**", "posts/**", "pages/**"]

collections:
  notes: { path: "notes", layout: "flat" }
  posts: { path: "posts", layout: "bundle", url_prefix: "/posts/" }
  pages: { path: "pages", layout: "flat" }

build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  stylesheets: [".config/meninx/site.css"]
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
```

```bash
meninx serve --site --drafts   # RAM-only preview of exact built bytes on 127.0.0.1
meninx build --clean --json    # deterministic static output; hard-fails on private/draft link leaks
```

---

## CLI at a Glance

Every command supports `--config <path>`, collection-scoped commands support `-c / --collection <name>`, and every non-`serve` command supports `--json`:

| Command | Purpose | Key Flags |
| :--- | :--- | :--- |
| `meninx serve [file\|dir]` | Ephemeral offline HTML workspace (or `--site` RAM-only public preview) on `127.0.0.1` | `--site`, `--drafts`, `--host`, `--port 1313`, `--open`, `--dry-run`, `--json` |
| `meninx build` | Build allowlisted public collections & pages into a deterministic static site | `--out`, `--clean`, `--drafts`, `--no-analytics`, `--base-url`, `--json` |
| `meninx check` | Validate closed YAML rules (exit `0` clean, `1` errors, `2` config/usage) | `-c`, `--staged`, `--json` |
| `meninx list` | Filterable, sortable document or dated-entry inventory | `-c`, `--entries`, `--since`, `--until`, `--tag`, `--draft`, `--orphan`, `--has-errors`, `--has-warnings`, `--has-markers`, `--min-links`, `--max-links`, `--limit`, `--sort`, `--json` |
| `meninx stats` | Quantitative cortex dashboard (counts, drafts, orphans, tags, links, insights) | `-c`, `--tags`, `--links`, `--insights`, `--json` |
| `meninx search <query>` | Field-weighted BM25 or `--regex` search across documents or dated entries | `-c`, `--tag`, `--entries`, `--since`, `--until`, `--regex`, `--limit`, `--json` |
| `meninx graph` | Export cross-collection knowledge graph | `-c`, `--format <mermaid\|dot\|json>`, `--min-degree`, `--json` |
| `meninx inspect <path\|slug>` | Deep single-document inspection (frontmatter, links, headings, diagnostics, assets) | `--json` |
| `meninx config` | Introspect active cortex config, scope, serve/build settings, collections, and rules | `-c`, `--json` |
| `meninx new <collection> [target]` | Exclusive-create Markdown scaffold (`O_CREATE\|O_EXCL`) | `--dry-run`, `--json` |
| `meninx tag <rename\|remove>` | Read-only bulk tag refactor planner (unified diff for `git apply` or JSON plan) | `-c`, `--prefix`, `--diff`, `--force`, `--json` |
| `meninx version` | Print binary version | `--json` |

---

## How Meninx Compares

Meninx makes deliberate trade-offs instead of trying to replace every tool in the ecosystem:

| Tool | Best When You Want… | Choose Meninx Instead When You Want… |
| :--- | :--- | :--- |
| **Obsidian** | A rich desktop/mobile GUI editor with a large plugin marketplace | Your own terminal editor, zero plugins, strict schema validation, and AI-native `--json` CLI |
| **SilverBullet** | A self-hosted browser workspace with Space Lua live scripting | A strictly read-only, non-mutating membrane with zero in-browser editing or scripting |
| **Hugo** | A general-purpose SSG with Go templates, shortcodes, and asset pipelines | One unified cortex for private notes + a minimal static site styled purely via CSS |
| **Quarto** | Multi-format scientific/academic publishing with executable code cells | One fast offline binary for plain-text notes and lightweight technical writing |

See **[docs/comparisons.md](docs/comparisons.md)** for the full trade-off breakdown.

---

## Documentation

| Document | What It Covers |
| :--- | :--- |
| [MANIFESTO.md](MANIFESTO.md) | Philosophy, origin story, seven opinionated tenets, and explicit non-goals |
| [docs/getting-started.md](docs/getting-started.md) | Progressive 4-stage tutorial: zero-config → collections & rules → AI workflows → static publishing |
| [docs/configuration.md](docs/configuration.md) | Complete reference for `config.yaml`, 5-tier precedence, layouts, closed rule catalog, scaffolding vars, and starter recipes |
| [docs/ai-workflows.md](docs/ai-workflows.md) | AI-first workflows, deterministic JSON contracts, and a drop-in `AGENTS.md` snippet for your cortex |
| [docs/publishing.md](docs/publishing.md) | Opt-in `build:` allowlists, private-link isolation, fixed semantic HTML anatomy, BYO CSS/font hooks, and deployment |
| [docs/comparisons.md](docs/comparisons.md) | Honest trade-off comparisons against Obsidian, SilverBullet, Hugo, and Quarto |

---

## Governance & Development

```bash
git clone https://github.com/lopes/meninx.git && cd meninx
git config core.hooksPath .githooks   # enables gofmt, go mod tidy -diff, go vet, go test -race
make check                            # runs go vet ./... and go test -race -count=1 ./...
make install                          # installs static binary to $GOBIN/meninx
```

- **Manifesto & Non-Goals:** [MANIFESTO.md](MANIFESTO.md)
- **Engineering Guardrails & Architecture Map:** [AGENTS.md](AGENTS.md)
- **Contributing Guide:** [CONTRIBUTING.md](CONTRIBUTING.md)
- **Security Policy:** [SECURITY.md](SECURITY.md)
- **Code of Conduct:** [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
- **Release History:** [CHANGELOG.md](CHANGELOG.md)

## License

Licensed under the **Apache License 2.0**. See [LICENSE](LICENSE).
