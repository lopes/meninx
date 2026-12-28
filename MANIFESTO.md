# The Meninx Manifesto

> **A thin membrane for plain-text notes.**
> *Order for your notes. JSON for your AI. Static HTML when you publish. One offline binary, zero plugins.*

---

## The Name

In anatomy, a **meninx** *(singular of meninges)* is one of the thin protective membranes (*dura*, *arachnoid*, *pia*) that surround and shield the **cortex** without interfering with what happens inside it.

In this tool, your plain-text Markdown repository is your **cortex**. **meninx** is the thin structural membrane around it: it inspects, validates, indexes, links, renders, and — only when you ask — compiles the public slice into a static site, while leaving your files, your editor, and your Git history completely untouched.

---

## How Meninx Happened

I have taken notes for years — first in physical agendas and paper notebooks, then in Obsidian with Markdown. Over time, a simple folder of notes grew into a sprawling, intricate system. Even though I stayed disciplined and deliberately stuck to boring, battle-tested, popular community plugins — never running more than five at once — the structure kept thickening until it felt like a civilization evolving to the point of collapse.

When a change in my daily environment pushed me onto a different stack, I tried rebuilding a simpler version inside cloud office suites (documents, spreadsheets, folders). That experiment failed quickly. Proprietary cloud editors are fine for shared corporate artifacts, not for a personal, long-lived body of technical thinking.

In parallel, I had been running a personal blog since 2020. I started with **Zola** (fast and simple), moved to **Quarto** (capable, but complex and slow), and settled on **Hugo** (fast, yet carrying an enormous surface area of templates, shortcodes, and features of which I only ever touched a tiny fraction).

The deeper problem wasn't any single tool. It was that a **single process of thinking and writing had been artificially split into two incompatible structures**. Most public posts begin as notes, while plenty of notes are perfectly fine staying private notes as-is. Maintaining one stack for thinking and another stack for publishing created constant friction and drift.

So I merged them into one plain-text Git repository — a **cortex** — writing in **Helix** with strict rules for manageability. That solved storage and editing, but left a clear gap: I needed a tool to bring order to the chaos, correlate metadata, validate rules, surface graphs and metrics, and let me read cleanly in the browser I already had open — without adopting another editor or a plugin ecosystem. I also wanted every capability to be **AI-friendly by default**, so any model or coding harness could learn the entire CLI in seconds and work on my notes alongside me.

At first, Meninx was strictly ephemeral: render Markdown in RAM on `127.0.0.1`, never write HTML to disk, and never let rendered output drift behind edited Markdown. Then something unexpected happened. The browser output Meninx produced for local reading turned out cleaner than the Hugo site living right next to it.

Looking honestly at what remained to publish directly from Meninx, the trade-off was clear: almost everything a clean technical site needed was already built, the remaining essentials (RSS, sitemap, tag archives, pagination, deterministic cache busting, hard private-link isolation) were straightforward wins, and the small sliver of hard, optional static-site-generator complexity (custom template engines, shortcodes, image pipelines, theme marketplaces) wasn't worth dragging in.

I dropped that optional complexity, built the essentials, and retired Hugo. Not because Hugo is bad — it is an impressive piece of software — but because simpler environments age better.

Meninx is the result of trial and error: an opinionated tool designed to fit quietly into an existing workflow instead of replacing it.

---

## Seven Tenets

### 1. Fit the environment; never replace it
Your editor is for writing (`hx`, `nvim`, or anything that edits UTF-8 text). Git is for history. Your browser is for reading. Your CI pipeline is for deployment. Meninx occupies only the missing structural layer between them and refuses to swallow any of those jobs.

### 2. Zero plugins. Zero HTML template languages.
Like Helix — and unlike Obsidian or Hugo — Meninx is **batteries-included and deliberately non-extensible**. There is no plugin API, no scripting runtime, no shortcode DSL, and no user HTML template engine.

