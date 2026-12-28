# Configuration & Rule Reference

Meninx is configured through **one static YAML file** using a closed, strictly typed schema. Unknown fields are rejected (`KnownFields(true)`), and invalid UTF-8 or non-mapping YAML returns a typed `*config.Error` (exit code `2`).

---

## Configuration Precedence

`meninx` loads **one** configuration file using strict first-match precedence — it never silently merges unrelated config files across directories:

1. `--config <path>` (CLI flag; cortex root is the current working directory).
2. `$MENINX_CONFIG` (environment variable; cortex root is the current working directory).
3. **Repository-local** (walking upward from the current directory to the nearest `.git` root inclusive; if no `.git` exists, checks the current directory only). In each directory, checks in order:
   1. `.config/meninx/config.yaml`
   2. `.meninx.yaml`
   3. `meninx.yaml`
   *(Cortex root is the directory containing the matched file.)*
4. `$XDG_CONFIG_HOME/meninx/config.yaml` (defaults to `~/.config/meninx/config.yaml`; cortex root is the current working directory).
5. **Built-in zero-config defaults:** `version: 1`, `scope.mode: block` with default exclusions, `tags.delimiter: ":"`, `serve.port: 1313`, embedded default theme, and a single `default` collection (`path: "."`, `layout: tree`).

When `meninx serve <file|dir>` targets a path inside the working directory and zero-config fallback would otherwise trigger inside that subdirectory, `serve` checks the working directory for a repository config first.

All relative paths inside `config.yaml` (`collections.*.path`, `collections.*.template`, `serve.logo`, `serve.stylesheets`, `build.out_dir`, `build.static_dir`, `build.stylesheets`) resolve relative to the cortex root using POSIX `/` separators and reject `..` or `.git` escapes.

---

## Top-Level Schema

```yaml
version: 1
scope: { ... }
tags: { ... }
serve: { ... }
build: { ... }        # optional; strictly opt-in
collections: { ... }  # preserves YAML declaration order
```

| Field | Type | Default | Notes |
| :--- | :--- | :--- | :--- |
| `version` | `int` | `1` | Must be `1`. |
| `scope` | object | `mode: block`, `patterns: []` | Controls file admission. Zero-config mode applies default block patterns. |
| `tags` | object | `delimiter: ":"`, `inline_hashtags: false` | Cortex-wide taxonomy settings used by CLI, search, and UI. |
| `serve` | object | `port: 1313`, default theme | Localhost workspace settings. |
| `build` | object | *(omitted / disabled)* | Opt-in static site builder (`meninx build`, `meninx serve --site`). |
| `collections` | map | `default: { path: ".", layout: tree }` | Named collections; YAML order controls topbar navigation and output ordering. |

---

## `scope`

Mutually exclusive file admission policy. `.git` and `.git/**` are always excluded regardless of mode.

| Field | Type | Default | Semantics |
| :--- | :--- | :--- | :--- |
| `mode` | `"block"` \| `"allow"` | `"block"` | `"allow"` processes *only* paths matching `patterns`; `"block"` processes everything *except* paths matching `patterns`. |
| `patterns` | `[]string` | `[]` | POSIX glob patterns supporting `*`, `?`, `[...]`, and `**` (0 or more path segments). |

- **Zero-config default block patterns:** `[".git/**", ".config/**", ".cache/**", "node_modules/**", ".*/**", "**/.*/**"]`.
- **Fail-fast allowlist validation:** In `mode: allow`, startup fails if any declared collection path falls outside `scope.patterns`.

---

## `tags`

| Field | Type | Default | Semantics |
| :--- | :--- | :--- | :--- |
| `delimiter` | `string` | `":"` | Separator for hierarchical tag domains (e.g., `systems:queues` with `":"`, or `systems/queues` with `"/"`). Used by `--tag`, `tag:` search queries, `meninx tag --prefix`, tag trees, and domain stats. |
| `inline_hashtags` | `bool` | `false` | When `true`, also extracts `#tag` tokens from prose outside code blocks, inline code, raw HTML, and images. (`meninx tag` never auto-patches prose `#hashtags`; it emits `file:line` manual-review warnings instead.) |

