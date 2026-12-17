package vault

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lopes/meninx/internal/config"
)

// BundleFile describes a companion file inside a bundle collection directory.
type BundleFile struct {
	Name    string `json:"name"`
	RelPath string `json:"rel_path"`
	Ext     string `json:"ext"`
	Size    int64  `json:"size"`
}

// LayoutIssue records a collection structural/layout violation discovered during scanning.
type LayoutIssue struct {
	Collection string
	Path       string
	Rule       string
	Message    string
}

// Document represents an indexed Markdown file in the vault.
type Document struct {
	Collection       string
	RelPath          string // Vault-relative POSIX path
	RelToCollection  string // Collection-relative POSIX path
	RelSlug          string // URL-friendly path slug within collection
	Slug             string // Filename stem or bundle directory name
	BundleDir        string // Vault-relative POSIX bundle dir (empty unless bundle)
	BundleFiles      []BundleFile
	ModTime          time.Time
	Size             int64
	RawContent       []byte
	HasFrontmatter   bool
	Frontmatter      map[string]any
	FrontmatterErr   error
	Body             string
	BodyLineOffset   int
	Title            string
	Description      string
	Date             string
	Tags             []string
	TopicTags        []string
	WorkflowTags     []string
	IsDraft          bool
	Headings         []Heading
	Links            []RawLink
	WordCount        int
	Markers          []MarkerMatch
	Entries          []Entry
	EntryIssues      []EntryIssue
	ListSectionCount int
	EffectiveRules   config.RulesConfig
	MatchesOverride  bool
}

// Vault holds the complete in-memory index of all scoped documents and layout issues.
type Vault struct {
	Config       *config.Config
	Docs         []*Document
	ByRelPath    map[string]*Document
	ByCollection map[string][]*Document
	LayoutIssues []LayoutIssue
}

// Load scans the vault read-only according to cfg and builds the in-memory Vault index.
func Load(cfg *config.Config) (*Vault, error) {
	v := &Vault{
		Config:       cfg,
		ByRelPath:    make(map[string]*Document),
		ByCollection: make(map[string][]*Document),
	}

	for _, colName := range cfg.CollectionOrder {
		col := cfg.Collections[colName]
		if err := v.scanCollection(col); err != nil {
			return nil, err
		}
	}

	sort.Slice(v.Docs, func(i, j int) bool {
		return v.Docs[i].RelPath < v.Docs[j].RelPath
	})
	for colName := range v.ByCollection {
		docs := v.ByCollection[colName]
		sort.Slice(docs, func(i, j int) bool {
			return docs[i].RelPath < docs[j].RelPath
		})
	}
	sort.Slice(v.LayoutIssues, func(i, j int) bool {
		if v.LayoutIssues[i].Path != v.LayoutIssues[j].Path {
			return v.LayoutIssues[i].Path < v.LayoutIssues[j].Path
		}
		if v.LayoutIssues[i].Rule != v.LayoutIssues[j].Rule {
			return v.LayoutIssues[i].Rule < v.LayoutIssues[j].Rule
		}
		return v.LayoutIssues[i].Message < v.LayoutIssues[j].Message
	})
	return v, nil
}

func (v *Vault) scanCollection(col *config.CollectionConfig) error {
	// Always verify required_files if configured.
	for _, req := range col.RequiredFiles {
		reqRel := joinRel(col.Path, req)
		full := filepath.Join(v.Config.VaultRoot, filepath.FromSlash(reqRel))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
				Collection: col.Name,
				Path:       reqRel,
				Rule:       "required_files",
				Message:    fmt.Sprintf("required file %q is missing", req),
			})
		}
	}

	switch col.Layout {
	case config.LayoutSingleFile:
		return v.scanSingleFile(col)
	case config.LayoutFlat:
		return v.scanFlat(col)
	case config.LayoutBundle:
		return v.scanBundle(col)
	case config.LayoutTree:
		return v.scanTree(col)
	default:
		return fmt.Errorf("unsupported layout %q on collection %q", col.Layout, col.Name)
	}
}

func (v *Vault) scanSingleFile(col *config.CollectionConfig) error {
	relPath := col.Path
	if !v.Config.ScopeAdmits(relPath) {
		return nil
	}
	full := filepath.Join(v.Config.VaultRoot, filepath.FromSlash(relPath))
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
			Collection: col.Name,
			Path:       relPath,
			Rule:       "layout",
			Message:    fmt.Sprintf("single_file target %q does not exist", relPath),
		})
		return nil
	}
	base := path.Base(relPath)
	slug := strings.TrimSuffix(base, path.Ext(base))
	doc, err := v.loadDocument(col, full, relPath, base, slug, slug, "", nil, info)
	if err != nil {
		return err
	}
	v.addDoc(doc)
	return nil
}

