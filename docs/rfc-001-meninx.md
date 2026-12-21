# RFC-001: Meninx — Standalone Go Note-Management Binary

- **Status:** Implemented (`v0.1.0`) — amended by [RFC-002](rfc-002-meninx-build.md) for opt-in `meninx build` and `meninx serve --site`
- **Project Name:** `meninx` *(singular of meninges — the protective structural layer surrounding the cortex)*
- **Author:** Joe Lopes
- **Date:** 2026-12-21 *(revised from 2026-12-17)*
- **Target Language:** Go (`CGO_ENABLED=0`, static single binary)
- **Target Platforms:** Linux (including remote workstations over SSH) and macOS

---

## 1. Summary & Problem Statement

Plain-text Markdown knowledge bases typically fall into one of two failure modes:

1. **Fragmented ad-hoc tooling:** Text editors (`hx`, `nvim`) excel at writing and Git excels at history, but navigating by tags, running full-text/frontmatter search, auditing backlink density, validating structural rules, querying chronological logs, and visualizing clusters require cobbling together shell aliases, `rg` one-liners, and static-site-generator hacks.
2. **Bloated PKM platforms:** Tools like Obsidian and SilverBullet bundle browser/Electron editors, plugin ecosystems, and embedded scripting runtimes (JS, Space Lua). That extensibility invites users to tinker with dashboards and extensions instead of writing and reviewing notes.

In `cortex`, this tension shows up concretely in three places:

- **Code and toolchains living inside a data vault:** A Markdown vault should follow the Obsidian-vault principle—**only data and per-tool configuration live in the vault**, while every tool (`hx`, `hugo`, `git`, `meninx`) is installed externally (`~/.local/bin/`).
- **Private-workspace logic leaking into a public blog theme:** Previewing private `notes/`, `journal/`, and `career/` files through Hugo forces private templates and `O(N²)` Go-template backlink scans into a public theme.
- **Missing exploratory & structured-query workflows:** Simple local previews lack a hierarchical tag navigator (`<domain>` → `:<subtopic>`), full-text/tag/date search, filtering/sorting by backlinks or lint status, visual graph/stats charts, and deterministic JSON output for scripts and AI agents (especially over periodic `journal/` logs).

This RFC specifies **`meninx`**, a standalone, opinionated Go binary for Markdown vault management—configured via a single static YAML file (`.config/meninx/config.yaml` or `.meninx.yaml`), strictly non-extensible by design, 100% offline, strictly non-mutating on existing files, and ephemeral in its HTML workspace—so editors stay editors, Hugo stays a public static site compiler, and vaults stay pure data + config.

---

## 2. Positioning & Core Principles (Do / Don't)

`meninx` sits cleanly in the **vault-management layer** with explicit, minimal seams against surrounding tools:

```mermaid
flowchart LR
    HX["Editor (hx / nvim)<br/>Writes & edits Markdown"] -->|"Plain .md files"| VAULT[("Git Vault (cortex)<br/>Data + .config/&lt;tool&gt;/ only")]
    VAULT -->|"Read / Index / Lint / Serve RAM-only"| BIN["meninx (Go Binary in ~/.local/bin)<br/>Search · Rules · Entries · Graph · Ephemeral HTML"]
    VAULT -->|"posts/ + .config/hugo/ only"| HUGO["Hugo + Vigil<br/>Public Static Site Compiler"]
    HUGO -->|".cache/hugo-public/"| EDGE["Cloudflare Pages & External Edge Ops<br/>Deploy & Drift Check (.config/cloudflare/)"]
```

### Responsibility Contract (Do / Don't)

> [!NOTE]
> **Amendment ([RFC-002](rfc-002-meninx-build.md)):** `v0.2.0` amends the static-publishing rows below to introduce strictly opt-in, fixed-HTML static publishing (`meninx build`) and RAM-only public site preview (`meninx serve --site`) under the same 0-new-dependency, zero-plugin, zero-template-engine, read-only-vault contract.

| Dimension | **DO** (In Scope) | **DON'T** (Hard Non-Goals) |
| :--- | :--- | :--- |
| **Editing** | Work smoothly alongside external editors (`hx`, `nvim`) via `fsnotify` live-reload and navigate-to-changed. | Never provide an in-browser Markdown editor, WYSIWYG mode, auto-formatter, or automated link-rewriting `mv`. |
| **Extensibility** | Configure behavior via **one static YAML file** using a fixed catalog of typed primitives. | Never add plugins, themes-as-code, Lua/JS scripting, webhooks, or custom query/rule DSLs. |
| **HTML Rendering & Styling** | Render semantic HTML (`goldmark`, GFM, GitHub alerts, TOC, Chroma CSS classes, Mermaid, KaTeX) in an **ephemeral, in-memory** localhost server (`serve`). Ships a light, modern embedded default theme when `serve.stylesheets` is omitted; specifying `serve.stylesheets` disables the default theme and loads 0..N configured CSS files in order (reusing e.g. Vigil CSS, or `[]` for bare browser HTML). | Never write rendered HTML to disk (`build` / `render` static export is explicitly rejected) and never force an embedded theme to collide with user-provided stylesheets. |
| **Validation Scope** | Validate Markdown collections, frontmatter, links, dated entries (`entries`), and generic bundle file constraints (`assets` via `os.Stat` + extension). | Never build public websites, decode/resize images, invoke Hugo, or call Cloudflare/DNS/WAF APIs. |
| **Network & Privacy** | Operate **100% offline** with all frontend assets embedded (`//go:embed`) and loopback-only (`127.0.0.1`) HTTP binding. | Never phone home, load external CDNs/fonts at runtime, or maintain a proprietary/binary database on disk. |
| **Filesystem Writes** | Stay strictly read-only on existing files; allow opt-in exclusive-create `new <collection> [target]` scaffolding only (`O_CREATE\|O_EXCL`). | Never mutate, append to, reformat, or rewrite existing Markdown files or frontmatter. |

