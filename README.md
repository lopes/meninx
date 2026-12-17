# meninx

A standalone, opinionated, 100% offline Go binary (`CGO_ENABLED=0`) for managing plain-text Markdown vaults.

`meninx` sits cleanly alongside external text editors (`hx`, `nvim`), Git, and static-site generators (such as Hugo):

- **Read-only on existing files:** `check`, `list`, `stats`, `search`, `graph`, and `serve` never mutate files. Only `new` writes to disk, strictly via exclusive create (`O_CREATE|O_EXCL`).
- **Closed declarative rule catalog:** Configure collections, layouts, frontmatter schemas, tags, word-count bounds, headings, dated entries, AST-parsed links, and bundle companion assets in one static YAML file—no plugins, no Lua/JS scripting, no custom rule DSLs.
- **Ephemeral, 100% offline HTML workspace (`serve`):** Binds to `127.0.0.1`, serves `GET` + SSE only, enforces a strict offline CSP (`default-src 'self'`), confines every document/CSS/image path via `filepath.EvalSymlinks`, embeds all frontend assets (including Mermaid and KaTeX) via `//go:embed`, and writes zero HTML to disk.
- **Zero-collision styling contract:** Ships a light, clean default theme (`72ch` measure, automatic light/dark via `prefers-color-scheme` and `html[data-theme="dark"]`) used **only** when `serve.stylesheets` is omitted. Configuring `serve.stylesheets` disables the default theme completely (keeping only scoped `.meninx-shell` structural layout), and `serve.stylesheets: []` renders bare semantic HTML.

---

## Install

Requires Go 1.25+ (builds a static `CGO_ENABLED=0` binary for Linux and macOS):

```bash
CGO_ENABLED=0 go install github.com/lopes/meninx/cmd/meninx@latest
```

From a local clone:

```bash
make check    # go vet ./... && go test -race -count=1 ./...
make install  # installs to $GOBIN/meninx (e.g. ~/.local/bin/meninx)
make cross    # builds linux/{amd64,arm64} and darwin/{amd64,arm64} in dist/
```

---

## CLI Reference

Every query command supports `--json`, `--config <path>`, and `-c / --collection <name>`.

| Command | Description | Key Flags |
| :--- | :--- | :--- |
| `meninx serve [file\|dir]` | Launch ephemeral offline HTML workspace on `127.0.0.1` with `fsnotify` live-reload | `--port 1313`, `--open`, `--dry-run` |
| `meninx check` | Run declarative rules (exit `0` clean, `1` errors; warnings exit `0`) | `--collection`, `--staged`, `--json` |
| `meninx list` | Filterable, sortable document or entry inventory | `--collection`, `--entries`, `--since`, `--until`, `--tag`, `--draft`, `--orphan`, `--has-errors`, `--has-markers`, `--sort`, `--json` |
| `meninx stats` | Vault dashboard (counts, entries, queue items, drafts, orphans, tags, link density, markers) | `--collection`, `--tags`, `--links`, `--json` |
| `meninx search <query>` | Field-weighted BM25 or `--regex` search across docs or dated entries | `--collection`, `--tag`, `--entries`, `--since`, `--until`, `--regex`, `--limit`, `--json` |
| `meninx graph` | Export cross-collection knowledge graph | `--collection`, `--format <mermaid\|dot\|json>`, `--min-degree N` |
| `meninx new <collection> [target]` | Scaffold a new file from a Go `text/template` (`O_CREATE\|O_EXCL`) | `--dry-run`, `--json` |

### Git Pre-Commit Hook (`check --staged`)

`meninx check --staged` reads staged paths via `git diff --cached --name-only --diff-filter=ACMR`:

- Exits `0` cleanly when 0 vault files are staged.
- Indexes the full working-tree graph so cross-file links resolve accurately, then filters violations strictly to staged documents (mapping staged bundle assets like `posts/<slug>/og.webp` to their owning bundle).

---

## Configuration Precedence

`meninx` loads **one** configuration file using strict first-match precedence (never silently merging multiple files):

1. `--config <path>`
2. `$MENINX_CONFIG`
3. Repository-local (walking up to the nearest `.git` root):
   - `.config/meninx/config.yaml`
   - `.meninx.yaml`
   - `meninx.yaml`
4. `$XDG_CONFIG_HOME/meninx/config.yaml` (defaults to `~/.config/meninx/config.yaml`)
5. Built-in zero-config defaults (`.` as a single `tree` collection, `scope.mode: block` skipping `.git/**`, `.config/**`, `.cache/**`, `node_modules/**`, and dot-directories, built-in light/dark theme, port `1313`)

---

## Example Setups

### 1. Plain Folder (Zero-Config)

No YAML required. Point `meninx` at any folder of Markdown files:

```bash
meninx serve ./my-notes
meninx search "backpressure"
meninx stats --tags --links
```

### 2. Zettelkasten + Periodic Journal (`.config/meninx/config.yaml`)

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
  port: 1313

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
      frontmatter:
        required: ["title"]
      headings:
        required: ["## Queue"]
```

### 3. Hugo YAML Blog (Bundle Layout + Bring-Your-Own CSS)

Works natively with Hugo sites using YAML (`---`) frontmatter and page bundles (`posts/<slug>/index.md`), reusing the site's existing CSS without duplicating theme files:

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

### 4. Architecture Decision Records (ADRs) & Technical Docs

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

---

## Specification

See [docs/rfc-001-meninx.md](docs/rfc-001-meninx.md) for the complete architecture, rule semantics, CLI contract, and security guardrails.
