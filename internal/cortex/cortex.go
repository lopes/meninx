package cortex

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/config"
)

var (
	// ErrRead indicates a cortex file could not be read from disk.
	ErrRead = errors.New("cortex read error")
	// ErrInvalidUTF8 indicates a cortex document contains invalid UTF-8 bytes.
	ErrInvalidUTF8 = errors.New("invalid UTF-8")
	// ErrInvalidFrontmatter indicates malformed or non-mapping YAML frontmatter.
	ErrInvalidFrontmatter = errors.New("invalid YAML frontmatter")
)

// Error is a typed cortex loading or parsing error.
type Error struct {
	Path string
	Err  error
}

func (e *Error) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("document %q: %v", e.Path, e.Err)
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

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

// Document represents an indexed Markdown file in the cortex.
type Document struct {
	Collection          string
	RelPath             string // Cortex-relative POSIX path
	RelToCollection     string // Collection-relative POSIX path
	RelSlug             string // URL-friendly path slug within collection
	Slug                string // Filename stem or bundle directory name
	BundleDir           string // Cortex-relative POSIX bundle dir (empty unless bundle)
	BundleFiles         []BundleFile
	ModTime             time.Time
	Size                int64
	RawContent          []byte
	HasFrontmatter      bool
	Frontmatter         map[string]any
	FrontmatterErr      error
	Body                string
	BodyLineOffset      int
	Title               string
	Description         string
	Date                string
	Image               string
	HideTOC             bool
	Tags                []string
	TopicTags           []string
	WorkflowTags        []string
	IsDraft             bool
	Headings            []Heading
	Links               []RawLink
	WordCount           int
	Markers             []MarkerMatch
	Entries             []Entry
	EntryIssues         []EntryIssue
	ListSectionCount    int
	EffectiveRules      config.RulesConfig
	MatchesOverride     bool
	IgnoredRules        []string
	InvalidIgnoredRules []string
}

// IgnoresRule reports whether rule is suppressed for this document via config rules.ignore,
// matching overrides, or an opt-in frontmatter ignore_field.
func (d *Document) IgnoresRule(rule string) bool {
	if d == nil {
		return false
	}
	for _, ig := range d.IgnoredRules {
		if ig == "*" || ig == rule {
			return true
		}
	}
	return false
}

// IsOrphanExempt reports whether this document is excluded from orphan tracking
// (via rules.ignore: ["orphans"] / ["*"] or rules.orphans.exempt_tags).
func (d *Document) IsOrphanExempt() bool {
	if d == nil {
		return false
	}
	if d.IgnoresRule("orphans") {
		return true
	}
	for _, tag := range d.Tags {
		for _, pat := range d.EffectiveRules.Orphans.ExemptTags {
			if ok, err := config.MatchGlob(pat, tag); err == nil && ok {
				return true
			}
		}
	}
	return false
}

// Cortex holds the complete in-memory index of all scoped documents and layout issues.
type Cortex struct {
	Config       *config.Config
	Docs         []*Document
	ByRelPath    map[string]*Document
	ByCollection map[string][]*Document
	LayoutIssues []LayoutIssue

	canonRoot string
	tasks     []docTask
}

type docTask struct {
	col         *config.CollectionConfig
	absPath     string
	relPath     string
	relToCol    string
	relSlug     string
	slug        string
	bundleDir   string
	bundleFiles []BundleFile
	confined    bool
}

// Load scans the cortex read-only according to cfg and builds the in-memory Cortex index.
func Load(cfg *config.Config) (*Cortex, error) {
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

	v := &Cortex{
		Config:       cfg,
		ByRelPath:    make(map[string]*Document),
		ByCollection: make(map[string][]*Document),
		canonRoot:    canonRoot,
	}

	for _, colName := range cfg.CollectionOrder {
		col := cfg.Collections[colName]
		if err := v.scanCollection(col); err != nil {
			return nil, err
		}
	}

	if err := v.loadTasksConcurrently(); err != nil {
		return nil, err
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

func (v *Cortex) loadTasksConcurrently() error {
	n := len(v.tasks)
	if n == 0 {
		return nil
	}

	docs := make([]*Document, n)
	errs := make([]error, n)

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > n {
		workers = n
	}

	if workers == 1 || n < 8 {
		for i, t := range v.tasks {
			docs[i], errs[i] = v.loadDocument(t)
		}
	} else {
		jobs := make(chan int, n)
		for i := 0; i < n; i++ {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					docs[idx], errs[idx] = v.loadDocument(v.tasks[idx])
				}
			}()
		}
		wg.Wait()
	}

	v.tasks = nil
	v.Docs = make([]*Document, 0, n)
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			return errs[i]
		}
		if docs[i] != nil {
			v.addDoc(docs[i])
		}
	}
	return nil
}