---

## 3. Repository Topology & Code-vs-Data Separation

The architecture enforces a hard boundary between **tool code** and **vault data + config**:

- **Tool Codebase (`~/Projects/meninx`):** Standalone Go module (`meninx`) compiled to `~/.local/bin/meninx` (`GOBIN`). Generic enough to manage any Markdown vault via a single YAML configuration file (or zero-config fallback). Once bootstrapped, this RFC moves into `~/Projects/meninx/docs/` alongside a generic public `README.md`.
- **Data Vault (`~/Documents/cortex`):** 100% code-free repository holding visible content collections (`inbox.md`, `journal/`, `notes/`, `posts/`, `career/`) and hidden per-tool configuration under `.config/` (`.config/meninx/`, `.config/hugo/`, `.config/cloudflare/`). See RFC-002 for the full vault topology, Vigil cleanup, and site/edge ops migration.

---

## 4. Configuration Precedence, Scope & Collection Model

### Config Discovery & Precedence Order

Following standard Unix / XDG / `hledger` conventions, `meninx` resolves **one** config file using strict first-match precedence (no silent multi-file merging, so global defaults never leak collections into an unrelated repo):

1. **CLI flag:** `--config <path>` (highest precedence; explicit per-invocation override).
2. **Environment variable:** `$MENINX_CONFIG` (mirrors `hledger`'s `$LEDGER_FILE` and `rg`'s `$RIPGREP_CONFIG_PATH` for scripts, CI, and `.zshenv`).
3. **Vault / repository-local config** (checked at vault root, or walking up to the nearest `.git` root):
   - `.config/meninx/config.yaml` (preferred repo-local XDG layout; keeps config and templates together).
   - `.meninx.yaml` or `meninx.yaml` (single-file convenience for smaller vaults).
4. **User-global XDG config:** `$XDG_CONFIG_HOME/meninx/config.yaml` (defaults to `~/.config/meninx/config.yaml`, matching `dotfiles` XDG conventions—useful as a fallback when browsing unconfigured folders).
5. **Built-in zero-config defaults:** Treat `.` as a single default collection with `scope.mode: block` skipping `.git/**`, `.config/**`, `.cache/**`, `node_modules/**`, and dot-directories; clean default light/dark theme; port `1313`.

Explicit per-setting CLI flags (such as `--port` or `--regex`) always override values from the loaded config file.

### Core Design Rules

- **YAML-only config & frontmatter:** Both config and Markdown frontmatter use YAML (`---`) via a single parser (`go.yaml.in/yaml/v3`). Hugo sites whose posts use YAML frontmatter (such as `cortex/posts/`) work natively out of the box; Hugo `+++` TOML frontmatter is an explicit non-goal to preserve the single-parser dependency budget.
- **Vault-root relative paths:** Paths declared inside `config.yaml` (`collections.*.path`, `collections.*.template`, `serve.stylesheets`) resolve relative to the vault root and use POSIX `/` separators internally (`filepath.ToSlash`).
- **Longest-path collection ownership:** When one collection's `path` lives inside another (e.g., `checkpoints` at `career/checkpoints` inside `career` at `career`), every file belongs to the collection with the longest matching `path` prefix. A `layout: flat` parent allows declared child-collection directories while still rejecting any undeclared subdirectory.
- **Mutually exclusive `scope` (`allow` vs. `block`):** File admission uses a single `scope` block with one `mode` enum (`allow` or `block`) and one `patterns` list—making conflicting allowlist/blocklist rules impossible by construction:
  - `mode: allow` (allowlist): process **only** paths matching `patterns` (ideal for structured vaults like `cortex`, so adding `docs/`, `README.md`, or `.config/` never requires updating a blocklist). Startup validation fails fast if any declared collection `path` falls outside `scope.patterns`.
  - `mode: block` (blocklist): process everything **except** paths matching `patterns` (ideal for loose single-folder vaults).
  - `.git/**` is always excluded internally regardless of mode.
- **Permissive parsing, strict opt-in linting:** By default, the parser resolves standard Markdown links, relative `../` paths, and `[[wikilinks]]` cleanly across collections (so Obsidian/`zk`/GitHub vaults work out of the box), and parses both inline (`[a, b]`) and block (`- a`) YAML tag lists. Stricter link rules (`style: "markdown_only"`, `allow_parent_traversal: false`) and inline body `#hashtags` (`tags.inline_hashtags: true`) are opt-in configuration choices.
- **Clear top-level separation (`scope`, `tags`, `serve`, `collections`):** Taxonomy settings (`tags.delimiter`, `tags.inline_hashtags`) stay top-level because CLI verbs (`stats`, `list`, `search`) rely on them, while `serve:` owns HTTP server and HTML rendering settings (`port`, `stylesheets`, `allow_unsafe_html`).

### Reference Configuration (`.config/meninx/config.yaml` Mapped to `cortex`)

