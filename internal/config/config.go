package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	// ErrRead indicates a configuration file could not be read from disk.
	ErrRead = errors.New("config read error")
	// ErrInvalidUTF8 indicates configuration bytes are not valid UTF-8.
	ErrInvalidUTF8 = errors.New("invalid UTF-8")
	// ErrInvalidYAML indicates malformed or non-mapping YAML configuration.
	ErrInvalidYAML = errors.New("invalid YAML")
	// ErrInvalidSchema indicates semantic or schema validation failure.
	ErrInvalidSchema = errors.New("invalid config schema")
)

// Error is a typed configuration loading, parsing, or validation error.
type Error struct {
	Path string
	Err  error
}

func (e *Error) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("config %q: %v", e.Path, e.Err)
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

// Source identifies which precedence tier produced the active configuration.
type Source string

const (
	SourceFlag     Source = "flag"
	SourceEnv      Source = "env"
	SourceRepo     Source = "repo"
	SourceXDG      Source = "xdg"
	SourceDefaults Source = "defaults"
)

// ScopeMode controls how scope.patterns admit files.
type ScopeMode string

const (
	ScopeAllow ScopeMode = "allow"
	ScopeBlock ScopeMode = "block"
)

// LayoutType defines a collection's directory structure.
type LayoutType string

const (
	LayoutFlat       LayoutType = "flat"
	LayoutBundle     LayoutType = "bundle"
	LayoutTree       LayoutType = "tree"
	LayoutSingleFile LayoutType = "single_file"
)

const (
	DefaultPort          = 1313
	DefaultTagDelimiter  = ":"
	DefaultIndexFile     = "index.md"
	DefaultCollectionKey = "default"
	DefaultBuildOutDir   = ".cache/site"
	DefaultBuildLanguage = "en"
	DefaultBuildPageSize = 15
)

// DefaultBlockPatterns are used in zero-config mode.
var DefaultBlockPatterns = []string{
	".git/**",
	".config/**",
	".cache/**",
	"node_modules/**",
	".*/**",
	"**/.*/**",
}

// LoadOptions configures 5-tier config discovery.
type LoadOptions struct {
	StartDir   string
	ConfigPath string
	Env        func(string) string
}

// Config is the top-level typed Meninx configuration.
type Config struct {
	Version     int                          `yaml:"version"`
	Scope       ScopeConfig                  `yaml:"scope"`
	Tags        TagsConfig                   `yaml:"tags"`
	Serve       ServeConfig                  `yaml:"serve"`
	Build       *BuildConfig                 `yaml:"build"`
	Collections map[string]*CollectionConfig `yaml:"collections"`

	// Runtime metadata (not serialized from YAML).
	Source          Source   `yaml:"-"`
	ConfigPath      string   `yaml:"-"`
	CortexRoot      string   `yaml:"-"`
	CollectionOrder []string `yaml:"-"`

	// Ownership order: single_file first, then longest path descending.
	ownershipOrder []*CollectionConfig
}

type ScopeConfig struct {
	Mode     ScopeMode `yaml:"mode" json:"mode"`
	Patterns []string  `yaml:"patterns" json:"patterns"`
}

type TagsConfig struct {
	Delimiter      string `yaml:"delimiter" json:"delimiter"`
	InlineHashtags bool   `yaml:"inline_hashtags" json:"inline_hashtags"`
}

type ServeConfig struct {
	Title           string    `yaml:"title"`
	Logo            string    `yaml:"logo"`
	Port            int       `yaml:"port"`
	Stylesheets     *[]string `yaml:"stylesheets"`
	AllowUnsafeHTML bool      `yaml:"allow_unsafe_html"`
	HomeCollections []string  `yaml:"home_collections"`
}

// UsesDefaultTheme reports true only when serve.stylesheets was omitted.
func (s ServeConfig) UsesDefaultTheme() bool {
	return s.Stylesheets == nil
}

// StylesheetPaths returns configured user stylesheets (nil if default theme is active,
// non-nil empty slice if explicitly set to [] for bare HTML).
func (s ServeConfig) StylesheetPaths() []string {
	if s.Stylesheets == nil {
		return nil
	}
	out := make([]string, len(*s.Stylesheets))
	copy(out, *s.Stylesheets)
	return out
}

// BuildConfig configures strictly opt-in static site publishing (`meninx build` / `serve --site`).
type BuildConfig struct {
	Collections []string              `yaml:"collections" json:"collections"`
	BaseURL     string                `yaml:"base_url" json:"base_url"`
	OutDir      string                `yaml:"out_dir" json:"out_dir"`
	Title       string                `yaml:"title" json:"title,omitempty"`
	Description string                `yaml:"description" json:"description,omitempty"`
	Author      string                `yaml:"author" json:"author,omitempty"`
	Language    string                `yaml:"language" json:"language"`
	Image       string                `yaml:"image" json:"image,omitempty"`
	Favicon     string                `yaml:"favicon" json:"favicon,omitempty"`
	Logo        string                `yaml:"logo" json:"logo,omitempty"`
	Footer      string                `yaml:"footer" json:"footer,omitempty"`
	PageSize    *int                  `yaml:"page_size" json:"page_size"`
	Stylesheets *[]string             `yaml:"stylesheets" json:"stylesheets,omitempty"`
	StaticDir   string                `yaml:"static_dir" json:"static_dir,omitempty"`
	Pages       []BuildPageConfig     `yaml:"pages" json:"pages,omitempty"`
	Links       []BuildNavLink        `yaml:"links" json:"links,omitempty"`
	Analytics   *BuildAnalyticsConfig `yaml:"analytics" json:"analytics,omitempty"`
}

// BuildAnalyticsConfig configures optional privacy-preserving web analytics providers
// emitted on non-404 pages during `meninx build` (suppressed in offline `serve --site`).
type BuildAnalyticsConfig struct {
	Cloudflare *CloudflareAnalyticsConfig `yaml:"cloudflare" json:"cloudflare,omitempty"`
}

// CloudflareAnalyticsConfig configures Cloudflare Web Analytics manual beacon injection.
type CloudflareAnalyticsConfig struct {
	Token    string `yaml:"token" json:"token"`
	Endpoint string `yaml:"endpoint" json:"endpoint,omitempty"`
}

