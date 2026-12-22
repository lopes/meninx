# How Meninx Compares

Meninx is deliberately opinionated and small. It does not try to beat full-featured PKM platforms or general-purpose static site generators at their own game — it trades away extensibility and feature breadth to give you a single offline binary that stays quiet, fast, AI-friendly, and free of drift.

---

## At a Glance

| Dimension | **Meninx** | **Obsidian** | **SilverBullet** | **Hugo** | **Quarto** |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Primary Role** | Plain-text cortex manager + optional 90/9/1 static publisher | Desktop/mobile Markdown PKM app | Self-hosted browser PKM workspace | General-purpose static site generator | Scientific & multi-format publishing system |
| **Editing Model** | External editor (`hx`, `nvim`, etc.); strictly read-only on existing files | Built-in Electron editor | Built-in browser editor | External editor | External editor / notebooks |
| **Extensibility** | **Closed by design** (typed YAML rules, fixed HTML, BYO CSS, `text/template` scaffolds) | Thousands of JS community plugins | Space Lua scripting & plugs | Go HTML templates, shortcodes, modules, asset pipes | Pandoc filters, Lua extensions, Jupyter/Knitr engines |
| **Schema & Rule Linting** | First-class closed YAML rule catalog + `check --staged` Git hook | Via community plugins | Via Space Lua scripts | None built-in | Project config / render validation |
| **AI & CLI Ergonomics** | **Native** — every UI view has a `--json` CLI command + strict error envelope | GUI-first (CLI/MCP via plugins) | Browser/Lua-first | Build CLI only | Render/preview CLI |
| **Static Site Publishing** | Opt-in allowlist (`build`), hard private-link isolation, fixed HTML + BYO CSS | Paid Publish or third-party tools | Not primary goal | Full-featured SSG | Multi-format (HTML, PDF, DOCX, slides, books) |
| **Runtime & Footprint** | Single `CGO_ENABLED=0` offline binary; zero disk DB | Electron app + `.obsidian/` state | Server daemon + client index | Single Go binary + theme/template tree | Heavy multi-runtime stack (Pandoc, Deno, Python/R) |

---

## Meninx vs. Obsidian

Obsidian popularized local-first Markdown vaults and showed how powerful a link graph over plain text can be. Even when used conservatively with a handful of mature community plugins, Obsidian's gravitational pull is toward living inside its GUI and maintaining an ecosystem of extensions.

**Choose Obsidian when you want:**
- A rich graphical desktop and mobile editing experience with live preview, canvas boards, and drag-and-drop refactoring.
- Automated link rewriting when renaming or moving files.
- Community plugins (Dataview, Kanban, Excalidraw, Sync) to turn your vault into a custom personal application.

**Choose Meninx when you want:**
- To write in your existing terminal editor (`hx`, `nvim`, Emacs, VS Code) and read in your browser without running Electron.
- Zero plugins, zero `.obsidian/` state churn, and zero temptation to spend weekends tinkering with extensions.
- Declarative schema enforcement (`meninx check --staged`) for frontmatter, tags, word bounds, dated journal entries, and bundle assets.
- Native AI workflows where any model queries your cortex directly via deterministic `--json` commands.

*Migration note:* Meninx parses `[[wikilinks]]`, `../` relative links, and optional inline `#hashtags` out of the box, so you can run `meninx serve .` on an existing Obsidian folder without modifying a single note.

---

## Meninx vs. SilverBullet

SilverBullet is a thoughtfully engineered, local-first Markdown workspace built for the browser and programmable via Space Lua. It treats your note environment as a live, hackable web application.

**Choose SilverBullet when you want:**
- A self-hosted browser app where you edit notes directly from any device on your network.
- Live queries, custom slash commands, widgets, and automations written in Space Lua inside your space.
- An extensible personal wiki that evolves through embedded scripts.

**Choose Meninx when you want:**
- A **strictly non-mutating membrane** (`GET`/`HEAD` only on `127.0.0.1`) that can never write to existing Markdown files through a browser.
- Pure data + static YAML config with zero embedded scripting languages.
- Ephemeral local browsing paired with an opt-in static site build for the public slice of your notes.

---

## Meninx vs. Hugo

Hugo is remarkably fast and battle-tested. If you are building a rich multi-section website with custom page layouts, multilingual routing, image processing pipelines, shortcodes, and theme inheritance, Hugo is hard to beat. The cost is surface area: even a simple blog drags in Go template syntax, partials, lookup order rules, and a separate toolchain from your private notes.

**Choose Hugo when you want:**
- Full control over custom HTML layouts, shortcodes, custom taxonomies, multilingual sites, and built-in image resizing/bundling.
- A dedicated website compiler supporting complex marketing, documentation, or multi-author publishing sites.
- TOML (`+++`) or JSON frontmatter support.

**Choose Meninx when you want:**
- Private notes, journals, and public posts living in **one unified cortex** with hard mechanical isolation so private links can never leak into public builds.
- The **90 / 9 / 1** trade-off: fixed semantic HTML, RSS 2.0, sitemap, tag archives, pagination, syntax highlighting, KaTeX, and Mermaid — styled purely with CSS and zero template language.
- Integrated note management (backlink graph, BM25 search, rule linting, dated entries, AI-ready `--json` CLI) in the same single binary.

*Migration note:* Existing Hugo sites using YAML (`---`) frontmatter and page bundles (`posts/<slug>/index.md` + sibling images) map cleanly onto Meninx `layout: "bundle"` collections. See [docs/publishing.md](publishing.md#migrating-existing-hugo-yaml-bundles--deploying).

---

## Meninx vs. Quarto

Quarto excels at reproducible technical and scientific publishing — executing Python, R, or Julia cells and compiling a single source into HTML sites, LaTeX PDFs, Reveal.js slide decks, and academic manuscripts. For day-to-day plain-text note-taking and a fast personal blog, however, its multi-runtime toolchain is heavy and slow.

**Choose Quarto when you want:**
- Executable computational notebooks (Python, R, Julia, Observable) embedded directly in published articles.
- Multi-format publishing (PDF/LaTeX, DOCX, academic citations/BibTeX, Reveal.js decks, books).

**Choose Meninx when you want:**
- Sub-50ms indexing and instant startup from a single static binary with zero runtime dependencies.
- Plain-text Markdown note management (rules, backlinks, search, dated logs, AI `--json` CLI) plus a fast, minimal static site without leaving Markdown.