```yaml
version: 1

scope:
  mode: allow                                   # "allow" (only listed paths) | "block" (everything except listed paths)
  patterns:
    - "notes/**"
    - "posts/**"
    - "journal/**"
    - "career/**"
    - "inbox.md"

tags:
  delimiter: ":"                                # Groups <domain>:<subtopic> across CLI and serve (use "/" for Obsidian-style)
  inline_hashtags: false                        # Frontmatter YAML tags only by default; set true to also index body #tags

serve:
  port: 1313
  stylesheets:                                  # Omit for built-in light modern theme; [] for bare HTML; list paths to replace theme
    - ".config/hugo/themes/vigil/static/styles/vigil.css"
  allow_unsafe_html: false                      # Can be overridden per collection (e.g., career tables using <br>)

collections:
  notes:
    path: "notes"
    layout: "flat"                              # Zero undeclared subdirectories allowed; ignores non-.md files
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
        pattern: "^(detection|engineering|dfir|logging|hardening|intel|deception|ai|career|random):[a-z0-9]+(-[a-z0-9]+)*$"
        workflow_tags: ["status:draft"]
        min: 1                                  # Excludes workflow_tags automatically
        max: 3
      word_count:
        min: 64
        max: 512
        target_max: 256
        exclude_sections: ["## Sources"]
      headings:
        required: ["## Sources"]
        forbidden: ["## Related"]
      links:
        style: "markdown_only"                  # Opt-in lint: bans [[wikilinks]] outside code spans/blocks
        allow_parent_traversal: false           # Opt-in lint: bans ../ traversal
        allow_self: false
        require_md_target: true
        allowed_targets: ["notes", "posts"]
      orphans:
        warn: true
        exempt_tags: ["random:*"]

  posts:
    path: "posts"
    layout: "bundle"                            # Expects <slug>/<index_file> + optional sibling assets
    index_file: "index.md"
    url_prefix: "/log/"                         # Resolves internal /log/<slug>/ permalinks to posts/<slug>/index.md
    allow_auxiliary_md_pattern: "^_.*\\.md$"    # Permits _notes.md; bans unprefixed extra .md and .qmd files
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
        allowed_values: ["detection", "engineering", "dfir", "logging", "hardening", "intel", "deception", "ai", "career", "random"]
        min: 1
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        allowed_targets: ["posts"]              # Public isolation: never link to private collections
        ignore_prefixes: ["/decks/"]            # Static non-vault site routes outside collections
      assets:
        match_extensions: [".webp", ".jpg", ".jpeg", ".png", ".gif", ".svg", ".ico"]
        required: ["og.webp"]
        allowed_extensions: [".webp"]
        max_bytes: 307200                       # 300 KB
        max_name_length: 70
        draft_skip: ["required", "allowed_extensions"]  # Drafts still enforce max_bytes & max_name_length

  journal:
    path: "journal"
    layout: "flat"                              # Flat YYYY-MM.md monthly files
    template: ".config/meninx/templates/journal.md"
    default_slug: "date:2006-01"                # Go time.Format layout (`meninx new journal` -> current YYYY-MM)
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
        require_period_match: true              # Entry YYYY-MM must match file slug/period
        order: "asc"                            # Chronological append (non-decreasing dates)
        subheadings_min_level: 3                # Reserve H2 strictly for entry boundaries
        inline_tags_prefix: "tags:"             # Optional comma-separated freeform line immediately under H2
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        require_md_target: true
        allowed_targets: ["notes", "posts", "journal"]
      orphans:
        warn: false
      markers:
        track: ["\\[(NOTE|TODO|VERIFY)(?::[^\\]]*)?\\]"]

  career:
    path: "career"
    layout: "flat"                              # Child collection `checkpoints` permitted; other subdirs/stray files rejected
    strict_overrides: true                      # Every file in career/ must match one of the declared overrides
    required_files: ["master-cv.md", "plan.md", "transitions.md"]
    allow_unsafe_html: true                     # Allows <br> inside Markdown tables (e.g. career/plan.md)
    rules:
      frontmatter:
        required: ["title", "description", "updated"]
      tags:
        workflow_tags: ["status:draft"]
      headings:
        forbidden_patterns: ["(?i)^##\\s+Provisional Review Appendix\\b"]
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        require_md_target: true
        allowed_targets: ["career", "checkpoints", "posts", "notes", "journal"]
      markers:
        track: ["\\[VERIFY:[^\\]]*\\]"]
    overrides:
      - match: "master-cv.md"
        rules:
          headings:
            required: ["## Header", "## Professional Summary", "## Professional Experience", "## Education", "## Certifications", "## Key Skills"]
      - match: "plan.md"
        rules:
          headings:
            required: ["## 1. Compass & Operating Stance", "## 2. Path Architecture & Decision Filters", "## 3. Execution Phases", "## 4. Serial Curriculum", "## 5. Quarterly Redraw Protocol"]
      - match: "transitions.md"
        rules:
          headings:
            required_patterns: ["^## 20\\d{2} — "]

  checkpoints:
    path: "career/checkpoints"
    layout: "flat"                              # Zero subdirs; rejects any non-matching filename
    strict_overrides: true
    allow_unsafe_html: true
    rules:
      slug:
        pattern: "^(20\\d{2})(?:-Q([1-4]))?$"
      frontmatter:
        required: ["title", "period", "year", "role"]
        match_slug: "period"
        match_slug_groups:
          year: 1
      tags:
        workflow_tags: ["status:draft"]
      headings:
        forbidden_patterns: ["(?i)^##\\s+Provisional Review Appendix\\b"]
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        require_md_target: true
        allowed_targets: ["career", "checkpoints", "posts", "notes", "journal"]
      markers:
        track: ["\\[VERIFY:[^\\]]*\\]"]
    overrides:
      - match: "20[0-9][0-9]-Q[1-4].md"
        template: ".config/meninx/templates/checkpoint-quarterly.md"
        rules:
          frontmatter:
            required: ["title", "period", "year", "quarter", "role"]
            match_slug_groups:
              year: 1
              quarter: 2
          headings:
            required:
              - "## 1. Quarter Objectives & Big Rocks"
              - "## 2. Quarterly Synthesis (STAR Checkpoint)"
              - "### Track 1: Security Engineering & Architecture"
              - "### Track 2: Scaled Artifacts & Public Voice"
              - "### Track 3: Technical Leadership & Influence"
              - "### Track 4: Capability Mastery & Plan Milestones"
              - "## 3. Quarterly Executive Assessment"
      - match: "20[0-9][0-9].md"
        template: ".config/meninx/templates/checkpoint-annual.md"
        rules:
          headings:
            required: ["## 1. Year in Review", "## 2. Personal Reflection", "## 3. Looking Forward"]

  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"              # Surfaces pending bullet count in `stats`
    rules:
      frontmatter:
        required: ["title", "description"]
      headings:
        required: ["## Queue"]
```

