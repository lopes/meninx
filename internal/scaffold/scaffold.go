package scaffold

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/config"
)

// Options controls `new <collection> [target]`.
type Options struct {
	Collection string
	Target     string
	DryRun     bool
	Now        time.Time
}

// Result describes a scaffolded (or dry-run previewed) document.
type Result struct {
	Collection string `json:"collection"`
	Slug       string `json:"slug"`
	RelPath    string `json:"rel_path"`
	AbsPath    string `json:"abs_path"`
	Template   string `json:"template,omitempty"`
	Content    string `json:"content"`
	DryRun     bool   `json:"dry_run"`
}

// TemplateVars are exposed to Go text/template files during `new`.
type TemplateVars struct {
	Slug         string
	Title        string
	Collection   string
	Date         string
	Period       string
	Year         string
	NextYear     string
	Month        string
	Quarter      string
	TargetWindow string
}

const fallbackTemplate = `---
title: "{{.Title}}"
date: {{.Date}}
---

`

var (
	reQuarter = regexp.MustCompile(`^(\d{4})-Q([1-4])$`)
	reYearMon = regexp.MustCompile(`^(\d{4})-(0[1-9]|1[0-2])$`)
	reDate    = regexp.MustCompile(`^(\d{4})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$`)
	reYear    = regexp.MustCompile(`^(\d{4})$`)
)