func (v *Vault) scanFlat(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.VaultRoot, filepath.FromSlash(col.Path))
	entries, err := os.ReadDir(colRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read flat collection %q: %w", col.Name, err)
	}

	childCols := v.Config.ChildCollections(col.Name)

	for _, entry := range entries {
		name := entry.Name()
		relPath := joinRel(col.Path, name)

		if entry.IsDir() {
			if name == ".git" {
				continue
			}
			if isChildCollectionDir(relPath, childCols) {
				continue
			}
			// In block mode, ignore explicitly blocked directories (e.g. .obsidian).
			if v.Config.Scope.Mode == config.ScopeBlock && !v.Config.ScopeAdmits(relPath+"/_probe.md") {
				continue
			}
			v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
				Collection: col.Name,
				Path:       relPath,
				Rule:       "layout",
				Message:    fmt.Sprintf("flat collection %q does not allow undeclared subdirectory %q", col.Name, name),
			})
			continue
		}

		if !v.Config.ScopeAdmits(relPath) {
			continue
		}
		if owner := v.Config.OwnerCollection(relPath); owner == nil || owner.Name != col.Name {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		if slices.Contains(col.ForbiddenExtensions, ext) {
			v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
				Collection: col.Name,
				Path:       relPath,
				Rule:       "forbidden_extensions",
				Message:    fmt.Sprintf("file %q uses forbidden extension %q", name, ext),
			})
			continue
		}
		if ext != ".md" {
			// Flat collections ignore non-.md files per RFC-001.
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		slug := strings.TrimSuffix(name, path.Ext(name))
		full := filepath.Join(colRoot, name)
		doc, err := v.loadDocument(col, full, relPath, name, slug, slug, "", nil, info)
		if err != nil {
			return err
		}
		v.addDoc(doc)
	}
	return nil
}

func (v *Vault) scanBundle(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.VaultRoot, filepath.FromSlash(col.Path))
	entries, err := os.ReadDir(colRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read bundle collection %q: %w", col.Name, err)
	}

	indexFile := col.IndexFile
	if indexFile == "" {
		indexFile = config.DefaultIndexFile
	}
	childCols := v.Config.ChildCollections(col.Name)

	for _, entry := range entries {
		name := entry.Name()
		relPath := joinRel(col.Path, name)

		if !entry.IsDir() {
			if !v.Config.ScopeAdmits(relPath) {
				continue
			}
			if owner := v.Config.OwnerCollection(relPath); owner == nil || owner.Name != col.Name {
				continue
			}
			ext := strings.ToLower(path.Ext(name))
			if slices.Contains(col.ForbiddenExtensions, ext) {
				v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
					Collection: col.Name,
					Path:       relPath,
					Rule:       "forbidden_extensions",
					Message:    fmt.Sprintf("file %q uses forbidden extension %q", name, ext),
				})
				continue
			}
			if ext == ".md" {
				v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
					Collection: col.Name,
					Path:       relPath,
					Rule:       "layout",
					Message:    fmt.Sprintf("bundle collection %q does not allow loose root markdown file %q", col.Name, name),
				})
			}
			continue
		}

		if name == ".git" || isChildCollectionDir(relPath, childCols) {
			continue
		}
		if v.Config.Scope.Mode == config.ScopeBlock && !v.Config.ScopeAdmits(relPath+"/"+indexFile) {
			continue
		}

		bundleAbs := filepath.Join(colRoot, name)
		subEntries, err := os.ReadDir(bundleAbs)
		if err != nil {
			return err
		}

		var indexInfo fs.FileInfo
		var indexFull string
		var indexRel string
		var bundleFiles []BundleFile

		for _, sub := range subEntries {
			subName := sub.Name()
			subRel := relPath + "/" + subName
			if sub.IsDir() {
				// Walk nested directory inside bundle for companion assets / forbidden files.
				if err := filepath.WalkDir(filepath.Join(bundleAbs, subName), func(p string, d fs.DirEntry, walkErr error) error {
					if walkErr != nil {
						return walkErr
					}
					if d.IsDir() {
						return nil
					}
					relFromVault, err := filepath.Rel(v.Config.VaultRoot, p)
					if err != nil {
						return err
					}
					relFromVault = filepath.ToSlash(relFromVault)
					if !v.Config.ScopeAdmits(relFromVault) {
						return nil
					}
					ext := strings.ToLower(path.Ext(d.Name()))
					if slices.Contains(col.ForbiddenExtensions, ext) {
						v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
							Collection: col.Name,
							Path:       relFromVault,
							Rule:       "forbidden_extensions",
							Message:    fmt.Sprintf("file %q uses forbidden extension %q", d.Name(), ext),
						})
						return nil
					}
					if ext == ".md" {
						if col.AuxMDRe == nil || !col.AuxMDRe.MatchString(d.Name()) {
							v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
								Collection: col.Name,
								Path:       relFromVault,
								Rule:       "layout",
								Message:    fmt.Sprintf("unexpected markdown file %q inside bundle %q", d.Name(), name),
							})
						}
						return nil
					}
					fi, err := d.Info()
					if err != nil {
						return err
					}
					bundleFiles = append(bundleFiles, BundleFile{
						Name:    d.Name(),
						RelPath: relFromVault,
						Ext:     ext,
						Size:    fi.Size(),
					})
					return nil
				}); err != nil {
					return err
				}
				continue
			}

			if !v.Config.ScopeAdmits(subRel) {
				continue
			}
			ext := strings.ToLower(path.Ext(subName))
			if slices.Contains(col.ForbiddenExtensions, ext) {
				v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
					Collection: col.Name,
					Path:       subRel,
					Rule:       "forbidden_extensions",
					Message:    fmt.Sprintf("file %q uses forbidden extension %q", subName, ext),
				})
				continue
			}
			if subName == indexFile {
				fi, err := sub.Info()
				if err != nil {
					return err
				}
				indexInfo = fi
				indexFull = filepath.Join(bundleAbs, subName)
				indexRel = subRel
				continue
			}
			if ext == ".md" {
				if col.AuxMDRe != nil && col.AuxMDRe.MatchString(subName) {
					continue
				}
				v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
					Collection: col.Name,
					Path:       subRel,
					Rule:       "layout",
					Message:    fmt.Sprintf("unexpected markdown file %q inside bundle %q", subName, name),
				})
				continue
			}
			fi, err := sub.Info()
			if err != nil {
				return err
			}
			bundleFiles = append(bundleFiles, BundleFile{
				Name:    subName,
				RelPath: subRel,
				Ext:     ext,
				Size:    fi.Size(),
			})
		}

		if indexInfo == nil {
			v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
				Collection: col.Name,
				Path:       relPath,
				Rule:       "layout",
				Message:    fmt.Sprintf("bundle directory %q is missing required %q", name, indexFile),
			})
			continue
		}

		sort.Slice(bundleFiles, func(i, j int) bool {
			return bundleFiles[i].RelPath < bundleFiles[j].RelPath
		})
		relToCol := name + "/" + indexFile
		doc, err := v.loadDocument(col, indexFull, indexRel, relToCol, name, name, relPath, bundleFiles, indexInfo)
		if err != nil {
			return err
		}
		v.addDoc(doc)
	}
	return nil
}