---

## 5. Declarative Rule Engine Catalog & Exact Semantics

The rule engine provides a **closed, typed catalog** of built-in validators. No scripting, no custom AST hooks, no arbitrary shell exec inside rules.

| Rule Primitive | Exact Semantics |
| :--- | :--- |
| **`layout`** | `flat` (zero undeclared subdirs; ignores non-`.md` files unless `strict_overrides` applies to `.md` files), `bundle` (`<slug>/<index_file>`, default `index.md`; rejects loose root `.md` files and subdirs without `<index_file>`, honors `allow_auxiliary_md_pattern` and `forbidden_extensions`), `tree` (arbitrary nesting, optional `max_depth`), or `single_file`. |
| **`required_files` & `strict_overrides`** | `required_files` asserts exact relative files exist inside the collection. `strict_overrides: true` fails if any Markdown file in the collection does not match at least one `overrides[].match` glob (closing silent bypasses on stray or mistyped files). |
| **`overrides`** | Ordered list of `{ match: "<glob-relative-to-collection>", template?: "<path>", rules?: {...} }`. Matching overrides extend/tighten the collection's base rules and select file-specific templates for `new`. |
| **`slug`** | Regex validation and `max_length` on filename stem (or bundle directory name). Capture groups are exposed to `frontmatter.match_slug_groups`. |
| **`ignore` & `frontmatter.ignore_field`** | Declarative rule suppression validated against the closed rule catalog (`assets`, `entries`, `forbidden_extensions`, `frontmatter`, `headings`, `layout`, `links`, `orphans`, `required_files`, `slug`, `strict_overrides`, `tags`, `word_count`, or `"*"`). Configured per collection (`rules.ignore`), per folder/file glob (`overrides[].rules.ignore`), or optionally per document via `frontmatter.ignore_field` (unknown frontmatter rule names fail `check`). |
| **`frontmatter`** | Parses YAML (`---`) via `yaml.v3`. Coerces YAML scalars cleanly for checks (`int` → decimal string, `time.Time` → `YYYY-MM-DD`, `bool` → `"true"`/`"false"`, trimmed non-empty required). Supports `required`, `max_length`, `equals` (exact scalar equality, e.g., `image == "og.webp"`), `match_slug` (`field == slug`; fails cleanly when absent), `match_slug_groups` (`field == regex group N`; fails cleanly even when frontmatter is absent), `draft_field` (accepts YAML `bool` `true` or case-insensitive `"true"`/`"yes"`/`"1"`), and opt-in `ignore_field`. |
| **`tags`** | Parses inline (`[a, b]`) and block (`- a`) YAML tag lists (plus optional body `#hashtags` when `tags.inline_hashtags: true`). Validates against `pattern` or `allowed_values`, exempts `workflow_tags` from `min`/`max` counts and `stats --tags` breakdowns, and recognizes `status:draft` (or configured `workflow_tags`) for `--draft` filtering. |
| **`word_count`** | Computes prose words via whitespace tokenization (`strings.Fields`) after stripping frontmatter and any section listed in `exclude_sections` (stripping from the matched heading line until the next heading of equal/higher level or EOF). Violations of `min`/`max` fail `check` (exit `1`); exceeding `target_max` emits an advisory warning (exit `0`, included in `--json` `warnings` and UI metadata). |
| **`headings`** | Extracted via Goldmark AST (never matching `#` comments inside fenced code blocks). Supports exact `required`, regex `required_patterns`, exact `forbidden`, and regex `forbidden_patterns` (Go RE2 syntax including `(?i)`). |
| **`entries`** | Splits periodic files on H2 headings matching `heading_pattern`. When `subheadings_min_level` is omitted, any non-entry H2 cleanly closes the currently open dated entry (supporting mixed topic + dated H2 logs); setting `subheadings_min_level: 3` rejects non-entry H2 headings. Optionally validates real calendar dates (`time.Parse("2006-01-02", ...)`), enforces entry `YYYY-MM == file period` regardless of `validate_calendar_date`, enforces non-decreasing (`asc`) or non-increasing (`desc`) date order, parses an optional freeform comma-separated `inline_tags_prefix` line immediately following the H2, and honors `tags.inline_hashtags` and `links.ignore_prefixes`. |
| **`links`** | Parsed strictly from **Goldmark AST** `ast.Link` nodes (never `ast.Image`, never fenced code blocks, never inline code spans, and never mistaking Markdown `[[1](/url)]` footnote links for wikilinks). Ignores external schemes (`http://`, `https://`, `mailto:`) and pure `#anchor` links; strips `<...>` and `#fragment`. By default resolves sibling links, relative `../`, vault-root `/path`, collection `url_prefix` (e.g., `/log/<slug>/`), and `[[wikilinks]]`. Opt-in lint rules enforce `style: "markdown_only"`, `allow_parent_traversal: false`, `allow_self: false` (default `false`), `require_md_target: true`, `allowed_targets`, and `ignore_prefixes`. Graph edges deduplicate multiple links between the same pair of documents and exclude self-links. |
| **`assets`** | Generic bundle companion-file validator using pure stdlib (`os.Stat` + `filepath.Ext`). Restricts checks to files matching `match_extensions` (leaving `_*.md` untouched), enforces `required` filenames, `allowed_extensions`, `max_bytes`, and `max_name_length`. `draft_skip` lists the exact sub-checks waived when a document is a draft (e.g., `["required", "allowed_extensions"]`, while still enforcing `max_bytes` and `max_name_length`). |
| **`orphans`** | Zero-inbound and zero-outbound detection across the resolved cross-collection graph. **Defaults to `warn: false`** unless explicitly set `true` on a collection; supports `exempt_tags` globs (e.g., `random:*`). Documents excluded via `rules.ignore: ["orphans"]` or `exempt_tags` are omitted from orphan counts, badges, and `--orphan` filters everywhere while remaining distinguishable via raw `isolated` (`degree == 0`) topology in graph outputs. |
| **`markers`** | Regex tracking for open work markers (e.g., `[VERIFY: ...]`, `[NOTE]`, `[TODO]`) across document bodies (excluding code blocks), surfaced in `stats`, `list`, `--entries --json`, and the HTML Explorer. |

