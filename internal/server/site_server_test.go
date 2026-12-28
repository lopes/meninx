package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/site"
)

func makeSyntheticSiteCortex(t *testing.T) (*config.Config, string) {
	t.Helper()
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "posts/**"
    - "pages/**"
    - "notes/**"
collections:
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    rules:
      frontmatter:
        draft_field: "draft"
  pages:
    path: "pages"
    layout: "flat"
  notes:
    path: "notes"
    layout: "flat"
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  description: "Synthetic preview site"
  static_dir: "static"
  pages:
    - collection: "pages"
      slug: "about"
      url: "/about/"
      nav: "About"
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	writeSrvFile(t, root, "posts/demo-post/index.md", "---\ntitle: Demo Post\ndate: 2026-02-01\ntags: [security]\n---\nInitial body text.\n")
	writeSrvFile(t, root, "posts/demo-post/diagram.svg", `<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	writeSrvFile(t, root, "posts/demo-post/compressed.svgz", "SYNTHETIC_SVGZ")
	writeSrvFile(t, root, "posts/draft-post/index.md", "---\ntitle: Draft Post\ndate: 2026-03-01\ndraft: true\ntags: [security]\n---\nDraft body.\n")
	writeSrvFile(t, root, "pages/about.md", "---\ntitle: About\n---\nAbout body.\n")
	writeSrvFile(t, root, "notes/private.md", "---\ntitle: Private\n---\nPrivate note.\n")
	writeSrvFile(t, root, "static/robots.txt", "User-agent: *\nAllow: /\n")
	return cfg, root
}

func TestSiteServerExactBytesRoutingSecurityAndZeroDiskWrites(t *testing.T) {
	cfg, root := makeSyntheticSiteCortex(t)
	baseURL := "http://127.0.0.1:1313/"

	// Build expected reference artifact directly to prove SiteServer serves untouched bytes.
	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	wantArt, err := site.Build(cfg, v, graph.Build(v), site.Options{BaseURL: baseURL})
	if err != nil {
		t.Fatal(err)
	}

	srv, err := NewSite(cfg, SiteOptions{BaseURL: baseURL})
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	h := srv.Handler()

	// Zero files written to out_dir on disk.
	if _, err := os.Stat(filepath.Join(root, ".cache", "site")); !os.IsNotExist(err) {
		t.Fatalf("SiteServer must never write files to disk")
	}

	// 1. Exact untouched byte identity for HTML, CSS, JS, RSS, Sitemap, static assets (zero SSE injection).
	exactChecks := map[string]struct {
		artKey string
		wantCT string
	}{
		"/":                        {artKey: "index.html", wantCT: "text/html"},
		"/log/demo-post/":          {artKey: "log/demo-post/index.html", wantCT: "text/html"},
		"/about/":                  {artKey: "about/index.html", wantCT: "text/html"},
		"/tags/security/":          {artKey: "tags/security/index.html", wantCT: "text/html"},
		"/index.xml":               {artKey: "index.xml", wantCT: "application/xml"},
		"/sitemap.xml":             {artKey: "sitemap.xml", wantCT: "application/xml"},
		"/robots.txt":              {artKey: "robots.txt", wantCT: "text/plain"},
		"/styles/site-default.css": {artKey: "styles/site-default.css", wantCT: "text/css"},
		"/assets/theme-init.js":    {artKey: "assets/theme-init.js", wantCT: "application/javascript"},
		"/assets/site.js":          {artKey: "assets/site.js", wantCT: "application/javascript"},
	}
	for reqPath, chk := range exactChecks {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, reqPath))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", reqPath, rec.Code)
		}
		if !bytes.Equal(rec.Body.Bytes(), wantArt.Files[chk.artKey]) {
			t.Fatalf("GET %s bytes differed from internal/site.Build output (HTML must never be mutated)", reqPath)
		}
		if !strings.Contains(rec.Header().Get("Content-Type"), chk.wantCT) {
			t.Errorf("GET %s Content-Type = %q, want substring %q", reqPath, rec.Header().Get("Content-Type"), chk.wantCT)
		}
		if strings.Contains(rec.Body.String(), "/events") || strings.Contains(rec.Body.String(), "EventSource") {
			t.Fatalf("GET %s unexpectedly contains SSE injection", reqPath)
		}
	}

	// 2. Strict CSP (script-src 'self', zero 'unsafe-inline') and SVG sandbox CSP.
	homeRec := httptest.NewRecorder()
	h.ServeHTTP(homeRec, newLocalRequest(http.MethodGet, "/"))
	csp := homeRec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Fatalf("unexpected CSP header: %q", csp)
	}
	for _, svgPath := range []string{"/log/demo-post/diagram.svg", "/log/demo-post/compressed.svgz"} {
		svgRec := httptest.NewRecorder()
		h.ServeHTTP(svgRec, newLocalRequest(http.MethodGet, svgPath))
		if svgRec.Code != http.StatusOK || !strings.Contains(svgRec.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("expected sandboxed CSP on %s, got code=%d csp=%q", svgPath, svgRec.Code, svgRec.Header().Get("Content-Security-Policy"))
		}
	}

	// 3. Trailing-slash 301 redirects.
	for reqPath, wantLoc := range map[string]string{
		"/log/demo-post":     "/log/demo-post/",
		"/about":             "/about/",
		"/tags/security?a=1": "/tags/security/?a=1",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, reqPath))
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != wantLoc {
			t.Fatalf("GET %s = (%d, %q), want (301, %q)", reqPath, rec.Code, rec.Header().Get("Location"), wantLoc)
		}
	}

	// 4. HEAD support returns headers without body.
	headRec := httptest.NewRecorder()
	h.ServeHTTP(headRec, newLocalRequest(http.MethodHead, "/"))
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD / = code %d len %d, want 200 len 0", headRec.Code, headRec.Body.Len())
	}

	// 5. Missing paths, drafts, private workspace paths, and traversal/open-redirect attempts return 404 with 404.html.
	for _, missing := range []string{
		"/does-not-exist/",
		"/log/draft-post/",
		"/notes/private.md",
		"/events",
		"/api/search",
		"//evil.example",
		"/../notes/private.md",
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, missing))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", missing, rec.Code)
		}
		if !bytes.Equal(rec.Body.Bytes(), wantArt.Files["404.html"]) {
			t.Fatalf("GET %s did not serve 404.html body", missing)
		}
	}

	// 6. DNS rebinding & read-only method enforcement.
	rebindRec := httptest.NewRecorder()
	h.ServeHTTP(rebindRec, httptest.NewRequest(http.MethodGet, "http://evil.example:1313/", nil))
	if rebindRec.Code != http.StatusForbidden {
		t.Fatalf("unknown Host returned %d, want 403", rebindRec.Code)
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(m, "/"))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s / returned %d, want 405", m, rec.Code)
		}
	}

	// 7. IncludeDrafts: true serves draft post.
	draftSrv, err := NewSite(cfg, SiteOptions{IncludeDrafts: true, BaseURL: baseURL})
	if err != nil {
		t.Fatalf("NewSite(drafts): %v", err)
	}
	draftRec := httptest.NewRecorder()
	draftSrv.Handler().ServeHTTP(draftRec, newLocalRequest(http.MethodGet, "/log/draft-post/"))
	if draftRec.Code != http.StatusOK || !strings.Contains(draftRec.Body.String(), "Draft body.") {
		t.Fatalf("expected 200 with draft body, got %d", draftRec.Code)
	}
}

func TestSiteServerWatcherAtomicSwapAndErrorResilience(t *testing.T) {
	cfg, root := makeSyntheticSiteCortex(t)
	srv, err := NewSite(cfg, SiteOptions{BaseURL: "http://127.0.0.1:1313/"})
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var errMu sync.Mutex
	var rebuildErrs []error
	if err := srv.StartWatcher(ctx, func(err error) {
		errMu.Lock()
		rebuildErrs = append(rebuildErrs, err)
		errMu.Unlock()
	}); err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}

	h := srv.Handler()
	time.Sleep(80 * time.Millisecond)

	// Update post -> watcher atomically swaps in-memory Artifact.
	writeSrvFile(t, root, "posts/demo-post/index.md", "---\ntitle: Demo Post\ndate: 2026-02-01\ntags: [security]\n---\nUpdated live body text.\n")
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/log/demo-post/"))
		if strings.Contains(rec.Body.String(), "Updated live body text.") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for SiteServer atomic Artifact swap; body:\n%s", rec.Body.String())
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Introduce a private link leak -> rebuild fails, previous valid Artifact stays live!
	writeSrvFile(t, root, "posts/demo-post/index.md", "---\ntitle: Demo Post\ndate: 2026-02-01\ntags: [security]\n---\nLeak [Private](/notes/private.md).\n")
	deadline = time.Now().Add(3 * time.Second)
	for {
		errMu.Lock()
		n := len(rebuildErrs)
		errMu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for SiteServer rebuild error callback")
		}
		time.Sleep(50 * time.Millisecond)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalRequest(http.MethodGet, "/log/demo-post/"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Updated live body text.") {
		t.Fatalf("expected previous valid Artifact to remain live after failed rebuild, got %d", rec.Code)
	}
}

func TestSiteServerSuppressesExternalAnalyticsForOfflineCSP(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["posts/**"] }
collections:
  posts: { path: "posts", layout: "flat" }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001"
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	writeSrvFile(t, root, "posts/hello.md", "---\ntitle: Hello\ndate: 2026-02-01\n---\nBody.\n")

	srv, err := NewSite(cfg, SiteOptions{BaseURL: "http://127.0.0.1:1313/"})
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	h := srv.Handler()
	for _, reqPath := range []string{"/", "/posts/hello/", "/does-not-exist/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(http.MethodGet, reqPath))
		if strings.Contains(rec.Body.String(), "cloudflareinsights.com") || strings.Contains(rec.Body.String(), "data-cf-beacon") {
			t.Fatalf("SiteServer GET %s leaked external analytics script under offline CSP:\n%s", reqPath, rec.Body.String())
		}
	}
}

func TestSiteServerWatcherEvictsDeletedDirAndWatchesNestedMkdirP(t *testing.T) {
	cfg, root := makeSyntheticSiteCortex(t)
	srv, err := NewSite(cfg, SiteOptions{BaseURL: "http://127.0.0.1:1313/"})
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.StartWatcher(ctx, nil); err != nil {
		t.Fatalf("StartWatcher: %v", err)
	}

	h := srv.Handler()
	waitForBody := func(reqPath, want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, newLocalRequest(http.MethodGet, reqPath))
			if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s to contain %q (last code=%d body=%q)", reqPath, want, rec.Code, rec.Body.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	time.Sleep(80 * time.Millisecond)

	// 1. Delete and recreate watched bundle dir -> subsequent edits still trigger live rebuild.
	bundleDir := filepath.Join(root, "posts", "demo-post")
	if err := os.RemoveAll(bundleDir); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := os.MkdirAll(bundleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "posts/demo-post/index.md", "---\ntitle: Demo Post\ndate: 2026-02-01\ntags: [security]\n---\nRecreated bundle body.\n")
	waitForBody("/log/demo-post/", "Recreated bundle body.")

	// 2. Nested mkdir -p under static_dir -> subsequent file write is served live.
	nestedStatic := filepath.Join(root, "static", "nested", "deep")
	if err := os.MkdirAll(nestedStatic, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	writeSrvFile(t, root, "static/nested/deep/ping.txt", "nested-static-ok")
	waitForBody("/nested/deep/ping.txt", "nested-static-ok")
}
