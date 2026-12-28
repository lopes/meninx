# Static Site Publishing & Bring-Your-Own Styling

Meninx takes an intentionally minimal approach to static publishing: it ships clean, deterministic HTML, RSS 2.0, sitemap, tag archives, pagination, offline KaTeX/Mermaid, and hard private-link isolation — without a template language, shortcodes, theme marketplace, or asset bundler.

You write Markdown in your cortex, customize appearance purely through CSS (or use the built-in light/dark theme), and deploy the generated static folder however you prefer.

---

## Opt-In Publishing Model

Static publishing is disabled by default. Running `meninx build` or `meninx serve --site` without an explicit `build:` block in `config.yaml` exits with code `2`.

### Minimal `build:` Configuration

```yaml
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  description: "Notes and essays on systems and security."
  author: "Example Author"
  language: "en"
  logo: "/images/logo.svg"
  favicon: "/favicon.svg"
  image: "/images/og-default.webp"
  footer: "Built from plain text."
  page_size: 15
  static_dir: ".config/meninx/site/static"
  stylesheets:
    - ".config/meninx/site/styles/site.css"
  pages:
    - { collection: "pages", slug: "about", url: "/about/", nav: "About" }
  links:
    - { label: "GitHub", url: "https://github.com/example" }
  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001" # optional; omitted from 404.html and `serve --site`
      endpoint: "/cdn-cgi/rum" # optional; use "/cdn-cgi/rum" on Cloudflare-proxied zones
```

### Commands

```bash
# Preview the exact built site in RAM on http://127.0.0.1:1313 (zero disk writes)
meninx serve --site
meninx serve --site --drafts

# Build deterministic static files into build.out_dir (or override with --out)
meninx build --clean --json
meninx build --out /tmp/preview-site --base-url https://staging.example.com/ --no-analytics --clean
```

`meninx serve --site` serves the in-memory output of `site.Build` (zero disk writes, zero SSE or HTML injection, external `build.analytics` beacons suppressed), handles 301 trailing-slash redirects and `404.html`, watches cortex/stylesheet/static changes via `fsnotify` (keeping the last good build on transient errors), and applies strict offline CSP headers (`script-src 'self'`).

---

## Cloudflare Web Analytics & CSP

`build.analytics.cloudflare` is strictly opt-in. When configured, `meninx build` emits Cloudflare's deferred `beacon.min.js` script on every published HTML page with `"spa": false` (so Chromium's Navigation API does not double-count in-page `#heading` TOC anchor clicks) while strictly omitting it from `/404.html`, offline `meninx serve --site`, and `meninx build --no-analytics` (recommended for PR previews and staging deployments).

- **Disable Cloudflare Automatic Injection:** Turn off automatic Web Analytics injection in the Cloudflare Dashboard / Pages settings when using `build.analytics.cloudflare`. Leaving automatic injection enabled causes Cloudflare's edge to inject a second script — including onto `/404.html` — defeating Meninx's 404 exclusion.
- **Required Production `Content-Security-Policy`:** Meninx's local preview server enforces a strict offline CSP (`script-src 'self'; connect-src 'self'`). If you copy that policy to production `_headers` or Cloudflare Transform Rules while `build.analytics.cloudflare` is enabled, browsers will silently block `beacon.min.js`. Allow the script origin and matching RUM ingestion target:
  - **With `endpoint: "/cdn-cgi/rum"` (Cloudflare-proxied zone):**
    - `script-src 'self' https://static.cloudflareinsights.com`
    - `connect-src 'self'`
  - **With `endpoint` omitted (default external host `https://cloudflareinsights.com/cdn-cgi/rum`):**
    - `script-src 'self' https://static.cloudflareinsights.com`
    - `connect-src 'self' https://cloudflareinsights.com`

---

## Security & Isolation Guarantees

Sharing one repository for private notes and public posts requires mechanical guardrails, not discipline alone:

1. **Unconditional Private & Draft Link Isolation:** `meninx build` inspects every raw link in published documents (including footnotes, independent of `links.ignore_prefixes`). If any public document links to a non-published collection, an excluded draft, an unresolved `[[wikilink]]`, or an unresolved `.md` target, the build **hard-fails** with `*site.Error`.
2. **Route & Tag-Slug Collision Detection:** Any two outputs targeting the same file path — or two distinct topic tags normalizing to the same archive slug (e.g., `go:tips` and `go-tips`) — fail the build.
3. **Origin-Only `base_url`:** `base_url` must be an origin-only `http://` or `https://` URL (no subpath, query, fragment, or userinfo).
4. **Symlink Confinement:** Bundle companion files, relative Markdown/frontmatter images, `static_dir`, stylesheets, and sibling fonts all enforce `filepath.EvalSymlinks` confinement inside the cortex root and reject escaping symlinks or cross-collection reads.
5. **Safe Write-Then-Prune (`--clean`):** Before writing a single byte, `meninx build` refuses to target the cortex root, any ancestor directory (such as `$HOME` or `/`), `.git`, symlinked `out_dir`, active config, any collection path, templates, `static_dir`, or stylesheets. With `--clean`, stale files and empty directories are pruned **only after** all fresh outputs succeed.