**Explicitly excluded from the rule engine:** Static site builds, Hugo build-output isolation checks, `.config/hugo/static/images/*` checks, `.config/cloudflare/cloudflare.json` checks, image pixel decoding/resizing, and Cloudflare API reconciliation. Those stay in the site build and external edge pipelines (RFC-002).

---

## 6. CLI Contract, Scaffolding & Machine Output

Every read/query verb supports `--json` for deterministic consumption by shell pipelines and AI agents, plus `--config <path>` and `-c / --collection <name>`.

| Command | Purpose | Key Flags |
| :--- | :--- | :--- |
| **`serve [file\|dir]`** | Start ephemeral in-memory HTML workspace on `127.0.0.1` with live-reload | `--port 1313`, `--open`, `--dry-run` |
| **`search <query>`** | Ranked full-text, title, slug, frontmatter, tag, and entry search across collections | `--tag`, `--collection`, `--entries`, `--since`, `--until`, `--regex`, `--limit`, `--json` |
| **`list`** | Filterable, sortable document (or entry) inventory with graph & rule metadata | `--collection`, `--entries`, `--since`, `--until`, `--tag`, `--draft`, `--orphan`, `--has-errors`, `--has-warnings`, `--has-markers`, `--min-links`, `--max-links`, `--limit`, `--sort <inbound\|outbound\|links\|words\|modified\|date\|title>`, `--json` |
| **`stats`** | Quantitative vault dashboard (counts, entries, queue items, drafts, orphans, tags, link density, insights, markers) | `--collection`, `--tags`, `--links`, `--insights`, `--json` |
| **`check`** | Run declarative collection rules; exit `0` (clean) or `1` (violations) | `--collection`, `--staged` (Git pre-commit), `--json` |
| **`graph`** | Export resolved cross-collection knowledge graph or connected clusters | `--collection`, `--format <mermaid\|dot\|json>`, `--min-degree N` |
| **`inspect <path\|slug>`** | Deep single-document inspection (frontmatter, metadata, bounds, headings, inbound/outbound/unresolved links, diagnostics, bundle assets) | `--json` |
| **`config`** | Introspect active vault configuration, scope, serve settings, collections, rules, and templates | `--collection`, `--json` |
| **`new <collection> [target]`** | Scaffold a new file from the collection (or matching override) Go `text/template` (`O_CREATE\|O_EXCL`) | `--dry-run` *(omitting `[target]` expands `default_slug`, e.g., `date:2006-01`)* |

### Deterministic Sorting, `--staged` & `new` Semantics

- **Deterministic tie-breakers:** `stats --tags` sorts by `(-count, tag_asc)` and excludes `workflow_tags`; `stats --links` and `list --sort links` sort by `(-total_links, path_asc)`.
- **`check --staged` semantics:**
  1. Reads staged paths via `git diff --cached --name-only --diff-filter=ACMR`.
  2. If **0 vault files are staged**, exits `0` cleanly (no spurious full-vault check on unrelated commits).
  3. Always indexes the **full working-tree vault graph** so cross-file link targets and backlinks resolve accurately, filters reported violations strictly to staged documents (mapping any staged bundle asset such as `posts/<slug>/og.webp` to its owning bundle `posts/<slug>/index.md`), and deduplicates staged bundle assets when counting `checked_files`.
- **`new <collection> [target]` contract:**
  1. Strips optional trailing `.md` from `[target]`; if `[target]` is omitted, expands `default_slug` (e.g., `date:2006-01` → current `YYYY-MM`). Exits `2` on unknown collection names (consistent with `-c <unknown>` across all query verbs).
  2. Validates `[target]` against the collection's `rules.slug`, `strict_overrides`, and `layout: tree` `max_depth` before touching disk.
  3. Selects the template from the first matching `overrides[].template` (e.g., `2027-Q1.md` → `checkpoint-quarterly.md`; `2027.md` → `checkpoint-annual.md`), falling back to `collection.template`.
  4. For `layout: bundle`, creates `<path>/<slug>/<index_file>` and fails if `<path>/<slug>/` already exists. Always opens the target file with `O_CREATE|O_EXCL`.
  5. Renders via Go `text/template` with deterministic, **target-derived** variables (so `meninx new checkpoints 2027-Q1` run in Dec 2026 populates `2027`, `1`, `2028`, not `2026`):
     - `{{.Slug}}`: normalized target slug
     - `{{.Title}}`: title-cased from slug, auto-truncated to `frontmatter.max_length.title` when configured
     - `{{.Collection}}`: collection name
     - `{{.Date}}`: current local ISO date (`YYYY-MM-DD`)
     - `{{.Period}}`: target slug when date/period-shaped (e.g., `2027-01`, `2027-Q1`, `2027`), else current `YYYY-MM`
     - `{{.Year}}`, `{{.NextYear}}`, `{{.Month}}`, `{{.Quarter}}`: extracted from target when matching `YYYY[-MM|-QN]`, else current date
     - `{{.TargetWindow}}`: convenience hint for quarterly slugs (`~Mar 10-15 (EOQ - 2..3w)`, `~Jun 10-15`, `~Sep 10-15`, `~Dec 5-10 (before YYYY Annual review)`)

### Machine-Friendly Entry Output (`--entries --json`)

When `--entries` is passed on a collection configured with `entries` (such as `journal`), `list` and `search` emit one deterministic JSON object per dated H2 section:

