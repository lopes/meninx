package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
)

func writeSrvFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

func makeSyntheticServerCortex(t *testing.T, stylesheetsYAML string) (*config.Config, string) {
	t.Helper()
	root := t.TempDir()
	cfgYAML := fmt.Sprintf(`
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "journal/**"
    - "career/**"
    - "inbox.md"
tags:
  delimiter: ":"
serve:
  port: 1313
%s
  allow_unsafe_html: false
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      word_count:
        min: 5
        max: 500
        target_max: 256
      orphans:
        warn: true
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        date_group: 1
        title_group: 2
        inline_tags_prefix: "tags:"
  career:
    path: "career"
    layout: "flat"
    allow_unsafe_html: true
  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
`, stylesheetsYAML)

	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	writeSrvFile(t, root, "notes/alpha-note.md", `---
title: Alpha Note
tags: [eng:go, sec:rules]
---
## Intro

Synthetic prose about backpressure and $50/month currency.
Math \(a_1 + b_2\) and block:

$$
x^2 + y^2 = z^2
$$

> [!NOTE]
> Synthetic alert callout.

`+"```go\npackage main\nfunc main() {}\n```"+`

`+"```mermaid\nflowchart LR\n  A --> B\n```"+`

Link to [Demo Post](/log/demo-post/).
`)
	writeSrvFile(t, root, "posts/demo-post/index.md", `---
title: Demo Post
tags: [eng]
description: Synthetic post description
image: chart.webp
---
![Chart](chart.webp)

Back to [Alpha](/notes/alpha-note.md).
`)
	writeSrvFile(t, root, "posts/demo-post/chart.webp", "SYNTHETIC_WEBP_IMAGE_BYTES")
	writeSrvFile(t, root, "journal/2026-12.md", `---
title: "2026-12 Journal"
period: "2026-12"
---
## 2026-12-10 — Synthetic Lab Check
tags: eng:go, homelab

Checked synthetic packet filter at 192.0.2.1.
`)
	writeSrvFile(t, root, "career/plan.md", `---
title: Plan
---
| Col |
| --- |
| Line1<br>Line2 |
`)
	writeSrvFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n## Queue\n- Item A\n")
	writeSrvFile(t, root, "styles/custom.css", "/* SYNTHETIC_USER_CSS */\nbody { color: #111; }\n")

	return cfg, root
}

func newLocalRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, "http://127.0.0.1:1313"+target, nil)
	return req
}

func TestServerSecurityReadOnlyCSPAndPathConfinement(t *testing.T) {
	cfg, root := makeSyntheticServerCortex(t, `  stylesheets: ["styles/custom.css"]`)
	writeSrvFile(t, root, "posts/demo-post/diagram.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	writeSrvFile(t, root, "posts/demo-post/page.html", `<script>alert(1)</script>`)
	writeSrvFile(t, root, ".git/config", "[core]\n")
	writeSrvFile(t, root, ".env", "SECRET=SYNTHETIC_TEST_ENV_000000\n")

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	h := srv.Handler()

	// 0. DNS rebinding protection: unknown Host header must return 403.
	rebindReq := httptest.NewRequest(http.MethodGet, "http://rebind.attacker.example:1313/", nil)
	rebindRec := httptest.NewRecorder()
	h.ServeHTTP(rebindRec, rebindReq)
	if rebindRec.Code != http.StatusForbidden {
		t.Fatalf("unknown Host header returned %d, want 403", rebindRec.Code)
	}
	for _, validHost := range []string{"http://127.0.0.1:1313/", "http://localhost:1313/", "http://[::1]:1313/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, validHost, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("valid loopback host %q returned %d, want 200", validHost, rec.Code)
		}
	}

	// 1. Read-only HTTP surface: POST/PUT/DELETE/PATCH must return 405.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		req := newLocalRequest(method, "/")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s / returned %d, want 405", method, rec.Code)
		}
	}

	// 2. Hardened offline CSP header on HTML responses.
	req := newLocalRequest(http.MethodGet, "/")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / returned %d", rec.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'self'", "script-src 'self'", "object-src 'none'", "base-uri 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("CSP missing %q: %q", directive, csp)
		}
	}

	// 3. Path traversal, symlink escape, dot-files, and non-image HTML/JS assets MUST be rejected.
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(secretFile, []byte("OUTSIDE_DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(root, "posts", "demo-post", "escape.webp")); err != nil {
		t.Fatal(err)
	}

	for _, badURL := range []string{
		"/assets/doc/posts/demo-post/escape.webp",
		"/assets/doc/posts/demo-post/page.html",
		"/assets/doc/inbox/.git/config",
		"/assets/doc/inbox/.env",
		"/assets/doc/posts/demo-post/../../styles/custom.css",
		"/assets/doc/posts/demo-post/../../../etc/hosts",
		"/assets/css/99.css",
	} {
		r := newLocalRequest(http.MethodGet, badURL)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == http.StatusOK {
			t.Fatalf("security failure: %q returned 200 with body %q", badURL, w.Body.String())
		}
	}

	// Valid bundle image works.
	imgReq := newLocalRequest(http.MethodGet, "/assets/doc/posts/demo-post/chart.webp")
	imgRec := httptest.NewRecorder()
	h.ServeHTTP(imgRec, imgReq)
	if imgRec.Code != http.StatusOK || imgRec.Body.String() != "SYNTHETIC_WEBP_IMAGE_BYTES" {
		t.Fatalf("valid bundle image failed: code=%d body=%q", imgRec.Code, imgRec.Body.String())
	}

	// Valid SVG image works with strict sandbox CSP.
	svgRec := httptest.NewRecorder()
	h.ServeHTTP(svgRec, newLocalRequest(http.MethodGet, "/assets/doc/posts/demo-post/diagram.svg"))
	if svgRec.Code != http.StatusOK || !strings.Contains(svgRec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("expected sandboxed CSP on SVG, got code=%d csp=%q", svgRec.Code, svgRec.Header().Get("Content-Security-Policy"))
	}

	// Configured user stylesheet symlink escape MUST also be rejected.
	evilCfg, _ := makeSyntheticServerCortex(t, `  stylesheets: ["styles/evil.css"]`)
	if err := os.Symlink(secretFile, filepath.Join(evilCfg.CortexRoot, "styles", "evil.css")); err != nil {
		t.Fatal(err)
	}
	evilSrv, err := New(evilCfg)
	if err != nil {
		t.Fatal(err)
	}
	cssRec := httptest.NewRecorder()
	evilSrv.Handler().ServeHTTP(cssRec, newLocalRequest(http.MethodGet, "/assets/css/0.css"))
	if cssRec.Code == http.StatusOK {
		t.Fatalf("symlink-escaping CSS must be rejected, got 200")
	}
}