var (
	reCFBeaconToken        = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
	reCFBeaconRelativePath = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{1,128}$`)
)

// CloudflareBeaconToken returns the validated Cloudflare Web Analytics beacon token, or "".
func (b *BuildConfig) CloudflareBeaconToken() string {
	if b == nil || b.Analytics == nil || b.Analytics.Cloudflare == nil {
		return ""
	}
	return b.Analytics.Cloudflare.Token
}

// CloudflareBeaconEndpoint returns the optional validated Cloudflare RUM send endpoint, or "".
func (b *BuildConfig) CloudflareBeaconEndpoint() string {
	if b == nil || b.Analytics == nil || b.Analytics.Cloudflare == nil {
		return ""
	}
	return b.Analytics.Cloudflare.Endpoint
}

func validateCFBeaconEndpoint(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return "", fmt.Errorf("build.analytics.cloudflare.endpoint must not contain control characters")
		}
		if unicode.IsSpace(r) {
			return "", fmt.Errorf("build.analytics.cloudflare.endpoint contains disallowed whitespace")
		}
	}
	if strings.ContainsAny(trimmed, "'\"\\<>") {
		return "", fmt.Errorf("build.analytics.cloudflare.endpoint contains disallowed characters")
	}
	if strings.HasPrefix(trimmed, "/") {
		if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "..") || !reCFBeaconRelativePath.MatchString(trimmed) {
			return "", fmt.Errorf("build.analytics.cloudflare.endpoint %q must be a clean root-relative path (e.g. /cdn-cgi/rum) or https:// URL", raw)
		}
		return trimmed, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || strings.ToLower(u.Scheme) != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("build.analytics.cloudflare.endpoint %q must be a clean root-relative path (e.g. /cdn-cgi/rum) or https:// URL", raw)
	}
	if err := validateHostPort(u.Host); err != nil {
		return "", fmt.Errorf("build.analytics.cloudflare.endpoint %q has invalid port: %w", raw, err)
	}
	return trimmed, nil
}

func validateHostPort(host string) error {
	hasPort := false
	if strings.HasPrefix(host, "[") {
		idx := strings.LastIndexByte(host, ']')
		if idx == -1 {
			return fmt.Errorf("malformed IPv6 host %q", host)
		}
		if idx+1 < len(host) {
			if host[idx+1] != ':' {
				return fmt.Errorf("malformed IPv6 host %q", host)
			}
			hasPort = true
		}
	} else if strings.Contains(host, ":") {
		hasPort = true
	}
	if !hasPort {
		return nil
	}
	_, portStr, err := net.SplitHostPort(host)
	if err != nil || portStr == "" {
		return fmt.Errorf("empty or malformed port")
	}
	for _, r := range portStr {
		if r < '0' || r > '9' {
			return fmt.Errorf("non-numeric port %q", portStr)
		}
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("port %q out of range (1-65535)", portStr)
	}
	return nil
}

// BuildPageConfig maps a document from an existing collection to a standalone public URL.
type BuildPageConfig struct {
	Collection string `yaml:"collection" json:"collection"`
	Slug       string `yaml:"slug" json:"slug,omitempty"`
	URL        string `yaml:"url" json:"url"`
	Nav        string `yaml:"nav" json:"nav,omitempty"`
}

// BuildNavLink represents an external navigation link rendered in the site header.
type BuildNavLink struct {
	Label string `yaml:"label" json:"label"`
	URL   string `yaml:"url" json:"url"`
}

// UsesDefaultTheme reports true only when build.stylesheets was omitted.
func (b *BuildConfig) UsesDefaultTheme() bool {
	return b == nil || b.Stylesheets == nil
}

// StylesheetPaths returns configured user stylesheets (nil if default theme is active,
// non-nil empty slice if explicitly set to [] for bare HTML).
func (b *BuildConfig) StylesheetPaths() []string {
	if b == nil || b.Stylesheets == nil {
		return nil
	}
	out := make([]string, len(*b.Stylesheets))
	copy(out, *b.Stylesheets)
	return out
}

// EffectivePageSize returns the configured feed page size (defaulting to DefaultBuildPageSize).
func (b *BuildConfig) EffectivePageSize() int {
	if b == nil || b.PageSize == nil {
		return DefaultBuildPageSize
	}
	return *b.PageSize
}

// ValidateBaseURL validates an origin-only http:// or https:// base URL (no subpath, query,
// fragment, or userinfo) and normalizes it with a lowercase scheme and trailing slash.
func ValidateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("base_url is required")
	}
	if strings.ContainsRune(trimmed, 0) || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("invalid base_url %q: contains whitespace or NUL", raw)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid base_url %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("invalid base_url %q: scheme must be http or https", raw)
	}
	if u.User != nil {
		return "", fmt.Errorf("invalid base_url %q: userinfo is not allowed", raw)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("invalid base_url %q: host is required", raw)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("invalid base_url %q: must be origin-only (non-root path %q is not supported)", raw, u.Path)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return "", fmt.Errorf("invalid base_url %q: query strings and fragments are not allowed", raw)
	}
	return scheme + "://" + u.Host + "/", nil
}

type CollectionConfig struct {
	Name                    string           `yaml:"-"`
	Path                    string           `yaml:"path"`
	Layout                  LayoutType       `yaml:"layout"`
	MaxDepth                int              `yaml:"max_depth"`
	IndexFile               string           `yaml:"index_file"`
	URLPrefix               string           `yaml:"url_prefix"`
	AllowAuxiliaryMDPattern string           `yaml:"allow_auxiliary_md_pattern"`
	ForbiddenExtensions     []string         `yaml:"forbidden_extensions"`
	Template                string           `yaml:"template"`
	DefaultSlug             string           `yaml:"default_slug"`
	StrictOverrides         bool             `yaml:"strict_overrides"`
	RequiredFiles           []string         `yaml:"required_files"`
	AllowUnsafeHTML         *bool            `yaml:"allow_unsafe_html"`
	CountListSection        string           `yaml:"count_list_section"`
	Rules                   RulesConfig      `yaml:"rules"`
	Overrides               []OverrideConfig `yaml:"overrides"`

	AuxMDRe *regexp.Regexp `yaml:"-"`
}

type OverrideConfig struct {
	Match    string      `yaml:"match" json:"match"`
	Template string      `yaml:"template" json:"template,omitempty"`
	Rules    RulesConfig `yaml:"rules" json:"rules"`
}

// KnownRuleNames lists the closed catalog of suppressible rule IDs.
var KnownRuleNames = []string{
	"assets",
	"entries",
	"forbidden_extensions",
	"frontmatter",
	"headings",
	"layout",
	"links",
	"orphans",
	"required_files",
	"slug",
	"strict_overrides",
	"tags",
	"word_count",
}

// IsValidIgnoreRule reports whether name is a recognized rule ID or "*" (suppress all rules).
func IsValidIgnoreRule(name string) bool {
	return name == "*" || slices.Contains(KnownRuleNames, name)
}

type RulesConfig struct {
	Ignore      []string         `yaml:"ignore" json:"ignore,omitempty"`
	Slug        SlugRules        `yaml:"slug" json:"slug"`
	Frontmatter FrontmatterRules `yaml:"frontmatter" json:"frontmatter"`
	Tags        TagRules         `yaml:"tags" json:"tags"`
	WordCount   WordCountRules   `yaml:"word_count" json:"word_count"`
	Headings    HeadingRules     `yaml:"headings" json:"headings"`
	Entries     EntryRules       `yaml:"entries" json:"entries"`
	Links       LinkRules        `yaml:"links" json:"links"`
	Assets      AssetRules       `yaml:"assets" json:"assets"`
	Orphans     OrphanRules      `yaml:"orphans" json:"orphans"`
	Markers     MarkerRules      `yaml:"markers" json:"markers"`
}

// Ignores reports whether rule is suppressed by RulesConfig.Ignore (exact match or "*").
func (r RulesConfig) Ignores(rule string) bool {
	for _, ig := range r.Ignore {
		if ig == "*" || ig == rule {
			return true
		}
	}
	return false
}

type SlugRules struct {
	Pattern   string `yaml:"pattern" json:"pattern,omitempty"`
	MaxLength *int   `yaml:"max_length" json:"max_length,omitempty"`
}

type FrontmatterRules struct {
	Required        []string          `yaml:"required" json:"required,omitempty"`
	MaxLength       map[string]int    `yaml:"max_length" json:"max_length,omitempty"`
	Equals          map[string]string `yaml:"equals" json:"equals,omitempty"`
	MatchSlug       string            `yaml:"match_slug" json:"match_slug,omitempty"`
	MatchSlugGroups map[string]int    `yaml:"match_slug_groups" json:"match_slug_groups,omitempty"`
	DraftField      string            `yaml:"draft_field" json:"draft_field,omitempty"`
	IgnoreField     string            `yaml:"ignore_field" json:"ignore_field,omitempty"`
}

type TagRules struct {
	Pattern       string   `yaml:"pattern" json:"pattern,omitempty"`
	AllowedValues []string `yaml:"allowed_values" json:"allowed_values,omitempty"`
	WorkflowTags  []string `yaml:"workflow_tags" json:"workflow_tags,omitempty"`
	DraftTags     []string `yaml:"draft_tags" json:"draft_tags,omitempty"`
	Min           *int     `yaml:"min" json:"min,omitempty"`
	Max           *int     `yaml:"max" json:"max,omitempty"`
}

type WordCountRules struct {
	Min             *int     `yaml:"min" json:"min,omitempty"`
	Max             *int     `yaml:"max" json:"max,omitempty"`
	TargetMax       *int     `yaml:"target_max" json:"target_max,omitempty"`
	ExcludeSections []string `yaml:"exclude_sections" json:"exclude_sections,omitempty"`
}

type HeadingRules struct {
	Required          []string `yaml:"required" json:"required,omitempty"`
	RequiredPatterns  []string `yaml:"required_patterns" json:"required_patterns,omitempty"`
	Forbidden         []string `yaml:"forbidden" json:"forbidden,omitempty"`
	ForbiddenPatterns []string `yaml:"forbidden_patterns" json:"forbidden_patterns,omitempty"`
}

type EntryRules struct {
	HeadingPattern       string `yaml:"heading_pattern" json:"heading_pattern,omitempty"`
	DateGroup            *int   `yaml:"date_group" json:"date_group,omitempty"`
	TitleGroup           *int   `yaml:"title_group" json:"title_group,omitempty"`
	ValidateCalendarDate *bool  `yaml:"validate_calendar_date" json:"validate_calendar_date,omitempty"`
	RequirePeriodMatch   *bool  `yaml:"require_period_match" json:"require_period_match,omitempty"`
	Order                string `yaml:"order" json:"order,omitempty"`
	SubheadingsMinLevel  *int   `yaml:"subheadings_min_level" json:"subheadings_min_level,omitempty"`
	InlineTagsPrefix     string `yaml:"inline_tags_prefix" json:"inline_tags_prefix,omitempty"`
}

func (e EntryRules) Enabled() bool {
	return e.HeadingPattern != ""
}

type LinkRules struct {
	Style                string   `yaml:"style" json:"style,omitempty"`
	AllowParentTraversal *bool    `yaml:"allow_parent_traversal" json:"allow_parent_traversal,omitempty"`
	AllowSelf            *bool    `yaml:"allow_self" json:"allow_self,omitempty"`
	RequireMDTarget      *bool    `yaml:"require_md_target" json:"require_md_target,omitempty"`
	AllowedTargets       []string `yaml:"allowed_targets" json:"allowed_targets,omitempty"`
	IgnorePrefixes       []string `yaml:"ignore_prefixes" json:"ignore_prefixes,omitempty"`
}

type AssetRules struct {
	MatchExtensions   []string `yaml:"match_extensions" json:"match_extensions,omitempty"`
	Required          []string `yaml:"required" json:"required,omitempty"`
	AllowedExtensions []string `yaml:"allowed_extensions" json:"allowed_extensions,omitempty"`
	MaxBytes          *int64   `yaml:"max_bytes" json:"max_bytes,omitempty"`
	MaxNameLength     *int     `yaml:"max_name_length" json:"max_name_length,omitempty"`
	DraftSkip         []string `yaml:"draft_skip" json:"draft_skip,omitempty"`
}

func (a AssetRules) Enabled() bool {
	return len(a.MatchExtensions) > 0 || len(a.Required) > 0 ||
		len(a.AllowedExtensions) > 0 || a.MaxBytes != nil || a.MaxNameLength != nil
}

type OrphanRules struct {
	Warn       *bool    `yaml:"warn" json:"warn,omitempty"`
	ExemptTags []string `yaml:"exempt_tags" json:"exempt_tags,omitempty"`
}

type MarkerRules struct {
	Track []string `yaml:"track" json:"track,omitempty"`
}

// Load resolves configuration via strict 5-tier first-match precedence.
func Load(opts LoadOptions) (*Config, error) {
	env := opts.Env
	if env == nil {
		env = os.Getenv
	}
	startDir := opts.StartDir
	if startDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("resolve working directory: %w", err)
		}
		startDir = wd
	}
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return nil, fmt.Errorf("resolve start directory %q: %w", startDir, err)
	}

	// Tier 1: CLI --config flag.
	if opts.ConfigPath != "" {
		cfg, err := loadFile(opts.ConfigPath, absStart)
		if err != nil {
			return nil, err
		}
		cfg.Source = SourceFlag
		return cfg, nil
	}

	// Tier 2: $MENINX_CONFIG environment variable.
	if envPath := strings.TrimSpace(env("MENINX_CONFIG")); envPath != "" {
		cfg, err := loadFile(envPath, absStart)
		if err != nil {
			return nil, err
		}
		cfg.Source = SourceEnv
		return cfg, nil
	}

	// Tier 3: Repo-local config (walking up to nearest .git root inclusive).
	if repoCfgPath, repoRoot, found := discoverRepoConfig(absStart); found {
		cfg, err := loadFile(repoCfgPath, repoRoot)
		if err != nil {
			return nil, err
		}
		cfg.Source = SourceRepo
		return cfg, nil
	}

	// Tier 4: User-global XDG config.
	if xdgPath := resolveXDGConfigPath(env); xdgPath != "" {
		if fileExists(xdgPath) {
			cfg, err := loadFile(xdgPath, absStart)
			if err != nil {
				return nil, err
			}
			cfg.Source = SourceXDG
			return cfg, nil
		}
	}

	// Tier 5: Zero-config defaults.
	cfg := DefaultConfig(absStart)
	cfg.Source = SourceDefaults
	return cfg, nil
}

// DefaultConfig returns the built-in zero-config fallback configuration.
func DefaultConfig(cortexRoot string) *Config {
	patterns := make([]string, len(DefaultBlockPatterns))
	copy(patterns, DefaultBlockPatterns)
	cfg := &Config{
		Version: 1,
		Scope: ScopeConfig{
			Mode:     ScopeBlock,
			Patterns: patterns,
		},
		Tags: TagsConfig{
			Delimiter:      DefaultTagDelimiter,
			InlineHashtags: false,
		},
		Serve: ServeConfig{
			Port:            DefaultPort,
			Stylesheets:     nil, // Omitted -> embedded light/dark default theme
			AllowUnsafeHTML: false,
		},
		Collections: map[string]*CollectionConfig{
			DefaultCollectionKey: {
				Name:   DefaultCollectionKey,
				Path:   ".",
				Layout: LayoutTree,
			},
		},
		Source:          SourceDefaults,
		CortexRoot:      cortexRoot,
		CollectionOrder: []string{DefaultCollectionKey},
	}
	_ = cfg.finalizeAndValidate()
	return cfg
}

func loadFile(cfgPath, cortexRoot string) (*Config, error) {
	absCfg, err := filepath.Abs(cfgPath)
	if err != nil {
		return nil, &Error{Path: cfgPath, Err: fmt.Errorf("%w: resolve path: %w", ErrRead, err)}
	}
	data, err := os.ReadFile(absCfg)
	if err != nil {
		return nil, &Error{Path: absCfg, Err: fmt.Errorf("%w: %w", ErrRead, err)}
	}
	cfg, err := Parse(data, cortexRoot)
	if err != nil {
		var cfgErr *Error
		if errors.As(err, &cfgErr) {
			cfgErr.Path = absCfg
			return nil, cfgErr
		}
		return nil, &Error{Path: absCfg, Err: err}
	}
	cfg.ConfigPath = absCfg
	return cfg, nil
}

// Parse decodes and validates YAML configuration bytes.
func Parse(data []byte, cortexRoot string) (*Config, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Err: fmt.Errorf("%w: configuration contains invalid UTF-8 bytes", ErrInvalidUTF8)}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, &Error{Err: fmt.Errorf("%w: %w", ErrInvalidYAML, err)}
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil, &Error{Err: fmt.Errorf("%w: configuration root must be a YAML mapping", ErrInvalidYAML)}
	}
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &Error{Err: fmt.Errorf("%w: configuration document is empty", ErrInvalidYAML)}
		}
		return nil, &Error{Err: fmt.Errorf("%w: %w", ErrInvalidYAML, err)}
	}
	cfg.CortexRoot = cortexRoot
	cfg.CollectionOrder = extractCollectionOrderFromNode(&root)
	if err := cfg.finalizeAndValidate(); err != nil {
		return nil, &Error{Err: fmt.Errorf("%w: %w", ErrInvalidSchema, err)}
	}
	return &cfg, nil
}

func extractCollectionOrderFromNode(root *yaml.Node) []string {
	if root == nil || len(root.Content) == 0 {
		return nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "collections" && doc.Content[i+1].Kind == yaml.MappingNode {
			colMap := doc.Content[i+1]
			order := make([]string, 0, len(colMap.Content)/2)
			for j := 0; j+1 < len(colMap.Content); j += 2 {
				order = append(order, colMap.Content[j].Value)
			}
			return order
		}
	}
	return nil
}

func discoverRepoConfig(startDir string) (cfgPath, root string, found bool) {
	gitRoot := findGitRoot(startDir)
	candidates := []string{
		filepath.Join(".config", "meninx", "config.yaml"),
		".meninx.yaml",
		"meninx.yaml",
	}

	dir := startDir
	for {
		for _, rel := range candidates {
			p := filepath.Join(dir, rel)
			if fileExists(p) {
				return p, dir, true
			}
		}
		if gitRoot == "" || dir == gitRoot {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", false
}

func findGitRoot(startDir string) string {
	dir := startDir
	for {
		gitPath := filepath.Join(dir, ".git")
		if _, err := os.Stat(gitPath); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func resolveXDGConfigPath(env func(string) string) string {
	if xdg := strings.TrimSpace(env("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "meninx", "config.yaml")
	}
	if home := strings.TrimSpace(env("HOME")); home != "" {
		return filepath.Join(home, ".config", "meninx", "config.yaml")
	}
	return ""
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func (c *Config) finalizeAndValidate() error {
	if c.Version == 0 {
		c.Version = 1
	}
	if c.Version != 1 {
		return fmt.Errorf("unsupported config version %d (only version 1 is supported)", c.Version)
	}

	if c.Scope.Mode == "" {
		c.Scope.Mode = ScopeBlock
	}
	if c.Scope.Mode != ScopeAllow && c.Scope.Mode != ScopeBlock {
		return fmt.Errorf("invalid scope.mode %q: must be %q or %q", c.Scope.Mode, ScopeAllow, ScopeBlock)
	}
	for _, pat := range c.Scope.Patterns {
		if _, err := MatchGlob(pat, "probe.md"); err != nil {
			return fmt.Errorf("invalid scope pattern %q: %w", pat, err)
		}
	}

	if c.Tags.Delimiter == "" {
		c.Tags.Delimiter = DefaultTagDelimiter
	}
	c.Serve.Title = strings.TrimSpace(c.Serve.Title)
	if strings.TrimSpace(c.Serve.Logo) != "" {
		norm, err := validateCortexRelPath("serve.logo", c.Serve.Logo, false)
		if err != nil {
			return err
		}
		if slices.Contains(strings.Split(norm, "/"), ".git") {
			return fmt.Errorf("serve.logo path %q cannot reference .git", c.Serve.Logo)
		}
		switch strings.ToLower(path.Ext(norm)) {
		case ".svg", ".webp", ".png":
		default:
			return fmt.Errorf("serve.logo path %q must have .svg, .webp, or .png extension", c.Serve.Logo)
		}
		c.Serve.Logo = norm
	} else {
		c.Serve.Logo = ""
	}
	if c.Serve.Port == 0 {
		c.Serve.Port = DefaultPort
	}
	if c.Serve.Port < 1 || c.Serve.Port > 65535 {
		return fmt.Errorf("invalid serve.port %d: must be between 1 and 65535", c.Serve.Port)
	}
	if c.Serve.Stylesheets != nil {
		cleaned := make([]string, 0, len(*c.Serve.Stylesheets))
		for _, s := range *c.Serve.Stylesheets {
			norm, err := validateCortexRelPath("serve.stylesheets", s, false)
			if err != nil {
				return err
			}
			if norm == ".git" || strings.HasPrefix(norm, ".git/") {
				return fmt.Errorf("serve.stylesheets path %q cannot reference .git", s)
			}
			if !strings.EqualFold(path.Ext(norm), ".css") {
				return fmt.Errorf("serve.stylesheets path %q must have .css extension", s)
			}
			cleaned = append(cleaned, norm)
		}
		c.Serve.Stylesheets = &cleaned
	}

	if len(c.Collections) == 0 {
		c.Collections = map[string]*CollectionConfig{
			DefaultCollectionKey: {
				Name:   DefaultCollectionKey,
				Path:   ".",
				Layout: LayoutTree,
			},
		}
	}

	// Ensure deterministic CollectionOrder covering all keys.
	seenOrder := make(map[string]bool, len(c.Collections))
	validOrder := make([]string, 0, len(c.Collections))
	for _, name := range c.CollectionOrder {
		if _, ok := c.Collections[name]; ok && !seenOrder[name] {
			seenOrder[name] = true
			validOrder = append(validOrder, name)
		}
	}
	var remaining []string
	for name := range c.Collections {
		if !seenOrder[name] {
			remaining = append(remaining, name)
		}
	}
	sort.Strings(remaining)
	c.CollectionOrder = append(validOrder, remaining...)

	for _, name := range c.CollectionOrder {
		col := c.Collections[name]
		if col == nil {
			return fmt.Errorf("collection %q is empty", name)
		}
		col.Name = name
		if col.Path == "" {
			col.Path = "."
		}
		normColPath, err := validateCortexRelPath(fmt.Sprintf("collection %q path", name), col.Path, true)
		if err != nil {
			return err
		}
		col.Path = normColPath
		if col.Layout == "" {
			col.Layout = LayoutTree
		}
		switch col.Layout {
		case LayoutFlat, LayoutBundle, LayoutTree, LayoutSingleFile:
		default:
			return fmt.Errorf("collection %q has invalid layout %q", name, col.Layout)
		}
		if col.Layout == LayoutBundle {
			if col.IndexFile == "" {
				col.IndexFile = DefaultIndexFile
			}
			if col.IndexFile == "." || col.IndexFile == ".." || strings.ContainsAny(col.IndexFile, `/\`) || path.Base(col.IndexFile) != col.IndexFile {
				return fmt.Errorf("collection %q invalid index_file %q: must be a single filename", name, col.IndexFile)
			}
		}
		for i, req := range col.RequiredFiles {
			normReq, err := validateCortexRelPath(fmt.Sprintf("collection %q required_files[%d]", name, i), req, false)
			if err != nil {
				return err
			}
			col.RequiredFiles[i] = normReq
		}
		if col.Template != "" {
			normTpl, err := validateCortexRelPath(fmt.Sprintf("collection %q template", name), col.Template, false)
			if err != nil {
				return err
			}
			col.Template = normTpl
		}
		if col.URLPrefix != "" {
			normPref, err := validateCollectionURLPrefix(name, col.URLPrefix)
			if err != nil {
				return err
			}
			col.URLPrefix = normPref
		}
		if col.AllowAuxiliaryMDPattern != "" {
			re, err := regexp.Compile(col.AllowAuxiliaryMDPattern)
			if err != nil {
				return fmt.Errorf("collection %q invalid allow_auxiliary_md_pattern: %w", name, err)
			}
			col.AuxMDRe = re
		}
		for i, ext := range col.ForbiddenExtensions {
			ext = strings.ToLower(strings.TrimSpace(ext))
			if ext != "" && !strings.HasPrefix(ext, ".") {
				ext = "." + ext
			}
			col.ForbiddenExtensions[i] = ext
		}
		if err := validateRules(name, col.Rules); err != nil {
			return err
		}
		for i := range col.Overrides {
			ov := &col.Overrides[i]
			if ov.Match == "" {
				return fmt.Errorf("collection %q override[%d] missing match glob", name, i)
			}
			if _, err := MatchGlob(ov.Match, "probe.md"); err != nil {
				return fmt.Errorf("collection %q override[%d] invalid match glob %q: %w", name, i, ov.Match, err)
			}
			if ov.Template != "" {
				normTpl, err := validateCortexRelPath(fmt.Sprintf("collection %q override[%d] template", name, i), ov.Template, false)
				if err != nil {
					return err
				}
				ov.Template = normTpl
			}
			if err := validateRules(fmt.Sprintf("%s.override[%d]", name, i), ov.Rules); err != nil {
				return err
			}
		}

		// Fail fast if scope.mode == allow and a declared collection falls outside scope.patterns.
		if c.Scope.Mode == ScopeAllow {
			if !c.collectionCoveredByAllowScope(col) {
				return fmt.Errorf("collection %q (path %q) falls outside scope.patterns in allow mode", name, col.Path)
			}
		}
	}

	if len(c.Serve.HomeCollections) > 0 {
		dedup := make([]string, 0, len(c.Serve.HomeCollections))
		for _, hc := range c.Serve.HomeCollections {
			hc = strings.TrimSpace(hc)
			if hc == "" {
				return fmt.Errorf("serve.home_collections cannot contain empty collection name")
			}
			if _, ok := c.Collections[hc]; !ok {
				return fmt.Errorf("serve.home_collections references unknown collection %q", hc)
			}
			if !slices.Contains(dedup, hc) {
				dedup = append(dedup, hc)
			}
		}
		c.Serve.HomeCollections = dedup
	}

	if c.Build != nil {
		if err := c.validateBuild(); err != nil {
			return err
		}
	}

	c.buildOwnershipOrder()
	return nil
}

func (c *Config) validateBuild() error {
	b := c.Build
	if len(b.Collections) == 0 {
		return fmt.Errorf("build.collections is required and must list at least one collection")
	}

	pubCols := make(map[string]bool, len(b.Collections))
	cleanedCols := make([]string, 0, len(b.Collections))
	for _, rawName := range b.Collections {
		name := strings.TrimSpace(rawName)
		if name == "" {
			return fmt.Errorf("build.collections cannot contain an empty collection name")
		}
		if pubCols[name] {
			return fmt.Errorf("build.collections contains duplicate collection %q", name)
		}
		col, ok := c.Collections[name]
		if !ok {
			return fmt.Errorf("build.collections references unknown collection %q", name)
		}
		if col.Layout == LayoutSingleFile {
			return fmt.Errorf("build.collections cannot include single_file collection %q (use build.pages instead)", name)
		}
		pubCols[name] = true
		cleanedCols = append(cleanedCols, name)
	}
	b.Collections = cleanedCols

	normBase, err := ValidateBaseURL(b.BaseURL)
	if err != nil {
		return fmt.Errorf("build.%w", err)
	}
	b.BaseURL = normBase

	if strings.TrimSpace(b.OutDir) == "" {
		b.OutDir = DefaultBuildOutDir
	} else {
		normOut, err := validateCortexRelPath("build.out_dir", b.OutDir, false)
		if err != nil {
			return err
		}
		b.OutDir = normOut
	}

	if b.PageSize == nil {
		def := DefaultBuildPageSize
		b.PageSize = &def
	} else if *b.PageSize < 0 {
		return fmt.Errorf("build.page_size must be >= 0 (got %d)", *b.PageSize)
	}

	if b.Stylesheets != nil {
		cleaned := make([]string, 0, len(*b.Stylesheets))
		for _, s := range *b.Stylesheets {
			norm, err := validateCortexRelPath("build.stylesheets", s, false)
			if err != nil {
				return err
			}
			if !strings.EqualFold(path.Ext(norm), ".css") {
				return fmt.Errorf("build.stylesheets path %q must have .css extension", s)
			}
			cleaned = append(cleaned, norm)
		}
		b.Stylesheets = &cleaned
	}

	if strings.TrimSpace(b.StaticDir) != "" {
		normStatic, err := validateCortexRelPath("build.static_dir", b.StaticDir, false)
		if err != nil {
			return err
		}
		b.StaticDir = normStatic
	}

	b.Language = strings.TrimSpace(b.Language)
	if b.Language == "" {
		b.Language = DefaultBuildLanguage
	}
	b.Title = strings.TrimSpace(b.Title)
	b.Description = strings.TrimSpace(b.Description)
	b.Author = strings.TrimSpace(b.Author)
	b.Footer = strings.TrimSpace(b.Footer)

	if err := validateOptionalAssetRef("build.image", &b.Image); err != nil {
		return err
	}
	if err := validateOptionalAssetRef("build.favicon", &b.Favicon); err != nil {
		return err
	}
	if err := validateOptionalAssetRef("build.logo", &b.Logo); err != nil {
		return err
	}

	seenPageOut := make(map[string]bool, len(b.Pages))
	seenPageDoc := make(map[string]bool, len(b.Pages))
	for i := range b.Pages {
		p := &b.Pages[i]
		p.Collection = strings.TrimSpace(p.Collection)
		p.Slug = strings.Trim(strings.TrimSpace(p.Slug), "/")
		p.Nav = strings.TrimSpace(p.Nav)

		if p.Collection == "" {
			return fmt.Errorf("build.pages[%d].collection is required", i)
		}
		col, ok := c.Collections[p.Collection]
		if !ok {
			return fmt.Errorf("build.pages[%d] references unknown collection %q", i, p.Collection)
		}
		if pubCols[p.Collection] {
			return fmt.Errorf("build.pages[%d] collection %q is already listed in build.collections", i, p.Collection)
		}
		if col.Layout != LayoutSingleFile && p.Slug == "" {
			return fmt.Errorf("build.pages[%d].slug is required for non-single_file collection %q", i, p.Collection)
		}
		if p.Slug != "" {
			if strings.ContainsRune(p.Slug, 0) || strings.Contains(p.Slug, `\`) {
				return fmt.Errorf("build.pages[%d].slug %q is invalid", i, p.Slug)
			}
			for _, seg := range strings.Split(p.Slug, "/") {
				if seg == "" || seg == "." || seg == ".." {
					return fmt.Errorf("build.pages[%d].slug %q contains invalid path segment", i, p.Slug)
				}
			}
		}

		docKey := p.Collection + "\x00" + p.Slug
		if col.Layout == LayoutSingleFile {
			docKey = p.Collection + "\x00"
		}
		if seenPageDoc[docKey] {
			return fmt.Errorf("build.pages[%d] duplicates standalone page target (%s/%s)", i, p.Collection, p.Slug)
		}
		seenPageDoc[docKey] = true

		normURL, outFile, err := normalizeBuildPageURL(i, p.URL)
		if err != nil {
			return err
		}
		if seenPageOut[outFile] {
			return fmt.Errorf("build.pages[%d].url %q collides with another standalone page URL", i, p.URL)
		}
		seenPageOut[outFile] = true
		p.URL = normURL
	}

	for i := range b.Links {
		l := &b.Links[i]
		l.Label = strings.TrimSpace(l.Label)
		l.URL = strings.TrimSpace(l.URL)
		if l.Label == "" {
			return fmt.Errorf("build.links[%d].label is required", i)
		}
		if l.URL == "" || strings.ContainsRune(l.URL, 0) {
			return fmt.Errorf("build.links[%d].url is required", i)
		}
		u, err := url.Parse(l.URL)
		if err != nil {
			return fmt.Errorf("build.links[%d].url %q is invalid: %w", i, l.URL, err)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			if u.Host == "" || u.Hostname() == "" {
				return fmt.Errorf("build.links[%d].url %q must include a host", i, l.URL)
			}
		case "mailto":
			if strings.TrimSpace(u.Opaque) == "" {
				return fmt.Errorf("build.links[%d].url %q must include a mailto address", i, l.URL)
			}
		default:
			return fmt.Errorf("build.links[%d].url %q must use http, https, or mailto scheme", i, l.URL)
		}
	}

	if b.Analytics != nil {
		if b.Analytics.Cloudflare != nil {
			tok := strings.TrimSpace(b.Analytics.Cloudflare.Token)
			if tok == "" {
				return fmt.Errorf("build.analytics.cloudflare.token is required")
			}
			if !reCFBeaconToken.MatchString(tok) {
				return fmt.Errorf("build.analytics.cloudflare.token must be 8-128 ASCII alphanumeric, underscore, or hyphen characters")
			}
			b.Analytics.Cloudflare.Token = tok

			ep, err := validateCFBeaconEndpoint(b.Analytics.Cloudflare.Endpoint)
			if err != nil {
				return err
			}
			b.Analytics.Cloudflare.Endpoint = ep
		}
		if b.Analytics.Cloudflare == nil {
			b.Analytics = nil
		}
	}

	return nil
}

func validateOptionalAssetRef(field string, val *string) error {
	norm, err := ValidateAssetRef(field, *val)
	if err != nil {
		return err
	}
	*val = norm
	return nil
}

// ValidateAssetRef enforces a strict allowlist for optional image/favicon asset references:
// empty, root-relative (/path), clean relative path without scheme or parent traversal,
// or an http:// / https:// URL with a non-empty host. Rejects control chars, whitespace,
// backslashes, protocol-relative // URLs, and non-HTTP schemes (javascript:, data:, file:, etc.).
func ValidateAssetRef(field, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%s %q contains disallowed control characters", field, raw)
		}
	}
	if strings.ContainsAny(trimmed, " \t\\") {
		return "", fmt.Errorf("%s %q contains disallowed whitespace or backslash", field, raw)
	}
	if strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("%s %q must not be a protocol-relative URL", field, raw)
	}
	if strings.HasPrefix(trimmed, "/") {
		for _, seg := range strings.Split(trimmed, "/") {
			if seg == ".." {
				return "", fmt.Errorf("%s %q must not contain parent traversal (..)", field, raw)
			}
		}
		return trimmed, nil
	}
	// If a colon appears before any slash, treat it as a URL scheme and allow only http/https.
	colonIdx := strings.IndexByte(trimmed, ':')
	slashIdx := strings.IndexByte(trimmed, '/')
	if colonIdx != -1 && (slashIdx == -1 || colonIdx < slashIdx) {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("%s %q is not a valid URL: %w", field, raw, err)
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return "", fmt.Errorf("%s %q uses disallowed URL scheme %q", field, raw, u.Scheme)
		}
		if u.Host == "" || u.Hostname() == "" {
			return "", fmt.Errorf("%s %q must include a valid host", field, raw)
		}
		return trimmed, nil
	}
	// Clean relative path (no parent traversal).
	diskPart := trimmed
	if idx := strings.IndexAny(diskPart, "?#"); idx != -1 {
		diskPart = diskPart[:idx]
	}
	for _, seg := range strings.Split(diskPart, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s %q must not contain parent traversal (..)", field, raw)
		}
	}
	return trimmed, nil
}

func validateCollectionURLPrefix(colName, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("collection %q invalid url_prefix %q: contains control characters", colName, raw)
		}
	}
	if strings.ContainsAny(trimmed, "?#\\ \t") {
		return "", fmt.Errorf("collection %q invalid url_prefix %q: contains disallowed characters", colName, raw)
	}
	if strings.Contains(trimmed, "//") {
		return "", fmt.Errorf("collection %q invalid url_prefix %q: must not contain //", colName, raw)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("collection %q invalid url_prefix %q: must not contain %q segments", colName, raw, seg)
		}
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	if !strings.HasSuffix(trimmed, "/") {
		trimmed += "/"
	}
	return trimmed, nil
}

func normalizeBuildPageURL(idx int, raw string) (normURL, outFile string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("build.pages[%d].url is required", idx)
	}
	if strings.ContainsRune(trimmed, 0) || strings.ContainsAny(trimmed, "?#\\\t\r\n ") {
		return "", "", fmt.Errorf("build.pages[%d].url %q contains disallowed characters", idx, raw)
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", fmt.Errorf("build.pages[%d].url %q must start with /", idx, raw)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." || seg == "." {
			return "", "", fmt.Errorf("build.pages[%d].url %q must not contain %q segments", idx, raw, seg)
		}
	}

	cleaned := path.Clean(trimmed)
	if cleaned == "/" {
		return "", "", fmt.Errorf("build.pages[%d].url %q collides with reserved route /", idx, raw)
	}
	lowerRaw := strings.ToLower(cleaned)
	for _, r := range []string{"/index.html", "/index.xml", "/sitemap.xml", "/404.html"} {
		if lowerRaw == r {
			return "", "", fmt.Errorf("build.pages[%d].url %q collides with reserved route %s", idx, raw, r)
		}
	}
	if !strings.HasSuffix(lowerRaw, ".html") {
		cleaned += "/"
	}

	lower := strings.ToLower(cleaned)
	for _, r := range []string{"/", "/index.html", "/index.xml/", "/sitemap.xml/", "/404.html"} {
		if lower == r {
			return "", "", fmt.Errorf("build.pages[%d].url %q collides with reserved route %s", idx, raw, r)
		}
	}
	for _, pref := range []string{"/tags/", "/page/", "/styles/", "/assets/"} {
		if strings.HasPrefix(lower, pref) {
			return "", "", fmt.Errorf("build.pages[%d].url %q collides with reserved route prefix %s", idx, raw, pref)
		}
	}

	if strings.HasSuffix(cleaned, "/") {
		outFile = strings.TrimPrefix(cleaned, "/") + "index.html"
	} else {
		outFile = strings.TrimPrefix(cleaned, "/")
	}
	return cleaned, outFile, nil
}

func validateRules(ctx string, r RulesConfig) error {
	for _, ig := range r.Ignore {
		if !IsValidIgnoreRule(ig) {
			return fmt.Errorf("%s: invalid rules.ignore entry %q (allowed: %s or \"*\")", ctx, ig, strings.Join(KnownRuleNames, ", "))
		}
	}
	if r.Slug.Pattern != "" {
		if _, err := regexp.Compile(r.Slug.Pattern); err != nil {
			return fmt.Errorf("%s: invalid slug.pattern: %w", ctx, err)
		}
	}
	if r.Tags.Pattern != "" {
		if _, err := regexp.Compile(r.Tags.Pattern); err != nil {
			return fmt.Errorf("%s: invalid tags.pattern: %w", ctx, err)
		}
	}
	for _, pat := range r.Headings.RequiredPatterns {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("%s: invalid headings.required_patterns %q: %w", ctx, pat, err)
		}
	}
	for _, pat := range r.Headings.ForbiddenPatterns {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("%s: invalid headings.forbidden_patterns %q: %w", ctx, pat, err)
		}
	}
	if r.Entries.HeadingPattern != "" {
		if _, err := regexp.Compile(r.Entries.HeadingPattern); err != nil {
			return fmt.Errorf("%s: invalid entries.heading_pattern: %w", ctx, err)
		}
	}
	if r.Entries.Order != "" && r.Entries.Order != "asc" && r.Entries.Order != "desc" {
		return fmt.Errorf("%s: invalid entries.order %q: must be asc or desc", ctx, r.Entries.Order)
	}
	if r.Links.Style != "" && r.Links.Style != "markdown_only" && r.Links.Style != "permissive" {
		return fmt.Errorf("%s: invalid links.style %q", ctx, r.Links.Style)
	}
	for _, pat := range r.Orphans.ExemptTags {
		if _, err := MatchGlob(pat, "probe:tag"); err != nil {
			return fmt.Errorf("%s: invalid orphans.exempt_tags glob %q: %w", ctx, pat, err)
		}
	}
	for _, pat := range r.Markers.Track {
		if _, err := regexp.Compile(pat); err != nil {
			return fmt.Errorf("%s: invalid markers.track regex %q: %w", ctx, pat, err)
		}
	}
	for _, skip := range r.Assets.DraftSkip {
		switch skip {
		case "required", "allowed_extensions", "max_bytes", "max_name_length":
		default:
			return fmt.Errorf("%s: invalid assets.draft_skip value %q", ctx, skip)
		}
	}
	return nil
}

func (c *Config) collectionCoveredByAllowScope(col *CollectionConfig) bool {
	var probe string
	switch col.Layout {
	case LayoutSingleFile:
		probe = col.Path
	case LayoutBundle:
		idx := col.IndexFile
		if idx == "" {
			idx = DefaultIndexFile
		}
		if col.Path == "." {
			probe = "_probe/" + idx
		} else {
			probe = col.Path + "/_probe/" + idx
		}
	case LayoutTree:
		if col.Path == "." {
			probe = "_probe.md"
		} else {
			probe = col.Path + "/_probe.md"
		}
		return c.ScopeAdmits(probe) || c.ScopeMayAdmitDir(col.Path)
	default:
		if col.Path == "." {
			probe = "_probe.md"
		} else {
			probe = col.Path + "/_probe.md"
		}
	}
	return c.ScopeAdmits(probe)
}

// ScopeMayAdmitDir reports whether the directory at dirRel could contain at least one
// admitted descendant path under the active scope policy.
func (c *Config) ScopeMayAdmitDir(dirRel string) bool {
	rel := normalizeCortexPath(dirRel)
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return false
	}
	if c.Scope.Mode == ScopeAllow {
		for _, pat := range c.Scope.Patterns {
			if ok, err := MatchGlobDirPrefix(pat, rel); err == nil && ok {
				return true
			}
		}
		return false
	}
	if rel == "" || rel == "." {
		return true
	}
	return c.ScopeAdmits(rel + "/_probe.md")
}

// ScopeAdmits checks whether a cortex-relative POSIX path is admitted by scope rules.
// .git/** is always excluded internally regardless of mode.
func (c *Config) ScopeAdmits(relPath string) bool {
	rel := normalizeCortexPath(relPath)
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return false
	}
	matched := false
	for _, pat := range c.Scope.Patterns {
		ok, err := MatchGlob(pat, rel)
		if err == nil && ok {
			matched = true
			break
		}
	}
	if c.Scope.Mode == ScopeAllow {
		return matched
	}
	return !matched
}

func (c *Config) buildOwnershipOrder() {
	cols := make([]*CollectionConfig, 0, len(c.Collections))
	for _, col := range c.Collections {
		cols = append(cols, col)
	}
	sort.Slice(cols, func(i, j int) bool {
		// single_file exact matches always rank before directory prefixes.
		si := cols[i].Layout == LayoutSingleFile
		sj := cols[j].Layout == LayoutSingleFile
		if si != sj {
			return si
		}
		li := pathPriority(cols[i].Path)
		lj := pathPriority(cols[j].Path)
		if li != lj {
			return li > lj
		}
		return cols[i].Name < cols[j].Name
	})
	c.ownershipOrder = cols
}

func pathPriority(p string) int {
	if p == "." || p == "" {
		return 0
	}
	return len(p)
}

// OwnerCollection returns the collection owning relPath by longest-path precedence.
func (c *Config) OwnerCollection(relPath string) *CollectionConfig {
	rel := normalizeCortexPath(relPath)
	for _, col := range c.ownershipOrder {
		if col.Layout == LayoutSingleFile {
			if rel == col.Path {
				return col
			}
			continue
		}
		if col.Path == "." {
			return col
		}
		if rel == col.Path || strings.HasPrefix(rel, col.Path+"/") {
			return col
		}
	}
	return nil
}

// ChildCollections returns declared collections nested directly or indirectly under colName.
func (c *Config) ChildCollections(colName string) []*CollectionConfig {
	parent, ok := c.Collections[colName]
	if !ok || parent.Layout == LayoutSingleFile {
		return nil
	}
	var children []*CollectionConfig
	for _, name := range c.CollectionOrder {
		if name == colName {
			continue
		}
		child := c.Collections[name]
		if parent.Path == "." {
			if child.Path != "." {
				children = append(children, child)
			}
			continue
		}
		if strings.HasPrefix(child.Path, parent.Path+"/") {
			children = append(children, child)
		}
	}
	return children
}

// IsHomeCollection reports whether colName is pinned to the workspace homepage via serve.home_collections.
func (c *Config) IsHomeCollection(colName string) bool {
	return slices.Contains(c.Serve.HomeCollections, colName)
}

// EffectiveServeTitle returns serve.title if configured, else the cortex directory basename,
// falling back to "meninx" when CortexRoot has no usable name.
func (c *Config) EffectiveServeTitle() string {
	if t := strings.TrimSpace(c.Serve.Title); t != "" {
		return t
	}
	if c.CortexRoot != "" {
		base := filepath.Base(filepath.Clean(c.CortexRoot))
		if base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return "meninx"
}

// EffectiveAllowUnsafeHTML resolves allow_unsafe_html for a collection (falling back to serve).
func (c *Config) EffectiveAllowUnsafeHTML(col *CollectionConfig) bool {
	if col != nil && col.AllowUnsafeHTML != nil {
		return *col.AllowUnsafeHTML
	}
	return c.Serve.AllowUnsafeHTML
}

// MatchesAnyOverride reports whether relToCollection matches at least one override glob.
func (col *CollectionConfig) MatchesAnyOverride(relToCollection string) bool {
	rel := normalizeCortexPath(relToCollection)
	for _, ov := range col.Overrides {
		if ok, err := MatchGlob(ov.Match, rel); err == nil && ok {
			return true
		}
	}
	return false
}

// EffectiveTemplate returns the first matching override template, falling back to collection template.
func (col *CollectionConfig) EffectiveTemplate(relToCollection string) string {
	rel := normalizeCortexPath(relToCollection)
	for _, ov := range col.Overrides {
		if ov.Template == "" {
			continue
		}
		if ok, err := MatchGlob(ov.Match, rel); err == nil && ok {
			return ov.Template
		}
	}
	return col.Template
}

// EffectiveRules returns a RulesConfig combining base rules and matching overrides.
func (col *CollectionConfig) EffectiveRules(relToCollection string) RulesConfig {
	if len(col.Overrides) == 0 {
		return col.Rules
	}
	rel := normalizeCortexPath(relToCollection)
	matchedAny := false
	var merged RulesConfig
	for _, ov := range col.Overrides {
		if ok, err := MatchGlob(ov.Match, rel); err == nil && ok {
			if !matchedAny {
				merged = cloneRules(col.Rules)
				matchedAny = true
			}
			merged = mergeRules(merged, ov.Rules)
		}
	}
	if !matchedAny {
		return col.Rules
	}
	return merged
}

func cloneRules(r RulesConfig) RulesConfig {
	out := r
	out.Ignore = slices.Clone(r.Ignore)
	out.Slug.MaxLength = cloneIntPtr(r.Slug.MaxLength)

	out.Frontmatter.Required = slices.Clone(r.Frontmatter.Required)
	out.Frontmatter.MaxLength = cloneMap(r.Frontmatter.MaxLength)
	out.Frontmatter.Equals = cloneMap(r.Frontmatter.Equals)
	out.Frontmatter.MatchSlugGroups = cloneMap(r.Frontmatter.MatchSlugGroups)

	out.Tags.AllowedValues = slices.Clone(r.Tags.AllowedValues)
	out.Tags.WorkflowTags = slices.Clone(r.Tags.WorkflowTags)
	out.Tags.DraftTags = slices.Clone(r.Tags.DraftTags)
	out.Tags.Min = cloneIntPtr(r.Tags.Min)
	out.Tags.Max = cloneIntPtr(r.Tags.Max)

	out.WordCount.Min = cloneIntPtr(r.WordCount.Min)
	out.WordCount.Max = cloneIntPtr(r.WordCount.Max)
	out.WordCount.TargetMax = cloneIntPtr(r.WordCount.TargetMax)
	out.WordCount.ExcludeSections = slices.Clone(r.WordCount.ExcludeSections)

	out.Headings.Required = slices.Clone(r.Headings.Required)
	out.Headings.RequiredPatterns = slices.Clone(r.Headings.RequiredPatterns)
	out.Headings.Forbidden = slices.Clone(r.Headings.Forbidden)
	out.Headings.ForbiddenPatterns = slices.Clone(r.Headings.ForbiddenPatterns)

	out.Entries.DateGroup = cloneIntPtr(r.Entries.DateGroup)
	out.Entries.TitleGroup = cloneIntPtr(r.Entries.TitleGroup)
	out.Entries.ValidateCalendarDate = cloneBoolPtr(r.Entries.ValidateCalendarDate)
	out.Entries.RequirePeriodMatch = cloneBoolPtr(r.Entries.RequirePeriodMatch)
	out.Entries.SubheadingsMinLevel = cloneIntPtr(r.Entries.SubheadingsMinLevel)

	out.Links.AllowParentTraversal = cloneBoolPtr(r.Links.AllowParentTraversal)
	out.Links.AllowSelf = cloneBoolPtr(r.Links.AllowSelf)
	out.Links.RequireMDTarget = cloneBoolPtr(r.Links.RequireMDTarget)
	out.Links.AllowedTargets = slices.Clone(r.Links.AllowedTargets)
	out.Links.IgnorePrefixes = slices.Clone(r.Links.IgnorePrefixes)

	out.Assets.MatchExtensions = slices.Clone(r.Assets.MatchExtensions)
	out.Assets.Required = slices.Clone(r.Assets.Required)
	out.Assets.AllowedExtensions = slices.Clone(r.Assets.AllowedExtensions)
	out.Assets.MaxBytes = cloneInt64Ptr(r.Assets.MaxBytes)
	out.Assets.MaxNameLength = cloneIntPtr(r.Assets.MaxNameLength)
	out.Assets.DraftSkip = slices.Clone(r.Assets.DraftSkip)

	out.Orphans.Warn = cloneBoolPtr(r.Orphans.Warn)
	out.Orphans.ExemptTags = slices.Clone(r.Orphans.ExemptTags)

	out.Markers.Track = slices.Clone(r.Markers.Track)
	return out
}

func mergeRules(base, ov RulesConfig) RulesConfig {
	out := cloneRules(base)
	out.Ignore = unionStrings(out.Ignore, ov.Ignore)

	if ov.Slug.Pattern != "" {
		out.Slug.Pattern = ov.Slug.Pattern
	}
	if ov.Slug.MaxLength != nil {
		out.Slug.MaxLength = cloneIntPtr(ov.Slug.MaxLength)
	}

	out.Frontmatter.Required = unionStrings(out.Frontmatter.Required, ov.Frontmatter.Required)
	out.Frontmatter.MaxLength = mergeMap(out.Frontmatter.MaxLength, ov.Frontmatter.MaxLength)
	out.Frontmatter.Equals = mergeMap(out.Frontmatter.Equals, ov.Frontmatter.Equals)
	out.Frontmatter.MatchSlugGroups = mergeMap(out.Frontmatter.MatchSlugGroups, ov.Frontmatter.MatchSlugGroups)
	if ov.Frontmatter.MatchSlug != "" {
		out.Frontmatter.MatchSlug = ov.Frontmatter.MatchSlug
	}
	if ov.Frontmatter.DraftField != "" {
		out.Frontmatter.DraftField = ov.Frontmatter.DraftField
	}
	if ov.Frontmatter.IgnoreField != "" {
		out.Frontmatter.IgnoreField = ov.Frontmatter.IgnoreField
	}

	if ov.Tags.Pattern != "" {
		out.Tags.Pattern = ov.Tags.Pattern
	}
	if len(ov.Tags.AllowedValues) > 0 {
		out.Tags.AllowedValues = slices.Clone(ov.Tags.AllowedValues)
	}
	out.Tags.WorkflowTags = unionStrings(out.Tags.WorkflowTags, ov.Tags.WorkflowTags)
	out.Tags.DraftTags = unionStrings(out.Tags.DraftTags, ov.Tags.DraftTags)
	if ov.Tags.Min != nil {
		out.Tags.Min = cloneIntPtr(ov.Tags.Min)
	}
	if ov.Tags.Max != nil {
		out.Tags.Max = cloneIntPtr(ov.Tags.Max)
	}

	if ov.WordCount.Min != nil {
		out.WordCount.Min = cloneIntPtr(ov.WordCount.Min)
	}
	if ov.WordCount.Max != nil {
		out.WordCount.Max = cloneIntPtr(ov.WordCount.Max)
	}
	if ov.WordCount.TargetMax != nil {
		out.WordCount.TargetMax = cloneIntPtr(ov.WordCount.TargetMax)
	}
	out.WordCount.ExcludeSections = unionStrings(out.WordCount.ExcludeSections, ov.WordCount.ExcludeSections)

	out.Headings.Required = unionStrings(out.Headings.Required, ov.Headings.Required)
	out.Headings.RequiredPatterns = unionStrings(out.Headings.RequiredPatterns, ov.Headings.RequiredPatterns)
	out.Headings.Forbidden = unionStrings(out.Headings.Forbidden, ov.Headings.Forbidden)
	out.Headings.ForbiddenPatterns = unionStrings(out.Headings.ForbiddenPatterns, ov.Headings.ForbiddenPatterns)

	if ov.Entries.HeadingPattern != "" {
		out.Entries.HeadingPattern = ov.Entries.HeadingPattern
	}
	if ov.Entries.DateGroup != nil {
		out.Entries.DateGroup = cloneIntPtr(ov.Entries.DateGroup)
	}
	if ov.Entries.TitleGroup != nil {
		out.Entries.TitleGroup = cloneIntPtr(ov.Entries.TitleGroup)
	}
	if ov.Entries.ValidateCalendarDate != nil {
		out.Entries.ValidateCalendarDate = cloneBoolPtr(ov.Entries.ValidateCalendarDate)
	}
	if ov.Entries.RequirePeriodMatch != nil {
		out.Entries.RequirePeriodMatch = cloneBoolPtr(ov.Entries.RequirePeriodMatch)
	}
	if ov.Entries.Order != "" {
		out.Entries.Order = ov.Entries.Order
	}
	if ov.Entries.SubheadingsMinLevel != nil {
		out.Entries.SubheadingsMinLevel = cloneIntPtr(ov.Entries.SubheadingsMinLevel)
	}
	if ov.Entries.InlineTagsPrefix != "" {
		out.Entries.InlineTagsPrefix = ov.Entries.InlineTagsPrefix
	}

	if ov.Links.Style != "" {
		out.Links.Style = ov.Links.Style
	}
	if ov.Links.AllowParentTraversal != nil {
		out.Links.AllowParentTraversal = cloneBoolPtr(ov.Links.AllowParentTraversal)
	}
	if ov.Links.AllowSelf != nil {
		out.Links.AllowSelf = cloneBoolPtr(ov.Links.AllowSelf)
	}
	if ov.Links.RequireMDTarget != nil {
		out.Links.RequireMDTarget = cloneBoolPtr(ov.Links.RequireMDTarget)
	}
	if len(ov.Links.AllowedTargets) > 0 {
		out.Links.AllowedTargets = slices.Clone(ov.Links.AllowedTargets)
	}
	out.Links.IgnorePrefixes = unionStrings(out.Links.IgnorePrefixes, ov.Links.IgnorePrefixes)

	if len(ov.Assets.MatchExtensions) > 0 {
		out.Assets.MatchExtensions = slices.Clone(ov.Assets.MatchExtensions)
	}
	out.Assets.Required = unionStrings(out.Assets.Required, ov.Assets.Required)
	if len(ov.Assets.AllowedExtensions) > 0 {
		out.Assets.AllowedExtensions = slices.Clone(ov.Assets.AllowedExtensions)
	}
	if ov.Assets.MaxBytes != nil {
		out.Assets.MaxBytes = cloneInt64Ptr(ov.Assets.MaxBytes)
	}
	if ov.Assets.MaxNameLength != nil {
		out.Assets.MaxNameLength = cloneIntPtr(ov.Assets.MaxNameLength)
	}
	if len(ov.Assets.DraftSkip) > 0 {
		out.Assets.DraftSkip = slices.Clone(ov.Assets.DraftSkip)
	}

	if ov.Orphans.Warn != nil {
		out.Orphans.Warn = cloneBoolPtr(ov.Orphans.Warn)
	}
	out.Orphans.ExemptTags = unionStrings(out.Orphans.ExemptTags, ov.Orphans.ExemptTags)

	out.Markers.Track = unionStrings(out.Markers.Track, ov.Markers.Track)

	return out
}

func unionStrings(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func cloneMap[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func mergeMap[K comparable, V any](base, ov map[K]V) map[K]V {
	if len(ov) == 0 {
		return base
	}
	out := cloneMap(base)
	if out == nil {
		out = make(map[K]V, len(ov))
	}
	for k, v := range ov {
		out[k] = v
	}
	return out
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneInt64Ptr(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func normalizeCortexPath(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "./")
	p = path.Clean(p)
	if p == "/" {
		return "."
	}
	return strings.TrimPrefix(p, "/")
}

func validateCortexRelPath(ctx, raw string, allowDot bool) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("%s: path contains NUL byte", ctx)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%s: path cannot be empty", ctx)
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return "", fmt.Errorf("%s: path %q must be cortex-relative", ctx, raw)
	}
	slashed := filepath.ToSlash(trimmed)
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s: path %q must not contain parent traversal (..)", ctx, raw)
		}
	}
	cleaned := path.Clean(slashed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("%s: path %q escapes cortex root", ctx, raw)
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", fmt.Errorf("%s: path %q cannot reference .git", ctx, raw)
	}
	if cleaned == "." && !allowDot {
		return "", fmt.Errorf("%s: path %q must point to a file or subdirectory", ctx, raw)
	}
	return cleaned, nil
}
