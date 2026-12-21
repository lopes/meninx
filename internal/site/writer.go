package site

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lopes/meninx/internal/config"
)

// Write persists Artifact.Files to outDir with strict symlink, ancestor, .git, and
// source-overlap safety checks. When clean is true, stale files inside outDir are
// pruned only after all fresh artifact files have been written successfully.
func Write(outDir, vaultRoot string, cfg *config.Config, art *Artifact, clean bool) error {
	if art == nil {
		return fmt.Errorf("site artifact is nil")
	}
	rawOut := strings.TrimSpace(outDir)
	if rawOut == "" || strings.ContainsRune(rawOut, 0) {
		return &Error{Path: outDir, Err: fmt.Errorf("invalid output directory")}
	}

	absVault, err := filepath.Abs(vaultRoot)
	if err != nil {
		return fmt.Errorf("resolve vault root: %w", err)
	}
	canonVault, err := canonicalizeExistingOrNearest(absVault)
	if err != nil {
		return fmt.Errorf("canonicalize vault root: %w", err)
	}

	absOut := rawOut
	if !filepath.IsAbs(absOut) {
		absOut = filepath.Join(absVault, absOut)
	}
	absOut = filepath.Clean(absOut)

	// Reject if outDir itself already exists as a symlink or non-directory.
	if linfo, err := os.Lstat(absOut); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return &Error{Path: outDir, Err: fmt.Errorf("output directory must not be a symlink")}
		}
		if !linfo.IsDir() {
			return &Error{Path: outDir, Err: fmt.Errorf("output path exists and is not a directory")}
		}
	} else if !os.IsNotExist(err) {
		return &Error{Path: outDir, Err: err}
	}

	canonOut, err := canonicalizeExistingOrNearest(absOut)
	if err != nil {
		return &Error{Path: outDir, Err: fmt.Errorf("canonicalize output directory: %w", err)}
	}

	if err := validateOutputDirSafety(canonOut, canonVault, cfg); err != nil {
		return &Error{Path: outDir, Err: err}
	}

	// Validate all artifact keys up front before mutating anything on disk.
	keys := make([]string, 0, len(art.Files))
	expected := make(map[string]bool, len(art.Files))
	for rel := range art.Files {
		norm, ok := cleanArtifactRelPath(rel)
		if !ok || norm != rel {
			return &Error{Path: rel, Err: fmt.Errorf("unsafe artifact relative path %q", rel)}
		}
		keys = append(keys, rel)
		expected[rel] = true
	}
	sort.Strings(keys)

	// Create output root and re-verify it is a real directory.
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return &Error{Path: outDir, Err: fmt.Errorf("create output directory: %w", err)}
	}
	if linfo, err := os.Lstat(absOut); err != nil {
		return &Error{Path: outDir, Err: err}
	} else if linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
		return &Error{Path: outDir, Err: fmt.Errorf("output directory must be a non-symlink directory")}
	}
	realOutCanon, err := filepath.EvalSymlinks(absOut)
	if err != nil {
		return &Error{Path: outDir, Err: err}
	}
	realOutCanon, err = filepath.Abs(realOutCanon)
	if err != nil {
		return &Error{Path: outDir, Err: err}
	}

	// Phase 1 (Write): write all fresh artifact files first before any pruning.
	for _, rel := range keys {
		data := art.Files[rel]
		dst := filepath.Join(absOut, filepath.FromSlash(rel))
		parent := filepath.Dir(dst)

		if err := ensureRealDirUnder(absOut, realOutCanon, parent); err != nil {
			return &Error{Path: rel, Err: err}
		}
		if linfo, err := os.Lstat(dst); err == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return &Error{Path: rel, Err: fmt.Errorf("refusing to overwrite symlink at %q", dst)}
			}
			if linfo.IsDir() {
				if !clean {
					return &Error{Path: rel, Err: fmt.Errorf("destination %q is an existing directory", dst)}
				}
				if err := os.RemoveAll(dst); err != nil {
					return &Error{Path: rel, Err: err}
				}
			}
		} else if !os.IsNotExist(err) {
			return &Error{Path: rel, Err: err}
		}

		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return &Error{Path: rel, Err: err}
		}
	}

	// Phase 2 (Prune): only after all fresh files succeeded, remove stale files and empty dirs.
	if clean {
		if err := pruneStaleOutput(absOut, expected); err != nil {
			return &Error{Path: outDir, Err: err}
		}
	}

	return nil
}

