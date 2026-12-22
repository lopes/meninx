package meninx_test

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type leakRule struct {
	name string
	re   *regexp.Regexp
}

// Generic workstation-path and local-URI patterns (never hardcode personal
// usernames or hostnames).
var workstationLeakRules = []leakRule{
	{name: "file_uri", re: regexp.MustCompile(`file:///`)},
	{name: "macos_home_path", re: regexp.MustCompile(`/Users/[A-Za-z0-9._-]+/`)},
	{name: "linux_home_path", re: regexp.MustCompile(`/home/[A-Za-z0-9._-]+/`)},
	{name: "corp_home_path", re: regexp.MustCompile(`/usr/local/[A-Za-z0-9._-]+/home/`)},
	{name: "windows_home_path", re: regexp.MustCompile(`[A-Za-z]:\\Users\\`)},
}

var (
	reFencedBacktick = regexp.MustCompile("(?s)```.*?```")
	reFencedTilde    = regexp.MustCompile("(?s)~~~.*?~~~")
	reInlineCode     = regexp.MustCompile("`[^`]*`")
	reMarkdownLink   = regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	reHTMLAssetAttr  = regexp.MustCompile(`(?i)\b(?:src|href)="([^"]+)"`)
)

func TestNoWorkstationPathsOrFileURILeaks(t *testing.T) {
	files, err := gitTrackedFiles()
	if err != nil {
		t.Fatalf("enumerate repository files: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("no repository files found")
	}

	for _, rel := range files {
		if rel == "hygiene_test.go" {
			continue
		}
		raw, err := os.ReadFile(rel)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Errorf("read %s: %v", rel, err)
			continue
		}
		if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) != -1 {
			continue
		}
		content := string(raw)
		for _, rule := range workstationLeakRules {
			if loc := rule.re.FindString(content); loc != "" {
				t.Errorf("%s matched forbidden %s pattern %q", rel, rule.name, loc)
			}
		}
	}
}

func TestMarkdownRelativeLinksResolve(t *testing.T) {
	var mdFiles []string

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read repo root: %v", err)
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			mdFiles = append(mdFiles, e.Name())
		}
	}

	if _, err := os.Stat("docs"); err == nil {
		err := filepath.WalkDir("docs", func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
				mdFiles = append(mdFiles, filepath.ToSlash(p))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk docs/: %v", err)
		}
	}

	slices.Sort(mdFiles)
	if !slices.Contains(mdFiles, "README.md") {
		t.Fatalf("README.md missing from repository root")
	}

	for _, mdPath := range mdFiles {
		raw, err := os.ReadFile(mdPath)
		if err != nil {
			t.Errorf("read %s: %v", mdPath, err)
			continue
		}
		cleaned := stripMarkdownCode(string(raw))

		var targets []string
		for _, m := range reMarkdownLink.FindAllStringSubmatch(cleaned, -1) {
			targets = append(targets, m[1])
		}
		for _, m := range reHTMLAssetAttr.FindAllStringSubmatch(cleaned, -1) {
			targets = append(targets, m[1])
		}

		for _, rawTarget := range targets {
			target := strings.TrimSpace(rawTarget)
			// Strip optional Markdown title: [text](path "title").
			if sp := strings.IndexAny(target, " \t"); sp != -1 {
				target = target[:sp]
			}
			target = strings.Trim(target, "<>")
			if target == "" || isExternalOrAnchor(target) {
				continue
			}
			if hash := strings.IndexByte(target, '#'); hash != -1 {
				target = target[:hash]
			}
			if q := strings.IndexByte(target, '?'); q != -1 {
				target = target[:q]
			}
			if target == "" {
				continue
			}

			var resolved string
			if strings.HasPrefix(target, "/") {
				resolved = filepath.FromSlash(strings.TrimPrefix(target, "/"))
			} else {
				resolved = filepath.Join(filepath.Dir(mdPath), filepath.FromSlash(target))
			}
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: broken relative link %q (resolved %q): %v", mdPath, rawTarget, resolved, err)
			}
		}
	}
}

func TestGovernanceFilesComplete(t *testing.T) {
	required := []string{
		"README.md",
		"MANIFESTO.md",
		"LICENSE",
		"CONTRIBUTING.md",
		"SECURITY.md",
		"CODE_OF_CONDUCT.md",
		"CHANGELOG.md",
		"AGENTS.md",
		".githooks/pre-commit",
	}
	for _, path := range required {
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("required governance file missing: %s", path)
			continue
		}
		if path == ".githooks/pre-commit" && info.Mode()&0o111 == 0 {
			t.Errorf("%s must be executable (chmod +x %s)", path, path)
		}
	}

	lic, err := os.ReadFile("LICENSE")
	if err != nil {
		t.Fatalf("read LICENSE: %v", err)
	}
	if strings.Contains(string(lic), "[yyyy] [name of copyright owner]") {
		t.Errorf("LICENSE still contains unreplaced Apache-2.0 placeholder")
	}
}

func stripMarkdownCode(s string) string {
	s = reFencedBacktick.ReplaceAllString(s, "")
	s = reFencedTilde.ReplaceAllString(s, "")
	s = reInlineCode.ReplaceAllString(s, "")
	return s
}

func isExternalOrAnchor(target string) bool {
	lower := strings.ToLower(target)
	return strings.HasPrefix(lower, "#") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "file://")
}

func gitTrackedFiles() ([]string, error) {
	cmd := exec.Command("git", "ls-files", "-z")
	out, err := cmd.Output()
	if err != nil {
		return walkFallbackFiles()
	}
	seen := make(map[string]bool)
	var files []string
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		p := filepath.ToSlash(string(entry))
		if !seen[p] {
			seen[p] = true
			files = append(files, p)
		}
	}
	// Also scan untracked non-ignored files so local edits are checked before staging.
	if extra, err := exec.Command("git", "ls-files", "--others", "--exclude-standard", "-z").Output(); err == nil {
		for _, entry := range bytes.Split(extra, []byte{0}) {
			if len(entry) == 0 {
				continue
			}
			p := filepath.ToSlash(string(entry))
			if !seen[p] {
				seen[p] = true
				files = append(files, p)
			}
		}
	}
	slices.Sort(files)
	return files, nil
}

func walkFallbackFiles() ([]string, error) {
	var files []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "bin", "dist":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".env") {
			return nil
		}
		files = append(files, filepath.ToSlash(p))
		return nil
	})
	slices.Sort(files)
	return files, err
}