---

## Generated Output Map

| Route / File | Description |
| :--- | :--- |
| `/index.html`, `/page/<N>/index.html` | Merged chronological feed across `build.collections` (newest first, undated last, tie-break by relative path). Page 1 renders `build.description`. Set `page_size: 0` to disable pagination. |
| `<url_prefix><slug>/index.html` | Published posts (`url_prefix` defaults to `/<collection>/`). Includes prev/next post navigation, metadata, tags, hero `<figure>`, TOC, and Open Graph `article` tags. |
| `<page.url>index.html` (or `.html`) | Standalone pages from `build.pages`. Omit post metadata, hero image, and prev/next navigation (`og:type="website"`). |
| `/tags/<slug>/index.html`, `/tags/<slug>/page/<N>/index.html` | Paginated tag archives built from topic tags only (excluding `workflow_tags`), sorted by count descending then slug ascending. |
| `/index.xml` | Deterministic RSS 2.0 feed (`lastBuildDate` derived from the latest post date — zero wall-clock timestamps). |
| `/sitemap.xml` | XML Sitemap 0.9 covering `/`, all posts, standalone pages, and tag archives. |
| `/404.html` | Clean 404 page omitting canonical/OG meta tags and analytics beacons. |
| `/styles/...`, `/assets/...` | Stylesheets, sibling fonts, `theme-init.js`, `site.js`, and **conditional** self-hosted KaTeX/Mermaid emitted only when published pages actually use math or diagrams (and loaded strictly on those pages). HTML-referenced CSS and JS URLs receive `?v=<sha256[:8]>` cache busting. |

---

## Fixed Semantic HTML & Bring-Your-Own Styling

Meninx deliberately omits user HTML templates. Instead, it guarantees a clean, stable semantic HTML structure that you style with plain CSS.

### Tri-State `stylesheets` Contract

Both `serve.stylesheets` and `build.stylesheets` follow the exact same tri-state contract:

| Setting | Workspace (`serve`) | Static Site (`build`) |
| :--- | :--- | :--- |
| **Omitted** | Embedded light/dark `default.css` + minimal `.meninx-*` shell layout | Embedded light/dark `site-default.css` |
| **`[]` (empty list)** | Bare browser HTML + minimal `.meninx-*` shell layout (`<html class="meninx-bare">`) | Bare semantic HTML (zero `<link rel="stylesheet">` tags) |
| **`["path/a.css", ...]`** | Disables `default.css`; serves listed CSS files in order + sibling fonts | Disables `site-default.css`; copies listed CSS files + sibling fonts into `/styles/` |

- **Sibling Fonts:** Any `.woff2`, `.woff`, `.ttf`, or `.otf` files inside a configured stylesheet's directory tree are automatically served/copied preserving relative URLs (when multiple stylesheets are configured in `build.stylesheets`, each is isolated under `/styles/<index>/` so relative font URLs never collide).
- **Theme Persistence:** `theme-init.js` runs synchronously in `<head>` (FOUC-free) and sets `data-theme="light"` or `data-theme="dark"` on `<html>` (and adds `class="has-js"`). Style dark mode with `html[data-theme="dark"]`.

### Public Site HTML Anatomy

Use these fixed semantic classes and attributes when writing custom CSS for `build.stylesheets`:

- **Shell (`base.html`):**
  - `header.site-header` (`.is-menu-open` when mobile drawer is open) → `a.site-brand` (`img.site-brand-logo`, `span`), `button.menu-toggle[aria-expanded]`, `nav.site-nav` (`a.nav-link`, `.is-active`, `aria-current="page"`), `div.site-links` (`a.nav-link[data-link="<slug>"]`, `a.nav-link[data-link="rss"]`, `button.theme-toggle[aria-pressed]`).
  - `main.site-main`
  - `footer.site-footer` (`p`, `nav.footer-links`)
- **Feed & Tag Archives (`listing.html`):**
  - `header.feed-header` (`h1.feed-title`, `p.feed-meta`, `a.feed-reset`)
  - `div.feed-layout` → `section.post-list` + `aside.tag-sidebar` (`nav.tag-nav` → `a.tag-link[.is-active]`, `span.tag-count`)
  - `article.post-card` → `div.post-card-body` (`time.post-card-date`, `h2.post-card-title`, `p.post-card-desc`, `div.post-tags` → `a.post-tag`) + optional `a.post-card-thumb > img`
  - `nav.pagination` (`a|span.page-link`, `.is-active`, `.is-disabled`)