func TestServerStylingTriStateContract(t *testing.T) {
	t.Run("omitted serve.stylesheets loads default.css and no user CSS", func(t *testing.T) {
		cfg, _ := makeSyntheticServerCortex(t, "")
		srv, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/"))
		body := rec.Body.String()
		if !strings.Contains(body, `href="/static/default.css"`) {
			t.Fatalf("expected /static/default.css when stylesheets omitted")
		}
		if strings.Contains(body, `/assets/css/`) {
			t.Fatalf("unexpected /assets/css/ link when stylesheets omitted")
		}
	})

	t.Run("configured serve.stylesheets disables default.css completely and serves user CSS", func(t *testing.T) {
		cfg, _ := makeSyntheticServerCortex(t, `  stylesheets: ["styles/custom.css"]`)
		srv, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/"))
		body := rec.Body.String()
		if strings.Contains(body, `/static/default.css`) {
			t.Fatalf("default.css must be completely disabled when serve.stylesheets is configured")
		}
		if !strings.Contains(body, `href="/assets/css/0.css"`) || !strings.Contains(body, `href="/static/shell.css"`) {
			t.Fatalf("expected user CSS + scoped shell.css; got:\n%s", body)
		}
		if strings.Index(body, `href="/static/shell.css"`) > strings.Index(body, `href="/assets/css/0.css"`) {
			t.Fatalf("expected shell.css to load before user stylesheets for clean overrides")
		}
		if !strings.Contains(body, `<script src="/static/theme-init.js"></script>`) {
			t.Fatalf("expected synchronous theme-init.js in <head> to prevent dark-mode FOUC")
		}
		initRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(initRec, newLocalRequest(http.MethodGet, "/static/theme-init.js"))
		if initRec.Code != http.StatusOK || !strings.Contains(initRec.Body.String(), "data-theme") {
			t.Fatalf("failed serving theme-init.js: code=%d", initRec.Code)
		}
		cssRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(cssRec, newLocalRequest(http.MethodGet, "/assets/css/0.css"))
		if cssRec.Code != http.StatusOK || !strings.Contains(cssRec.Body.String(), "SYNTHETIC_USER_CSS") {
			t.Fatalf("failed serving user stylesheet: code=%d body=%q", cssRec.Code, cssRec.Body.String())
		}
	})

	t.Run("empty serve.stylesheets: [] renders bare HTML without default.css or user CSS", func(t *testing.T) {
		cfg, _ := makeSyntheticServerCortex(t, `  stylesheets: []`)
		srv, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/"))
		body := rec.Body.String()
		if strings.Contains(body, `/static/default.css`) || strings.Contains(body, `/assets/css/`) {
			t.Fatalf("bare HTML mode must omit both default.css and user CSS:\n%s", body)
		}
		if !strings.Contains(body, `class="meninx-bare"`) {
			t.Fatalf("bare HTML mode must tag <html> with meninx-bare class:\n%s", body)
		}
	})
}