```json
{
  "collection": "journal",
  "file": "journal/2026-12.md",
  "date": "2026-12-16",
  "title": "Podman nftables bridge check",
  "tags": ["hardening:containers", "lab-node"],
  "markers": ["[NOTE]"],
  "links": ["/notes/ebpf-enables-kernel-monitoring-without-modules.md"],
  "body": "Verified UID-scoped OUTPUT drop..."
}
```

### Non-Mutation Guarantee

- `serve`, `search`, `list`, `stats`, `check`, `graph`, `inspect`, and `config` open vault files **read-only**.
- `new` uses exclusive create (`O_CREATE|O_EXCL`) and refuses to overwrite or append to any existing file. For periodic journals, `meninx new journal` creates `journal/YYYY-MM.md` once per month; adding new `## YYYY-MM-DD` entries happens in the external editor (`hx`) or a user-owned shell helper outside `meninx`.

---

## 7. Ephemeral, 100% Offline HTML Workspace (`serve`)

Running `serve` indexes the vault in RAM, binds strictly to `127.0.0.1`, and serves a multi-view HTML workspace directly from memory. Stopping the process discards all rendered HTML—**zero generated HTML ever touches disk**.

### Why Ephemeral-Only

1. **Zero Markdown-vs-HTML drift:** Git-tracked Markdown remains the sole artifact on disk.
2. **Zero accidental leakage:** Private notes, journals, and career records never exist as HTML files on disk that could be committed or swept into a public deploy.
3. **Works identically everywhere:** Accessible locally on macOS (`http://127.0.0.1:1313`) and on remote Linux workstations over standard SSH port forwarding (`ssh -L 1313:127.0.0.1:1313`).

### Routing & Target Resolution (`serve [file|dir]`)

- No argument → opens `/`.
- Collection directory (`meninx serve notes/` or `meninx serve career/checkpoints`) → opens `/c/<collection>`.
- Bundle directory (`meninx serve posts/my-post`) or any document file (`notes/foo.md`, `career/checkpoints/2026-Q3.md`, `inbox.md`) → opens `/doc/<collection>/<rel-slug>` (preserving nested path segments for `tree` collections, e.g., `/doc/career/plan`).

### Core Views

1. **Homepage Command Center (`/` via `meninx` brand link):**
   - Settled interactive Knowledge Graph directly beneath the topbar (component-aware Fruchterman-Reingold layout, 2D shelf packing, auto-fit viewport, pan/zoom/fit, multi-select collection filter pills with stable color dots, hub labels, hover neighborhood focus, opt-in `Show isolated (N)`), followed by the Insights grid starting with a **Summary** widget (docs, connected ratio, tracked orphans, edges, avg links, total/median/avg words, clickable queue/diagnostic jumps) alongside Top Connected Hubs, Needs Attention, Tag Domains / Top Tags, Word Count & Outliers, Link Density, Collections Overview, and Activity Timeline.
   - Optional pinned collections via `serve.home_collections` rendered inline below a divider with full Markdown, Mermaid, and KaTeX rendering and omitted from the top menu bar. Legacy `/charts` and `/charts?c=<col>` redirect cleanly to `/` and `/c/<col>`.
2. **All-Vault Explorer (`/all`) & Collection Views (`/c/<collection>`):**
   - Centered `1200px` topbar shows `All` plus every declared collection in YAML order (excluding collections pinned via `serve.home_collections`), with zero competing stat banner beneath it.
   - Collection views (`/c/<collection>`) display a collapsible 2-column framed **Collection Overview** (compact settled Knowledge Graph + tabbed `Hubs` / `Attention` / `Tags` / `Words` insights, automatically omitted when a collection has zero edges), followed by the document list (or entry timeline) with facet/sort controls (plus `since` / `until` date-filter inputs on collections with `entries` enabled) on the left and a sticky right sidebar containing the scoped **Summary** widget above the collapsible hierarchical tag tree.
3. **Global & Collection-Scoped Instant Search (`/` or `Cmd+K` from any view):**
   - Queries the in-memory index (`/api/search`) across full body text, title, slug, frontmatter (`description` and string scalars), entry headings, tags (`tag:detection:rules`), collection (`in:journal` or the `"In <collection>"` toggle on collection views), and date bounds (`since:2026-10-01`), with optional regex toggle and XSS-safe DOM `<mark>` term highlighting on snippets.
4. **Document Reader (`/doc/<collection>/<rel-slug>`):**
   - Rendered via `goldmark` with GFM (tables, task lists, footnotes), Typographer smart punctuation, GitHub alerts (`> [!NOTE]`/`[!TIP]`/`[!IMPORTANT]`/`[!WARNING]`/`[!CAUTION]`), heading anchors, and **direct `chroma/v2` highlighting with `html.WithClasses(true)`** (emitting `.chroma` classes compatible with `vigil.css` light/dark syntax highlighting).
   - Left sticky scroll-spy Table of Contents rail (doubling as a chronological date-jump rail for `journal/YYYY-MM.md`), capped at H2–H3 with collapsible subsections on long documents, respecting `toc: false`, and collapsing cleanly when a document has no headings.
   - Mermaid diagrams and LaTeX math rendered client-side from **embedded** assets. Math passthrough enables **`$$...$$`**, **`\[...\]`**, and **`\(...\)`** while keeping single **`$...$`** strictly **disabled** (preventing false math rendering on currency like `$50/month`).
   - Respects `allow_unsafe_html` (default `false`; overridable per collection, e.g., `true` on `career` for `<br>` in tables).
   - Local bundle images (e.g., `posts/<slug>/chart.webp`, frontmatter `image: "og.webp"`) served read-only relative to the document path with strict vault confinement (surfacing verified local cover images as reader hero `<figure>` banners and Explorer `16:9` thumbnails without broken placeholders).
   - Editorial header (`<h1>` title, italic description, clickable tags, labeled metadata bar with collection, date, words/bounds, `▼in ▲out`, status, markers, and file path, optional hero `<figure>`, and inline lint diagnostics) + clickable inbound/outbound backlinks footer.

