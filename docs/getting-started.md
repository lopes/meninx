# Getting Started with Meninx

This guide walks you from a plain folder of Markdown files to a structured **cortex** with validation rules, Git pre-commit checks, AI workflows, and an optional static site — in four incremental stages. Adopt only the stages you actually need.

---

## Install

Download a pre-built static binary (`CGO_ENABLED=0`) from [GitHub Releases](https://github.com/lopes/meninx/releases), or install from source with Go 1.27+:

```bash
CGO_ENABLED=0 go install github.com/lopes/meninx/cmd/meninx@latest
meninx --version
```

`meninx` is installed externally (for example in `~/.local/bin/` or `$GOBIN`). Zero scripts, plugins, or caches live inside your note repository.

---

## Stage 1: Zero-Config Cortex (2 Minutes)

You do not need a config file to start. Point `meninx` at any directory of Markdown files:

```bash
cd my-notes
meninx serve .
```

`meninx` indexes every `.md` file in RAM (automatically skipping `.git/**`, `.config/**`, `.cache/**`, `node_modules/**`, and hidden dot-directories) and opens an offline workspace at `http://127.0.0.1:1313` with:

- An interactive Knowledge Graph and Insights dashboard on `/`.
- A full-cortex Explorer (`/all`) with hierarchical tag filtering and `Cmd+K` instant search.
- A Document Reader with scroll-spy TOC, GFM tables, GitHub callouts, syntax highlighting, backlinks, and offline KaTeX/Mermaid rendering.
- Automatic `fsnotify` live-reload whenever you save a file in your editor (`hx`, `nvim`, etc.).

Stop the process (`Ctrl-C`) and zero generated HTML remains on disk.

You can query the exact same index from the terminal:

```bash
meninx stats --tags --links
meninx search "backpressure"
meninx list --orphan
meninx graph --format mermaid --min-degree 2
```

---

## Stage 2: Add Collections, Rules, Templates & Git Hooks

Once your cortex holds different kinds of notes — say atomic notes, a monthly journal, and an inbox — add `.config/meninx/config.yaml` at the root of your repository. `meninx` discovers it automatically (see [5-tier precedence](configuration.md#configuration-precedence)).

### 1. Create `.config/meninx/config.yaml`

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
  title: "my-cortex"
  port: 1313
  home_collections: ["inbox"]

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
        pattern: "^(systems|security|reading):[a-z0-9]+(-[a-z0-9]+)*$"
        workflow_tags: ["status:draft"]
        draft_tags: ["status:draft"]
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

### 2. Add Markdown Scaffolding Templates

Create `.config/meninx/templates/note.md`:

```markdown
---
title: "{{.Title}}"
tags:
  - systems:general
  - status:draft
---

## Summary

## Sources
```

Create `.config/meninx/templates/journal.md`:

```markdown
---
title: "Journal {{.Period}}"
period: "{{.Period}}"
---

## {{.Date}} — First entry
tags: notes
```

Now scaffold files safely using `meninx new` (which validates slugs upfront and opens files with `O_CREATE|O_EXCL` so existing notes can never be overwritten):

```bash
meninx new notes bounded-queues       # creates notes/bounded-queues.md
meninx new journal                    # expands default_slug -> journal/YYYY-MM.md
meninx new notes bounded-queues --dry-run
```

### 3. Validate Locally & in Git Pre-Commit

Run rules across the whole cortex:

```bash
meninx check
```

To enforce rules only on staged files before every commit (while still resolving links against the full working tree), add `.githooks/pre-commit` to your cortex repository:

```sh
#!/bin/sh
set -eu
exec meninx check --staged
```

Enable it once:

```bash
chmod +x .githooks/pre-commit
git config core.hooksPath .githooks
```

If zero scoped cortex files are staged (for example, when editing `README.md`), `meninx check --staged` exits `0` immediately.

### 4. Refactor Tags Without In-Place Mutation

When your taxonomy evolves, `meninx tag` plans exact renames, hierarchical `--prefix` rewrites (honoring `tags.delimiter`), merge deduplication, and removals across YAML frontmatter `tags:` and configured journal `entries.inline_tags_prefix` lines — while keeping Meninx strictly read-only on existing notes:

```bash
# 1. Preview affected files, pre-flight rule checks, and config.yaml drift:
meninx tag rename --prefix systems infra

# 2. Dry-check and apply cleanly from the cortex root via Git (or `patch -p1` outside Git):
meninx tag rename --prefix systems infra --diff | git apply --check
meninx tag rename --prefix systems infra --diff | git apply
meninx check
```

If a refactor would introduce new rule violations (such as breaking `rules.tags.pattern` before you update `config.yaml`, or removing the last required tag), `meninx tag` exits `1` and suppresses `--diff` output unless you pass `--force`. It never auto-patches `config.yaml` or prose `#hashtags` — instead it prints `config_drift` advisories and `file:line` manual-review warnings.

---

## Stage 3: Pair With Your AI Agent

Every capability in Meninx works identically via deterministic `--json` output, so any LLM or coding agent can work inside your cortex without custom plugins:

```bash
meninx config --json                       # learn collections, layouts, and active rules
meninx stats --tags --insights --json      # audit hubs, orphans, weak links, and health
meninx search "queues" --json              # rank relevant notes via BM25
meninx inspect bounded-queues --json       # inspect frontmatter, links, headings, diagnostics
meninx list -c journal --entries --since 2026-01-01 --json
meninx check --staged --json               # verify rules before committing
```

For full agent workflows and a ready-to-copy `AGENTS.md` template to drop into your cortex, see **[docs/ai-workflows.md](ai-workflows.md)**.

---

## Stage 4: Publish the Public Subset (Optional)

When you want to publish a public blog or essays directly from the same cortex — without Hugo, Zola, or a template language — add a public collection and an opt-in `build:` block to `.config/meninx/config.yaml`:

```yaml
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
    - "inbox.md"
    - "posts/**"
    - "pages/**"

collections:
  # ... existing private collections (notes, journal, inbox) ...

  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/posts/"
    rules:
      frontmatter:
        required: ["title", "description", "tags"]
        draft_field: "draft"
      links:
        allowed_targets: ["posts"]

  pages:
    path: "pages"
    layout: "flat"
    rules:
      ignore: ["orphans"]
      frontmatter:
        required: ["title"]

build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  description: "Notes and essays on systems and security."
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
```

Preview the exact built site from RAM (zero disk writes):

```bash
meninx serve --site --drafts
```

Build deterministic static output into `.cache/site/`:

```bash
meninx build --clean --json
```

If any public post accidentally links to a private note in `notes/` or an excluded draft, `meninx build` hard-fails before writing output.

---

## Next Steps

- **[docs/configuration.md](configuration.md)** — Full schema, layouts, rule catalog, and starter recipes.
- **[docs/ai-workflows.md](ai-workflows.md)** — AI agent loops and drop-in cortex `AGENTS.md`.
- **[docs/publishing.md](publishing.md)** — Static site layout, private-link isolation, BYO CSS hooks, and deployment.
- **[docs/comparisons.md](comparisons.md)** — Trade-offs vs. Obsidian, SilverBullet, Hugo, and Quarto.
- **[MANIFESTO.md](../MANIFESTO.md)** — Philosophy and explicit non-goals.