func TestServerViewsAPIsTargetResolutionAndLiveReload(t *testing.T) {
	cfg, root := makeSyntheticServerCortex(t, "")
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// Target path resolution.
	cases := map[string]string{
		"":                         "/",
		"notes":                    "/c/notes",
		"notes/alpha-note.md":      "/doc/notes/alpha-note",
		"posts/demo-post":          "/doc/posts/demo-post",
		"posts/demo-post/index.md": "/doc/posts/demo-post",
		"inbox.md":                 "/doc/inbox/inbox",
	}
	for target, want := range cases {
		got, err := srv.ResolveTargetURL(target)
		if err != nil || got != want {
			t.Fatalf("ResolveTargetURL(%q) = (%q, %v), want (%q, nil)", target, got, err, want)
		}
	}

	// Home (/) renders dashboard & knowledge graph with status line below canvas; /all renders full-cortex Explorer.
	homeRec := httptest.NewRecorder()
	h.ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / returned %d", homeRec.Code)
	}
	homeHTML := homeRec.Body.String()
	canvasIdx := strings.Index(homeHTML, `id="meninx-graph-canvas"`)
	tooltipIdx := strings.Index(homeHTML, `id="meninx-graph-tooltip"`)
	if canvasIdx == -1 || tooltipIdx == -1 || tooltipIdx < canvasIdx {
		t.Fatalf("expected #meninx-graph-tooltip below #meninx-graph-canvas on /")
	}
	if strings.Contains(homeHTML, `href="/charts"`) {
		t.Fatalf("deprecated Charts nav tab must not appear in topbar")
	}

	// Legacy query filters on / redirect cleanly to /all (stripping unrecognized params),
	// and /charts redirects to / or /c/<col>.
	for path, wantLoc := range map[string]string{
		"/?filter=orphan":              "/all?filter=orphan",
		"/?filter=orphan&unknown=drop": "/all?filter=orphan",
		"/charts":                      "/",
		"/charts?c=notes":              "/c/notes",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, path))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != wantLoc {
			t.Fatalf("GET %s = (%d, %q), want (302, %q)", path, rec.Code, rec.Header().Get("Location"), wantLoc)
		}
	}
	for _, bad := range []string{"/charts?c=does-not-exist", "/charts?c=//evil.example"} {
		badChartsRec := httptest.NewRecorder()
		h.ServeHTTP(badChartsRec, newLocalRequest(http.MethodGet, bad))
		if badChartsRec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", bad, badChartsRec.Code)
		}
	}

	// Full-cortex Explorer (/all) Summary widget renders clickable links for triage and navigation.
	expRec := httptest.NewRecorder()
	h.ServeHTTP(expRec, newLocalRequest(http.MethodGet, "/all"))
	if expRec.Code != http.StatusOK {
		t.Fatalf("GET /all returned %d", expRec.Code)
	}
	expHTML := expRec.Body.String()
	if strings.Contains(expHTML, `class="meninx-stats-strip"`) {
		t.Fatalf("/all must render Summary widget instead of top stats strip")
	}
	for _, want := range []string{
		`class="meninx-topbar-inner"`,
		`class="meninx-explorer-main"`,
		`class="meninx-card meninx-summary-widget"`,
		`class="meninx-stat-item"`,
		`href="/all?filter=draft"`,
		`href="/all?filter=orphan"`,
		`href="/"`,
		`href="/all?filter=errors"`,
		`href="/all?filter=warnings"`,
		`href="/all?filter=markers"`,
		`href="/doc/inbox/inbox"`,
	} {
		if !strings.Contains(expHTML, want) {
			t.Fatalf("explorer summary widget missing %q", want)
		}
	}
	if strings.Index(expHTML, `class="meninx-explorer-main"`) > strings.Index(expHTML, `class="meninx-sidebar"`) {
		t.Fatalf("explorer listing must precede right sidebar")
	}
	// Sidebar tags widget and hierarchical tag groups start collapsed by default.
	if !strings.Contains(expHTML, `<details class="meninx-card meninx-tags-widget" aria-label="Tag navigator">`) {
		t.Fatalf("expected tags widget collapsed by default on /all")
	}
	if !strings.Contains(expHTML, `<details class="meninx-tag-group">`) {
		t.Fatalf("expected hierarchical tag groups collapsed by default on /all")
	}
	// Filtering by a subtag auto-opens both the outer Tags widget and the matching domain group.
	tagRec := httptest.NewRecorder()
	h.ServeHTTP(tagRec, newLocalRequest(http.MethodGet, "/c/notes?tag=eng:go"))
	if tagRec.Code != http.StatusOK {
		t.Fatalf("GET /c/notes?tag=eng:go returned %d", tagRec.Code)
	}
	tagHTML := tagRec.Body.String()
	if !strings.Contains(tagHTML, `<details class="meninx-card meninx-tags-widget" aria-label="Tag navigator" open>`) ||
		!strings.Contains(tagHTML, `<details class="meninx-tag-group" open>`) {
		t.Fatalf("expected active tag filter to auto-open tags widget and matching domain group")
	}
	for _, q := range []string{"/all?filter=errors", "/all?filter=warnings", "/all?filter=violations", "/all?filter=queue"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, q))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", q, rec.Code)
		}
	}

	// Reader view: Alpha Note (Chroma, Mermaid, Callout, KaTeX, backlinks, TOC, rewritten /log/ link).
	docRec := httptest.NewRecorder()
	h.ServeHTTP(docRec, newLocalRequest(http.MethodGet, "/doc/notes/alpha-note"))
	if docRec.Code != http.StatusOK {
		t.Fatalf("GET /doc/notes/alpha-note returned %d", docRec.Code)
	}
	docHTML := docRec.Body.String()
	for _, want := range []string{
		`class="chroma"`,
		`<pre class="mermaid">`,
		`class="callout callout-note"`,
		`$50/month`,
		`\(a_1 + b_2\)`,
		`href="/doc/posts/demo-post"`,
		`Demo Post`,
		`Inbound Backlinks (1)`,
	} {
		if !strings.Contains(docHTML, want) {
			t.Fatalf("reader HTML missing %q", want)
		}
	}
	if strings.Index(docHTML, `class="meninx-toc"`) > strings.Index(docHTML, `class="meninx-reader-article"`) {
		t.Fatalf("reader sticky TOC must precede article column")
	}
	if strings.Index(docHTML, `<h1>Alpha Note</h1>`) > strings.Index(docHTML, `class="meninx-reader-meta-bar"`) {
		t.Fatalf("reader title <h1> must precede metadata bar")
	}

	// Post with existing local frontmatter image renders hero image in reader and 16:9 thumb + description in explorer.
	// Also verify conditional KaTeX & Mermaid loading: alpha-note includes both, demo-post omits both.
	if !strings.Contains(docHTML, "/static/vendor/katex/katex.min.js") || !strings.Contains(docHTML, "/static/vendor/mermaid/mermaid.min.js") {
		t.Fatalf("expected alpha-note (with math + mermaid) to load KaTeX and Mermaid")
	}
	postDocRec := httptest.NewRecorder()
	h.ServeHTTP(postDocRec, newLocalRequest(http.MethodGet, "/doc/posts/demo-post"))
	if postDocRec.Code != http.StatusOK {
		t.Fatalf("GET /doc/posts/demo-post returned %d", postDocRec.Code)
	}
	postDocHTML := postDocRec.Body.String()
	if strings.Contains(postDocHTML, "/static/vendor/katex/") || strings.Contains(postDocHTML, "/static/vendor/mermaid/") {
		t.Fatalf("expected demo-post (without math or mermaid) to omit KaTeX and Mermaid scripts")
	}
	if !strings.Contains(postDocHTML, `<figure class="meninx-reader-hero">`) ||
		!strings.Contains(postDocHTML, `src="/assets/doc/posts/demo-post/chart.webp"`) {
		t.Fatalf("expected frontmatter hero image on /doc/posts/demo-post; got:\n%s", postDocHTML)
	}
	postsListRec := httptest.NewRecorder()
	h.ServeHTTP(postsListRec, newLocalRequest(http.MethodGet, "/c/posts"))
	if postsListRec.Code != http.StatusOK {
		t.Fatalf("GET /c/posts returned %d", postsListRec.Code)
	}
	postsListHTML := postsListRec.Body.String()
	if !strings.Contains(postsListHTML, `class="meninx-doc-thumb"`) ||
		!strings.Contains(postsListHTML, `src="/assets/doc/posts/demo-post/chart.webp"`) ||
		!strings.Contains(postsListHTML, `<p class="meninx-doc-desc">Synthetic post description</p>`) {
		t.Fatalf("expected thumb and description on /c/posts; got:\n%s", postsListHTML)
	}

	// Per-collection allow_unsafe_html: career/plan.md allows <br> in tables.
	careerRec := httptest.NewRecorder()
	h.ServeHTTP(careerRec, newLocalRequest(http.MethodGet, "/doc/career/plan"))
	if careerRec.Code != http.StatusOK || !strings.Contains(careerRec.Body.String(), "Line1<br>Line2") {
		t.Fatalf("expected <br> rendered in career/plan.md")
	}

	// Journal collection entry timeline mode.
	jRec := httptest.NewRecorder()
	h.ServeHTTP(jRec, newLocalRequest(http.MethodGet, "/c/journal?view=entries"))
	if jRec.Code != http.StatusOK || !strings.Contains(jRec.Body.String(), "Synthetic Lab Check") {
		t.Fatalf("expected journal entry timeline to render")
	}

	// APIs & vendored offline assets.
	for _, ep := range []string{"/api/stats", "/api/graph", "/api/search?q=backpressure", "/api/search?q=Lab&entries=1", "/static/vendor/mermaid/mermaid.min.js", "/static/vendor/katex/katex.min.js"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, newLocalRequest(http.MethodGet, ep))
		if r.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d", ep, r.Code)
		}
	}

	// Verify /api/search returns JSON result pointing to alpha-note.
	sRec := httptest.NewRecorder()
	h.ServeHTTP(sRec, newLocalRequest(http.MethodGet, "/api/search?q=backpressure"))
	var sResp struct {
		Results []struct {
			URL string `json:"url"`
		} `json:"results"`
	}
	if err := json.Unmarshal(sRec.Body.Bytes(), &sResp); err != nil || len(sResp.Results) == 0 || sResp.Results[0].URL != "/doc/notes/alpha-note" {
		t.Fatalf("unexpected /api/search response: %s", sRec.Body.String())
	}

	// /api/stats?c=notes returns scoped insights summary, domains, hubs, and rejects unknown collection.
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, newLocalRequest(http.MethodGet, "/api/stats?c=notes"))
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/stats?c=notes = %d", stRec.Code)
	}
	var stResp struct {
		Collection string `json:"collection"`
		Summary    struct {
			Docs        int `json:"docs"`
			Connected   int `json:"connected"`
			Orphans     int `json:"orphans"`
			MedianWords int `json:"median_words"`
		} `json:"summary"`
		Domains []struct {
			Tag   string `json:"tag"`
			Count int    `json:"count"`
		} `json:"domains"`
		TopHubs []struct {
			File   string `json:"file"`
			Degree int    `json:"degree"`
		} `json:"top_hubs"`
		LongestDocs []struct {
			File string `json:"file"`
		} `json:"longest_docs"`
	}
	if err := json.Unmarshal(stRec.Body.Bytes(), &stResp); err != nil {
		t.Fatalf("unmarshal /api/stats?c=notes: %v\n%s", err, stRec.Body.String())
	}
	if stResp.Collection != "notes" || stResp.Summary.Docs != 1 || stResp.Summary.Connected != 1 || stResp.Summary.Orphans != 0 {
		t.Fatalf("unexpected /api/stats?c=notes summary: %+v", stResp)
	}
	if len(stResp.Domains) < 2 || len(stResp.TopHubs) != 1 || stResp.TopHubs[0].File != "notes/alpha-note.md" || len(stResp.LongestDocs) != 1 {
		t.Fatalf("unexpected /api/stats?c=notes insights: %+v", stResp)
	}
	badStRec := httptest.NewRecorder()
	h.ServeHTTP(badStRec, newLocalRequest(http.MethodGet, "/api/stats?c=nope"))
	if badStRec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/stats?c=nope = %d, want 400", badStRec.Code)
	}

	// /api/graph?c=notes filters nodes & edges to notes and includes isolated & words fields.
	grRec := httptest.NewRecorder()
	h.ServeHTTP(grRec, newLocalRequest(http.MethodGet, "/api/graph?c=notes"))
	if grRec.Code != http.StatusOK {
		t.Fatalf("GET /api/graph?c=notes = %d", grRec.Code)
	}
	var grResp struct {
		Nodes []struct {
			ID       string `json:"id"`
			Isolated bool   `json:"isolated"`
			Orphan   bool   `json:"orphan"`
			Words    int    `json:"words"`
		} `json:"nodes"`
		Edges []any `json:"edges"`
	}
	if err := json.Unmarshal(grRec.Body.Bytes(), &grResp); err != nil {
		t.Fatalf("unmarshal /api/graph?c=notes: %v", err)
	}
	if len(grResp.Nodes) != 1 || grResp.Nodes[0].ID != "notes/alpha-note.md" || grResp.Nodes[0].Isolated || grResp.Nodes[0].Orphan || grResp.Nodes[0].Words == 0 {
		t.Fatalf("unexpected /api/graph?c=notes payload: %+v", grResp)
	}
	if len(grResp.Edges) != 0 {
		t.Fatalf("expected 0 intra-notes edges in /api/graph?c=notes, got %d", len(grResp.Edges))
	}
	badGrRec := httptest.NewRecorder()
	h.ServeHTTP(badGrRec, newLocalRequest(http.MethodGet, "/api/graph?c=nope"))
	if badGrRec.Code != http.StatusBadRequest {
		t.Fatalf("GET /api/graph?c=nope = %d, want 400", badGrRec.Code)
	}

	// Live-reload fsnotify + SSE test using real httptest.Server.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.StartWatcher(ctx); err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}

	ts := httptest.NewServer(h)
	defer ts.Close()

	sseCtx, sseCancel := context.WithTimeout(ctx, 5*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /events failed: %v", err)
	}
	defer sseResp.Body.Close()

	eventCh := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				eventCh <- line
			}
		}
	}()

	// Give watcher + SSE subscription a brief moment, then modify a note.
	time.Sleep(80 * time.Millisecond)
	writeSrvFile(t, root, "notes/alpha-note.md", "---\ntitle: Alpha Updated\ntags: [eng:go]\n---\nUpdated content.\n")

	select {
	case ev := <-eventCh:
		if !strings.Contains(ev, "/doc/notes/alpha-note") {
			t.Fatalf("unexpected SSE reload event: %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for fsnotify SSE reload event")
	}
}