// Create validates target, renders the collection/override template, and creates the new file
// exclusively via O_CREATE|O_EXCL (unless opts.DryRun is true).
func Create(cfg *config.Config, opts Options) (*Result, error) {
	col, ok := cfg.Collections[opts.Collection]
	if !ok {
		return nil, fmt.Errorf("unknown collection %q", opts.Collection)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	target := strings.TrimSpace(opts.Target)
	if target == "" {
		if col.DefaultSlug != "" {
			if strings.HasPrefix(col.DefaultSlug, "date:") {
				layout := strings.TrimPrefix(col.DefaultSlug, "date:")
				target = now.Format(layout)
			} else {
				target = col.DefaultSlug
			}
		} else if col.Layout == config.LayoutSingleFile {
			base := path.Base(col.Path)
			target = strings.TrimSuffix(base, path.Ext(base))
		} else {
			return nil, fmt.Errorf("collection %q requires a target slug (no default_slug configured)", col.Name)
		}
	}

	// Normalize optional trailing .md.
	target = filepath.ToSlash(target)
	target = strings.TrimPrefix(target, "/")
	if strings.HasSuffix(strings.ToLower(target), ".md") {
		target = target[:len(target)-3]
	}
	target = strings.Trim(target, "/")
	if target == "" {
		return nil, fmt.Errorf("target slug cannot be empty")
	}

	// Reject any parent directory traversal in target.
	for _, seg := range strings.Split(target, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return nil, fmt.Errorf("invalid target slug %q", opts.Target)
		}
	}
	if (col.Layout == config.LayoutFlat || col.Layout == config.LayoutBundle) && strings.Contains(target, "/") {
		return nil, fmt.Errorf("collection %q (layout %q) does not allow nested path %q", col.Name, col.Layout, target)
	}

	slug := path.Base(target)

	// Determine output relative path before touching disk.
	var relToCol, relPath, bundleDirAbs string
	switch col.Layout {
	case config.LayoutFlat:
		relToCol = slug + ".md"
		relPath = joinVaultRel(col.Path, relToCol)
	case config.LayoutBundle:
		idx := col.IndexFile
		if idx == "" {
			idx = config.DefaultIndexFile
		}
		relToCol = slug + "/" + idx
		relPath = joinVaultRel(col.Path, relToCol)
		bundleDirAbs = filepath.Join(cfg.VaultRoot, filepath.FromSlash(joinVaultRel(col.Path, slug)))
	case config.LayoutTree:
		relToCol = target + ".md"
		relPath = joinVaultRel(col.Path, relToCol)
	case config.LayoutSingleFile:
		relToCol = path.Base(col.Path)
		relPath = col.Path
	default:
		return nil, fmt.Errorf("unsupported layout %q", col.Layout)
	}

	// Validate strict_overrides and slug rules before touching disk.
	if col.StrictOverrides && !col.MatchesAnyOverride(relToCol) {
		return nil, fmt.Errorf("target %q does not match any override in strict_overrides collection %q", relToCol, col.Name)
	}
	effRules := col.EffectiveRules(relToCol)
	if effRules.Slug.Pattern != "" {
		re, err := regexp.Compile(effRules.Slug.Pattern)
		if err != nil {
			return nil, fmt.Errorf("compile slug pattern: %w", err)
		}
		if !re.MatchString(slug) {
			return nil, fmt.Errorf("slug %q does not match collection %q slug.pattern %q", slug, col.Name, effRules.Slug.Pattern)
		}
	}
	if effRules.Slug.MaxLength != nil && utf8.RuneCountInString(slug) > *effRules.Slug.MaxLength {
		return nil, fmt.Errorf("slug %q exceeds max_length %d", slug, *effRules.Slug.MaxLength)
	}

	// Load template from matching override or collection default.
	canonRoot, err := canonicalizeRoot(cfg.VaultRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve vault root: %w", err)
	}

	tplRel := col.EffectiveTemplate(relToCol)
	tplText := fallbackTemplate
	if tplRel != "" {
		tplAbs := filepath.Join(cfg.VaultRoot, filepath.FromSlash(tplRel))
		canonTpl, err := ensureExistingInsideRoot(canonRoot, tplAbs)
		if err != nil {
			return nil, fmt.Errorf("template %q escapes vault root: %w", tplRel, err)
		}
		rawTpl, err := os.ReadFile(canonTpl)
		if err != nil {
			return nil, fmt.Errorf("read template %q: %w", tplRel, err)
		}
		tplText = string(rawTpl)
	}

	vars := buildTemplateVars(col.Name, slug, effRules.Frontmatter.MaxLength["title"], now)
	tmpl, err := template.New("scaffold").Option("missingkey=error").Parse(tplText)
	if err != nil {
		return nil, fmt.Errorf("parse template %q: %w", tplRel, err)
	}
	var rendered bytes.Buffer
	if err := tmpl.Execute(&rendered, vars); err != nil {
		return nil, fmt.Errorf("render template %q: %w", tplRel, err)
	}

	absPath := filepath.Join(cfg.VaultRoot, filepath.FromSlash(relPath))
	if err := ensureTargetInsideRoot(canonRoot, absPath); err != nil {
		return nil, err
	}
	if bundleDirAbs != "" {
		if err := ensureTargetInsideRoot(canonRoot, bundleDirAbs); err != nil {
			return nil, err
		}
	}

	res := &Result{
		Collection: col.Name,
		Slug:       slug,
		RelPath:    relPath,
		AbsPath:    absPath,
		Template:   tplRel,
		Content:    rendered.String(),
		DryRun:     opts.DryRun,
	}
	if opts.DryRun {
		return res, nil
	}

	// Exclusive creation (O_CREATE|O_EXCL): never overwrite or append to existing files.
	if col.Layout == config.LayoutBundle {
		if err := os.MkdirAll(filepath.Dir(bundleDirAbs), 0o755); err != nil {
			return nil, fmt.Errorf("create collection directory: %w", err)
		}
		if err := os.Mkdir(bundleDirAbs, 0o755); err != nil {
			return nil, fmt.Errorf("create bundle directory %q: %w", joinVaultRel(col.Path, slug), err)
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return nil, fmt.Errorf("create parent directory: %w", err)
		}
	}

	f, err := os.OpenFile(absPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("create %q: %w", relPath, err)
	}
	_, writeErr := f.WriteString(res.Content)
	closeErr := f.Close()
	if writeErr != nil {
		return nil, fmt.Errorf("write %q: %w", relPath, writeErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close %q: %w", relPath, closeErr)
	}
	return res, nil
}

func buildTemplateVars(collection, slug string, titleMax int, now time.Time) TemplateVars {
	yearNum := now.Year()
	monthStr := now.Format("01")
	quarterNum := int(now.Month()-1)/3 + 1
	period := now.Format("2006-01")
	targetWindow := ""

	switch {
	case reQuarter.MatchString(slug):
		m := reQuarter.FindStringSubmatch(slug)
		yearNum, _ = strconv.Atoi(m[1])
		quarterNum, _ = strconv.Atoi(m[2])
		period = slug
		targetWindow = quarterlyTargetWindow(yearNum, quarterNum)
	case reYearMon.MatchString(slug):
		m := reYearMon.FindStringSubmatch(slug)
		yearNum, _ = strconv.Atoi(m[1])
		monthStr = m[2]
		monNum, _ := strconv.Atoi(m[2])
		quarterNum = (monNum-1)/3 + 1
		period = slug
	case reDate.MatchString(slug):
		m := reDate.FindStringSubmatch(slug)
		yearNum, _ = strconv.Atoi(m[1])
		monthStr = m[2]
		monNum, _ := strconv.Atoi(m[2])
		quarterNum = (monNum-1)/3 + 1
		period = m[1] + "-" + m[2]
	case reYear.MatchString(slug):
		m := reYear.FindStringSubmatch(slug)
		yearNum, _ = strconv.Atoi(m[1])
		period = slug
	}

	title := slugToTitle(slug)
	if titleMax > 0 && utf8.RuneCountInString(title) > titleMax {
		title = truncateTitle(title, titleMax)
	}

	return TemplateVars{
		Slug:         slug,
		Title:        title,
		Collection:   collection,
		Date:         now.Format("2006-01-02"),
		Period:       period,
		Year:         strconv.Itoa(yearNum),
		NextYear:     strconv.Itoa(yearNum + 1),
		Month:        monthStr,
		Quarter:      strconv.Itoa(quarterNum),
		TargetWindow: targetWindow,
	}
}

func quarterlyTargetWindow(year, quarter int) string {
	switch quarter {
	case 1:
		return "~Mar 10-15 (EOQ - 2..3w)"
	case 2:
		return "~Jun 10-15"
	case 3:
		return "~Sep 10-15"
	case 4:
		return fmt.Sprintf("~Dec 5-10 (before %d Annual review)", year)
	default:
		return ""
	}
}

func slugToTitle(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool {
		return r == '-' || r == '_' || r == '/'
	})
	for i, p := range parts {
		runes := []rune(p)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			parts[i] = string(runes)
		}
	}
	return strings.Join(parts, " ")
}