func (v *Cortex) isConfined(absPath string) (string, bool) {
	canon, _, ok := v.confineRel(absPath)
	return canon, ok
}

func (v *Cortex) isConfinedInScope(absPath string) (string, bool) {
	canon, relSlash, ok := v.confineRel(absPath)
	if !ok {
		return "", false
	}
	if !v.Config.ScopeAdmits(relSlash) {
		return "", false
	}
	return canon, true
}

func (v *Cortex) confineRel(absPath string) (string, string, bool) {
	canon, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", "", false
	}
	canon, err = filepath.Abs(canon)
	if err != nil {
		return "", "", false
	}
	rel, err := filepath.Rel(v.canonRoot, canon)
	if err != nil {
		return "", "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "", false
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == ".git" || strings.HasPrefix(relSlash, ".git/") {
		return "", "", false
	}
	return canon, relSlash, true
}

func (v *Cortex) enqueueTask(t docTask) {
	v.tasks = append(v.tasks, t)
}

func (v *Cortex) scanCollection(col *config.CollectionConfig) error {
	// Always verify required_files if configured.
	for _, req := range col.RequiredFiles {
		reqRel := joinRel(col.Path, req)
		full := filepath.Join(v.Config.CortexRoot, filepath.FromSlash(reqRel))
		canon, ok := v.isConfined(full)
		info, err := os.Stat(canon)
		if !ok || err != nil || info.IsDir() {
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

func (v *Cortex) scanSingleFile(col *config.CollectionConfig) error {
	relPath := col.Path
	if !v.Config.ScopeAdmits(relPath) {
		return nil
	}
	full := filepath.Join(v.Config.CortexRoot, filepath.FromSlash(relPath))
	canon, ok := v.isConfinedInScope(full)
	if !ok {
		v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
			Collection: col.Name,
			Path:       relPath,
			Rule:       "layout",
			Message:    fmt.Sprintf("single_file target %q does not exist or escapes cortex root", relPath),
		})
		return nil
	}
	info, err := os.Stat(canon)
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
	v.enqueueTask(docTask{
		col:      col,
		absPath:  canon,
		relPath:  relPath,
		relToCol: base,
		relSlug:  slug,
		slug:     slug,
		confined: true,
	})
	return nil
}

func (v *Cortex) scanFlat(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.CortexRoot, filepath.FromSlash(col.Path))
	colCanon, ok := v.isConfined(colRoot)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(colCanon)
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
			// Flat collections ignore non-.md files by design.
			continue
		}
		slug := strings.TrimSuffix(name, path.Ext(name))
		v.enqueueTask(docTask{
			col:      col,
			absPath:  filepath.Join(colCanon, name),
			relPath:  relPath,
			relToCol: name,
			relSlug:  slug,
			slug:     slug,
			confined: entry.Type().IsRegular(),
		})
	}
	return nil
}

