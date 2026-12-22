package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/gitmeta"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
	"github.com/lopes/meninx/internal/search"
	"github.com/lopes/meninx/web"
)

const cspHeader = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self';"

type snapshot struct {
	cortex      *cortex.Cortex
	graph       *graph.Graph
	report      *rules.Report
	searchIdx   *search.Index
	gitActivity []gitmeta.ActivityPoint
	loadedAt    time.Time
}

// Server serves the ephemeral, read-only, 100% offline HTML workspace.
type Server struct {
	cfg       *config.Config
	canonRoot string

	hostMu       sync.RWMutex
	allowedHosts map[string]bool

	mu   sync.RWMutex
	snap *snapshot

	explorerTmpl *template.Template
	docTmpl      *template.Template
	homeTmpl     *template.Template
	staticFS     http.Handler

	sseMu      sync.Mutex
	sseClients map[chan []byte]struct{}
}

// New initializes a Server, indexes the cortex into RAM, and prepares embedded templates.
func New(cfg *config.Config) (*Server, error) {
	absRoot, err := filepath.Abs(cfg.CortexRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve cortex root: %w", err)
	}
	canonRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		canonRoot = absRoot
	}

	explorerTmpl, err := template.ParseFS(web.FS, "templates/layout.html", "templates/explorer.html")
	if err != nil {
		return nil, fmt.Errorf("parse explorer template: %w", err)
	}
	docTmpl, err := template.ParseFS(web.FS, "templates/layout.html", "templates/doc.html")
	if err != nil {
		return nil, fmt.Errorf("parse doc template: %w", err)
	}
	homeTmpl, err := template.ParseFS(web.FS, "templates/layout.html", "templates/home.html")
	if err != nil {
		return nil, fmt.Errorf("parse home template: %w", err)
	}
	staticSub, err := fs.Sub(web.FS, "static")
	if err != nil {
		return nil, fmt.Errorf("sub static fs: %w", err)
	}

	s := &Server{
		cfg:       cfg,
		canonRoot: canonRoot,
		allowedHosts: map[string]bool{
			"127.0.0.1": true,
			"localhost": true,
			"::1":       true,
		},
		explorerTmpl: explorerTmpl,
		docTmpl:      docTmpl,
		homeTmpl:     homeTmpl,
		staticFS:     http.FileServer(http.FS(staticSub)),
		sseClients:   make(map[chan []byte]struct{}),
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload re-indexes the cortex in memory and atomically swaps the live snapshot.
func (s *Server) Reload() error {
	v, err := cortex.Load(s.cfg)
	if err != nil {
		return err
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)
	idx := search.Build(v)
	act, _ := gitmeta.Activity(s.cfg.CortexRoot, 90)

	next := &snapshot{
		cortex:      v,
		graph:       g,
		report:      rep,
		searchIdx:   idx,
		gitActivity: act,
		loadedAt:    time.Now(),
	}
	s.mu.Lock()
	s.snap = next
	s.mu.Unlock()
	return nil
}

func (s *Server) current() *snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// DocCount returns the current number of indexed documents.
func (s *Server) DocCount() int {
	return len(s.current().cortex.Docs)
}

// ResolveTargetURL resolves an optional `serve [file|dir]` argument into a workspace URL.
func (s *Server) ResolveTargetURL(targetArg string) (string, error) {
	if strings.TrimSpace(targetArg) == "" {
		return "/", nil
	}

	absTarget := targetArg
	if !filepath.IsAbs(absTarget) {
		absTarget = filepath.Join(s.cfg.CortexRoot, absTarget)
	}
	absTarget = filepath.Clean(absTarget)

	rel, err := filepath.Rel(s.cfg.CortexRoot, absTarget)
	if err != nil {
		return "", fmt.Errorf("resolve target %q: %w", targetArg, err)
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || rel == "" {
		return "/", nil
	}
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("target %q is outside cortex root %q", targetArg, s.cfg.CortexRoot)
	}

	snap := s.current()

	// 1. Exact document path match.
	if doc := snap.cortex.ByRelPath[rel]; doc != nil {
		return docURL(doc), nil
	}

	// 2. Exact bundle directory match.
	for _, doc := range snap.cortex.Docs {
		if doc.BundleDir != "" && doc.BundleDir == rel {
			return docURL(doc), nil
		}
	}

	// 3. Exact collection directory match.
	for _, colName := range s.cfg.CollectionOrder {
		col := s.cfg.Collections[colName]
		if col.Path == rel {
			if col.Layout == config.LayoutSingleFile {
				if doc := snap.cortex.ByRelPath[col.Path]; doc != nil {
					return docURL(doc), nil
				}
			}
			return "/c/" + col.Name, nil
		}
	}

	return "", fmt.Errorf("target %q does not match any collection or indexed document", targetArg)
}

// Handler returns the read-only, CSP-hardened HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /all", s.handleExplorerAll)
	mux.HandleFunc("GET /c/{collection}", s.handleExplorerCollection)
	mux.HandleFunc("GET /doc/{collection}/{slug...}", s.handleDocument)
	mux.HandleFunc("GET /charts", s.handleChartsRedirect)
	mux.HandleFunc("GET /events", s.handleSSE)
	mux.HandleFunc("GET /api/search", s.handleAPISearch)
	mux.HandleFunc("GET /api/stats", s.handleAPIStats)
	mux.HandleFunc("GET /api/graph", s.handleAPIGraph)
	mux.HandleFunc("GET /assets/css/{rest...}", s.handleUserCSS)
	mux.HandleFunc("GET /assets/logo", s.handleBrandLogo)
	mux.HandleFunc("GET /assets/doc/{collection}/{rest...}", s.handleDocAsset)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/static/favicon.svg", http.StatusFound)
	})
	mux.Handle("GET /static/", http.StripPrefix("/static/", s.staticFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent DNS rebinding against unauthenticated loopback server.
		if !s.isAllowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		// Enforce strictly read-only HTTP surface (GET + HEAD only).
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Security-Policy", cspHeader)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) isAllowedHost(rawHost string) bool {
	if rawHost == "" {
		return false
	}
	host := rawHost
	if h, _, err := net.SplitHostPort(rawHost); err == nil {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "]"), "[")
	s.hostMu.RLock()
	defer s.hostMu.RUnlock()
	return s.allowedHosts[host]
}