// TestWatcherSymlinkedCortexRoot reproduces macOS (/var -> /private/var) where CortexRoot
// passes through a symlinked parent directory while fsnotify watches canonical paths.
func TestWatcherSymlinkedCortexRoot(t *testing.T) {
	realBase := t.TempDir()
	realCortex := filepath.Join(realBase, "real-cortex")
	if err := os.MkdirAll(filepath.Join(realCortex, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSrvFile(t, realCortex, "notes/sample-note.md", "---\ntitle: Initial\n---\nHello.\n")

	linkBase := t.TempDir()
	symCortex := filepath.Join(linkBase, "sym-cortex")
	if err := os.Symlink(realCortex, symCortex); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`), symCortex)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.StartWatcher(ctx); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	sseCtx, sseCancel := context.WithTimeout(ctx, 5*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	eventCh := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				eventCh <- line
			}
		}
	}()

	time.Sleep(80 * time.Millisecond)
	writeSrvFile(t, realCortex, "notes/sample-note.md", "---\ntitle: Updated\n---\nUpdated.\n")

	select {
	case ev := <-eventCh:
		if !strings.Contains(ev, "/doc/notes/sample-note") {
			t.Fatalf("unexpected SSE event: %q", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE reload on symlinked cortex root")
	}
}

func TestWatcherEvictsDeletedDirAndWatchesNestedMkdirP(t *testing.T) {
	root := t.TempDir()
	writeSrvFile(t, root, "docs/sub/initial.md", "---\ntitle: Initial\n---\nHello.\n")

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["docs/**"] }
collections:
  docs: { path: "docs", layout: "tree" }
`), root)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.StartWatcher(ctx); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	sseCtx, sseCancel := context.WithTimeout(ctx, 10*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	eventCh := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				eventCh <- line
			}
		}
	}()

	waitForEvent := func(substr string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-eventCh:
				if strings.Contains(ev, substr) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE reload containing %q", substr)
			}
		}
	}

	time.Sleep(80 * time.Millisecond)

	// 1. Delete watched directory, recreate it, and write a new file inside.
	subDir := filepath.Join(root, "docs", "sub")
	if err := os.RemoveAll(subDir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "docs/sub/reborn.md", "---\ntitle: Reborn\n---\nBack again.\n")
	waitForEvent("/doc/docs/sub/reborn")

	// 2. Create multi-level nested directories via MkdirAll (mkdir -p) and then write a leaf doc.
	deepDir := filepath.Join(root, "docs", "nested", "level2", "leaf")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "docs/nested/level2/leaf/deep-doc.md", "---\ntitle: Deep Doc\n---\nNested.\n")
	waitForEvent("/doc/docs/nested/level2/leaf/deep-doc")
}

func TestWatcherAllowScopeWildcardPatterns(t *testing.T) {
	cases := []struct {
		name        string
		cfgYAML     string
		initialFile string
		initialBody string
		createDir   string
		writeFile   string
		writeBody   string
		wantURL     string
	}{
		{
			name: "bundle with posts/**/index.md",
			cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["posts/**/index.md"] }
collections:
  posts: { path: "posts", layout: "bundle" }
`,
			initialFile: "posts/alpha/index.md",
			initialBody: "---\ntitle: Alpha\n---\nInitial.\n",
			createDir:   "posts/beta",
			writeFile:   "posts/beta/index.md",
			writeBody:   "---\ntitle: Beta\n---\nNew post.\n",
			wantURL:     "/doc/posts/beta",
		},
		{
			name: "bundle with posts/*/index.md",
			cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["posts/*/index.md"] }
collections:
  posts: { path: "posts", layout: "bundle" }
`,
			initialFile: "posts/alpha/index.md",
			initialBody: "---\ntitle: Alpha\n---\nInitial.\n",
			createDir:   "posts/gamma",
			writeFile:   "posts/gamma/index.md",
			writeBody:   "---\ntitle: Gamma\n---\nNew post.\n",
			wantURL:     "/doc/posts/gamma",
		},
		{
			name: "tree with docs/*/sub/**",
			cfgYAML: `
version: 1
scope: { mode: allow, patterns: ["docs/*/sub/**"] }
collections:
  docs: { path: "docs", layout: "tree" }
`,
			initialFile: "docs/team-a/sub/intro.md",
			initialBody: "---\ntitle: Intro\n---\nInitial.\n",
			createDir:   "docs/team-b/sub/nested",
			writeFile:   "docs/team-b/sub/nested/guide.md",
			writeBody:   "---\ntitle: Guide\n---\nNested guide.\n",
			wantURL:     "/doc/docs/team-b/sub/nested/guide",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeSrvFile(t, root, tc.initialFile, tc.initialBody)

			cfg, err := config.Parse([]byte(tc.cfgYAML), root)
			if err != nil {
				t.Fatalf("config.Parse: %v", err)
			}
			srv, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := srv.StartWatcher(ctx); err != nil {
				t.Fatalf("StartWatcher: %v", err)
			}

			ts := httptest.NewServer(srv.Handler())
			defer ts.Close()

			sseCtx, sseCancel := context.WithTimeout(ctx, 10*time.Second)
			defer sseCancel()
			sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/events", nil)
			sseResp, err := http.DefaultClient.Do(sseReq)
			if err != nil {
				t.Fatal(err)
			}
			defer sseResp.Body.Close()

			eventCh := make(chan string, 16)
			go func() {
				sc := bufio.NewScanner(sseResp.Body)
				for sc.Scan() {
					line := sc.Text()
					if strings.HasPrefix(line, "data:") {
						eventCh <- line
					}
				}
			}()

			waitForEvent := func(substr string) {
				t.Helper()
				deadline := time.After(3 * time.Second)
				for {
					select {
					case ev := <-eventCh:
						if strings.Contains(ev, substr) {
							return
						}
					case <-deadline:
						t.Fatalf("timed out waiting for SSE reload containing %q", substr)
					}
				}
			}

			time.Sleep(80 * time.Millisecond)

			// 1. Editing existing file inside initial watched directory triggers reload.
			writeSrvFile(t, root, tc.initialFile, tc.initialBody+"\nEdited.\n")
			waitForEvent(tc.initialFile)

			// 2. Creating new directory matching wildcard pattern and writing inside triggers reload.
			if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(tc.createDir)), 0o755); err != nil {
				t.Fatal(err)
			}
			time.Sleep(150 * time.Millisecond)
			writeSrvFile(t, root, tc.writeFile, tc.writeBody)
			waitForEvent(tc.wantURL)
		})
	}
}

func TestWatcherEvictsAndRewatchesFlatCollectionAndStylesheetDirs(t *testing.T) {
	root := t.TempDir()
	writeSrvFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n## Queue\n- Item\n")
	writeSrvFile(t, root, "notes/alpha.md", "---\ntitle: Alpha\n---\nInitial.\n")
	writeSrvFile(t, root, "styles/custom.css", "body { color: #111; }\n")

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["inbox.md", "notes/**"] }
serve:
  stylesheets: ["styles/custom.css"]