func validateOutputDirSafety(canonOut, canonVault string, cfg *config.Config) error {
	// 1. Refuse vault root itself or any ancestor of vault root (including /, $HOME, etc.).
	if isSameOrAncestor(canonOut, canonVault) {
		return fmt.Errorf("refusing to write to vault root or ancestor directory %q", canonOut)
	}

	// 2. Refuse .git anywhere in or overlapping out_dir.
	gitDir := filepath.Join(canonVault, ".git")
	if pathsOverlap(canonOut, gitDir) {
		return fmt.Errorf("refusing to write inside or overlapping .git (%q)", canonOut)
	}
	for _, seg := range strings.Split(filepath.ToSlash(canonOut), "/") {
		if seg == ".git" {
			return fmt.Errorf("refusing to write inside .git path (%q)", canonOut)
		}
	}

	if cfg == nil {
		return nil
	}

	// 3. Refuse overlap with any configured collection path.
	for _, colName := range cfg.CollectionOrder {
		col := cfg.Collections[colName]
		if col == nil {
			continue
		}
		if col.Path == "." {
			// For root collections (path: "."), allow output dirs inside vault only when
			// excluded by scope (e.g., .cache/site under block mode).
			if isWithinRoot(canonVault, canonOut) {
				rel, err := filepath.Rel(canonVault, canonOut)
				if err == nil {
					relSlash := filepath.ToSlash(rel)
					if cfg.ScopeAdmits(relSlash + "/_probe.md") {
						return fmt.Errorf("output directory %q overlaps scoped root collection %q", canonOut, col.Name)
					}
				}
			}
			continue
		}
		colCanon, err := canonicalizeExistingOrNearest(filepath.Join(canonVault, filepath.FromSlash(col.Path)))
		if err != nil {
			continue
		}
		if pathsOverlap(canonOut, colCanon) {
			return fmt.Errorf("output directory %q overlaps collection %q (%q)", canonOut, col.Name, col.Path)
		}
	}

	// 4. Refuse overlap with static_dir and stylesheets (build and serve).
	if cfg.Build != nil && cfg.Build.StaticDir != "" {
		staticCanon, err := canonicalizeExistingOrNearest(filepath.Join(canonVault, filepath.FromSlash(cfg.Build.StaticDir)))
		if err == nil && pathsOverlap(canonOut, staticCanon) {
			return fmt.Errorf("output directory %q overlaps build.static_dir (%q)", canonOut, cfg.Build.StaticDir)
		}
	}
	var allCSS []string
	if cfg.Build != nil {
		allCSS = append(allCSS, cfg.Build.StylesheetPaths()...)
	}
	allCSS = append(allCSS, cfg.Serve.StylesheetPaths()...)
	for _, cssRel := range allCSS {
		cssCanon, err := canonicalizeExistingOrNearest(filepath.Join(canonVault, filepath.FromSlash(cssRel)))
		if err != nil {
			continue
		}
		if pathsOverlap(canonOut, cssCanon) || canonOut == filepath.Dir(cssCanon) {
			return fmt.Errorf("output directory %q overlaps stylesheet %q", canonOut, cssRel)
		}
	}

	return nil
}

func ensureRealDirUnder(absOut, realOutCanon, targetDir string) error {
	if targetDir == absOut {
		return nil
	}
	rel, err := filepath.Rel(absOut, targetDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("target directory %q escapes output directory", targetDir)
	}
	cur := absOut
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		linfo, err := os.Lstat(cur)
		if err == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing to traverse symlink directory %q inside output dir", cur)
			}
			if !linfo.IsDir() {
				return fmt.Errorf("path %q exists as a file, cannot create subdirectory", cur)
			}
			continue
		}
		if !os.IsNotExist(err) {
			return err
		}
		if err := os.Mkdir(cur, 0o755); err != nil {
			return err
		}
	}
	canon, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		return err
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return err
	}
	if !isWithinRoot(realOutCanon, canon) {
		return fmt.Errorf("target directory %q resolved outside output dir", targetDir)
	}
	return nil
}

func pruneStaleOutput(absOut string, expected map[string]bool) error {
	var staleFiles []string
	var dirs []string

	err := filepath.WalkDir(absOut, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == absOut {
			return nil
		}
		rel, err := filepath.Rel(absOut, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			// Remove stale symlinks directly without following them.
			staleFiles = append(staleFiles, p)
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		if !expected[relSlash] {
			staleFiles = append(staleFiles, p)
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, f := range staleFiles {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}

	// Remove empty directories deepest-first (never absOut itself).
	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(dirs[i], string(filepath.Separator))
		dj := strings.Count(dirs[j], string(filepath.Separator))
		if di != dj {
			return di > dj
		}
		return dirs[i] > dirs[j]
	})
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err == nil && len(entries) == 0 {
			_ = os.Remove(d)
		}
	}
	return nil
}

func canonicalizeExistingOrNearest(absPath string) (string, error) {
	cleaned := filepath.Clean(absPath)
	var tail []string
	cur := cleaned
	for {
		if _, err := os.Lstat(cur); err == nil {
			canon, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			canon, err = filepath.Abs(canon)
			if err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				canon = filepath.Join(canon, tail[i])
			}
			return filepath.Clean(canon), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func isSameOrAncestor(parent, child string) bool {
	return isWithinRoot(parent, child)
}

func pathsOverlap(a, b string) bool {
	return isSameOrAncestor(a, b) || isSameOrAncestor(b, a)
}

func cleanArtifactRelPath(raw string) (string, bool) {
	if raw == "" || strings.ContainsRune(raw, 0) || strings.HasPrefix(raw, "/") || strings.Contains(raw, `\`) {
		return "", false
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	return cleaned, true
}
