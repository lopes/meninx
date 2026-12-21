package site

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/vault"
	"github.com/lopes/meninx/web"
)

var allowedFontExtensions = map[string]bool{
	".woff2": true,
	".woff":  true,
	".ttf":   true,
	".otf":   true,
}

func sha256Hex8(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:4])
}

func canonicalizeRoot(vaultRoot string) (string, error) {
	absRoot, err := filepath.Abs(vaultRoot)
	if err != nil {
		return "", fmt.Errorf("resolve vault root: %w", err)
	}
	canon, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		canon = absRoot
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return "", fmt.Errorf("canonicalize vault root: %w", err)
	}
	return canon, nil
}

// readConfinedFile resolves candidate via EvalSymlinks, verifies it stays inside canonRoot
// (and optional extraRoot when non-empty), rejects .git and directories, and returns its bytes.
func readConfinedFile(canonRoot, extraRoot, candidate, contextLabel string) ([]byte, string, error) {
	canon, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("resolve path: %w", err)}
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("canonicalize path: %w", err)}
	}
	if !isWithinRoot(canonRoot, canon) {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("path escapes vault root")}
	}
	relVault, err := filepath.Rel(canonRoot, canon)
	if err != nil {
		return nil, "", &Error{Path: contextLabel, Err: err}
	}
	relSlash := filepath.ToSlash(relVault)
	if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("cannot read inside .git")}
	}
	if extraRoot != "" && !isWithinRoot(extraRoot, canon) {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("path escapes allowed directory")}
	}
	info, err := os.Stat(canon)
	if err != nil {
		return nil, "", &Error{Path: contextLabel, Err: err}
	}
	if info.IsDir() {
		return nil, "", &Error{Path: contextLabel, Err: fmt.Errorf("expected regular file, got directory")}
	}
	data, err := os.ReadFile(canon)
	if err != nil {
		return nil, "", &Error{Path: contextLabel, Err: err}
	}
	return data, canon, nil
}