`meninx tag rename <old> <new>` and `meninx tag remove <tag>` (with optional `--prefix`, `-c`, `--diff`, `--force`, `--json`) plan read-only, byte-preserving patches across YAML frontmatter `tags:` and configured journal `entries.inline_tags_prefix` lines, gate on newly introduced rule errors, and report `config_drift` advisories for stale `allowed_values`, `workflow_tags`, `draft_tags`, `pattern`, and `orphans.exempt_tags` entries without ever modifying `config.yaml`:

```bash
meninx tag rename --prefix systems infra                  # read-only preview + rule/drift checks
meninx tag rename --prefix systems infra --diff | git apply  # apply from cortex root (or `patch -p1`)
```

---

## `serve`

Controls the ephemeral offline workspace (`meninx serve`).

| Field | Type | Default | Semantics |
| :--- | :--- | :--- | :--- |
| `title` | `string` | cortex folder basename | Header brand title and browser `<title>` suffix (falls back to `"meninx"`). |
| `logo` | `string` | `""` | Optional cortex-relative `.svg`, `.webp`, or `.png` logo (served at `/assets/logo`, 256 KB max, SVG sandbox CSP). |
| `port` | `int` | `1313` | Loopback listen port (`1..65535`). Overridable via `--port`. |
| `stylesheets` | `[]string` (tri-state) | *(omitted)* | **Omitted:** loads embedded light/dark `default.css` + `.meninx-*` shell layout. **`[]`:** bare browser HTML (shell layout only). **`[paths...]`:** disables `default.css` and loads cortex-relative `.css` files in order (plus sibling fonts). |
| `allow_unsafe_html` | `bool` | `false` | Enables raw HTML pass-through in Goldmark. Overridable per collection. |
| `home_collections` | `[]string` | `[]` | Collection names rendered inline on `/` (below the graph/insights grid) and omitted from the top navigation bar. |

---

## `build` (Opt-In Static Site)

`meninx build` and `meninx serve --site` fail with exit code `2` unless `build:` is explicitly configured. See [docs/publishing.md](publishing.md) for output routes, isolation guarantees, and styling hooks.