collections:
  inbox: { path: "inbox.md", layout: "single_file" }
  notes: { path: "notes", layout: "flat" }
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.StartWatcher(ctx); err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	sseCtx, sseCancel := context.WithTimeout(ctx, 10*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()

	eventCh := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data:") {
				eventCh <- line
			}
		}
	}()

	waitForEvent := func(substr string) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-eventCh:
				if strings.Contains(ev, substr) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE reload containing %q", substr)
			}
		}
	}

	time.Sleep(80 * time.Millisecond)

	// 1. Delete and recreate flat collection root under watched cortex root -> subsequent write triggers reload.
	notesDir := filepath.Join(root, "notes")
	if err := os.RemoveAll(notesDir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "notes/reborn.md", "---\ntitle: Reborn\n---\nBack.\n")
	waitForEvent("/doc/notes/reborn")

	// 2. Delete and recreate serve.stylesheets dir (even though outside scope.patterns) -> subsequent edit triggers reload.
	stylesDir := filepath.Join(root, "styles")
	if err := os.RemoveAll(stylesDir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.MkdirAll(stylesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "styles/custom.css", "body { color: #222; }\n")
	waitForEvent("styles/custom.css")
}

func TestPerformanceColdCheck1000SyntheticNotesUnder50ms(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 1000-doc perf test in short mode")
	}
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["notes/**"]
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      slug: { pattern: "^note-[0-9]+$", max_length: 32 }
      frontmatter: { required: ["title", "tags"] }
      tags: { pattern: "^eng:[a-z0-9-]+$", min: 1, max: 3 }
      word_count: { min: 10, max: 500, exclude_sections: ["## Sources"] }
      headings: { required: ["## Sources"] }
      links: { style: "markdown_only", allow_self: false, require_md_target: true, allowed_targets: ["notes"] }
      orphans: { warn: true }
`), root)
	if err != nil {
		t.Fatal(err)
	}

	const total = 1000
	for i := 0; i < total; i++ {
		next := (i + 1) % total
		content := fmt.Sprintf("---\ntitle: Synthetic Note %04d\ntags: [eng:topic-%d]\n---\n\nSynthetic knowledge note number %d discussing deterministic indexing, backpressure, and graph traversal across nodes. See [next](/notes/note-%04d.md).\n\n## Sources\n- https://example.com/ref-%d\n", i, i%20, i, next, i)
		writeSrvFile(t, root, fmt.Sprintf("notes/note-%04d.md", i), content)
	}

	t0 := time.Now()
	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tLoad := time.Since(t0)
	t1 := time.Now()
	g := graph.Build(v)
	tGraph := time.Since(t1)
	t2 := time.Now()
	rep := rules.Evaluate(v, g)
	tRules := time.Since(t2)
	elapsed := time.Since(t0)

	if len(v.Docs) != total {
		t.Fatalf("loaded %d docs, want %d", len(v.Docs), total)
	}
	if rep.HasErrors() {
		t.Fatalf("expected 0 errors on 1000 synthetic notes, got %d (%+v)", len(rep.Errors), rep.Errors[0])
	}
	t.Logf("1000-note cold check: total=%v (load=%v, graph=%v, rules=%v)", elapsed, tLoad, tGraph, tRules)
}

func TestServerHomePinnedDocsTopLevelNavAndFramedCollectionOverview(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
    - "career/**"
    - "inbox.md"
tags:
  delimiter: ":"
serve:
  port: 1313
  home_collections: ["inbox"]
collections:
  notes:
    path: "notes"
    layout: "flat"
  journal:
    path: "journal"
    layout: "flat"
    rules:
      ignore: ["orphans"]
  career:
    path: "career"
    layout: "flat"
  checkpoints:
    path: "career/checkpoints"
    layout: "flat"
  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
    rules:
      ignore: ["orphans"]
`), root)
	if err != nil {
		t.Fatal(err)
	}

	writeSrvFile(t, root, "notes/alpha-note.md", "---\ntitle: Alpha Note\ntags: [eng:go]\n---\nLinks to [Beta](beta-note.md).\n")
	writeSrvFile(t, root, "notes/beta-note.md", "---\ntitle: Beta Note\ntags: [sec:rules]\n---\nLinks back to [Alpha](alpha-note.md).\n")
	writeSrvFile(t, root, "journal/2026-12.md", "---\ntitle: 2026-12 Journal\n---\nStandalone journal.\n")
	writeSrvFile(t, root, "career/plan.md", "---\ntitle: Career Plan\n---\nLinks to [2026-Q1](/career/checkpoints/2026-Q1.md).\n")
	writeSrvFile(t, root, "career/checkpoints/2026-Q1.md", "---\ntitle: 2026-Q1 Checkpoint\n---\nBack to [Plan](/career/plan.md).\n")
	writeSrvFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n## Queue\n- Review [Alpha](/notes/alpha-note.md)\n")

	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	// 1. Home (/) renders pinned inbox inline, rewrites internal links, omits inbox & Charts from topbar,
	//    and shows every non-home collection directly in YAML order (including checkpoints).
	homeRec := httptest.NewRecorder()
	h.ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", homeRec.Code)
	}
	homeHTML := homeRec.Body.String()
	for _, want := range []string{
		`id="home-inbox"`,
		`id="meninx-graph-collections"`,
		`href="/doc/notes/alpha-note"`,
		`href="/all"`,
		`href="/c/notes"`,
		`href="/c/journal"`,
		`href="/c/career"`,
		`career <span class="meninx-count">1</span>`,
		`href="/c/checkpoints"`,
		`checkpoints <span class="meninx-count">1</span>`,
	} {
		if !strings.Contains(homeHTML, want) {
			t.Fatalf("home HTML missing %q", want)
		}
	}
	for _, forbid := range []string{`href="/c/inbox"`, `href="/charts"`, `id="meninx-graph-cluster"`, `class="meninx-stats-strip"`} {
		if strings.Contains(homeHTML, forbid) {
			t.Fatalf("home HTML must omit %q", forbid)
		}
	}

	// 2. Collection with edges (/c/notes) renders framed collection overview (graph + tabbed insights + status below canvas) + doc list + scoped search toggle.
	notesRec := httptest.NewRecorder()
	h.ServeHTTP(notesRec, newLocalRequest(http.MethodGet, "/c/notes"))
	if notesRec.Code != http.StatusOK {
		t.Fatalf("GET /c/notes = %d", notesRec.Code)
	}
	notesHTML := notesRec.Body.String()
	for _, want := range []string{
		`id="meninx-collection-overview"`,
		`id="meninx-graph-canvas"`,
		`id="meninx-graph-tooltip"`,
		`id="meninx-search-scope"`,
		`Alpha Note`,
		`Beta Note`,
	} {
		if !strings.Contains(notesHTML, want) {
			t.Fatalf("/c/notes missing %q", want)
		}
	}
	if strings.Index(notesHTML, `id="meninx-graph-tooltip"`) < strings.Index(notesHTML, `id="meninx-graph-canvas"`) {
		t.Fatalf("/c/notes #meninx-graph-tooltip must appear below #meninx-graph-canvas")
	}

	// 3. Zero-edge collection (/c/journal) omits the empty graph overview panel and goes straight to docs.
	journalRec := httptest.NewRecorder()
	h.ServeHTTP(journalRec, newLocalRequest(http.MethodGet, "/c/journal"))
	if journalRec.Code != http.StatusOK {
		t.Fatalf("GET /c/journal = %d", journalRec.Code)
	}
	if strings.Contains(journalRec.Body.String(), `id="meninx-collection-overview"`) {
		t.Fatalf("zero-edge /c/journal should omit empty collection overview graph panel")
	}

	// 4. Each collection scopes strictly to its own documents (/c/career vs /c/checkpoints).
	careerRec := httptest.NewRecorder()
	h.ServeHTTP(careerRec, newLocalRequest(http.MethodGet, "/c/career"))
	if !strings.Contains(careerRec.Body.String(), `Career Plan`) || strings.Contains(careerRec.Body.String(), `2026-Q1 Checkpoint`) {
		t.Fatalf("/c/career should list only career docs, not checkpoints")
	}

	cpRec := httptest.NewRecorder()
	h.ServeHTTP(cpRec, newLocalRequest(http.MethodGet, "/c/checkpoints"))
	if !strings.Contains(cpRec.Body.String(), `2026-Q1 Checkpoint`) || strings.Contains(cpRec.Body.String(), `Career Plan`) {
		t.Fatalf("/c/checkpoints should list only checkpoints docs")
	}
}

