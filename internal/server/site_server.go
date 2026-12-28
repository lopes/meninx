package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/site"
)

// SiteOptions configures the RAM-only public site preview server (`meninx serve --site`).
type SiteOptions struct {
	IncludeDrafts bool
	BaseURL       string
}

// SiteServer serves the exact untouched static bytes produced by internal/site.Build
// directly from RAM with zero disk writes and zero HTML/SSE injection.
type SiteServer struct {
	cfg       *config.Config
	opts      SiteOptions
	canonRoot string

	hostMu       sync.RWMutex
	allowedHosts map[string]bool

	mu  sync.RWMutex
	art *site.Artifact
}

// NewSite initializes a SiteServer and builds the initial in-memory site Artifact.
func NewSite(cfg *config.Config, opts SiteOptions) (*SiteServer, error) {
	if cfg == nil || cfg.Build == nil || len(cfg.Build.Collections) == 0 {
		return nil, fmt.Errorf("build configuration is required for serve --site")
	}
	absRoot, err := filepath.Abs(cfg.CortexRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve cortex root: %w", err)
	}
	canonRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		canonRoot = absRoot
	}
	canonRoot, err = filepath.Abs(canonRoot)
	if err != nil {
		return nil, fmt.Errorf("canonicalize cortex root: %w", err)
	}

	s := &SiteServer{
		cfg:       cfg,
		opts:      opts,
		canonRoot: canonRoot,
		allowedHosts: map[string]bool{
			"127.0.0.1": true,
			"localhost": true,
			"::1":       true,
		},
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload rebuilds the site Artifact in RAM (skipping gitmeta, search, and rules overhead)
// and atomically swaps it into place on success.
func (s *SiteServer) Reload() error {
	v, err := cortex.Load(s.cfg)
	if err != nil {
		return err
	}
	g := graph.Build(v)
	art, err := site.Build(s.cfg, v, g, site.Options{
		IncludeDrafts:    s.opts.IncludeDrafts,
		BaseURL:          s.opts.BaseURL,
		DisableAnalytics: true,
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.art = art
	s.mu.Unlock()
	return nil
}

func (s *SiteServer) current() *site.Artifact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.art
}

// Stats returns build metrics for the currently active in-memory site Artifact.
func (s *SiteServer) Stats() site.BuildStats {
	if art := s.current(); art != nil {
		return art.Stats
	}
	return site.BuildStats{}
}

// Handler returns the read-only, CSP-hardened HTTP handler serving exact Artifact bytes.
func (s *SiteServer) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAllowedHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Security-Policy", cspHeader)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Cache-Control", "no-cache")

		s.serveArtifact(w, r)
	})
}