func truncateTitle(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	cut := string(runes[:maxRunes])
	if lastSpace := strings.LastIndex(cut, " "); lastSpace > 0 {
		return strings.TrimSpace(cut[:lastSpace])
	}
	return strings.TrimSpace(cut)
}

func joinVaultRel(base, rel string) string {
	if base == "." || base == "" {
		return rel
	}
	return base + "/" + rel
}

func canonicalizeRoot(root string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	canon, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", err
	}
	return filepath.Abs(canon)
}

func isWithinCanonRoot(canonRoot, canonCand string) bool {
	rel, err := filepath.Rel(canonRoot, canonCand)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func ensureExistingInsideRoot(canonRoot, candidate string) (string, error) {
	canon, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return "", err
	}
	if !isWithinCanonRoot(canonRoot, canon) {
		return "", fmt.Errorf("path %q escapes vault root", candidate)
	}
	return canon, nil
}

// ensureTargetInsideRoot resolves symlinks on the nearest existing ancestor of candidate
// so new files and directories cannot be created through a symlink pointing outside vault root.
func ensureTargetInsideRoot(canonRoot, candidate string) error {
	absCand, err := filepath.Abs(candidate)
	if err != nil {
		return err
	}
	cur := absCand
	for {
		if _, err := os.Lstat(cur); err == nil {
			canon, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return err
			}
			canon, err = filepath.Abs(canon)
			if err != nil {
				return err
			}
			if !isWithinCanonRoot(canonRoot, canon) {
				return fmt.Errorf("target path %q resolves outside vault root via %q", candidate, cur)
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("target path %q has no existing ancestor", candidate)
		}
		cur = parent
	}
}
