package site

import (
	"fmt"
	"time"

	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/render"
)

// Error is a typed static site build, isolation, collision, or write error.
type Error struct {
	Path string
	Line int
	Err  error
}

func (e *Error) Error() string {
	switch {
	case e.Path != "" && e.Line > 0:
		return fmt.Sprintf("%s:%d: %v", e.Path, e.Line, e.Err)
	case e.Path != "" && e.Line == 0:
		return fmt.Sprintf("%s: %v", e.Path, e.Err)
	default:
		return e.Err.Error()
	}
}

func (e *Error) Unwrap() error {
	return e.Err
}

// Options configures a single in-memory static site build.
type Options struct {
	IncludeDrafts    bool
	BaseURL          string // Optional override of cfg.Build.BaseURL (validated origin-only)
	DisableAnalytics bool   // Suppress external analytics beacons (e.g., offline `serve --site`)
}

// BuildStats captures deterministic build metrics for CLI text and --json reporting.
type BuildStats struct {
	BaseURL           string `json:"base_url"`
	Posts             int    `json:"posts"`
	Pages             int    `json:"pages"`
	Tags              int    `json:"tags"`
	Assets            int    `json:"assets"`
	FilesWritten      int    `json:"files_written"`
	HasMath           bool   `json:"has_math"`
	HasMermaid        bool   `json:"has_mermaid"`
	DraftsIncluded    bool   `json:"drafts_included"`
	AnalyticsDisabled bool   `json:"analytics_disabled"`
}

// Artifact holds the complete deterministic in-memory output of a static site build.
// Keys in Files are clean cortex/output-relative POSIX paths (e.g. "index.html", "log/foo/index.html").
type Artifact struct {
	Files map[string][]byte
	Stats BuildStats
}

type builtTagRef struct {
	Label string
	Slug  string
	URL   string
}

type builtPost struct {
	Doc        *cortex.Document
	URL        string // Root-relative public URL ending with "/" (e.g. "/log/slug/")
	OutFile    string // Output-relative path (e.g. "log/slug/index.html")
	OutDir     string // Output-relative directory (e.g. "log/slug")
	ParsedDate time.Time
	HasDate    bool
	LastMod    string // YYYY-MM-DD when HasDate is true
	Tags       []builtTagRef
	ThumbURL   string
	OGImage    string
	Rendered   render.Result
	Prev       *builtPost // Older post in merged chronological feed
	Next       *builtPost // Newer post in merged chronological feed
}

type builtPage struct {
	Doc        *cortex.Document
	URL        string // Normalized public URL (trailing "/" or ".html")
	OutFile    string // Output-relative path (e.g. "about/index.html" or "about.html")
	OutDir     string // Output-relative dir (e.g. "about" or ".")
	Nav        string
	ParsedDate time.Time
	HasDate    bool
	LastMod    string
	OGImage    string
	Rendered   render.Result
}

type tagArchive struct {
	Label   string
	Slug    string
	URL     string // "/tags/<slug>/"
	Posts   []*builtPost
	LastMod string // Latest post YYYY-MM-DD, if any
}

type siteAssets struct {
	StylesheetURLs []string // Root-relative URLs with ?v=<hash8>
	BareMode       bool
	ThemeInitURL   string
	SiteJSURL      string
	KaTeXCSSURL    string
	KaTeXJSURL     string
	KaTeXAutoURL   string
	MermaidJSURL   string
}

type sitePlan struct {
	Title            string
	Description      string
	Author           string
	Language         string
	BaseURL          string
	Image            string
	Favicon          string
	Logo             string
	Footer           string
	CFBeaconToken    string
	CFBeaconEndpoint string
	PageSize         int
	HasMath          bool
	HasMermaid       bool
	Posts            []*builtPost
	Pages            []*builtPage
	Tags             []*tagArchive
	Assets           siteAssets
}