### Live-Reload & Editor Loop

- `fsnotify` watches configured collection roots and configured `serve.stylesheets` (debounced ~100ms), performs a concurrent full reload across `GOMAXPROCS` workers (atomically swapping the in-memory vault, graph, rule, search, and entry snapshot), and pushes an event over Server-Sent Events (`/events`).
- Saving a buffer in `hx` (`:w`) automatically updates the open view—or navigates directly to the saved file when auto-follow mode is toggled on.

### Offline Bundling, Default Theme & Bring-Your-Own CSS (`serve.stylesheets`)

- **Zero external requests:** HTML templates, minimal structural layout CSS, light default theme CSS, vanilla JS, Mermaid bundle, KaTeX bundle + fonts, and lightweight chart/graph code are compiled into the binary via `//go:embed`.
- **Clean, light modern default theme (zero-config friendly):** When `serve.stylesheets` is **omitted**, `meninx serve` loads a minimal (~100-line) classless default theme using system fonts, readable `72ch` measure, crisp hairline borders, clean tables/code blocks, and automatic light/dark adaptation (`prefers-color-scheme` + `html[data-theme="dark"]`).
- **Full stylesheet replacement (`serve.stylesheets`):**
  - Setting `serve.stylesheets` to one or more vault-relative CSS paths **disables the embedded default theme completely** (keeping only minimal scoped structural shell layout on `.meninx-shell`) and serves the listed CSS files read-only in declared order (`/assets/css/<n>.css`, path-confined to the vault root and watched by `fsnotify`). Relative font files (`.woff2`, `.woff`, `.ttf`, `.otf`) placed beneath a configured stylesheet's directory are served offline at `/assets/css/<relpath>` with strict `EvalSymlinks` confinement to that stylesheet directory; `.meninx-*` shell primitives expose optional `--mx-bg`, `--mx-font-ui`, `--mx-font-mono`, `--mx-measure`, `--mx-err`, and `--mx-warn` hooks, and client-side Mermaid rendering honors optional `--mermaid-*` CSS custom properties via Mermaid's `base` `themeVariables` (falling back cleanly when unset).
  - Setting `serve.stylesheets: []` disables the default theme without loading external CSS, yielding bare browser-default semantic HTML.
  - In `cortex`, pointing directly at `.config/hugo/themes/vigil/static/styles/vigil.css` reuses Vigil's typography, colors, callouts, `.chroma` classes, and `html[data-theme="dark"]` mode with zero duplicated CSS files.
- **Shell isolation note:** Structural layout rules attach to a dedicated wrapper element (`.meninx-shell`) rather than `body` so stylesheets like `vigil.css` (which style `body` directly as a flex column) coexist cleanly without layout clashes.

---

## 8. Go Architecture, Search Model & Dependency Budget

### Proposed Package Layout (`~/Projects/meninx`)

```text
meninx/
├── cmd/meninx/main.go          # CLI entrypoint & flag dispatch
├── internal/
│   ├── config/                 # Precedence loader (--config > $MENINX_CONFIG > repo > XDG), validation & defaults
│   ├── vault/                  # Scope filter (allow|block), longest-path collection owner, frontmatter, entry & asset loader
│   ├── graph/                  # Cross-collection AST link resolver, url_prefix, backlinks, orphans, clusters
│   ├── rules/                  # Closed declarative rule engine (incl. overrides, entries & assets) & violation types
│   ├── insights/               # Pure shared vault analytics (hubs, orphans, weak links, histograms, domains)
│   ├── search/                 # In-memory field-weighted BM25 + optional regex matcher
│   ├── render/                 # Goldmark pipeline (GFM, alerts, math passthrough, TOC, Chroma CSS classes)
│   ├── gitmeta/                # Optional read-only git log stats & --staged file list
│   ├── scaffold/               # Exclusive-create `new` template rendering (O_CREATE|O_EXCL, target-derived vars)
│   └── server/                 # Loopback HTTP server, JSON APIs, user CSS & local image serving, fsnotify & SSE
├── web/                        # //go:embed semantic templates, light default theme CSS, shell layout CSS, JS, Mermaid/KaTeX
├── docs/                       # RFCs and architecture notes
├── go.mod
└── Makefile
```

### Search Ranking Model (v1)

- **Default mode:** Zero-dependency in-memory **field-weighted BM25** with deterministic boosts (`title > tags > slug > frontmatter > headings/entry_title > body`), indexing frontmatter `description` and string frontmatter scalars and tokenizing cleanly for prose and kebab-case slugs.
- **Exact/pattern mode (`--regex`):** Deterministic Go `regexp` scan across the same indexed fields for identifiers, error codes, or literal strings.

### Dependency Budget (Minimalist by Contract — 4 Direct Go Modules)

Mechanically enforced by `arch_test.go`: Go standard library plus exactly **4** direct Go modules (`goldmark`, `chroma/v2`, `go.yaml.in/yaml/v3`, `fsnotify`).

| Concern | Implementation | Notes |
| :--- | :--- | :--- |
| HTTP server, routing, SSE, templates, asset embedding, JSON, regex, `**` globs, flags, exec, asset `os.Stat` | **Go Standard Library** (`net/http`, `html/template`, `text/template`, `embed`, `encoding/json`, `path`, `regexp`, `flag`, `os/exec`) | Zero web frameworks (`gin`/`fiber`/`echo` prohibited); linear DP `**` glob matcher built on stdlib `path.Match`. |
| Markdown → HTML + TOC + syntax highlighting | `github.com/yuin/goldmark` + `github.com/alecthomas/chroma/v2` | Matches Hugo's exact Markdown parser and `.chroma` class highlighting via direct Goldmark `NodeRenderer`. |
| Config & Frontmatter parsing | `go.yaml.in/yaml/v3` | Single actively maintained YAML parser shared by config and frontmatter. |
| File watching | `github.com/fsnotify/fsnotify` | Cross-platform Linux (`inotify`) and macOS (`kqueue`/`FSEvents`). |