func (v *Cortex) scanBundle(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.CortexRoot, filepath.FromSlash(col.Path))
	if _, ok := v.isConfined(colRoot); !ok {
		return nil
	}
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
		if _, ok := v.isConfined(bundleAbs); !ok {
			continue
		}
		subEntries, err := os.ReadDir(bundleAbs)
		if err != nil {
			return err
		}

		var indexFull string
		var indexRel string
		var bundleFiles []BundleFile

		for _, sub := range subEntries {
			subName := sub.Name()
			subRel := relPath + "/" + subName
			if sub.IsDir() {
				if err := filepath.WalkDir(filepath.Join(bundleAbs, subName), func(p string, d fs.DirEntry, walkErr error) error {
					if walkErr != nil {
						return walkErr
					}
					if d.IsDir() {
						return nil
					}
					relFromCortex, err := filepath.Rel(v.Config.CortexRoot, p)
					if err != nil {
						return err
					}
					relFromCortex = filepath.ToSlash(relFromCortex)
					if !v.Config.ScopeAdmits(relFromCortex) {
						return nil
					}
					ext := strings.ToLower(path.Ext(d.Name()))
					if slices.Contains(col.ForbiddenExtensions, ext) {
						v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
							Collection: col.Name,
							Path:       relFromCortex,
							Rule:       "forbidden_extensions",
							Message:    fmt.Sprintf("file %q uses forbidden extension %q", d.Name(), ext),
						})
						return nil
					}
					if ext == ".md" {
						if col.AuxMDRe == nil || !col.AuxMDRe.MatchString(d.Name()) {
							v.LayoutIssues = append(v.LayoutIssues, LayoutIssue{
								Collection: col.Name,
								Path:       relFromCortex,
								Rule:       "layout",
								Message:    fmt.Sprintf("unexpected markdown file %q inside bundle %q", d.Name(), name),
							})
						}
						return nil
					}
					canonAsset, ok := v.isConfinedInScope(p)
					if !ok {
						return nil
					}
					fi, err := os.Stat(canonAsset)
					if err != nil || fi.IsDir() {
						return nil
					}
					bundleFiles = append(bundleFiles, BundleFile{
						Name:    d.Name(),
						RelPath: relFromCortex,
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
			canonAsset, ok := v.isConfinedInScope(filepath.Join(bundleAbs, subName))
			if !ok {
				continue
			}
			fi, err := os.Stat(canonAsset)
			if err != nil || fi.IsDir() {
				continue
			}
			bundleFiles = append(bundleFiles, BundleFile{
				Name:    subName,
				RelPath: subRel,
				Ext:     ext,
				Size:    fi.Size(),
			})
		}

		if indexFull == "" {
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
		v.enqueueTask(docTask{
			col:         col,
			absPath:     indexFull,
			relPath:     indexRel,
			relToCol:    name + "/" + indexFile,
			relSlug:     name,
			slug:        name,
			bundleDir:   relPath,
			bundleFiles: bundleFiles,
		})
	}
	return nil
}

func (v *Cortex) scanTree(col *config.CollectionConfig) error {
	colRoot := filepath.Join(v.Config.CortexRoot, filepath.FromSlash(col.Path))
	colCanon, ok := v.isConfined(colRoot)
	if !ok {
		return nil
	}
	if _, err := os.Stat(colCanon); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	childCols := v.Config.ChildCollections(col.Name)

	return filepath.WalkDir(colCanon, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == colCanon {
			return nil
		}
		relToColFS, err := filepath.Rel(colCanon, p)
		if err != nil {
			return err
		}
		relToCol := filepath.ToSlash(relToColFS)
		relPath := joinRel(col.Path, relToCol)
		canonRelFS, err := filepath.Rel(v.canonRoot, p)
		if err != nil {
			return err
		}
		canonRel := filepath.ToSlash(canonRelFS)

		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			for _, child := range childCols {
				if relPath == child.Path {
					return filepath.SkipDir
				}
			}
			if v.Config.Scope.Mode == config.ScopeBlock &&
				(!v.Config.ScopeAdmits(relPath+"/_probe.md") || !v.Config.ScopeAdmits(canonRel+"/_probe.md")) {
				return filepath.SkipDir
			}
			return nil
		}

		if !v.Config.ScopeAdmits(relPath) || !v.Config.ScopeAdmits(canonRel) {
			return nil
		}
		if owner := v.Config.OwnerCollection(relPath); owner == nil || owner.Name != col.Name {
			return nil
		}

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

		slug := strings.TrimSuffix(d.Name(), path.Ext(d.Name()))
		relSlug := strings.TrimSuffix(relToCol, path.Ext(relToCol))
		v.enqueueTask(docTask{
			col:      col,
			absPath:  p,
			relPath:  relPath,
			relToCol: relToCol,
			relSlug:  relSlug,
			slug:     slug,
		})
		return nil
	})
}

func readFileWithStat(absPath string) ([]byte, fs.FileInfo, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	size := info.Size()
	if size <= 0 {
		data, err := io.ReadAll(f)
		return data, info, err
	}
	buf := make([]byte, size+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, info, err
	}
	if n == len(buf) {
		rest, err := io.ReadAll(f)
		if err != nil {
			return nil, info, err
		}
		buf = append(buf, rest...)
		return buf, info, nil
	}
	return buf[:n], info, nil
}

func (v *Cortex) loadDocument(t docTask) (*Document, error) {
	openPath := t.absPath
	if !t.confined {
		canon, ok := v.isConfinedInScope(t.absPath)
		if !ok {
			return nil, nil
		}
		openPath = canon
	}
	if st, err := os.Stat(openPath); err == nil && st.IsDir() {
		return nil, nil
	}
	raw, info, err := readFileWithStat(openPath)
	if err != nil {
		return nil, &Error{Path: t.relPath, Err: fmt.Errorf("%w: %w", ErrRead, err)}
	}
	return parseDocumentBytes(
		v.Config,
		t.col,
		t.relPath,
		t.relToCol,
		t.relSlug,
		t.slug,
		t.bundleDir,
		t.bundleFiles,
		info.ModTime(),
		info.Size(),
		raw,
	)
}