func (s *SiteServer) serveArtifact(w http.ResponseWriter, r *http.Request) {
	art := s.current()
	if art == nil {
		http.Error(w, "site not ready", http.StatusServiceUnavailable)
		return
	}

	rawPath := r.URL.Path
	if rawPath == "" {
		rawPath = "/"
	}
	if strings.ContainsRune(rawPath, 0) || strings.Contains(rawPath, `\`) {
		s.writeNotFound(w, r, art)
		return
	}
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			s.writeNotFound(w, r, art)
			return
		}
	}

	// Reject multi-slash root paths like //evil.example to prevent protocol-relative redirects.
	if strings.HasPrefix(rawPath, "//") {
		s.writeNotFound(w, r, art)
		return
	}

	if rawPath == "/" {
		if data, ok := art.Files["index.html"]; ok {
			writeArtifactBytes(w, r, http.StatusOK, "index.html", data)
			return
		}
		s.writeNotFound(w, r, art)
		return
	}

	if strings.HasSuffix(rawPath, "/") {
		key := strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(rawPath, "/")), "/") + "/index.html"
		if data, ok := art.Files[key]; ok {
			writeArtifactBytes(w, r, http.StatusOK, key, data)
			return
		}
		s.writeNotFound(w, r, art)
		return
	}

	cleaned := path.Clean("/" + strings.TrimPrefix(rawPath, "/"))
	key := strings.TrimPrefix(cleaned, "/")
	if data, ok := art.Files[key]; ok {
		writeArtifactBytes(w, r, http.StatusOK, key, data)
		return
	}

	// Trailing-slash 301 redirect when <path>/index.html exists.
	if _, ok := art.Files[key+"/index.html"]; ok {
		loc := (&url.URL{Path: "/" + key + "/"}).EscapedPath()
		if r.URL.RawQuery != "" {
			loc += "?" + r.URL.RawQuery
		}
		w.Header().Set("Location", loc)
		w.WriteHeader(http.StatusMovedPermanently)
		return
	}

	s.writeNotFound(w, r, art)
}

func (s *SiteServer) writeNotFound(w http.ResponseWriter, r *http.Request, art *site.Artifact) {
	if art != nil {
		if data, ok := art.Files["404.html"]; ok {
			writeArtifactBytes(w, r, http.StatusNotFound, "404.html", data)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte("404 page not found\n"))
	}
}

func writeArtifactBytes(w http.ResponseWriter, r *http.Request, status int, key string, data []byte) {
	ct := detectSiteContentType(key, data)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	ext := strings.ToLower(path.Ext(key))
	if ext == ".svg" || ext == ".svgz" || strings.Contains(strings.ToLower(ct), "image/svg+xml") {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

var siteContentTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "application/javascript; charset=utf-8",
	".xml":   "application/xml; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".txt":   "text/plain; charset=utf-8",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
	".avif":  "image/avif",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
	".pdf":   "application/pdf",
}

func detectSiteContentType(key string, data []byte) string {
	ext := strings.ToLower(path.Ext(key))
	if ct, ok := siteContentTypes[ext]; ok {
		return ct
	}
	if ext != "" {
		if ct := mime.TypeByExtension(ext); ct != "" {
			return ct
		}
	}
	return http.DetectContentType(data)
}

func (s *SiteServer) isAllowedHost(rawHost string) bool {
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

// ListenAndServeWithReady binds host:port, invokes onReady, and serves until ctx is cancelled.
func (s *SiteServer) ListenAndServeWithReady(ctx context.Context, host string, port int, onReady func()) error {
	if host == "" {
		host = "127.0.0.1"
	}
	normHost := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "]"), "[")
	if normHost != "" && normHost != "0.0.0.0" && normHost != "::" {
		s.hostMu.Lock()
		s.allowedHosts[normHost] = true
		s.hostMu.Unlock()
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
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

// StartWatcher watches public collections, build.pages collections, build.stylesheets dirs,
// and build.static_dir via fsnotify, swapping the in-memory Artifact atomically on save.
func (s *SiteServer) StartWatcher(ctx context.Context, onError func(error)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	watchedDirs := make(map[string]bool)
	addDir := func(dir string) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		linfo, err := os.Lstat(abs)
		if err != nil || !linfo.IsDir() || linfo.Mode()&os.ModeSymlink != 0 {
			return
		}
		canon, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return
		}
		canon, err = filepath.Abs(canon)
		if err != nil || watchedDirs[canon] {
			return
		}
		rel, err := filepath.Rel(s.canonRoot, canon)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return
		}
		if err := w.Add(canon); err == nil {
			watchedDirs[canon] = true
		}
	}

	evictDir := func(dir string) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return
		}
		prefix := abs + string(filepath.Separator)
		for k := range watchedDirs {
			if k == abs || strings.HasPrefix(k, prefix) {
				_ = w.Remove(k)
				delete(watchedDirs, k)
			}
		}
	}

	// Collect unique public collections (feed + standalone pages).
	watchedCols := make(map[string]bool)
	for _, colName := range s.cfg.Build.Collections {
		watchedCols[colName] = true
	}
	for _, pg := range s.cfg.Build.Pages {
		watchedCols[pg.Collection] = true
	}

	var styleDirs []string
	for _, cssRel := range s.cfg.Build.StylesheetPaths() {
		styleDirs = append(styleDirs, path.Dir(cssRel))
	}
	staticDirRel := s.cfg.Build.StaticDir

	isRelevant := func(absPath string) bool {
		rel, err := filepath.Rel(s.canonRoot, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rel, err = filepath.Rel(s.cfg.CortexRoot, absPath)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return false
			}
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
			return false
		}
		if staticDirRel != "" && (relSlash == staticDirRel || strings.HasPrefix(relSlash, staticDirRel+"/")) {
			return true
		}
		for _, sd := range styleDirs {
			if sd == "." || relSlash == sd || strings.HasPrefix(relSlash, sd+"/") {
				return true
			}
		}
		if owner := s.cfg.OwnerCollection(relSlash); owner != nil && watchedCols[owner.Name] {
			return true
		}
		return false
	}

	addTree := func(root string) bool {
		foundRelevantFile := false
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				addDir(p)
				return nil
			}
			if isRelevant(p) {
				foundRelevantFile = true
			}
			return nil
		})
		return foundRelevantFile
	}

	for colName := range watchedCols {
		col := s.cfg.Collections[colName]
		if col == nil {
			continue
		}
		if col.Layout == config.LayoutSingleFile {
			addDir(filepath.Dir(filepath.Join(s.canonRoot, filepath.FromSlash(col.Path))))
			continue
		}
		colRoot := filepath.Join(s.canonRoot, filepath.FromSlash(col.Path))
		if col.Layout == config.LayoutFlat {
			addDir(colRoot)
			continue
		}
		addTree(colRoot)
	}

	// Watch build.stylesheets directories (recursively for sibling fonts).
	for _, dirRel := range styleDirs {
		addTree(filepath.Join(s.canonRoot, filepath.FromSlash(dirRel)))
	}

	// Watch build.static_dir recursively.
	if staticDirRel != "" {
		addTree(filepath.Join(s.canonRoot, filepath.FromSlash(staticDirRel)))
	}

	go func() {
		defer w.Close()

		const debounce = 100 * time.Millisecond
		var timer *time.Timer
		var timerC <-chan time.Time

		scheduleDebounce := func() {
			if timer == nil {
				timer = time.NewTimer(debounce)
				timerC = timer.C
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(debounce)
			}
		}

		for {
			select {
			case <-ctx.Done():
				if timer != nil {
					timer.Stop()
				}
				return
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
					evictDir(ev.Name)
				}
				if ev.Has(fsnotify.Create) {
					if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
						if filepath.Base(ev.Name) != ".git" && isRelevant(ev.Name) {
							if addTree(ev.Name) {
								scheduleDebounce()
							}
						}
					}
				}
				if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
					continue
				}
				if !isRelevant(ev.Name) {
					continue
				}
				scheduleDebounce()
			case <-timerC:
				timer = nil
				timerC = nil
				if err := s.Reload(); err != nil && onError != nil {
					onError(err)
				}
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()

	return nil
}