func (v *Vault) scanTree(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.VaultRoot, filepath.FromSlash(col.Path))
	if _, err := os.Stat(colRoot); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	childCols := v.Config.ChildCollections(col.Name)

	return filepath.WalkDir(colRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == colRoot {
			return nil
		}
		relFromVault, err := filepath.Rel(v.Config.VaultRoot, p)
		if err != nil {
			return err
		}
		relPath := filepath.ToSlash(relFromVault)

		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			for _, child := range childCols {
				if relPath == child.Path {
					return filepath.SkipDir
				}
			}
			if v.Config.Scope.Mode == config.ScopeBlock && !v.Config.ScopeAdmits(relPath+"/_probe.md") {
				return filepath.SkipDir
			}
			return nil
		}

		if !v.Config.ScopeAdmits(relPath) {
			return nil
		}
		if owner := v.Config.OwnerCollection(relPath); owner == nil || owner.Name != col.Name {
			return nil
		}

		relToCol, err := filepath.Rel(colRoot, p)
		if err != nil {
			return err
		}
		relToCol = filepath.ToSlash(relToCol)

		ext := strings.ToLower(path.Ext(d.Name()))
		if slices.Contains(col.ForbiddenExtensions, ext) {
			v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
				Collection: col.Name,
				Path:       relPath,
				Rule:       "forbidden_extensions",
				Message:    fmt.Sprintf("file %q uses forbidden extension %q", d.Name(), ext),
			})
			return nil
		}
		if ext != ".md" {
			return nil
		}

		if col.MaxDepth > 0 {
			depth := strings.Count(relToCol, "/") + 1
			if depth > col.MaxDepth {
				v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
					Collection: col.Name,
					Path:       relPath,
					Rule:       "layout",
					Message:    fmt.Sprintf("file %q exceeds max_depth %d (depth %d)", relToCol, col.MaxDepth, depth),
				})
			}
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		slug := strings.TrimSuffix(d.Name(), path.Ext(d.Name()))
		relSlug := strings.TrimSuffix(relToCol, path.Ext(relToCol))
		doc, err := v.loadDocument(col, p, relPath, relToCol, relSlug, slug, "", nil, info)
		if err != nil {
			return err
		}
		v.addDoc(doc)
		return nil
	})
}

