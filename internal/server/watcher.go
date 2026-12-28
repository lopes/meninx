package server

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/lopes/meninx/internal/config"
)

// StartWatcher watches configured collection directories and serve.stylesheets
// with ~100ms debouncing, reloads the in-memory index on change, and pushes SSE events.
func (s *Server) StartWatcher(ctx context.Context) error {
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
		// Reject symlinks and directories resolving outside the cortex root.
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

	// Watch configured user stylesheets (watch parent dir to handle atomic editor saves).
	styleSet := make(map[string]bool)
	for _, cssRel := range s.cfg.Serve.StylesheetPaths() {
		styleSet[cssRel] = true
	}

	isRelevant := func(absPath string) (string, bool) {
		rel, err := filepath.Rel(s.canonRoot, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			rel, err = filepath.Rel(s.cfg.CortexRoot, absPath)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", false
			}
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
			return "", false
		}
		if styleSet[relSlash] {
			return relSlash, true
		}
		if s.cfg.ScopeAdmits(relSlash) && s.cfg.OwnerCollection(relSlash) != nil {
			return relSlash, true
		}
		return "", false
	}

	shouldWatchDir := func(absPath string) bool {
		rel, err := filepath.Rel(s.canonRoot, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return false
		}
		if rel == "." {
			return true
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
			return false
		}
		if s.cfg.Scope.Mode == config.ScopeBlock && !s.cfg.ScopeAdmits(relSlash+"/_probe.md") {
			return false
		}
		inRecursiveCol := false
		if owner := s.cfg.OwnerCollection(relSlash + "/_probe.md"); owner != nil &&
			(owner.Layout == config.LayoutBundle || owner.Layout == config.LayoutTree) {
			inRecursiveCol = true
		}
		if !inRecursiveCol {
			for _, colName := range s.cfg.CollectionOrder {
				col := s.cfg.Collections[colName]
				if col.Layout != config.LayoutBundle && col.Layout != config.LayoutTree {
					continue
				}
				if col.Path == relSlash || strings.HasPrefix(col.Path, relSlash+"/") {
					inRecursiveCol = true
					break
				}
			}
		}
		if !inRecursiveCol {
			return false
		}
		if s.cfg.Scope.Mode == config.ScopeAllow && !s.cfg.ScopeAdmits(relSlash+"/_probe.md") {
			for _, pat := range s.cfg.Scope.Patterns {
				if strings.HasPrefix(pat, relSlash+"/") || strings.HasPrefix(pat, "**") {
					return true
				}
				if slash := strings.IndexByte(pat, '/'); slash >= 0 && strings.ContainsAny(pat[:slash], "*?[") {
					return true
				}
			}
			return false
		}
		return true
	}

	addTree := func(root string) []string {
		var found []string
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
				if !shouldWatchDir(p) {
					return filepath.SkipDir
				}
				addDir(p)
				return nil
			}
			if rel, ok := isRelevant(p); ok {
				found = append(found, rel)
			}
			return nil
		})
		return found
	}

	// Watch collection roots (recursively for bundle/tree), rooted at s.canonRoot so
	// symlinked cortex roots (e.g. macOS /var -> /private/var) still reject internal symlinks cleanly.
	for _, colName := range s.cfg.CollectionOrder {
		col := s.cfg.Collections[colName]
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

	for _, cssRel := range s.cfg.Serve.StylesheetPaths() {
		addDir(filepath.Dir(filepath.Join(s.canonRoot, filepath.FromSlash(cssRel))))
	}

	go func() {
		defer w.Close()

		const debounce = 100 * time.Millisecond
		var timer *time.Timer
		var timerC <-chan time.Time
		pending := make(map[string]bool)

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

		flush := func() {
			if len(pending) == 0 {
				return
			}
			changed := make([]string, 0, len(pending))
			for p := range pending {
				changed = append(changed, p)
			}
			sort.Strings(changed)
			clear(pending)

			if err := s.Reload(); err != nil {
				return
			}

			// Compute direct URL for auto-follow when a Markdown doc changed.
			snap := s.current()
			followURL := ""
			for _, p := range changed {
				if doc := snap.cortex.ByRelPath[p]; doc != nil {
					followURL = docURL(doc)
					break
				}
			}
			s.broadcastReload(changed, followURL)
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
						if shouldWatchDir(ev.Name) {
							for _, rel := range addTree(ev.Name) {
								pending[rel] = true
							}
							if len(pending) > 0 {
								scheduleDebounce()
							}
						}
					}
				}
				if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
					continue
				}
				rel, ok := isRelevant(ev.Name)
				if !ok {
					continue
				}
				pending[rel] = true
				scheduleDebounce()
			case <-timerC:
				timer = nil
				timerC = nil
				flush()
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}()

	return nil
}