- **Post / Standalone Page (`single.html`):**
  - `div.article-layout` (`.no-toc` when no H2–H3 headings or `toc: false`) → `aside.article-toc > nav.toc-nav` (scroll-spy toggles `.is-active` on links and `.is-expanded` on top-level `li`) + `article.article-main`
  - `header.article-header` (`h1.article-title`, `p.article-desc`, `div.post-tags`, `div.article-meta`, `figure.article-hero > img`)
  - `details.toc-mobile` → `summary` + `nav.toc-nav`
  - `div.article-body`
  - `nav.post-nav` (`a.post-nav-prev`, `a.post-nav-next`)
- **Rendered Markdown Primitives (shared by `serve` and `build`):**
  - **Code blocks:** `<div class="code-block-wrap"><div class="highlight"><pre class="chroma">...</pre></div><button class="code-copy-btn">...</button></div>` (direct Chroma v2 CSS classes via `html.WithClasses(true)`).
  - **Tables:** `<div class="table-wrap" tabindex="0"><table>...</table></div>` (keyboard-focusable horizontal scroll container).
  - **GitHub Alerts:** `<div class="callout callout-<type>" data-callout="<type>"><div class="callout-header">...</div><div class="callout-body">...</div></div>` (`note`, `tip`, `important`, `warning`, `caution`).
  - **Math (`$$...$$`, `\[...\]`, `\(...\)`; single `$` disabled):** `.math.math-display`, `.math.math-inline`.
  - **Mermaid (` ```mermaid `):** `<div class="mermaid-container"><pre class="mermaid">`.

### CSS Custom Property Hooks

#### Workspace Shell Hooks (`serve.stylesheets`)
When supplying your own stylesheet to `serve.stylesheets`, `.meninx-*` workspace chrome automatically reads these optional CSS custom properties from `<html>`:

| Token | Controls |
| :--- | :--- |
| `--mx-bg` | Sticky topbar, search dialog, select options, and Knowledge Graph canvas label backgrounds |
| `--mx-font-ui` | Topbar, sidebar, toolbars, badges, metadata labels, tables, and charts |
| `--mx-font-mono` | Stat counters, badges, and monospace metadata values |
| `--mx-measure` | Document reader column max-width (default `72ch`) |
| `--mx-err`, `--mx-warn` | Diagnostic error and warning accents |

#### Mermaid Diagram Hooks (`serve` & `build`)
Both `app.js` and `site.js` read optional `--mermaid-*` custom properties from `<html>` computed styles and re-render Mermaid diagrams live whenever the user toggles light/dark theme:

`--mermaid-theme`, `--mermaid-font-family`, `--mermaid-bg`, `--mermaid-primary-color`, `--mermaid-primary-text`, `--mermaid-primary-border`, `--mermaid-secondary-color`, `--mermaid-tertiary-color`, `--mermaid-line-color`, `--mermaid-text-color`, `--mermaid-cluster-bg`, `--mermaid-cluster-border`, `--mermaid-note-bg`, `--mermaid-note-text`, `--mermaid-note-border`.

*(When `--mermaid-theme` is unset and any of `--mermaid-bg`, `--mermaid-primary-color`, `--mermaid-primary-border`, or `--mermaid-line-color` is defined, Meninx switches Mermaid to `theme: "base"` with your custom `themeVariables`.)*

---

## Migrating Existing Hugo YAML Bundles & Deploying

If you already write Hugo posts as YAML-frontmatter page bundles (`content/posts/<slug>/index.md` + `og.webp`), Meninx reads them without modifying your Markdown:
1. Point a `layout: "bundle"` collection at `content/posts` with `url_prefix: "/posts/"` (or `/log/`, etc.).
2. Point `build.stylesheets` at your existing CSS file (adapting selectors to the semantic classes above).
3. Run `meninx serve --site` to verify visually and `meninx build --clean` in CI.

*(Note: Meninx supports YAML `---` frontmatter only; Hugo `+++` TOML frontmatter and Hugo shortcodes are intentional non-goals.)*

### Deploying Without Vendor Lock-In

`meninx build --clean` produces a plain directory of static files (`out_dir`) with zero server-side runtime. Deploy it in any CI workflow using your host's standard upload step (Cloudflare Pages, GitHub Pages, Netlify, Caddy/Nginx, or `rsync`) — keeping deployment credentials and vendor CLIs completely outside `meninx`.