// ReindexDocument re-parses an existing Document from proposed raw bytes purely in memory
// (zero filesystem access), preserving collection, path, and bundle metadata.
func ReindexDocument(cfg *config.Config, orig *Document, newRaw []byte) (*Document, error) {
	if cfg == nil || orig == nil {
		return nil, fmt.Errorf("reindex document: nil config or document")
	}
	col := cfg.Collections[orig.Collection]
	if col == nil {
		return nil, fmt.Errorf("reindex document %q: unknown collection %q", orig.RelPath, orig.Collection)
	}
	return parseDocumentBytes(
		cfg,
		col,
		orig.RelPath,
		orig.RelToCollection,
		orig.RelSlug,
		orig.Slug,
		orig.BundleDir,
		orig.BundleFiles,
		orig.ModTime,
		int64(len(newRaw)),
		newRaw,
	)
}

func parseDocumentBytes(
	cfg *config.Config,
	col *config.CollectionConfig,
	relPath string,
	relToCol string,
	relSlug string,
	slug string,
	bundleDir string,
	bundleFiles []BundleFile,
	modTime time.Time,
	size int64,
	raw []byte,
) (*Document, error) {
	if !utf8.Valid(raw) {
		return nil, &Error{Path: relPath, Err: fmt.Errorf("%w: document contains invalid UTF-8 bytes", ErrInvalidUTF8)}
	}

	effRules := col.EffectiveRules(relToCol)
	fm, body, bodyLineOffset, fmErr := ParseFrontmatter(raw)

	astInfo := ExtractMarkdownAST(body, bodyLineOffset, effRules.Markers.Track, cfg.Tags.InlineHashtags)

	doc := &Document{
		Collection:      col.Name,
		RelPath:         relPath,
		RelToCollection: relToCol,
		RelSlug:         relSlug,
		Slug:            slug,
		BundleDir:       bundleDir,
		BundleFiles:     bundleFiles,
		ModTime:         modTime,
		Size:            size,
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
	if img, ok := CoerceScalar(fm["image"]); ok {
		doc.Image = img
	}
	if tocRaw, ok := fm["toc"]; ok {
		switch tv := tocRaw.(type) {
		case bool:
			doc.HideTOC = !tv
		default:
			if s, ok := CoerceScalar(tv); ok {
				ls := strings.ToLower(strings.TrimSpace(s))
				if ls == "false" || ls == "no" || ls == "0" {
					doc.HideTOC = true
				}
			}
		}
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

	// Draft detection: draft_field (or default "draft") OR configured rules.tags.draft_tags.
	draftField := effRules.Frontmatter.DraftField
	if draftField == "" {
		draftField = "draft"
	}
	if IsTruthyDraft(fm[draftField]) {
		doc.IsDraft = true
	}
	if !doc.IsDraft && len(effRules.Tags.DraftTags) > 0 {
		draftSet := make(map[string]bool, len(effRules.Tags.DraftTags))
		for _, dt := range effRules.Tags.DraftTags {
			draftSet[dt] = true
		}
		for _, tag := range allTags {
			if draftSet[tag] {
				doc.IsDraft = true
				break
			}
		}
	}

	// Ignored rules: collection/override rules.ignore + optional opt-in frontmatter ignore_field.
	ignored := slices.Clone(effRules.Ignore)
	if ignoreField := strings.TrimSpace(effRules.Frontmatter.IgnoreField); ignoreField != "" && fm != nil {
		for _, rawRule := range ExtractYAMLTags(fm[ignoreField]) {
			ruleName := strings.TrimSpace(rawRule)
			if ruleName == "" {
				continue
			}
			if config.IsValidIgnoreRule(ruleName) {
				if !slices.Contains(ignored, ruleName) {
					ignored = append(ignored, ruleName)
				}
			} else if !slices.Contains(doc.InvalidIgnoredRules, ruleName) {
				doc.InvalidIgnoredRules = append(doc.InvalidIgnoredRules, ruleName)
			}
		}
	}
	doc.IgnoredRules = ignored

	// Entries parsing when configured.
	if effRules.Entries.Enabled() {
		period, _ := CoerceScalar(fm["period"])
		if period == "" {
			period = slug
		}
		doc.Entries, doc.EntryIssues = ParseEntries(body, bodyLineOffset, period, col.Name, relPath, effRules.Entries, effRules.Markers.Track, cfg.Tags.InlineHashtags, effRules.Links.IgnorePrefixes)
	}

	return doc, nil
}

func (v *Cortex) addDoc(doc *Document) {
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
