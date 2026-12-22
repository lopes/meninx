<p align="center">
  <img src="assets/meninx-logo.svg" alt="meninx Logo" width="160" height="160">
</p>

<h1 align="center">meninx</h1>

<p align="center">
  <strong>Standalone, 100% offline Markdown vault manager in a single static Go binary.</strong><br>
  <em>Validate schemas, query dated logs, rank full-text search, inspect backlink graphs, and browse an ephemeral localhost workspace — without mutating files, installing plugins, or coupling tools into your vault.</em>
</p>

<p align="center">
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-%3E%3D1.25-00ADD8.svg" alt="Go Version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-blue.svg" alt="License: Apache 2.0"></a>
  <a href="Makefile"><img src="https://img.shields.io/badge/CGO__ENABLED-0-057dbc.svg" alt="Static Binary: CGO_ENABLED=0"></a>
  <a href="https://github.com/lopes/meninx/actions/workflows/ci.yml"><img src="https://github.com/lopes/meninx/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/lopes/meninx/releases"><img src="https://img.shields.io/github/v/release/lopes/meninx?include_prereleases" alt="Release"></a>
</p>

---

## The Philosophy

In anatomy, a **meninx** *(singular of meninges)* is one of the three thin, protective structural membranes (*dura*, *arachnoid*, *pia*) that surround and shield the cerebral cortex without interfering with what happens inside it.

Plain-text Markdown knowledge bases usually break down in one of two directions: brittle piles of ad-hoc shell aliases and static-site-generator hacks, or sprawling Electron/plugin platforms that invite endless tinkering instead of writing. **meninx** takes a strict third path — a thin structural layer around your plain-text files that keeps editors as editors, Git as history, static-site generators as compilers, and vaults as pure data + config:

- **Pure Data + Config Separation:** Install one external `CGO_ENABLED=0` binary; zero scripts, virtualenvs, or tool code live inside your Markdown repository.
- **Strictly Non-Mutating on Existing Vault Files:** `check`, `list`, `stats`, `search`, `graph`, `inspect`, `config`, and `serve` open files read-only. `new` uses `O_CREATE|O_EXCL`, and opt-in `build` writes exclusively inside its validated `out_dir` target.
- **Closed Declarative Catalog:** Collections, layouts (`flat`, `bundle`, `tree`, `single_file`), frontmatter schemas, hierarchical tags, word-count bounds, headings, dated entries, AST-parsed links, and bundle companion assets live in one static YAML file.
- **100% Offline Workspace & Optional Static Publishing:** `serve` binds `127.0.0.1` only (`GET`/`HEAD` + SSE, strict offline CSP `default-src 'self'`, `filepath.EvalSymlinks` confinement, zero HTML on disk). Opt-in `build` and `serve --site` publish designated public collections into a deterministic, zero-CDN static site with fixed semantic HTML and hard private-link isolation.
- **Zero-Collision Styling Contract:** Ships embedded light/dark themes used *only* when `serve.stylesheets` or `build.stylesheets` is omitted; specifying paths disables the default theme completely so your own CSS and sibling fonts render verbatim (or `[]` for bare semantic HTML).

---

## Architecture at a Glance

One offline pipeline feeds every CLI query and the ephemeral localhost workspace from a single in-memory Goldmark AST pass:

<p align="center">
  <img src="assets/architecture-overview.svg" alt="meninx Architecture: Read-Only Vault Boundary, In-RAM Goldmark AST and Engines, and CLI / 127.0.0.1 Outputs" width="820">
</p>

---

## Key Features

### 1. Closed Declarative Validation & Staged Git Hooks (`check`)

Express vault invariants once in YAML and run them offline or inside `.githooks/pre-commit`:

```yaml
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      slug: { pattern: "^[a-z0-9]+(-[a-z0-9]+)+$", max_length: 64 }
      frontmatter: { required: ["title", "tags"], max_length: { title: 64 } }
      tags: { pattern: "^(systems|security|reading):[a-z0-9-]+$", workflow_tags: ["status:draft"], min: 1, max: 3 }
      word_count: { min: 64, max: 512, target_max: 256, exclude_sections: ["## Sources"] }
      links: { style: "markdown_only", allow_parent_traversal: false, allow_self: false, require_md_target: true }
      orphans: { warn: true }
```

```bash
meninx check --staged
```

```text
WARN [word_count] notes/backpressure-queues.md: word count 284 exceeds target_max 256
OK (2 files checked, 0 errors, 1 warnings)
```

`meninx check --staged` reads staged paths via `git diff --cached --name-only --diff-filter=ACMR -z`, exits `0` when zero vault files are staged, builds the full working-tree graph for accurate link resolution, and scopes violations strictly to staged documents (mapping staged bundle assets like `posts/<slug>/og.webp` back to their owning bundle).