func (v *Vault) loadDocument(
	col *config.CollectionConfig,
	absPath string,
	relPath string,
	relToCol string,
	relSlug string,
	slug string,
	bundleDir string,
	bundleFiles []BundleFile,
	info fs.FileInfo,
) (*Document, error) {
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read document %q: %w", relPath, err)
	}

	effRules := col.EffectiveRules(relToCol)
	fm, body, bodyLineOffset, fmErr := ParseFrontmatter(raw)

	astInfo := ExtractMarkdownAST(body, bodyLineOffset, effRules.Markers.Track, v.Config.Tags.InlineHashtags)

	doc := &Document{
		Collection:      col.Name,
		RelPath:         relPath,
		RelToCollection: relToCol,
		RelSlug:         relSlug,
		Slug:            slug,
		BundleDir:       bundleDir,
		BundleFiles:     bundleFiles,
		ModTime:         info.ModTime(),
		Size:            info.Size(),
		RawContent:      raw,
		HasFrontmatter:  fm != nil,
		Frontmatter:     fm,
		FrontmatterErr:  fmErr,
		Body:            body,
		BodyLineOffset:  bodyLineOffset,
		Headings:        astInfo.Headings,
		Links:           astInfo.Links,
		Markers:         astInfo.Markers,
		WordCount:       CountProseWords(body, effRules.WordCount.ExcludeSections),
		EffectiveRules:  effRules,
		MatchesOverride: col.MatchesAnyOverride(relToCol),
	}

	if col.CountListSection != "" {
		doc.ListSectionCount = astInfo.SectionListItems[strings.TrimSpace(col.CountListSection)]
	}

	// Title: frontmatter title > first H1 > slug.
	if title, ok := CoerceScalar(fm["title"]); ok {
		doc.Title = title
	} else {
		for _, h := range doc.Headings {
			if h.Level == 1 && h.Text != "" {
				doc.Title = h.Text
				break
			}
		}
		if doc.Title == "" {
			doc.Title = slug
		}
	}
	if desc, ok := CoerceScalar(fm["description"]); ok {
		doc.Description = desc
	}
	for _, dateKey := range []string{"date", "updated", "period"} {
		if d, ok := CoerceScalar(fm[dateKey]); ok {
			doc.Date = d
			break
		}
	}

	// Tags: YAML frontmatter + optional inline hashtags.
	allTags := ExtractYAMLTags(fm["tags"])
	for _, ht := range astInfo.InlineHashtags {
		if !slices.Contains(allTags, ht) {
			allTags = append(allTags, ht)
		}
	}
	doc.Tags = allTags

	wfSet := make(map[string]bool, len(effRules.Tags.WorkflowTags))
	for _, wt := range effRules.Tags.WorkflowTags {
		wfSet[wt] = true
	}
	for _, tag := range allTags {
		if wfSet[tag] {
			doc.WorkflowTags = append(doc.WorkflowTags, tag)
		} else {
			doc.TopicTags = append(doc.TopicTags, tag)
		}
	}

	// Draft detection: draft_field (or default "draft") OR status:draft / workflow_tags.
	draftField := effRules.Frontmatter.DraftField
	if draftField == "" {
		draftField = "draft"
	}
	if IsTruthyDraft(fm[draftField]) {
		doc.IsDraft = true
	}
	if !doc.IsDraft {
		for _, tag := range allTags {
			if tag == "status:draft" || wfSet[tag] {
				doc.IsDraft = true
				break
			}
		}
	}

	// Entries parsing when configured.
	if effRules.Entries.Enabled() {
		period, _ := CoerceScalar(fm["period"])
		if period == "" {
			period = slug
		}
		doc.Entries, doc.EntryIssues = ParseEntries(body, period, col.Name, relPath, effRules.Entries, effRules.Markers.Track)
	}

	return doc, nil
}

func (v *Vault) addDoc(doc *Document) {
	v.Docs = append(v.Docs, doc)
	v.ByRelPath[doc.RelPath] = doc
	v.ByCollection[doc.Collection] = append(v.ByCollection[doc.Collection], doc)
}

func joinRel(base, name string) string {
	if base == "." || base == "" {
		return name
	}
	return base + "/" + name
}

func isChildCollectionDir(dirRel string, children []*config.CollectionConfig) bool {
	for _, child := range children {
		if child.Path == dirRel || strings.HasPrefix(child.Path, dirRel+"/") {
			return true
		}
	}
	return false
}