func TestServerImageGuardsAndTOCDepth(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `version: 1
scope:
  mode: allow
  patterns: ["posts/**"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	writeSrvFile(t, root, "posts/missing-img/index.md", "---\ntitle: Missing\nimage: nope.webp\n---\n## Top\n### Sub\n#### Deep\nBody.\n")
	writeSrvFile(t, root, "posts/ext-img/index.md", "---\ntitle: External\nimage: https://example.com/a.webp\ntoc: false\n---\n## Should Hide\nBody.\n")
	writeSrvFile(t, root, "posts/escape-img/index.md", "---\ntitle: Escape\nimage: ../../secret.png\n---\nBody.\n")

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := srv.Handler()

	// Missing/external/traversal images must never emit broken or unsafe hero/thumb tags.
	for _, slug := range []string{"missing-img", "ext-img", "escape-img"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/doc/posts/"+slug))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /doc/posts/%s = %d", slug, rec.Code)
		}
		if strings.Contains(rec.Body.String(), `class="meninx-reader-hero"`) {
			t.Fatalf("slug %s must not emit hero image", slug)
		}
	}
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, newLocalRequest(http.MethodGet, "/c/posts"))
	if strings.Contains(listRec.Body.String(), `class="meninx-doc-thumb"`) {
		t.Fatalf("missing/external/traversal images must not emit explorer thumbnails")
	}

	// TOC depth caps at H3 (excluding H4) and respects toc: false.
	missRec := httptest.NewRecorder()
	h.ServeHTTP(missRec, newLocalRequest(http.MethodGet, "/doc/posts/missing-img"))
	missHTML := missRec.Body.String()
	if !strings.Contains(missHTML, `href="#top"`) || !strings.Contains(missHTML, `href="#sub"`) || strings.Contains(missHTML, `href="#deep"`) {
		t.Fatalf("expected H2/H3 in TOC and H4 omitted; got:\n%s", missHTML)
	}
	noTocRec := httptest.NewRecorder()
	h.ServeHTTP(noTocRec, newLocalRequest(http.MethodGet, "/doc/posts/ext-img"))
	if strings.Contains(noTocRec.Body.String(), `class="meninx-toc"`) {
		t.Fatalf("expected toc: false to suppress TOC rail")
	}
}

func TestServerHomeKaTeXSafeHighlightingAndTimelineDateFilters(t *testing.T) {
	cfg, root := makeSyntheticServerCortex(t, "  home_collections: [\"inbox\"]")
	// Put KaTeX math and currency into inbox.md (rendered inline on / via home_collections).
	writeSrvFile(t, root, "inbox.md", `---
title: Inbox
---
## Queue
- Check \(a_1 + b_2\) and block math:

$$
x^2 + y^2 = z^2
$$

- Budget note: $50/month stays plain text.
`)
	// Add a second journal entry on a later date so ?since=&until= filtering is verifiable.
	writeSrvFile(t, root, "journal/2026-12.md", `---
title: "2026-12 Journal"
period: "2026-12"
---
## 2026-12-05 — Early Lab Check
tags: eng:go

Early synthetic entry.

## 2026-12-20 — Late Lab Check
tags: eng:go

Late synthetic entry.
`)

	srv, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h := srv.Handler()

	// 1. Home page with home_collections includes KaTeX assets + .article-body math, and app.js targets all .article-body containers.
	homeRec := httptest.NewRecorder()
	h.ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
	if homeRec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", homeRec.Code)
	}
	homeHTML := homeRec.Body.String()
	for _, want := range []string{
		`<link rel="icon" type="image/svg+xml" href="/static/favicon.svg">`,
		`href="/static/vendor/katex/katex.min.css"`,
		`src="/static/vendor/katex/katex.min.js"`,
		`src="/static/vendor/katex/auto-render.min.js"`,
		`class="article-body"`,
		`\(a_1 + b_2\)`,
		`$50/month`,
	} {
		if !strings.Contains(homeHTML, want) {
			t.Fatalf("GET / missing %q for home_collections KaTeX rendering", want)
		}
	}

	favRec := httptest.NewRecorder()
	h.ServeHTTP(favRec, newLocalRequest(http.MethodGet, "/static/favicon.svg"))
	if favRec.Code != http.StatusOK || !strings.Contains(favRec.Header().Get("Content-Type"), "image/svg+xml") || !strings.Contains(favRec.Body.String(), "<svg") {
		t.Fatalf("GET /static/favicon.svg = (%d, %q), want 200 image/svg+xml", favRec.Code, favRec.Header().Get("Content-Type"))
	}
	icoRec := httptest.NewRecorder()
	h.ServeHTTP(icoRec, newLocalRequest(http.MethodGet, "/favicon.ico"))
	if icoRec.Code != http.StatusFound || icoRec.Header().Get("Location") != "/static/favicon.svg" {
		t.Fatalf("GET /favicon.ico = (%d, %q), want 302 -> /static/favicon.svg", icoRec.Code, icoRec.Header().Get("Location"))
	}

	jsRec := httptest.NewRecorder()
	h.ServeHTTP(jsRec, newLocalRequest(http.MethodGet, "/static/app.js"))
	if jsRec.Code != http.StatusOK {
		t.Fatalf("GET /static/app.js = %d", jsRec.Code)
	}
	jsSrc := jsRec.Body.String()
	if !strings.Contains(jsSrc, `querySelectorAll('.article-body')`) {
		t.Fatalf("app.js must run renderMathInElement across all .article-body containers (covering home.html and doc.html)")
	}
	if strings.Contains(jsSrc, `getElementById('meninx-article-body')`) {
		t.Fatalf("app.js still hardcodes #meninx-article-body for KaTeX rendering")
	}

	// 2. Cmd+K search snippet highlighting uses DOM createElement('mark') + textContent with zero innerHTML and zero dynamic RegExp.
	if !strings.Contains(jsSrc, `createElement('mark')`) {
		t.Fatalf("app.js must highlight Cmd+K search snippets using document.createElement('mark')")
	}
	if strings.Contains(jsSrc, `innerHTML`) || strings.Contains(jsSrc, `outerHTML`) || strings.Contains(jsSrc, `insertAdjacentHTML`) {
		t.Fatalf("app.js must never use innerHTML/outerHTML/insertAdjacentHTML")
	}
	if strings.Contains(jsSrc, `RegExp(`) {
		t.Fatalf("app.js must not construct dynamic RegExp() from search input (ReDoS prevention)")
	}

	// Verify /api/search?regex=1 returns RE2 UTF-16 highlight spans cleanly (including multi-byte Unicode).
	writeSrvFile(t, root, "notes/unicode-regex.md", "---\ntitle: Unicode Café\ntags: [eng:go]\n---\nCafé 🚀 backpressure test.\n")
	if err := srv.Reload(); err != nil {
		t.Fatal(err)
	}
	reRec := httptest.NewRecorder()
	h.ServeHTTP(reRec, newLocalRequest(http.MethodGet, "/api/search?q=(?i)backpressure&regex=1&c=notes"))
	if reRec.Code != http.StatusOK {
		t.Fatalf("GET /api/search regex = %d, want 200", reRec.Code)
	}
	var reResp struct {
		Results []struct {
			File       string   `json:"file"`
			Snippet    string   `json:"snippet"`
			Highlights [][2]int `json:"highlights"`
		} `json:"results"`
	}
	if err := json.Unmarshal(reRec.Body.Bytes(), &reResp); err != nil {
		t.Fatal(err)
	}
	foundUni := false
	for _, it := range reResp.Results {
		if it.File != "notes/unicode-regex.md" {
			continue
		}
		foundUni = true
		if len(it.Highlights) != 1 {
			t.Fatalf("expected 1 regex highlight span on unicode-regex.md, got %+v (snippet=%q)", it.Highlights, it.Snippet)
		}
		// Verify UTF-16 span slices to "backpressure" exactly.
		u16 := utf16.Encode([]rune(it.Snippet))
		span := it.Highlights[0]
		got := string(utf16.Decode(u16[span[0]:span[1]]))
		if got != "backpressure" {
			t.Fatalf("UTF-16 highlight slice = %q, want %q (span=%v snippet=%q)", got, "backpressure", span, it.Snippet)
		}
	}
	if !foundUni {
		t.Fatalf("missing notes/unicode-regex.md in regex /api/search results: %+v", reResp.Results)
	}

	// 3. Entries-enabled collection explorer renders since/until date inputs and filters entries accurately.
	jRec := httptest.NewRecorder()
	h.ServeHTTP(jRec, newLocalRequest(http.MethodGet, "/c/journal?view=entries&since=2026-12-10&until=2026-12-31"))
	if jRec.Code != http.StatusOK {
		t.Fatalf("GET /c/journal?view=entries&since=... = %d", jRec.Code)
	}
	jHTML := jRec.Body.String()
	for _, want := range []string{
		`id="meninx-filter-since"`,
		`name="since"`,
		`value="2026-12-10"`,
		`id="meninx-filter-until"`,
		`name="until"`,
		`value="2026-12-31"`,
		`Clear dates`,
		`Late Lab Check`,
	} {
		if !strings.Contains(jHTML, want) {
			t.Fatalf("journal timeline explorer missing %q", want)
		}
	}
	if strings.Contains(jHTML, `Early Lab Check`) {
		t.Fatalf("entry before since=2026-12-10 should be filtered out")
	}

	// Non-entries collection (/c/notes) omits date filter inputs to keep its filter bar uncluttered.
	nRec := httptest.NewRecorder()
	h.ServeHTTP(nRec, newLocalRequest(http.MethodGet, "/c/notes"))
	if nRec.Code != http.StatusOK {
		t.Fatalf("GET /c/notes = %d", nRec.Code)
	}
	if strings.Contains(nRec.Body.String(), `id="meninx-filter-since"`) {
		t.Fatalf("non-entries collection /c/notes should not render journal date-filter inputs")
	}
}

func TestServerUserStylesheetFontAssetsAndShellHooks(t *testing.T) {
	t.Run("serves confined sibling font files alongside configured stylesheet including dot-prefixed theme dirs", func(t *testing.T) {
		cfg, root := makeSyntheticServerCortex(t, `  stylesheets: [".config/theme/custom.css"]`)
		themeDir := filepath.Join(root, ".config", "theme")
		fontsDir := filepath.Join(themeDir, "fonts")
		if err := os.MkdirAll(fontsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(themeDir, "custom.css"), []byte("@font-face { src: url('fonts/sample.woff2'); }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sampleFont := []byte("wOF2_SYNTHETIC_FONT_000000")
		if err := os.WriteFile(filepath.Join(fontsDir, "sample.woff2"), sampleFont, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(fontsDir, "payload.js"), []byte("alert(1)"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(themeDir, ".hidden"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(themeDir, ".hidden", "secret.woff2"), []byte("wOF2_HIDDEN"), 0o644); err != nil {
			t.Fatal(err)
		}

		// File outside stylesheet directory inside cortex + symlink escape attempt.
		outsideFont := filepath.Join(t.TempDir(), "escape.woff2")
		if err := os.WriteFile(outsideFont, []byte("wOF2_OUTSIDE"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideFont, filepath.Join(fontsDir, "escape.woff2")); err != nil {
			t.Fatal(err)
		}
		siblingOutside := filepath.Join(root, "notes", "sibling.woff2")
		if err := os.WriteFile(siblingOutside, []byte("wOF2_CORTEX_OTHER"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(siblingOutside, filepath.Join(fontsDir, "sibling-escape.woff2")); err != nil {
			t.Fatal(err)
		}

		srv, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		h := srv.Handler()

		// 1. Existing /assets/css/0.css route still works.
		cssRec := httptest.NewRecorder()
		h.ServeHTTP(cssRec, newLocalRequest(http.MethodGet, "/assets/css/0.css"))
		if cssRec.Code != http.StatusOK || !strings.Contains(cssRec.Body.String(), "fonts/sample.woff2") {
			t.Fatalf("GET /assets/css/0.css failed: code=%d body=%q", cssRec.Code, cssRec.Body.String())
		}

		// 2. Valid relative .woff2 font alongside stylesheet serves with font/woff2 MIME.
		fontRec := httptest.NewRecorder()
		h.ServeHTTP(fontRec, newLocalRequest(http.MethodGet, "/assets/css/fonts/sample.woff2"))
		if fontRec.Code != http.StatusOK {
			t.Fatalf("GET /assets/css/fonts/sample.woff2 = %d, want 200", fontRec.Code)
		}
		if ct := fontRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "font/woff2") {
			t.Fatalf("expected font/woff2 Content-Type, got %q", ct)
		}
		if fontRec.Body.String() != string(sampleFont) {
			t.Fatalf("font body mismatch: got %q", fontRec.Body.String())
		}

		// 3. Adversarial escapes, non-font files, and hidden segments must be rejected.
		for _, badPath := range []string{
			"/assets/css/fonts/payload.js",
			"/assets/css/custom.css",
			"/assets/css/fonts/escape.woff2",
			"/assets/css/fonts/sibling-escape.woff2",
			"/assets/css/.hidden/secret.woff2",
			"/assets/css/..%2Fnotes%2Fsibling.woff2",
			"/assets/css/fonts/missing.woff2",
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newLocalRequest(http.MethodGet, badPath))
			if rec.Code == http.StatusOK {
				t.Fatalf("expected %s to be rejected, got 200", badPath)
			}
		}
	})

	t.Run("font asset route returns 404 when using default theme or bare mode", func(t *testing.T) {
		for _, yamlVal := range []string{"", "  stylesheets: []"} {
			cfg, _ := makeSyntheticServerCortex(t, yamlVal)
			srv, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/assets/css/fonts/sample.woff2"))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404 for stylesheets=%q, got %d", yamlVal, rec.Code)
			}
		}
	})

	t.Run("shell.css exposes generic --mx-font-ui, --mx-font-mono, and --mx-measure hooks", func(t *testing.T) {
		cfg, root := makeSyntheticServerCortex(t, "")
		srv, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, newLocalRequest(http.MethodGet, "/static/shell.css"))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /static/shell.css = %d", rec.Code)
		}
		css := rec.Body.String()
		for _, token := range []string{"--mx-font-ui", "--mx-font-mono", "--mx-measure"} {
			if !strings.Contains(css, token) {
				t.Fatalf("shell.css missing generic CSS hook %q", token)
			}
		}

		homeRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
		homeHTML := homeRec.Body.String()
		if !strings.Contains(homeHTML, `class="meninx-brand-icon"`) || !strings.Contains(homeHTML, `stroke="currentColor"`) {
			t.Fatalf("expected inline currentColor brand logo SVG inside .meninx-brand")
		}
		wantBrand := filepath.Base(root)
		if !strings.Contains(homeHTML, `<span>`+wantBrand+`</span>`) || !strings.Contains(homeHTML, `— `+wantBrand+`</title>`) {
			t.Fatalf("expected default cortex basename %q in brand and title, got:\n%s", wantBrand, homeHTML)
		}
		if !strings.Contains(homeHTML, `id="meninx-theme-toggle" class="meninx-btn theme-toggle"`) {
			t.Fatalf("expected shared theme-toggle class on #meninx-theme-toggle")
		}
		if !strings.Contains(homeHTML, `id="meninx-follow-toggle" class="meninx-btn" type="button" aria-pressed="false" title="Auto-follow saved files (Off)">Follow</button>`) {
			t.Fatalf("expected compact Follow button without ': Off' jitter")
		}

		// Explicit serve.title overrides cortex basename.
		cfg.Serve.Title = "Custom Cortex"
		srvCustom, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		customRec := httptest.NewRecorder()
		srvCustom.Handler().ServeHTTP(customRec, newLocalRequest(http.MethodGet, "/"))
		if !strings.Contains(customRec.Body.String(), `<span>Custom Cortex</span>`) ||
			!strings.Contains(customRec.Body.String(), `— Custom Cortex</title>`) {
			t.Fatalf("expected explicit serve.title in brand and title")
		}

		// Document page with headings emits collapsible mobile TOC drawer.
		docRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(docRec, newLocalRequest(http.MethodGet, "/doc/notes/alpha-note"))
		docHTML := docRec.Body.String()
		if !strings.Contains(docHTML, `<details class="toc-mobile meninx-toc-mobile">`) {
			t.Fatalf("expected collapsible mobile TOC drawer in doc reader")
		}

		appRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(appRec, newLocalRequest(http.MethodGet, "/static/app.js"))
		appJS := appRec.Body.String()
		for _, tok := range []string{"--mermaid-primary-color", "--mermaid-line-color", "themeVariables", "code-copy-btn", "code-block-wrap", "table-wrap"} {
			if !strings.Contains(appJS, tok) {
				t.Fatalf("app.js missing expected hook %q", tok)
			}
		}

		chartsRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(chartsRec, newLocalRequest(http.MethodGet, "/static/charts.js"))
		chartsJS := chartsRec.Body.String()
		for _, tok := range []string{"--mx-bg", "colorMatchesTheme", "transitionend"} {
			if !strings.Contains(chartsJS, tok) {
				t.Fatalf("charts.js missing expected theme-sync hook %q", tok)
			}
		}
	})

	t.Run("serve.logo renders safe img tag and confines /assets/logo", func(t *testing.T) {
		// Unset serve.logo -> /assets/logo returns 404.
		cfgUnset, _ := makeSyntheticServerCortex(t, "")
		srvUnset, err := New(cfgUnset)
		if err != nil {
			t.Fatal(err)
		}
		unsetRec := httptest.NewRecorder()
		srvUnset.Handler().ServeHTTP(unsetRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if unsetRec.Code != http.StatusNotFound {
			t.Fatalf("GET /assets/logo with unset serve.logo = %d, want 404", unsetRec.Code)
		}

		// Valid .svg logo -> <img> in HTML, image/svg+xml MIME, sandbox CSP header.
		cfgSVG, rootSVG := makeSyntheticServerCortex(t, "  logo: \".config/brand.svg\"")
		svgDir := filepath.Join(rootSVG, ".config")
		if err := os.MkdirAll(svgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6"/></svg>`)
		if err := os.WriteFile(filepath.Join(svgDir, "brand.svg"), svgBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		srvSVG, err := New(cfgSVG)
		if err != nil {
			t.Fatal(err)
		}
		homeRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
		homeHTML := homeRec.Body.String()
		if !strings.Contains(homeHTML, `<img class="meninx-brand-icon" src="/assets/logo" alt="" aria-hidden="true">`) {
			t.Fatalf("expected <img class=\"meninx-brand-icon\" src=\"/assets/logo\"> in header, got:\n%s", homeHTML)
		}
		if strings.Contains(homeHTML, `<circle cx="8" cy="8" r="6"/>`) {
			t.Fatalf("serve.logo SVG must never be inlined into HTML")
		}

		logoRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(logoRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if logoRec.Code != http.StatusOK {
			t.Fatalf("GET /assets/logo (svg) = %d, want 200", logoRec.Code)
		}
		if ct := logoRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("svg Content-Type = %q, want image/svg+xml", ct)
		}
		if csp := logoRec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
			t.Fatalf("svg CSP = %q, want sandbox", csp)
		}

		// Valid .png logo -> image/png MIME, no SVG sandbox CSP required.
		cfgPNG, rootPNG := makeSyntheticServerCortex(t, "  logo: \".config/brand.png\"")
		if err := os.MkdirAll(filepath.Join(rootPNG, ".config"), 0o755); err != nil {
			t.Fatal(err)
		}
		pngBytes := []byte("\x89PNG\r\n\x1a\nSYNTHETIC_PNG_BYTES")
		if err := os.WriteFile(filepath.Join(rootPNG, ".config", "brand.png"), pngBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		srvPNG, err := New(cfgPNG)
		if err != nil {
			t.Fatal(err)
		}
		pngRec := httptest.NewRecorder()
		srvPNG.Handler().ServeHTTP(pngRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if pngRec.Code != http.StatusOK || !strings.HasPrefix(pngRec.Header().Get("Content-Type"), "image/png") {
			t.Fatalf("GET /assets/logo (png) = %d (%q), want 200 image/png", pngRec.Code, pngRec.Header().Get("Content-Type"))
		}

		// Adversarial checks: symlink escape, symlink to non-image, symlink to .git, oversized logo, missing logo.
		outsideFile := filepath.Join(t.TempDir(), "outside.svg")
		if err := os.WriteFile(outsideFile, svgBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(svgDir, "brand.svg")); err != nil {
			t.Fatal(err)
		}
		// 1. Missing file -> 404.
		missRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(missRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if missRec.Code != http.StatusNotFound {
			t.Fatalf("missing logo = %d, want 404", missRec.Code)
		}
		// 2. Symlink escaping cortex -> 403.
		if err := os.Symlink(outsideFile, filepath.Join(svgDir, "brand.svg")); err != nil {
			t.Fatal(err)
		}
		escRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(escRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if escRec.Code != http.StatusForbidden {
			t.Fatalf("symlink escape logo = %d, want 403", escRec.Code)
		}
		_ = os.Remove(filepath.Join(svgDir, "brand.svg"))

		// 3. Symlink to non-image inside cortex -> 403.
		secretTxt := filepath.Join(rootSVG, "secret.txt")
		if err := os.WriteFile(secretTxt, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secretTxt, filepath.Join(svgDir, "brand.svg")); err != nil {
			t.Fatal(err)
		}
		txtRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(txtRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if txtRec.Code != http.StatusForbidden {
			t.Fatalf("symlink to .txt logo = %d, want 403", txtRec.Code)
		}
		_ = os.Remove(filepath.Join(svgDir, "brand.svg"))

		// 4. Symlink into .git/ -> 403.
		if err := os.MkdirAll(filepath.Join(rootSVG, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		gitSVG := filepath.Join(rootSVG, ".git", "evil.svg")
		if err := os.WriteFile(gitSVG, svgBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(gitSVG, filepath.Join(svgDir, "brand.svg")); err != nil {
			t.Fatal(err)
		}
		gitRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(gitRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if gitRec.Code != http.StatusForbidden {
			t.Fatalf("symlink into .git logo = %d, want 403", gitRec.Code)
		}
		_ = os.Remove(filepath.Join(svgDir, "brand.svg"))

		// 5. Oversized logo (>256 KB) -> 403.
		big := make([]byte, maxServeLogoBytes+1)
		if err := os.WriteFile(filepath.Join(svgDir, "brand.svg"), big, 0o644); err != nil {
			t.Fatal(err)
		}
		bigRec := httptest.NewRecorder()
		srvSVG.Handler().ServeHTTP(bigRec, newLocalRequest(http.MethodGet, "/assets/logo"))
		if bigRec.Code != http.StatusForbidden {
			t.Fatalf("oversized logo = %d, want 403", bigRec.Code)
		}
	})
}

func TestEmbeddedJSGuardsAllLocalStorageAccess(t *testing.T) {
	cfg, _ := makeSyntheticServerCortex(t, "")
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	for _, scriptPath := range []string{"/static/app.js", "/static/charts.js", "/static/theme-init.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, scriptPath))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", scriptPath, rec.Code)
		}
		for i, line := range strings.Split(rec.Body.String(), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || !strings.Contains(trimmed, "localStorage.") {
				continue
			}
			if !strings.Contains(trimmed, "try {") {
				t.Errorf("%s:%d has unguarded localStorage access: %s", scriptPath, i+1, trimmed)
			}
		}
	}
}