### 2. Cross-Collection Graph & Quantitative Dashboard (`graph`, `stats`)

Links are extracted strictly from the **Goldmark AST** (never matching links inside fenced code blocks, inline code spans, or image tags) and resolve sibling links, vault-root `/path`, collection `url_prefix`, and `[[wikilinks]]`:

```bash
meninx stats --tags --links
```

```text
Vault: 42 docs, 18 entries, 4 queue items, 3 drafts, 2 orphans, 9840 words, 67 edges (avg 3.19 links/doc), 0 errors, 1 warnings, 3 markers

COLLECTION      DOCS ENTRIES QUEUE DRAFTS ORPHANS   WORDS ERRORS MARKERS
notes             34       0     0      2       2    6420      0       1
journal            7      18     0      0       0    3180      0       2
inbox              1       0     4      1       0     240      0       0
```

Export subgraphs filtered by collection or connectivity in Mermaid, Graphviz DOT, or JSON (`meninx graph --format mermaid|dot|json --min-degree 2`).

### 3. Field-Weighted BM25 Search, Regex & Dated Entries (`search`, `list`)

Rank documents or individual H2-dated journal entries completely offline with zero database files on disk:

```bash
meninx search "backpressure" -c notes --json
meninx list -c journal --entries --since 2026-01-01 --json
```

```json
[
  {
    "collection": "notes",
    "file": "notes/backpressure-queues.md",
    "slug": "backpressure-queues",
    "title": "Bounded Queues and Backpressure",
    "tags": ["systems:queues"],
    "score": 4.82,
    "snippet": "...bounded queues apply backpressure upstream before memory exhaustion..."
  }
]
```

### 4. Deterministic `--json` Contract for Scripts & AI Agents

Every query/scaffolding verb (`check`, `list`, `stats`, `search`, `graph --format json`, `inspect`, `config`, `new`, `version`) emits deterministic JSON on `stdout` and honors a strict error envelope on every failure path (`exit 1` for rule/scaffold/not-found failures, `exit 2` for flag/config/load errors):