What you *do* control is clean and bounded:
- **Collections & declarative rules** from a closed, typed YAML catalog (`config.yaml`).
- **Markdown scaffolds** (`text/template`) for creating new files via `meninx new`.
- **Visual styling** via Bring-Your-Own CSS stylesheets and sibling fonts over fixed semantic HTML — or zero config to use the embedded light/dark theme.

Constraints are the feature. A closed surface prevents tinkering from replacing writing.

### 3. AI-first by contract, not by gimmick
Note management today is a collaboration between human judgment and AI models. Meninx does not bundle chat sidebars, prompt stores, or fragile daemon protocols. Instead, **every view and metric rendered in the browser has a 1:1 deterministic CLI command with `--json` output**, predictable exit codes (`0`, `1`, `2`), and a strict error envelope (`{"ok": false, "command": "...", "error": "..."}`).

Any model or harness can orient itself via `meninx config --json`, explore via `stats`, `search`, `list`, `graph`, and `inspect`, create files via `new`, and verify integrity via `check --staged` — with zero special integration code.

### 4. Never mutate existing notes
Your Markdown files are the single source of truth. `check`, `list`, `stats`, `search`, `graph`, `inspect`, `config`, `tag`, and `serve` open cortex files strictly read-only (`meninx tag` plans bulk tag refactors as unified diffs or JSON without writing to disk, delegating patching to `git apply`). `meninx new` uses `O_CREATE|O_EXCL` and refuses to overwrite or append to anything that already exists. Opt-in `meninx build` writes exclusively inside its validated `out_dir` target while keeping every source file read-only.

### 5. Ephemeral by default; static only when publishing
Local browsing (`meninx serve`) indexes your cortex in RAM, serves on `127.0.0.1` with live-reload, and discards every rendered byte on exit. Zero generated HTML drifts behind your Markdown, and zero SQLite databases or binary caches pollute your repository.

### 6. One cortex, hard wall between private and public
Private notes, journals, and public posts belong in the same plain-text repository — separated by an explicit boundary, not by two disconnected toolchains. Static publishing (`meninx build`) is strictly opt-in through a `build:` allowlist, and **any link from a published document to a private collection or excluded draft hard-fails the build**.

### 7. Small, boring, offline
Meninx compiles to a single static binary (`CGO_ENABLED=0`) with zero runtime network calls, zero external CDNs by default (external beacons in built HTML exist only when you explicitly configure `build.analytics`), loopback binding by default, strict Content-Security-Policy headers, `filepath.EvalSymlinks` confinement, vendored KaTeX and Mermaid, and a locked four-module dependency budget mechanically enforced by tests.

---

## Explicit Non-Goals

Meninx intentionally says **no** to:

- **In-browser editing or file mutation:** No WYSIWYG editor, no in-place auto-formatter, no general frontmatter editor or bulk `add-tag`, no prose `#hashtag` or marker rewriter, no auto-editing of `config.yaml`, and no link-rewriting `mv`.
- **Plugins, user HTML templates, or scripting:** No community extension ecosystem, no Lua/JS hooks, no custom query DSLs, no shortcodes.
- **Zero-config publishing or vendor deploys:** `build` never runs without an explicit `build:` allowlist and never talks to Cloudflare, GitHub, S3, or external APIs.
- **Network calls, tool telemetry, or disk indexes:** Zero runtime HTTP requests from the binary, zero telemetry or phone-home analytics (static site `build.analytics` is strictly opt-in HTML markup emitted only during `meninx build`), and zero persistent index databases in your cortex.
- **Asset compilers or image pipelines:** Asset rules check filenames and byte sizes only; `build` copies assets verbatim without Sass, Tailwind, JS bundlers, or image resizing.

---

## Who This Is For

If you want a malleable GUI workspace with thousands of community plugins, or a full-powered static site framework with arbitrary template logic and asset pipelines, mature tools already do that well — see [docs/comparisons.md](docs/comparisons.md).

If you want a small, fast, opinionated binary that brings order to plain-text notes, speaks fluent JSON to your AI, stays out of your editor's way, and publishes the public slice of your cortex cleanly when you ask — start with [docs/getting-started.md](docs/getting-started.md).
