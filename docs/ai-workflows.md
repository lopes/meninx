# AI Workflows

Meninx was designed from day one to be **AI-friendly by default**. Instead of bundling a proprietary chat panel, background daemon, or custom MCP server, Meninx exposes its entire graph, search, analytics, schema, and validation engine as a fast, deterministic CLI with `--json` output.

Any model or coding harness that can run shell commands can learn and operate your cortex in seconds.

---

## Why CLI + `--json` Beats Plugins & Wrappers

- **Zero setup overhead:** No server to register, no API keys inside your note tool, no protocol drift between clients.
- **1:1 UI parity:** Everything rendered in `meninx serve` (insights, hubs, weak links, tag domains, backlinks, dated entries, diagnostics) is computed by the exact same core packages and exposed through `--json`.
- **Token-efficient discovery:** Instead of grepping raw directories and loading dozens of files into context, an agent can query `config --json`, `stats --insights --json`, `search --json`, and `inspect <slug> --json` first, then open only the exact Markdown files it needs to edit.
- **Deterministic exit codes & error envelopes:**
  - `0` — Success (including `check` with 0 errors and advisory warnings).
  - `1` — Domain failure (rule violation in `check`, missing/ambiguous doc in `inspect`, scaffold conflict in `new`, build/isolation error in `build`).
  - `2` — Usage/config/load error (invalid flag, unknown collection, malformed YAML, invalid regex, missing `build:` block).
  - Whenever `--json` (or `graph --format json`) is active, **every** failure emits valid JSON on `stdout`:

```json
{
  "ok": false,
  "command": "inspect",
  "error": "document \"missing-note\" not found in cortex"
}
```

---

## Five Core Agent Loops

### 1. Orient First (`config` & `stats`)

Before touching any file, an agent should learn the cortex's exact collections, layouts, naming rules, required frontmatter, and current health:

```bash
meninx config --json
meninx stats --tags --insights --json
```

`meninx config --json` returns `version`, `source`, `cortex_root`, `scope`, `tags`, `serve`, optional `build`, and every collection's `path`, `layout`, `template`, `rules`, and `overrides` — eliminating guesswork about conventions.

`meninx stats --tags --insights --json` returns:
- `summary`: `docs`, `entries`, `queue_items`, `drafts`, `connected`, `connected_pct`, `orphans`, `isolated`, `clusters`, `words`, `avg_words`, `median_words`, `edges`, `avg_links`, `errors`, `warnings`, `markers`.
- `collections`: per-collection breakdown.
- `tags` / `domains`: topic-tag frequencies (excluding workflow tags).
- `top_hubs`, `orphans`, `weak_links` (degree 1), `attention_docs`, `shortest_docs`, `longest_docs`, `link_histogram`, `word_histogram`, and `entry_activity`.

### 2. Search & Correlate (`search` & `graph`)

Use field-weighted BM25 (`title > tags > slug > frontmatter > headings > body`) or `--regex` to locate relevant material before reading files:

```bash
meninx search "backpressure queues" -c notes --limit 10 --json
meninx search "in:journal since:2026-01-01 tag:security" --entries --json
meninx search "CVE-2026-[0-9]+" --regex --json
meninx graph -c notes --format json
```

Inline search operators (`in:<col>`, `collection:<col>`, `tag:<tag>`, `since:<date>`, `until:<date>`) work in non-regex queries alongside explicit flags.

### 3. Deep-Inspect a Single Document (`inspect`)

Inspect a document's complete structural neighborhood without loading its neighbors:

```bash
meninx inspect bounded-queues --json
meninx inspect notes/bounded-queues.md --json
```

Returns `frontmatter`, `tags`/`topic_tags`/`workflow_tags`, `words` and configured `word_bounds`, `headings`, `inbound` and `outbound` links, `unresolved_links`, `markers`, `entries`, `bundle_files`, and active `errors`/`warnings`.

### 4. Triage & Maintenance (`list`)

Filter and sort your cortex to find drafts, orphans, oversized notes, open markers, or broken rules:

```bash
meninx list --orphan --json
meninx list --has-errors --json
meninx list --has-markers -c journal --json
meninx list -c notes --min-links 0 --max-links 1 --sort words --limit 15 --json
meninx list -c journal --entries --since 2026-06-01 --until 2026-06-30 --json
```

### 5. Create & Validate Safely (`new` & `check`)

Scaffold new files through `meninx new` so slugs, directory layouts, override templates, and `O_CREATE|O_EXCL` safety are enforced automatically:

```bash
meninx new notes rate-limiting --dry-run --json
meninx new notes rate-limiting --json
```

After editing Markdown files directly, verify rules (and public build isolation, if configured):

```bash
meninx check --json
meninx check --staged --json
meninx build --clean --json   # only if build: is configured
```

### 6. Refactor Taxonomies Safely (`tag`)

Plan bulk tag renames (including hierarchical `--prefix` rewrites and automatic merge deduplication) or removals across YAML frontmatter `tags:` and configured journal `entries.inline_tags_prefix` lines without letting Meninx mutate files directly:

```bash
# Preview changes, newly introduced rule diagnostics, and config.yaml drift:
meninx tag rename --prefix systems infra --json

# Apply verified, byte-preserving patch cleanly via Git:
meninx tag rename --prefix systems infra --diff | git apply
meninx check --json
```

`meninx tag` never patches prose `#hashtags` (it emits `manual_warnings` when `tags.inline_hashtags: true`) and never patches `config.yaml` (it surfaces `config_drift` advisories). If a refactor introduces new rule violations, `meninx tag` exits `1` and suppresses `--diff` output unless `--force` is passed.

---

## Drop-In `AGENTS.md` Snippet for Your Cortex

Copy this snippet into your own cortex repository's `AGENTS.md` (or your AI harness's project instructions) so any model knows immediately how to operate with `meninx`:

````markdown
## Cortex Operations (meninx)

This repository is a plain-text Markdown cortex managed by `meninx`. Never guess schemas, grep for backlinks manually, or invent file paths when `meninx` can answer deterministically.

### Discovery & Queries (Read-Only)
- Inspect active collections, layouts, and rules first:
  `meninx config --json`
- Check cortex health, tag taxonomy, hubs, orphans, and attention items:
  `meninx stats --tags --insights --json`
- Search notes or dated journal entries before reading raw files:
  `meninx search "<query>" --json` (add `--entries`, `--regex`, `-c <col>`, `--tag <tag>`, `--since YYYY-MM-DD`)
- Inspect one document's frontmatter, headings, inbound/outbound links, markers, and diagnostics:
  `meninx inspect <path|slug> --json`
- Filter documents by status or connectivity:
  `meninx list [--draft|--orphan|--has-errors|--has-warnings|--has-markers] [--min-links N] [--max-links N] --json`
- Export link topology:
  `meninx graph --format json`

### Creating & Validating Notes
- Always scaffold new documents via `meninx new <collection> [target] --json` (uses `O_CREATE|O_EXCL` and applies collection/override templates).
- For bulk tag renames/merges/removals, preview with `meninx tag <rename|remove> ... --json` (check `validation_errors`, `config_drift`, and `manual_warnings`), then apply with `meninx tag ... --diff | git apply` from the cortex root.
- After editing any Markdown file, run `meninx check --json` (or `meninx check --staged --json` before committing) and fix all reported errors.
- If a `build:` block is configured, run `meninx build --clean --json` after editing public collections to verify zero private/draft link leaks or route collisions.
````