```json
{
  "ok": false,
  "command": "search",
  "error": "compile regex: error parsing regexp: missing closing ]: `[unclosed`"
}
```

### 5. Ephemeral Offline HTML Workspace (`serve`)

Browse your vault from a unified `/` command-center homepage (health KPIs, settled knowledge graph, insights, and optional `serve.home_collections` pinned inline), collection views with compact framed overviews + document lists, `/all` full-vault explorer with hierarchical tag navigation, chronological journal timeline, `Cmd+K` BM25/regex search (with optional active-collection scoping), AST-rendered reader (GFM, GitHub alerts, TOC, Chroma CSS classes, Mermaid, KaTeX, backlinks), and `fsnotify` SSE live-reload:

```bash
meninx serve notes/backpressure-queues.md --dry-run
```

```text
url: http://127.0.0.1:1313/doc/notes/backpressure-queues
vault: /srv/vault
config: repo
theme: default
docs: 42
```

### 6. Minimalist Static Site Publishing (`build` & `serve --site`)

Declare an opt-in `build:` allowlist in `config.yaml` to compile designated public collections and standalone pages into a self-contained, zero-CDN static site (RSS 2.0 `/index.xml`, `/sitemap.xml`, `/404.html`, tag archives, pagination, conditional self-hosted KaTeX/Mermaid, `?v=<hash8>` cache busting, and BYO CSS + sibling fonts) without learning a template language:

```yaml
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  logo: "/images/logo.svg"              # optional topbar logo rendered safely via <img>
  description: "Notes and essays on systems and security."
  static_dir: ".config/meninx/site/static"
  stylesheets: [".config/meninx/site/styles/site.css"]
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
```

```bash
meninx build --clean --json          # deterministic static output (hard-fails on private/draft link leaks)
meninx serve --site --drafts         # RAM-only preview of exact built bytes on 127.0.0.1 (zero disk writes)
```

### CLI Reference

Every query verb supports `--config <path>`, `-c / --collection <name>`, and `--json` (before or after the subcommand):

| Command | Purpose | Key Flags |
| :--- | :--- | :--- |
| `meninx serve [file\|dir]` | Start ephemeral offline HTML workspace (or `--site` RAM-only public site preview) on `127.0.0.1` | `--site`, `--drafts`, `--host`, `--port 1313`, `--open`, `--dry-run` |
| `meninx build` | Build configured public collections & standalone pages into a deterministic static site | `--out`, `--clean`, `--drafts`, `--base-url`, `--json` |
| `meninx check` | Validate declarative rules (exit `0` clean, `1` errors, `2` config/usage) | `-c`, `--staged`, `--json` |
| `meninx list` | Filterable, sortable document or dated-entry inventory | `-c`, `--entries`, `--since`, `--until`, `--tag`, `--draft`, `--orphan`, `--has-errors`, `--has-warnings`, `--has-markers`, `--min-links`, `--max-links`, `--limit`, `--sort`, `--json` |
| `meninx stats` | Quantitative dashboard (counts, drafts, orphans, tags, links, insights) | `-c`, `--tags`, `--links`, `--insights`, `--json` |
| `meninx search <query>` | Field-weighted BM25 or `--regex` search across docs or entries | `-c`, `--tag`, `--entries`, `--since`, `--until`, `--regex`, `--limit`, `--json` |
| `meninx graph` | Export cross-collection knowledge graph | `-c`, `--format <mermaid\|dot\|json>`, `--min-degree`, `--json` |
| `meninx inspect <path\|slug>` | Deep single-document inspection (metadata, links, headings, diagnostics, assets) | `--json` |
| `meninx config` | Introspect active vault configuration, collections, rules, and templates | `-c`, `--json` |
| `meninx new <collection> [target]` | Exclusive-create scaffold from Go `text/template` (`O_CREATE\|O_EXCL`) | `--dry-run`, `--json` |
| `meninx version` | Print binary version | `--json` |

### Configuration Precedence

`meninx` loads **one** configuration file using strict first-match precedence (never silently merging unrelated configs):

1. `--config <path>`
2. `$MENINX_CONFIG`
3. Repository-local (walking up to the nearest `.git` root): `.config/meninx/config.yaml`, `.meninx.yaml`, `meninx.yaml`
4. `$XDG_CONFIG_HOME/meninx/config.yaml` (defaults to `~/.config/meninx/config.yaml`)
5. Built-in zero-config defaults (`.` as a single `tree` collection, `scope.mode: block` skipping `.git/**`, `.config/**`, `.cache/**`, `node_modules/**`, and dot-directories, embedded light/dark theme, port `1313`)

---

## Quick Start

### Install

**Pre-built static binary (Linux & macOS):**

```bash
VERSION="0.1.0"
curl -fsSL "https://github.com/lopes/meninx/releases/download/v${VERSION}/meninx_${VERSION}_linux_amd64.tar.gz" \
  | tar -xz -C ~/.local/bin meninx
meninx --version
```

**From source with Go 1.25+ (`CGO_ENABLED=0`):**

```bash
CGO_ENABLED=0 go install github.com/lopes/meninx/cmd/meninx@latest
```

**Local development clone & offline pre-commit hook:**

```bash
git clone https://github.com/lopes/meninx.git
cd meninx
git config core.hooksPath .githooks   # enables gofmt, go mod tidy -diff, go vet, go test -race
make check                            # runs go vet ./... and go test -race -count=1 ./...
make install                          # installs static binary to $GOBIN/meninx
```

### Example 1: Plain Folder (Zero-Config)

No YAML required — point `meninx` at any directory of Markdown files:

```bash
meninx serve ./my-notes
meninx search "backpressure"
meninx stats --tags --links
```

### Example 2: Zettelkasten + Periodic Journal (`.config/meninx/config.yaml`)

```yaml
version: 1

scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
    - "inbox.md"

tags:
  delimiter: ":"
  inline_hashtags: false

serve:
  title: "my-vault"                       # optional topbar & tab title (defaults to vault folder name)
  logo: ".config/brand.svg"               # optional vault-relative .svg/.webp/.png topbar logo (<=256 KB)
  port: 1313
  home_collections: ["inbox"]             # renders inbox inline on / and omits it from top nav

collections:
  notes:
    path: "notes"
    layout: "flat"
    template: ".config/meninx/templates/note.md"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)+$"
        max_length: 64
      frontmatter:
        required: ["title", "tags"]
        ignore_field: "meninx_ignore"     # optional per-doc rule opt-out, e.g. [word_count]
        max_length:
          title: 64
      tags:
        pattern: "^(systems|security|reading|random):[a-z0-9]+(-[a-z0-9]+)*$"
        workflow_tags: ["status:draft"]
        min: 1
        max: 3
      word_count:
        min: 64
        max: 512
        target_max: 256
        exclude_sections: ["## Sources"]
      headings:
        required: ["## Sources"]
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        require_md_target: true
        allowed_targets: ["notes"]
      orphans:
        warn: true
        exempt_tags: ["random:*"]

  journal:
    path: "journal"
    layout: "flat"
    template: ".config/meninx/templates/journal.md"
    default_slug: "date:2006-01"
    rules:
      ignore: ["orphans"]
      slug:
        pattern: "^(20\\d{2})-(0[1-9]|1[0-2])$"
      frontmatter:
        required: ["title", "period"]
        match_slug: "period"
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        date_group: 1
        title_group: 2
        validate_calendar_date: true
        require_period_match: true
        order: "asc"
        subheadings_min_level: 3
        inline_tags_prefix: "tags:"
      markers:
        track: ["\\[(NOTE|TODO|VERIFY)(?::[^\\]]*)?\\]"]

  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
    rules:
      ignore: ["orphans"]
      frontmatter:
        required: ["title"]
      headings:
        required: ["## Queue"]
```

### Example 3: Hugo YAML Blog (Bundle Layout + Bring-Your-Own CSS)

Works natively with Hugo sites using YAML (`---`) frontmatter and page bundles (`content/posts/<slug>/index.md`), reusing your site's own CSS without duplicating theme files:

```yaml
version: 1

scope:
  mode: allow
  patterns:
    - "content/posts/**"

serve:
  port: 1313
  stylesheets:
    - "themes/editorial/static/styles/main.css"

collections:
  posts:
    path: "content/posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/posts/"
    allow_auxiliary_md_pattern: "^_.*\\.md$"
    forbidden_extensions: [".qmd"]
    template: ".config/meninx/templates/post.md"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)*$"
        max_length: 50
      frontmatter:
        required: ["title", "description", "tags", "image"]
        equals:
          image: "og.webp"
        draft_field: "draft"
        max_length:
          title: 60
          description: 160
      tags:
        allowed_values: ["systems", "security", "engineering"]
        min: 1
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        allowed_targets: ["posts"]
      assets:
        match_extensions: [".webp", ".jpg", ".jpeg", ".png", ".gif", ".svg"]
        required: ["og.webp"]
        allowed_extensions: [".webp"]
        max_bytes: 307200
        max_name_length: 70
        draft_skip: ["required", "allowed_extensions"]
```

### Example 4: Architecture Decision Records (ADRs) & Technical Docs

```yaml
version: 1

scope:
  mode: allow
  patterns:
    - "docs/**"

tags:
  delimiter: "/"

collections:
  adrs:
    path: "docs/adr"
    layout: "flat"
    template: ".config/meninx/templates/adr.md"
    rules:
      slug:
        pattern: "^adr-(\\d{4})-[a-z0-9]+(-[a-z0-9]+)*$"
        max_length: 64
      frontmatter:
        required: ["title", "status", "date"]
      headings:
        required:
          - "## Context"
          - "## Decision"
          - "## Consequences"
      links:
        allow_self: false
        allowed_targets: ["adrs", "guides"]
      markers:
        track: ["\\[(TODO|OPEN-QUESTION)(?::[^\\]]*)?\\]"]

  guides:
    path: "docs/guides"
    layout: "tree"
    max_depth: 3
    rules:
      frontmatter:
        required: ["title"]
```

> [!NOTE]
> **Explicit Non-Goals**
>
> `meninx` is intentionally narrow by contract:
> - **No in-browser editing or file mutation:** It will never provide a WYSIWYG editor, auto-formatter, or automated link-rewriting `mv`. Existing files are strictly read-only.
> - **No plugins, user HTML templates, or custom DSLs:** All behavior is configured through the closed typed YAML catalog and fixed built-in semantic HTML—no user template engine, shortcodes, Lua/JS runtimes, webhooks, or third-party theme packages.
> - **No zero-config publishing or network deploys:** `build` is strictly opt-in via an explicit `build:` allowlist, never runs on unconfigured vaults, and never calls Cloudflare, GitHub, S3, or external CDN APIs.
> - **No network calls, telemetry, or binary index databases:** Zero runtime external requests, zero CDN assets, and zero SQLite/cache files written into your vault.
> - **No image decoding or asset bundlers:** Asset rules inspect filenames and byte sizes via stdlib `os.Stat` only; `build` copies assets verbatim without Sass/Tailwind/JS bundling or image resizing.

---

## Governance

- **Product Specifications:** [docs/rfc-001-meninx.md](docs/rfc-001-meninx.md) · [docs/rfc-002-meninx-build.md](docs/rfc-002-meninx-build.md)
- **Engineering Guardrails & Architecture Map:** [AGENTS.md](AGENTS.md)
- **Contributing Guide:** [CONTRIBUTING.md](CONTRIBUTING.md)
- **Security Policy:** [SECURITY.md](SECURITY.md)
- **Code of Conduct:** [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)
- **Release History:** [CHANGELOG.md](CHANGELOG.md)

---

## License

This project is licensed under the **Apache License 2.0**. See the [LICENSE](LICENSE) file for full license terms.