| Field | Type | Required / Default | Semantics |
| :--- | :--- | :--- | :--- |
| `collections` | `[]string` | **Required** (≥ 1) | Allowlisted collections included in the merged chronological feed. Must exist in `collections` and cannot be `single_file` collections (use `build.pages` for single files). |
| `base_url` | `string` | **Required** | Origin-only `http://` or `https://` URL (no subpath, query, fragment, or userinfo). Normalized to lowercase scheme with trailing `/`. Overridable via `--base-url`. |
| `out_dir` | `string` | `".cache/site"` | Cortex-relative output directory (cannot be `"."`, `.git`, or contain `..`). Overridable via `--out`. |
| `title` | `string` | cortex folder basename | Site brand title (falls back to `"Site"`). |
| `description` | `string` | `""` | Homepage hero subtitle, meta description, and RSS channel description. |
| `author` | `string` | `""` | Default author metadata displayed on posts and meta tags. |
| `language` | `string` | `"en"` | `<html lang>` and RSS `<language>` (overridable per doc via frontmatter `lang` or `language`). |
| `image` | `string` | `""` | Default Open Graph / Twitter image (`/root-relative`, relative, or `http(s)://`). |
| `favicon` | `string` | `""` | Optional favicon asset reference. |
| `logo` | `string` | `""` | Optional brand logo rendered safely via `<img>` in the topbar. |
| `footer` | `string` | `""` | Plain-text footer line. |
| `page_size` | `int` | `15` | Posts per listing/tag archive page. `0` disables pagination (all posts on page 1). |
| `stylesheets` | `[]string` (tri-state) | *(omitted)* | **Omitted:** embedded light/dark `site-default.css`. **`[]`:** zero stylesheets (bare HTML). **`[paths...]`:** cortex-relative `.css` files + sibling fonts copied into output. |
| `static_dir` | `string` | `""` | Optional cortex-relative directory copied verbatim into the site root (cannot be `"."`). |
| `pages` | `[]object` | `[]` | Standalone pages mapped from existing collections not in `build.collections`. Each item: `{ collection, slug, url, nav }`. `slug` is optional for `single_file` collections; `url` must start with `/` and cannot collide with reserved routes (`/`, `/index.html`, `/index.xml`, `/sitemap.xml`, `/404.html`, `/tags/`, `/page/`, `/styles/`, `/assets/`). Setting `nav` adds the page to header and footer navigation. |
| `links` | `[]object` | `[]` | External header links: `{ label, url }` (`http://`, `https://`, or `mailto:`). |
| `analytics` | object | *(omitted)* | Optional static-site analytics providers emitted on non-404 pages during `meninx build` and suppressed in offline `meninx serve --site` and `meninx build --no-analytics`. Currently supports `cloudflare: { token: "<8-128 ASCII alphanumeric/_/- token>", endpoint: "/cdn-cgi/rum" }`, emitting Cloudflare Web Analytics' deferred `beacon.min.js` script with `"spa": false` (preventing Chromium's Navigation API from double-counting in-page `#heading` TOC anchor clicks) and omitting it from `/404.html`. Set `endpoint: "/cdn-cgi/rum"` for Cloudflare-proxied zones (same-origin RUM ingestion without CORS preflight); omit `endpoint` for unproxied/external hosts. See [docs/publishing.md](publishing.md#cloudflare-web-analytics--csp) for required production CSP headers. |

---

## `collections` & Layouts

### Ownership Precedence

Every file belongs to **at most one** collection:
1. Exact `single_file` path matches first.
2. Longest `path` prefix descending (`"."` has lowest priority).
3. Collection name ascending as deterministic tie-breaker.

When one collection lives inside another (for example, `docs/adr` inside `docs`), scanning the parent automatically skips the child collection's directory.

### Layouts

| Layout | Structure | Validation Behavior |
| :--- | :--- | :--- |
| `tree` *(default)* | Arbitrary nested `.md` files under `path` | Optional `max_depth` (`1` = files directly in `path`, `0` = unlimited). |
| `flat` | Top-level `.md` files directly inside `path` | Undeclared subdirectories emit a `layout` error (declared child collections and blocked dirs are skipped). Non-`.md` files are ignored unless listed in `forbidden_extensions`. |
| `bundle` | One directory per document: `<path>/<slug>/<index_file>` | Default `index_file: "index.md"`. Loose `.md` files in `path`, subdirectories missing `<index_file>`, and extra `.md` files not matching `allow_auxiliary_md_pattern` emit `layout` errors. Companion non-`.md` files are indexed for `assets` rules and local rendering/copying. |
| `single_file` | One Markdown file at exact `path` | Missing file, directory, or symlink escape emits a `layout` error. |

### Collection Fields

| Field | Type | Default | Semantics |
| :--- | :--- | :--- | :--- |
| `path` | `string` | `"."` | Cortex-relative directory (or file for `single_file`). |
| `layout` | string | `"tree"` | `"flat"` \| `"bundle"` \| `"tree"` \| `"single_file"`. |
| `max_depth` | `int` | `0` | Max nesting depth for `tree` collections (`0` = unlimited). |
| `index_file` | `string` | `"index.md"` | Primary Markdown filename inside `bundle` directories. |
| `url_prefix` | `string` | `""` | Normalized to `/<prefix>/`. Resolves internal `/<prefix>/<slug>/` links in the graph and sets public permalink prefixes in `build` (defaults to `/<collection>/` in `build`). |
| `allow_auxiliary_md_pattern` | `string` | `""` | Go regex allowing auxiliary Markdown files inside a `bundle` (e.g., `"^_.*\\.md$"` for `_notes.md`). |
| `forbidden_extensions` | `[]string` | `[]` | File extensions rejected in this collection (e.g., `[".qmd"]`). |
| `template` | `string` | `""` | Cortex-relative Go `text/template` path used by `meninx new`. |
| `default_slug` | `string` | `""` | Default target when `meninx new <collection>` omits `[target]`: literal string or `"date:<Go time layout>"` (e.g., `"date:2006-01"`). |
| `strict_overrides` | `bool` | `false` | Fails `check` (and `new`) if a Markdown file does not match at least one `overrides[].match` glob. |
| `required_files` | `[]string` | `[]` | Exact paths relative to `col.path` that must exist. |
| `allow_unsafe_html` | `*bool` | inherits `serve` | Per-collection override for raw HTML in Goldmark. |
| `count_list_section` | `string` | `""` | Exact normalized ATX heading (e.g., `"## Queue"`) whose list items are counted as `queue_items` in `stats`. |
| `rules` | object | `{}` | Collection-level declarative rules (see below). |
| `overrides` | `[]object` | `[]` | Ordered list of `{ match, template, rules }` matched against the file's path relative to `col.path`. |

### `overrides` Merge Semantics

- **`template`:** First matching override with a non-empty `template` wins (else falls back to `collection.template`).
- **`rules`:** All matching overrides merge in declaration order on top of `collection.rules`:
  - **Unioned slices:** `ignore`, `frontmatter.required`, `tags.workflow_tags`, `tags.draft_tags`, `word_count.exclude_sections`, `headings.*`, `links.ignore_prefixes`, `assets.required`, `orphans.exempt_tags`, `markers.track`.
  - **Key-merged maps (later override wins per key):** `frontmatter.max_length`, `frontmatter.equals`, `frontmatter.match_slug_groups`.
  - **Replaced when set:** All scalar/pointer fields plus `tags.allowed_values`, `links.allowed_targets`, `assets.match_extensions`, `assets.allowed_extensions`, `assets.draft_skip`.

---

## Closed Declarative Rule Catalog

Only **two** checks emit advisory `warning` diagnostics (which still exit `0` in `meninx check`): `word_count.target_max` and `orphans.warn`. Every other rule emits an `error` (exit `1`).

### Rule Suppression (`ignore` & `frontmatter.ignore_field`)

Any of the 13 known rule IDs — `assets`, `entries`, `forbidden_extensions`, `frontmatter`, `headings`, `layout`, `links`, `orphans`, `required_files`, `slug`, `strict_overrides`, `tags`, `word_count` — or `"*"` (suppress all) can be listed in:
- `collections.<name>.rules.ignore` (applies to collection and scanner-level issues like `layout`, `required_files`, `forbidden_extensions`).
- `collections.<name>.overrides[].rules.ignore` (per-glob document suppression).
- Per-document frontmatter via `rules.frontmatter.ignore_field` (e.g., `meninx_ignore: [word_count]`). Unknown rule IDs in frontmatter fail `check`.

### Recognized Frontmatter Fields

Even without rules, the scanner recognizes these YAML (`---`) frontmatter keys: `title` (fallback: first H1 → slug), `description`, `image`, `toc` (`false`/`"false"`/`"no"`/`"0"` hides the TOC), date (`date` → `updated` → `period`), `tags`, `period` (for dated entries), `lang`/`language` (for `build`), and `draft` (or configured `draft_field`).

### Rule Primitives

| Rule | Fields | Exact Semantics |
| :--- | :--- | :--- |
| **`slug`** | `pattern`, `max_length` | Validates filename stem (or bundle dir name) against Go RE2 regex and UTF-8 rune limit. Regex capture groups remain available to `frontmatter.match_slug_groups` even if `"slug"` is ignored. |
| **`frontmatter`** | `required`, `max_length`, `equals`, `match_slug`, `match_slug_groups`, `draft_field`, `ignore_field` | Parses YAML `---` blocks via `yaml/v3` (coercing `int`, `float`, `bool`, and `time.Time` as `YYYY-MM-DD` for date-only values or RFC3339 when time-of-day or timezone offset is present). `match_slug` asserts `field == slug`; `match_slug_groups` maps field names to 1-based capture groups from `slug.pattern`. `draft_field` defaults to `"draft"` (`true`/`"true"`/`"yes"`/`"1"`). For tag-based draft detection, configure `tags.draft_tags`. |
| **`tags`** | `pattern`, `allowed_values`, `workflow_tags`, `draft_tags`, `min`, `max` | Evaluates **topic tags** only (all tags minus `workflow_tags`). `workflow_tags` are excluded from `min`/`max` counts, `stats --tags`, and `build` tag archives without marking documents as drafts. Any tag listed in `draft_tags` marks the document as a draft (list it in both `workflow_tags` and `draft_tags` to also exclude it from topic tags). |
| **`word_count`** | `min`, `max`, `target_max`, `exclude_sections` | Whitespace-delimited word count over the document body after stripping frontmatter and any heading section matching `exclude_sections` (e.g., `"## Sources"`, skipped until the next heading of equal/higher level or EOF). `min`/`max` emit `error`; `target_max` emits `warning`. |
| **`headings`** | `required`, `required_patterns`, `forbidden`, `forbidden_patterns` | Evaluated against Goldmark AST headings normalized as `## Heading Text` (never matches `#` inside fenced code blocks). |
| **`entries`** | `heading_pattern`, `date_group`, `title_group`, `validate_calendar_date`, `require_period_match`, `order`, `subheadings_min_level`, `inline_tags_prefix` | Splits periodic documents on ATX H2 lines matching `heading_pattern` (defaults: `date_group: 1`, `title_group: 2`). When `subheadings_min_level` is omitted, non-matching H2 headings close the active entry cleanly; setting `subheadings_min_level: 3` rejects non-entry H2s. `validate_calendar_date` verifies real `YYYY-MM-DD` dates; `require_period_match` checks entry date matches frontmatter `period` (or slug); `order` enforces `"asc"` or `"desc"`; `inline_tags_prefix` parses comma-separated tags from the first non-empty line under the H2. |
| **`links`** | `style`, `allow_parent_traversal`, `allow_self`, `require_md_target`, `allowed_targets`, `ignore_prefixes` | Extracted strictly from Goldmark AST `ast.Link` nodes (never images, code blocks, or code spans). Ignores external URLs (`http://`, `https://`, `mailto:`), `#anchor` links, and `ignore_prefixes`. Resolves sibling paths, `../`, cortex-root `/path`, collection `url_prefix`, and `[[wikilinks]]`. `style: "markdown_only"` bans `[[wikilinks]]`; `allow_self` defaults to `false`; broken links always error; `allowed_targets` restricts cross-collection targets. |
| **`assets`** | `match_extensions`, `required`, `allowed_extensions`, `max_bytes`, `max_name_length`, `draft_skip` | Pure `os.Stat` + extension checks over bundle companion files. `match_extensions` filters which files undergo `allowed_extensions`, `max_bytes`, and `max_name_length` checks (`required` always checks exact filenames). `draft_skip` accepts `["required", "allowed_extensions", "max_bytes", "max_name_length"]` to waive checks on drafts. |
| **`orphans`** | `warn`, `exempt_tags` | Emits `warning` when `warn: true` and a document has 0 inbound and 0 outbound links, is not suppressing `"orphans"`, and has no tag matching `exempt_tags` globs. |
| **`markers`** | `track` | Regex patterns tracked outside code/HTML/images (e.g., `\\[(NOTE\|TODO\|VERIFY)(?::[^\\]]*)?\\]`). Surfaced in `stats`, `list --has-markers`, `inspect`, `--entries`, and UI without failing `check`. |

---

## Scaffolding Templates (`meninx new`)

`meninx new <collection> [target]` validates the target against `slug`, `strict_overrides`, and `tree` `max_depth` upfront, renders via Go `text/template` with `missingkey=error`, and writes exclusively via `O_CREATE|O_EXCL`. If no template is configured, Meninx uses a minimal built-in frontmatter template (`title` + `date`).

### Available Template Variables

| Variable | Value / Derivation |
| :--- | :--- |
| `{{.Slug}}` | Final path segment of target without `.md`. |
| `{{.Title}}` | Title-cased from `Slug`, truncated to `frontmatter.max_length.title` when configured. |
| `{{.Collection}}` | Collection name. |
| `{{.Date}}` | Current local date (`YYYY-MM-DD`). |
| `{{.Period}}` | Derived from `Slug` when matching `YYYY-Q[1-4]`, `YYYY-MM`, `YYYY-MM-DD` (→ `YYYY-MM`), or `YYYY`; otherwise current `YYYY-MM`. |
| `{{.Year}}` | 4-digit year from `Slug` if period-shaped, else current year. |
| `{{.NextYear}}` | `Year + 1`. |
| `{{.Month}}` | 2-digit month from `Slug` if matched, else current month. |
| `{{.Quarter}}` | `"1"`–`"4"` derived from `Slug` (or month), else current quarter. |
| `{{.TargetWindow}}` | Non-empty for `YYYY-Q[1-4]` slugs (e.g., `~Mar 10-15 (EOQ - 2..3w)`). |

---

## Starter Recipes

### Recipe 1: Unified Cortex (Private Notes + Journal + Inbox + Public Blog)

```yaml
version: 1

scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
    - "inbox.md"
    - "posts/**"
    - "pages/**"

tags:
  delimiter: ":"
  inline_hashtags: false

serve:
  title: "example-cortex"
  port: 1313
  home_collections: ["inbox"]

collections:
  notes:
    path: "notes"
    layout: "flat"
    template: ".config/meninx/templates/note.md"
    rules:
      slug: { pattern: "^[a-z0-9]+(-[a-z0-9]+)+$", max_length: 64 }
      frontmatter: { required: ["title", "tags"], ignore_field: "meninx_ignore", max_length: { title: 64 } }
      tags: { pattern: "^(systems|security|reading|random):[a-z0-9]+(-[a-z0-9]+)*$", workflow_tags: ["status:draft"], draft_tags: ["status:draft"], min: 1, max: 3 }
      word_count: { min: 64, max: 512, target_max: 256, exclude_sections: ["## Sources"] }
      headings: { required: ["## Sources"] }
      links: { style: "markdown_only", allow_parent_traversal: false, allow_self: false, require_md_target: true, allowed_targets: ["notes", "posts"] }
      orphans: { warn: true, exempt_tags: ["random:*"] }

  journal:
    path: "journal"
    layout: "flat"
    template: ".config/meninx/templates/journal.md"
    default_slug: "date:2006-01"
    rules:
      ignore: ["orphans"]
      slug: { pattern: "^(20\\d{2})-(0[1-9]|1[0-2])$" }
      frontmatter: { required: ["title", "period"], match_slug: "period" }
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        validate_calendar_date: true
        require_period_match: true
        order: "asc"
        subheadings_min_level: 3
        inline_tags_prefix: "tags:"
      markers: { track: ["\\[(NOTE|TODO|VERIFY)(?::[^\\]]*)?\\]"] }

  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
    rules:
      ignore: ["orphans"]
      frontmatter: { required: ["title"] }
      headings: { required: ["## Queue"] }

  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/posts/"
    allow_auxiliary_md_pattern: "^_.*\\.md$"
    template: ".config/meninx/templates/post.md"
    rules:
      slug: { pattern: "^[a-z0-9]+(-[a-z0-9]+)*$", max_length: 50 }
      frontmatter:
        required: ["title", "description", "tags", "image"]
        equals: { image: "og.webp" }
        draft_field: "draft"
        max_length: { title: 60, description: 160 }
      tags: { allowed_values: ["systems", "security", "engineering"], min: 1 }
      links: { style: "markdown_only", allow_parent_traversal: false, allow_self: false, allowed_targets: ["posts"] }
      assets:
        match_extensions: [".webp", ".jpg", ".jpeg", ".png", ".gif", ".svg"]
        required: ["og.webp"]
        allowed_extensions: [".webp"]
        max_bytes: 307200
        max_name_length: 70
        draft_skip: ["required", "allowed_extensions"]

  pages:
    path: "pages"
    layout: "flat"
    rules:
      ignore: ["orphans"]
      frontmatter: { required: ["title"] }

build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  description: "Notes and essays on systems and security."
  static_dir: ".config/meninx/site/static"
  stylesheets: [".config/meninx/site/styles/site.css"]
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
  links:
    - { label: "GitHub", url: "https://github.com/example" }
  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001"
      endpoint: "/cdn-cgi/rum"
```

### Recipe 2: Minimal Zettelkasten (Permissive Wikilinks & Inline Tags)

```yaml
version: 1

scope:
  mode: block
  patterns: [".git/**", ".config/**", ".obsidian/**"]

tags:
  delimiter: "/"
  inline_hashtags: true

collections:
  notes:
    path: "."
    layout: "tree"
    rules:
      orphans:
        warn: true
```

### Recipe 3: Architecture Decision Records (ADRs) & Technical Guides

```yaml
version: 1

scope:
  mode: allow
  patterns: ["docs/**"]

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
        required: ["## Context", "## Decision", "## Consequences"]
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