func isWithinRoot(rootCanon, targetCanon string) bool {
	rel, err := filepath.Rel(rootCanon, targetCanon)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// collectBundleAssets reads all non-Markdown companion files in a published bundle directory
// with strict EvalSymlinks vault and bundle confinement.
func collectBundleAssets(canonRoot string, cfg *config.Config, col *config.CollectionConfig, doc *vault.Document, outDir string, addAsset func(relOut string, data []byte) error) (int, error) {
	if doc.BundleDir == "" {
		return 0, nil
	}
	bundleAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(doc.BundleDir))
	bundleCanon, err := filepath.EvalSymlinks(bundleAbs)
	if err != nil {
		return 0, &Error{Path: doc.BundleDir, Err: fmt.Errorf("resolve bundle directory: %w", err)}
	}
	bundleCanon, err = filepath.Abs(bundleCanon)
	if err != nil {
		return 0, &Error{Path: doc.BundleDir, Err: err}
	}
	if !isWithinRoot(canonRoot, bundleCanon) {
		return 0, &Error{Path: doc.BundleDir, Err: fmt.Errorf("bundle directory escapes vault root")}
	}

	indexFile := col.IndexFile
	if indexFile == "" {
		indexFile = config.DefaultIndexFile
	}

	type assetEntry struct {
		relInBundle string
		absPath     string
	}
	var entries []assetEntry

	err = filepath.WalkDir(bundleAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == bundleAbs {
			return nil
		}
		relToBundle, err := filepath.Rel(bundleAbs, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(relToBundle)
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			// Check symlink target confinement (whether file or dir).
			targetCanon, err := filepath.EvalSymlinks(p)
			if err != nil {
				return &Error{Path: doc.BundleDir + "/" + relSlash, Err: fmt.Errorf("broken or invalid symlink: %w", err)}
			}
			targetCanon, err = filepath.Abs(targetCanon)
			if err != nil {
				return &Error{Path: doc.BundleDir + "/" + relSlash, Err: err}
			}
			if !isWithinRoot(canonRoot, targetCanon) || !isWithinRoot(bundleCanon, targetCanon) {
				return &Error{Path: doc.BundleDir + "/" + relSlash, Err: fmt.Errorf("bundle symlink escapes bundle or vault root")}
			}
			info, err := os.Stat(targetCanon)
			if err != nil {
				return &Error{Path: doc.BundleDir + "/" + relSlash, Err: err}
			}
			if info.IsDir() {
				return &Error{Path: doc.BundleDir + "/" + relSlash, Err: fmt.Errorf("symlinked subdirectory inside bundle is not permitted")}
			}
		}
		if d.IsDir() {
			return nil
		}
		// Skip the bundle index markdown file and any markdown files (including _*.md).
		if relSlash == indexFile || strings.EqualFold(path.Ext(d.Name()), ".md") {
			return nil
		}
		relFromVault := doc.BundleDir + "/" + relSlash
		if !cfg.ScopeAdmits(relFromVault) {
			return nil
		}
		entries = append(entries, assetEntry{
			relInBundle: relSlash,
			absPath:     p,
		})
		return nil
	})
	if err != nil {
		return 0, err
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relInBundle < entries[j].relInBundle
	})

	count := 0
	for _, ent := range entries {
		data, _, err := readConfinedFile(canonRoot, bundleCanon, ent.absPath, doc.BundleDir+"/"+ent.relInBundle)
		if err != nil {
			return count, err
		}
		outPath := joinOutPath(outDir, ent.relInBundle)
		if err := addAsset(outPath, data); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// resolveAndCollectDocImage resolves a relative local image for flat/tree/single_file docs,
// verifies EvalSymlinks confinement inside both vault root and collection dir, and collects it.
func resolveAndCollectDocImage(
	canonRoot string,
	cfg *config.Config,
	col *config.CollectionConfig,
	doc *vault.Document,
	outDir string,
	rawTarget string,
	collected map[string][]byte,
) (string, error) {
	t := strings.TrimSpace(rawTarget)
	if t == "" || strings.HasPrefix(t, "/") || strings.HasPrefix(t, "//") || externalLinkSchemeRe.MatchString(t) {
		return "", nil
	}
	// Strip optional fragment/query when locating on disk.
	diskPart := t
	if idx := strings.IndexAny(diskPart, "?#"); idx != -1 {
		diskPart = diskPart[:idx]
	}
	if diskPart == "" {
		return "", nil
	}
	if strings.ContainsRune(diskPart, 0) || strings.Contains(diskPart, `\`) {
		return "", &Error{Path: doc.RelPath, Err: fmt.Errorf("invalid image path %q", rawTarget)}
	}
	for _, seg := range strings.Split(diskPart, "/") {
		if seg == ".." {
			return "", &Error{Path: doc.RelPath, Err: fmt.Errorf("image path %q must not traverse parent directories", rawTarget)}
		}
	}
	cleanRel := strings.TrimPrefix(path.Clean(diskPart), "./")
	if cleanRel == "." || cleanRel == "" || cleanRel == ".." || strings.HasPrefix(cleanRel, "../") || strings.HasPrefix(cleanRel, "/") {
		return "", &Error{Path: doc.RelPath, Err: fmt.Errorf("invalid relative image path %q", rawTarget)}
	}

	// Bundle docs already copy all non-markdown sibling files into outDir verbatim.
	if doc.BundleDir != "" {
		return cleanRel, nil
	}

	colBase := col.Path
	if col.Layout == config.LayoutSingleFile {
		colBase = path.Dir(col.Path)
	}
	colAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(colBase))
	colCanon, err := filepath.EvalSymlinks(colAbs)
	if err != nil {
		return "", &Error{Path: doc.RelPath, Err: fmt.Errorf("resolve collection dir for image %q: %w", rawTarget, err)}
	}
	colCanon, err = filepath.Abs(colCanon)
	if err != nil {
		return "", &Error{Path: doc.RelPath, Err: err}
	}

	docDir := path.Dir(doc.RelPath)
	var srcRel string
	if docDir == "." || docDir == "" {
		srcRel = cleanRel
	} else {
		srcRel = path.Clean(docDir + "/" + cleanRel)
	}
	srcAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(srcRel))
	data, _, err := readConfinedFile(canonRoot, colCanon, srcAbs, doc.RelPath+" -> "+rawTarget)
	if err != nil {
		return "", err
	}

	outPath := joinOutPath(outDir, cleanRel)
	if existing, ok := collected[outPath]; ok {
		if !bytes.Equal(existing, data) {
			return "", &Error{Path: outPath, Err: fmt.Errorf("asset route collision on %q", outPath)}
		}
		return cleanRel, nil
	}
	collected[outPath] = data
	return cleanRel, nil
}

// collectStaticDir copies build.static_dir verbatim to the site output root with strict EvalSymlinks confinement.
func collectStaticDir(canonRoot string, cfg *config.Config, addAsset func(relOut string, data []byte) error) (int, error) {
	if cfg.Build == nil || cfg.Build.StaticDir == "" {
		return 0, nil
	}
	staticAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(cfg.Build.StaticDir))
	staticCanon, err := filepath.EvalSymlinks(staticAbs)
	if err != nil {
		return 0, &Error{Path: cfg.Build.StaticDir, Err: fmt.Errorf("resolve static_dir: %w", err)}
	}
	staticCanon, err = filepath.Abs(staticCanon)
	if err != nil {
		return 0, &Error{Path: cfg.Build.StaticDir, Err: err}
	}
	if !isWithinRoot(canonRoot, staticCanon) {
		return 0, &Error{Path: cfg.Build.StaticDir, Err: fmt.Errorf("static_dir escapes vault root")}
	}
	info, err := os.Stat(staticCanon)
	if err != nil {
		return 0, &Error{Path: cfg.Build.StaticDir, Err: err}
	}
	if !info.IsDir() {
		return 0, &Error{Path: cfg.Build.StaticDir, Err: fmt.Errorf("static_dir must be a directory")}
	}

	type staticEntry struct {
		relOut  string
		absPath string
	}
	var entries []staticEntry

	err = filepath.WalkDir(staticAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == staticAbs {
			return nil
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(staticAbs, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			targetCanon, err := filepath.EvalSymlinks(p)
			if err != nil {
				return &Error{Path: cfg.Build.StaticDir + "/" + relSlash, Err: fmt.Errorf("broken or invalid symlink: %w", err)}
			}
			targetCanon, err = filepath.Abs(targetCanon)
			if err != nil {
				return &Error{Path: cfg.Build.StaticDir + "/" + relSlash, Err: err}
			}
			if !isWithinRoot(canonRoot, targetCanon) || !isWithinRoot(staticCanon, targetCanon) {
				return &Error{Path: cfg.Build.StaticDir + "/" + relSlash, Err: fmt.Errorf("static_dir symlink escapes static_dir or vault root")}
			}
			st, err := os.Stat(targetCanon)
			if err != nil {
				return &Error{Path: cfg.Build.StaticDir + "/" + relSlash, Err: err}
			}
			if st.IsDir() {
				return &Error{Path: cfg.Build.StaticDir + "/" + relSlash, Err: fmt.Errorf("symlinked subdirectory inside static_dir is not permitted")}
			}
		}
		if d.IsDir() {
			return nil
		}
		entries = append(entries, staticEntry{relOut: relSlash, absPath: p})
		return nil
	})
	if err != nil {
		return 0, err
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relOut < entries[j].relOut
	})

	count := 0
	for _, ent := range entries {
		data, _, err := readConfinedFile(canonRoot, staticCanon, ent.absPath, cfg.Build.StaticDir+"/"+ent.relOut)
		if err != nil {
			return count, err
		}
		if err := addAsset(ent.relOut, data); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// collectStylesheets emits either default site-default.css (omitted), nothing ([]),
// or user CSS + sibling fonts (.woff2/.woff/.ttf/.otf) with per-stylesheet isolation when >1 CSS.
func collectStylesheets(canonRoot string, cfg *config.Config, addAsset func(relOut string, data []byte) error) (urls []string, bare bool, count int, err error) {
	if cfg.Build.UsesDefaultTheme() {
		data, rerr := web.FS.ReadFile("static/site-default.css")
		if rerr != nil {
			if os.IsNotExist(rerr) {
				data = []byte("/* meninx site-default.css */\n")
			} else {
				return nil, false, 0, fmt.Errorf("read embedded site-default.css: %w", rerr)
			}
		}
		outPath := "styles/site-default.css"
		if err := addAsset(outPath, data); err != nil {
			return nil, false, 0, err
		}
		return []string{"/" + outPath + "?v=" + sha256Hex8(data)}, false, 1, nil
	}

	paths := cfg.Build.StylesheetPaths()
	if len(paths) == 0 {
		return nil, true, 0, nil
	}

	multi := len(paths) > 1
	for i, relCSS := range paths {
		cssAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(relCSS))
		data, canonCSS, err := readConfinedFile(canonRoot, "", cssAbs, relCSS)
		if err != nil {
			return nil, false, count, err
		}
		if !strings.EqualFold(filepath.Ext(canonCSS), ".css") {
			return nil, false, count, &Error{Path: relCSS, Err: fmt.Errorf("resolved stylesheet must have .css extension")}
		}

		prefix := "styles"
		if multi {
			prefix = "styles/" + strconv.Itoa(i)
		}
		baseName := path.Base(relCSS)
		cssOut := prefix + "/" + baseName
		if err := addAsset(cssOut, data); err != nil {
			return nil, false, count, err
		}
		urls = append(urls, "/"+cssOut+"?v="+sha256Hex8(data))
		count++

		// Collect sibling fonts (.woff2/.woff/.ttf/.otf) confined strictly to stylesheet's directory.
		cssDirAbs := filepath.Dir(cssAbs)
		cssDirCanon := filepath.Dir(canonCSS)
		nFonts, err := collectSiblingFonts(canonRoot, cssDirAbs, cssDirCanon, relCSS, prefix, addAsset)
		if err != nil {
			return nil, false, count, err
		}
		count += nFonts
	}
	return urls, false, count, nil
}

func collectSiblingFonts(canonRoot, cssDirAbs, cssDirCanon, relCSS, outPrefix string, addAsset func(relOut string, data []byte) error) (int, error) {
	type fontEntry struct {
		relPath string
		absPath string
	}
	var fonts []fontEntry

	err := filepath.WalkDir(cssDirAbs, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == cssDirAbs {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(cssDirAbs, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)

		if d.Type()&os.ModeSymlink != 0 {
			ext := strings.ToLower(path.Ext(d.Name()))
			targetCanon, err := filepath.EvalSymlinks(p)
			if err != nil {
				if allowedFontExtensions[ext] {
					return &Error{Path: relCSS + " font " + relSlash, Err: fmt.Errorf("broken font symlink: %w", err)}
				}
				return nil
			}
			targetCanon, err = filepath.Abs(targetCanon)
			if err != nil {
				return err
			}
			info, statErr := os.Stat(targetCanon)
			if statErr != nil {
				if allowedFontExtensions[ext] {
					return &Error{Path: relCSS + " font " + relSlash, Err: statErr}
				}
				return nil
			}
			if !info.IsDir() && (allowedFontExtensions[ext] || allowedFontExtensions[strings.ToLower(filepath.Ext(targetCanon))]) {
				if !isWithinRoot(canonRoot, targetCanon) || !isWithinRoot(cssDirCanon, targetCanon) {
					return &Error{Path: relCSS + " font " + relSlash, Err: fmt.Errorf("font symlink escapes stylesheet directory or vault root")}
				}
				fonts = append(fonts, fontEntry{relPath: relSlash, absPath: p})
			} else if info.IsDir() && (!isWithinRoot(canonRoot, targetCanon) || !isWithinRoot(cssDirCanon, targetCanon)) {
				return &Error{Path: relCSS + " dir " + relSlash, Err: fmt.Errorf("symlinked directory inside stylesheet folder escapes allowed root")}
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		ext := strings.ToLower(path.Ext(d.Name()))
		if !allowedFontExtensions[ext] {
			return nil
		}
		fonts = append(fonts, fontEntry{relPath: relSlash, absPath: p})
		return nil
	})
	if err != nil {
		return 0, err
	}

	sort.Slice(fonts, func(i, j int) bool {
		return fonts[i].relPath < fonts[j].relPath
	})

	count := 0
	for _, f := range fonts {
		data, canonFont, err := readConfinedFile(canonRoot, cssDirCanon, f.absPath, relCSS+" font "+f.relPath)
		if err != nil {
			return count, err
		}
		if !allowedFontExtensions[strings.ToLower(filepath.Ext(canonFont))] {
			return count, &Error{Path: f.relPath, Err: fmt.Errorf("resolved font must have an allowed font extension")}
		}
		if err := addAsset(outPrefix+"/"+f.relPath, data); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// collectEmbeddedSiteAssets emits external theme-init.js, site.js, and conditional
// self-hosted KaTeX and Mermaid vendor assets from web.FS with ?v=<sha256[:8]> hashes.
func collectEmbeddedSiteAssets(hasMath, hasMermaid bool, sa *siteAssets, addAsset func(relOut string, data []byte) error) (int, error) {
	count := 0

	themeInitBytes, err := web.FS.ReadFile("static/theme-init.js")
	if err != nil {
		return count, fmt.Errorf("read embedded theme-init.js: %w", err)
	}
	if err := addAsset("assets/theme-init.js", themeInitBytes); err != nil {
		return count, err
	}
	sa.ThemeInitURL = "/assets/theme-init.js?v=" + sha256Hex8(themeInitBytes)
	count++

	siteJSBytes, err := web.FS.ReadFile("static/site.js")
	if err != nil {
		if os.IsNotExist(err) {
			siteJSBytes = []byte("/* meninx site.js */\n")
		} else {
			return count, fmt.Errorf("read embedded site.js: %w", err)
		}
	}
	if err := addAsset("assets/site.js", siteJSBytes); err != nil {
		return count, err
	}
	sa.SiteJSURL = "/assets/site.js?v=" + sha256Hex8(siteJSBytes)
	count++

	if hasMath {
		n, err := emitVendorSubtree("static/vendor/katex", "assets/katex", addAsset, func(rel string, data []byte) {
			switch rel {
			case "katex.min.css":
				sa.KaTeXCSSURL = "/assets/katex/katex.min.css?v=" + sha256Hex8(data)
			case "katex.min.js":
				sa.KaTeXJSURL = "/assets/katex/katex.min.js?v=" + sha256Hex8(data)
			case "auto-render.min.js":
				sa.KaTeXAutoURL = "/assets/katex/auto-render.min.js?v=" + sha256Hex8(data)
			}
		})
		if err != nil {
			return count, err
		}
		count += n
	}

	if hasMermaid {
		n, err := emitVendorSubtree("static/vendor/mermaid", "assets/mermaid", addAsset, func(rel string, data []byte) {
			if rel == "mermaid.min.js" {
				sa.MermaidJSURL = "/assets/mermaid/mermaid.min.js?v=" + sha256Hex8(data)
			}
		})
		if err != nil {
			return count, err
		}
		count += n
	}

	return count, nil
}

func emitVendorSubtree(srcDir, dstDir string, addAsset func(relOut string, data []byte) error, onFile func(rel string, data []byte)) (int, error) {
	var paths []string
	err := fs.WalkDir(web.FS, srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("walk embedded %s: %w", srcDir, err)
	}
	slices.Sort(paths)

	count := 0
	for _, p := range paths {
		data, err := web.FS.ReadFile(p)
		if err != nil {
			return count, fmt.Errorf("read embedded %s: %w", p, err)
		}
		rel := strings.TrimPrefix(p, srcDir+"/")
		outPath := dstDir + "/" + rel
		if err := addAsset(outPath, data); err != nil {
			return count, err
		}
		if onFile != nil {
			onFile(rel, data)
		}
		count++
	}
	return count, nil
}

func joinOutPath(dir, rel string) string {
	cleanRel := strings.TrimPrefix(path.Clean(rel), "/")
	if dir == "" || dir == "." {
		return cleanRel
	}
	return strings.TrimSuffix(dir, "/") + "/" + cleanRel
}