### Performance & Binary Targets

- **Cold full index + rule check (1,000 documents):** `< 50ms`.
- **Live-reload full re-index (`fsnotify`):** concurrent full reload across `GOMAXPROCS` workers on ~100ms debounce with atomic snapshot swap.
- **Binary size:** ~18 MB stripped static binary (`CGO_ENABLED=0`, `-ldflags="-s -w"`), including vendored Mermaid 13 + KaTeX 0.19 (`//go:embed`) and Chroma v2 syntax highlighters.
- **Cross-compilation & install:** `CGO_ENABLED=0 GOOS={linux,darwin} GOARCH={amd64,arm64} go build`, installed locally via `go install` into `~/.local/bin/meninx` (`GOBIN`).

---

## 9. Security & Privacy Guardrails

1. **Loopback-only by default:** `serve` binds strictly to `127.0.0.1`. Exposing on `0.0.0.0` is discouraged and requires an explicit opt-in flag.
2. **Read-only HTTP surface:** The server exposes `GET`/`HEAD` routes and an SSE stream only—zero `POST`/`PUT`/`DELETE` endpoints that touch disk, eliminating localhost CSRF write risk.
3. **Strict Content-Security-Policy:** `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self';` — enforces the 100% offline guarantee at the browser level.
4. **Path confinement:** Every document, stylesheet, and local-image request canonicalizes paths (`filepath.EvalSymlinks`) and rejects symlinks or traversals resolving outside the vault root.
5. **Local trust boundary:** Raw HTML in Markdown is disabled in Goldmark by default (`allow_unsafe_html: false`); enabling it globally under `serve:` or per collection must be explicit in YAML.

---

## 10. Phased Delivery

### Phase 0 — Bootstrap & Schema Freeze (`~/Projects/meninx`)
- Initialize standalone Go module under `~/Projects/meninx`.
- Lock config precedence loader, `scope` (`allow`/`block`), longest-path collection ownership, `vault` parser, `entries` splitter, `assets` checker, AST `graph` resolver, and `goldmark` rendering tests against synthetic fixtures.

### Phase 1 — CLI Parity (`check`, `list`, `stats`, `search`, `graph`, `new`)
- Implement the full CLI with `--json`, `--entries`, `--since`/`--until`, `--regex`, and `--staged` pre-commit mode.
- Validate directly against the restructured vault at `~/Documents/cortex/.config/meninx/config.yaml`: `meninx check` must pass with **0 errors and 0 false positives** across all `notes/`, `posts/`, `journal/`, `career/`, `career/checkpoints/`, and `inbox.md`.

### Phase 2 — Ephemeral Offline HTML Workspace (`serve`)
- Build embedded semantic web UI (`web/`) with light modern default theme + full replacement via `serve.stylesheets` (tested both zero-config and directly against `.config/hugo/themes/vigil/static/styles/vigil.css`), `fsnotify` SSE reload, Explorer + hierarchical Tag Navigator + Journal timeline, `Cmd+K` BM25/regex search, Reader (TOC, Chroma classes, Mermaid, KaTeX, backlinks), and Charts/Graph view.
- Verify identically on macOS native browser and remote Linux workstation over SSH port forwarding (`-L 1313:127.0.0.1:1313`).

### Phase 3 — Release & `cortex` Commit (RFC-002)
- Install `~/.local/bin/meninx` (`go install`) and tag a pinned GitHub release for CI workflows (`ci.yml`, `cd.yml`).
- Relocate Cloudflare `edge.py` outside `cortex` per RFC-002 §4, verify `drift.yml`, and commit the restructured `cortex` vault.
- Copy this RFC into `~/Projects/meninx/docs/rfc-001-meninx.md` and publish a generic `README.md` (plain-folder, Zettelkasten, Hugo-blog, and ADR/docs examples).

---

## 11. Resolved Decisions

1. **Remaining Site & Cloudflare Ops (`edge.py` & Hugo `build`):** Resolved in RFC-002. `cortex` becomes 100% code-free: `meninx`'s generic `assets` rule absorbs `posts/` `.webp` validation, Hugo build + shell isolation/static-image/JSON checks run in CI, and `edge.py` moves outside `cortex` (external tool / reusable CI workflow reading `.config/cloudflare/cloudflare.json`).
2. **HTML Styling Contract:** Resolved in Section 7. Ships a light, clean, modern default theme when `serve.stylesheets` is omitted; configuring `serve.stylesheets` disables the default theme completely and loads 0..N vault CSS files in order (`[]` for bare HTML, or Vigil CSS directly with zero duplication).
3. **Config Precedence, Scope & Reusability:** Resolved in Sections 4–6. Strict 5-tier first-match precedence (`--config` > `$MENINX_CONFIG` > repo `.config/meninx/config.yaml` / `.meninx.yaml` > `$XDG_CONFIG_HOME/meninx/config.yaml` > zero-config defaults); mutually exclusive `scope` (`mode: allow | block` + `patterns`); YAML-only frontmatter; permissive AST link parsing with opt-in strict lint rules; longest-path child collections + `overrides` + `strict_overrides`; Go `time.Format` `default_slug` and target-derived `text/template` variables.
4. **Search Ranking Model (v1):** Resolved in Section 8 (zero-dependency in-memory field-weighted BM25 + `--regex` flag).
5. **Journal Non-Mutation Contract:** Resolved in Section 6 (`meninx new journal [YYYY-MM]` creates the monthly file via `O_CREATE|O_EXCL` only; appending dated `## YYYY-MM-DD` entries happens in the external editor or a user shell helper).