// ListenAndServe starts the loopback HTTP server and blocks until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, host string, port int) error {
	return s.ListenAndServeWithReady(ctx, host, port, nil)
}

// ListenAndServeWithReady binds host:port, invokes onReady after binding succeeds,
// and serves until ctx is cancelled.
func (s *Server) ListenAndServeWithReady(ctx context.Context, host string, port int, onReady func()) error {
	if host == "" {
		host = "127.0.0.1"
	}
	normHost := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "]"), "[")
	if normHost != "" && normHost != "0.0.0.0" && normHost != "::" {
		s.hostMu.Lock()
		s.allowedHosts[normHost] = true
		s.hostMu.Unlock()
	}

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	if onReady != nil {
		onReady()
	}

	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	err = httpSrv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) confinePath(rootCanon, candidate string) (string, os.FileInfo, error) {
	canon, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", nil, err
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return "", nil, err
	}
	rel, err := filepath.Rel(rootCanon, canon)
	if err != nil {
		return "", nil, err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", nil, os.ErrPermission
	}
	info, err := os.Stat(canon)
	if err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		return "", nil, os.ErrPermission
	}
	return canon, info, nil
}

func (s *Server) broadcastReload(changed []string, url string) {
	payload, err := json.Marshal(map[string]any{
		"changed": changed,
		"url":     url,
	})
	if err != nil {
		return
	}
	msg := fmt.Appendf(nil, "event: reload\ndata: %s\n\n", payload)

	s.sseMu.Lock()
	for ch := range s.sseClients {
		select {
		case ch <- msg:
		default:
		}
	}
	s.sseMu.Unlock()
}

func (s *Server) addSSEClient() chan []byte {
	ch := make(chan []byte, 8)
	s.sseMu.Lock()
	s.sseClients[ch] = struct{}{}
	s.sseMu.Unlock()
	return ch
}

func (s *Server) removeSSEClient(ch chan []byte) {
	s.sseMu.Lock()
	delete(s.sseClients, ch)
	s.sseMu.Unlock()
}

func docURL(doc *cortex.Document) string {
	return "/doc/" + doc.Collection + "/" + doc.RelSlug
}

func cleanAssetRel(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" || strings.HasPrefix(p, "/") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}
