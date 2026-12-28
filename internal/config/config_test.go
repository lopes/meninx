package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestLoadPrecedence5Tiers(t *testing.T) {
	t.Run("tier 5 zero-config defaults", func(t *testing.T) {
		root := t.TempDir()
		xdg := t.TempDir()
		cfg, err := Load(LoadOptions{
			StartDir: root,
			Env: func(k string) string {
				if k == "XDG_CONFIG_HOME" {
					return xdg
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceDefaults {
			t.Fatalf("Source = %q, want %q", cfg.Source, SourceDefaults)
		}
		if cfg.CortexRoot != root {
			t.Fatalf("CortexRoot = %q, want %q", cfg.CortexRoot, root)
		}
		if cfg.Version != 1 {
			t.Fatalf("Version = %d, want 1", cfg.Version)
		}
		if cfg.Scope.Mode != ScopeBlock {
			t.Fatalf("Scope.Mode = %q, want %q", cfg.Scope.Mode, ScopeBlock)
		}
		if cfg.Serve.Port != 1313 {
			t.Fatalf("Serve.Port = %d, want 1313", cfg.Serve.Port)
		}
		if !cfg.Serve.UsesDefaultTheme() {
			t.Fatalf("expected default theme when stylesheets omitted")
		}
		if cfg.Tags.Delimiter != ":" {
			t.Fatalf("Tags.Delimiter = %q, want ':'", cfg.Tags.Delimiter)
		}
		if len(cfg.Collections) != 1 {
			t.Fatalf("len(Collections) = %d, want 1", len(cfg.Collections))
		}
		def, ok := cfg.Collections["default"]
		if !ok || def.Path != "." || def.Layout != LayoutTree {
			t.Fatalf("unexpected default collection: %+v", def)
		}
	})

	t.Run("tier 4 XDG global config", func(t *testing.T) {
		root := t.TempDir()
		xdg := t.TempDir()
		writeTestFile(t, xdg, "meninx/config.yaml", `
version: 1
scope:
  mode: block
  patterns: [".git/**"]
serve:
  port: 4040
collections:
  docs:
    path: "."
    layout: "tree"
`)
		cfg, err := Load(LoadOptions{
			StartDir: root,
			Env: func(k string) string {
				if k == "XDG_CONFIG_HOME" {
					return xdg
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceXDG {
			t.Fatalf("Source = %q, want %q", cfg.Source, SourceXDG)
		}
		if cfg.Serve.Port != 4040 {
			t.Fatalf("Serve.Port = %d, want 4040", cfg.Serve.Port)
		}
		if cfg.CortexRoot != root {
			t.Fatalf("CortexRoot = %q, want %q", cfg.CortexRoot, root)
		}
	})

	t.Run("tier 3 repo-local filename priority and git walk-up boundary", func(t *testing.T) {
		outer := t.TempDir()
		// Put a config outside the git repo to verify walk-up stops at .git.
		writeTestFile(t, outer, "meninx.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 9999
collections:
  outer:
    path: "."
    layout: "tree"
`)
		repo := filepath.Join(outer, "cortex")
		if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(repo, "alpha", "nested")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}

		// With no config inside repo, outer config must NOT be picked up.
		cfg, err := Load(LoadOptions{
			StartDir: sub,
			Env:      func(string) string { return "" },
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceDefaults {
			t.Fatalf("expected walk-up to stop at .git, got source %q from %q", cfg.Source, cfg.ConfigPath)
		}

		// Add meninx.yaml at repo root.
		writeTestFile(t, repo, "meninx.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 2003
collections:
  all:
    path: "."
    layout: "tree"
`)
		cfg, err = Load(LoadOptions{StartDir: sub, Env: func(string) string { return "" }})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceRepo || cfg.Serve.Port != 2003 || cfg.CortexRoot != repo {
			t.Fatalf("got source=%q port=%d root=%q", cfg.Source, cfg.Serve.Port, cfg.CortexRoot)
		}

		// .meninx.yaml beats meninx.yaml.
		writeTestFile(t, repo, ".meninx.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 2002
collections:
  all:
    path: "."
    layout: "tree"
`)
		cfg, err = Load(LoadOptions{StartDir: sub, Env: func(string) string { return "" }})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Serve.Port != 2002 {
			t.Fatalf("expected .meninx.yaml to beat meninx.yaml, got port %d", cfg.Serve.Port)
		}

		// .config/meninx/config.yaml beats .meninx.yaml.
		writeTestFile(t, repo, ".config/meninx/config.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 2001
collections:
  all:
    path: "."
    layout: "tree"
`)
		cfg, err = Load(LoadOptions{StartDir: sub, Env: func(string) string { return "" }})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Serve.Port != 2001 || cfg.CortexRoot != repo {
			t.Fatalf("expected .config/meninx/config.yaml priority, got port=%d root=%q", cfg.Serve.Port, cfg.CortexRoot)
		}
	})

	t.Run("tier 2 MENINX_CONFIG beats repo-local", func(t *testing.T) {
		repo := t.TempDir()
		writeTestFile(t, repo, ".config/meninx/config.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 2001
collections:
  all:
    path: "."
    layout: "tree"
`)
		envCfg := writeTestFile(t, t.TempDir(), "env.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 3001
collections:
  all:
    path: "."
    layout: "tree"
`)
		cfg, err := Load(LoadOptions{
			StartDir: repo,
			Env: func(k string) string {
				if k == "MENINX_CONFIG" {
					return envCfg
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceEnv || cfg.Serve.Port != 3001 {
			t.Fatalf("got source=%q port=%d", cfg.Source, cfg.Serve.Port)
		}
	})

	t.Run("tier 1 CLI --config beats MENINX_CONFIG", func(t *testing.T) {
		repo := t.TempDir()
		envCfg := writeTestFile(t, t.TempDir(), "env.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 3001
collections:
  all:
    path: "."
    layout: "tree"
`)
		cliCfg := writeTestFile(t, t.TempDir(), "cli.yaml", `
version: 1
scope:
  mode: block
  patterns: []
serve:
  port: 4001
collections:
  all:
    path: "."
    layout: "tree"
`)
		cfg, err := Load(LoadOptions{
			StartDir:   repo,
			ConfigPath: cliCfg,
			Env: func(k string) string {
				if k == "MENINX_CONFIG" {
					return envCfg
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Source != SourceFlag || cfg.Serve.Port != 4001 {
			t.Fatalf("got source=%q port=%d", cfg.Source, cfg.Serve.Port)
		}
	})

	t.Run("explicit --config or MENINX_CONFIG missing fails fast", func(t *testing.T) {
		_, err := Load(LoadOptions{
			StartDir:   t.TempDir(),
			ConfigPath: filepath.Join(t.TempDir(), "missing.yaml"),
		})
		if err == nil {
			t.Fatalf("expected error for missing --config")
		}

		_, err = Load(LoadOptions{
			StartDir: t.TempDir(),
			Env: func(k string) string {
				if k == "MENINX_CONFIG" {
					return filepath.Join(t.TempDir(), "missing-env.yaml")
				}
				return ""
			},
		})
		if err == nil {
			t.Fatalf("expected error for missing $MENINX_CONFIG")
		}
	})
}

func TestStylesheetsTriState(t *testing.T) {
	cases := []struct {
		name        string
		yaml        string
		wantDefault bool
		wantPaths   []string
	}{
		{
			name: "omitted uses default theme",
			yaml: `
version: 1
scope: { mode: block, patterns: [] }
serve: { port: 1313 }
collections: { docs: { path: ".", layout: "tree" } }
`,
			wantDefault: true,
			wantPaths:   nil,
		},
		{
			name: "empty slice disables default theme (bare HTML)",
			yaml: `
version: 1
scope: { mode: block, patterns: [] }
serve: { port: 1313, stylesheets: [] }
collections: { docs: { path: ".", layout: "tree" } }
`,
			wantDefault: false,
			wantPaths:   []string{},
		},
		{
			name: "configured list replaces default theme",
			yaml: `
version: 1
scope: { mode: block, patterns: [] }
serve:
  stylesheets:
    - "styles/base.css"
    - "styles/custom.css"
collections: { docs: { path: ".", layout: "tree" } }
`,
			wantDefault: false,
			wantPaths:   []string{"styles/base.css", "styles/custom.css"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.yaml), t.TempDir())
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if cfg.Serve.UsesDefaultTheme() != tc.wantDefault {
				t.Fatalf("UsesDefaultTheme() = %v, want %v", cfg.Serve.UsesDefaultTheme(), tc.wantDefault)
			}
			got := cfg.Serve.StylesheetPaths()
			if !slices.Equal(got, tc.wantPaths) {
				t.Fatalf("StylesheetPaths() = %#v, want %#v", got, tc.wantPaths)
			}
		})
	}
}

func TestValidationAndScopeAllowCoverage(t *testing.T) {
	t.Run("rejects unknown fields", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 1
unknown_top_level: true
scope: { mode: block, patterns: [] }
collections: { docs: { path: ".", layout: "tree" } }
`), t.TempDir())
		if err == nil {
			t.Fatalf("expected error for unknown YAML key")
		}
	})

	t.Run("rejects unsupported version", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 2
scope: { mode: block, patterns: [] }
collections: { docs: { path: ".", layout: "tree" } }
`), t.TempDir())
		if err == nil {
			t.Fatalf("expected error for version 2")
		}
	})

	t.Run("rejects invalid scope mode", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 1
scope: { mode: hybrid, patterns: [] }
collections: { docs: { path: ".", layout: "tree" } }
`), t.TempDir())
		if err == nil {
			t.Fatalf("expected error for invalid scope.mode")
		}
	})

	t.Run("scope allow fails fast if collection outside patterns", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "alpha/**"
collections:
  alpha:
    path: "alpha"
    layout: "flat"
  beta:
    path: "beta"
    layout: "flat"
`), t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "beta") {
			t.Fatalf("expected allow-scope coverage error mentioning beta, got %v", err)
		}
	})

	t.Run("scope allow accepts nested and single_file collections covered by patterns", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "alpha/**"
    - "articles/**"
    - "queue.md"
collections:
  alpha:
    path: "alpha"
    layout: "flat"
  nested:
    path: "alpha/nested"
    layout: "flat"
  articles:
    path: "articles"
    layout: "bundle"
  queue:
    path: "queue.md"
    layout: "single_file"
`), t.TempDir())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("scope allow accepts tree and bundle collections with nested wildcard patterns", func(t *testing.T) {
		cfg, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "posts/**/index.md"
    - "docs/*/sub/**"
collections:
  posts:
    path: "posts"
    layout: "bundle"
  docs:
    path: "docs"
    layout: "tree"
`), t.TempDir())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, wantTrue := range []string{"posts", "posts/alpha", "docs", "docs/team-a", "docs/team-a/sub", "docs/team-a/sub/deep"} {
			if !cfg.ScopeMayAdmitDir(wantTrue) {
				t.Errorf("ScopeMayAdmitDir(%q) = false, want true", wantTrue)
			}
		}
		for _, wantFalse := range []string{".git", ".cache", "node_modules", "docs/team-a/other"} {
			if cfg.ScopeMayAdmitDir(wantFalse) {
				t.Errorf("ScopeMayAdmitDir(%q) = true, want false", wantFalse)
			}
		}
	})

	t.Run("rejects invalid regex at load time", func(t *testing.T) {
		_, err := Parse([]byte(`
version: 1
scope: { mode: block, patterns: [] }
collections:
  alpha:
    path: "alpha"
    layout: "flat"
    rules:
      slug:
        pattern: "[unclosed"
`), t.TempDir())
		if err == nil {
			t.Fatalf("expected error for invalid slug regex")
		}
	})

	t.Run("rejects parent traversal and unsafe stylesheet/index_file paths", func(t *testing.T) {
		badConfigs := []string{
			`version: 1
scope: { mode: block, patterns: [] }
collections: { bad: { path: "../../etc", layout: "flat" } }`,
			`version: 1
scope: { mode: block, patterns: [] }
collections: { bad: { path: "notes", layout: "flat", template: "../outside.md" } }`,
			`version: 1
scope: { mode: block, patterns: [] }
collections: { bad: { path: "posts", layout: "bundle", index_file: "../index.md" } }`,
			`version: 1
scope: { mode: block, patterns: [] }
serve: { stylesheets: [".git/config"] }
collections: { ok: { path: "notes", layout: "flat" } }`,
			`version: 1
scope: { mode: block, patterns: [] }
serve: { stylesheets: ["notes/not-css.txt"] }
collections: { ok: { path: "notes", layout: "flat" } }`,
		}
		for i, y := range badConfigs {
			if _, err := Parse([]byte(y), t.TempDir()); err == nil {
				t.Fatalf("bad config[%d] unexpectedly passed validation:\n%s", i, y)
			}
		}
	})
}

func TestLongestPathCollectionOwnershipAndOverrides(t *testing.T) {
	cfg, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "docs/**"
    - "queue.md"
serve:
  allow_unsafe_html: false
collections:
  docs:
    path: "docs"
    layout: "flat"
    allow_unsafe_html: true
    rules:
      frontmatter:
        required: ["title", "updated"]
      headings:
        forbidden_patterns: ["(?i)^##\\s+Appendix\\b"]
      links:
        allow_self: false
    overrides:
      - match: "overview.md"
        template: "templates/overview.md"
        rules:
          headings:
            required: ["## Summary"]
  subdocs:
    path: "docs/subdocs"
    layout: "flat"
    strict_overrides: true
    allow_unsafe_html: false
    template: "templates/default-sub.md"
    rules:
      slug:
        pattern: "^(20\\d{2})(?:-Q([1-4]))?$"
      frontmatter:
        required: ["title", "period", "year"]
        match_slug: "period"
        match_slug_groups:
          year: 1
    overrides:
      - match: "20[0-9][0-9]-Q[1-4].md"
        template: "templates/quarterly.md"
        rules:
          frontmatter:
            required: ["title", "period", "year", "quarter"]
            match_slug_groups:
              year: 1
              quarter: 2
          headings:
            required: ["## Quarter Objectives"]
      - match: "20[0-9][0-9].md"
        template: "templates/annual.md"
        rules:
          headings:
            required: ["## Year Review"]
  queue:
    path: "queue.md"
    layout: "single_file"
`), t.TempDir())
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	// Longest-path ownership.
	if got := cfg.OwnerCollection("docs/subdocs/2026-Q1.md"); got == nil || got.Name != "subdocs" {
		t.Fatalf("owner of docs/subdocs/2026-Q1.md = %+v, want subdocs", got)
	}
	if got := cfg.OwnerCollection("docs/overview.md"); got == nil || got.Name != "docs" {
		t.Fatalf("owner of docs/overview.md = %+v, want docs", got)
	}
	if got := cfg.OwnerCollection("queue.md"); got == nil || got.Name != "queue" {
		t.Fatalf("owner of queue.md = %+v, want queue", got)
	}
	if got := cfg.OwnerCollection("other/file.md"); got != nil {
		t.Fatalf("owner of other/file.md = %+v, want nil", got)
	}

	// Child collection discovery.
	children := cfg.ChildCollections("docs")
	if len(children) != 1 || children[0].Name != "subdocs" {
		t.Fatalf("ChildCollections(docs) = %+v, want [subdocs]", children)
	}

	// Per-collection allow_unsafe_html override.
	if !cfg.EffectiveAllowUnsafeHTML(cfg.Collections["docs"]) {
		t.Fatalf("expected docs allow_unsafe_html=true")
	}
	if cfg.EffectiveAllowUnsafeHTML(cfg.Collections["subdocs"]) {
		t.Fatalf("expected subdocs allow_unsafe_html=false")
	}
	if cfg.EffectiveAllowUnsafeHTML(cfg.Collections["queue"]) {
		t.Fatalf("expected queue to inherit serve.allow_unsafe_html=false")
	}

	// Override rule merge + template selection.
	sub := cfg.Collections["subdocs"]
	qRules := sub.EffectiveRules("2026-Q1.md")
	if qRules.Frontmatter.MatchSlug != "period" {
		t.Fatalf("base match_slug lost after override merge: %q", qRules.Frontmatter.MatchSlug)
	}
	if qRules.Frontmatter.MatchSlugGroups["year"] != 1 || qRules.Frontmatter.MatchSlugGroups["quarter"] != 2 {
		t.Fatalf("unexpected match_slug_groups: %+v", qRules.Frontmatter.MatchSlugGroups)
	}
	if !slices.Contains(qRules.Frontmatter.Required, "quarter") {
		t.Fatalf("expected merged required to contain quarter: %+v", qRules.Frontmatter.Required)
	}
	if !slices.Equal(qRules.Headings.Required, []string{"## Quarter Objectives"}) {
		t.Fatalf("unexpected headings.required: %+v", qRules.Headings.Required)
	}
	// Ensure base collection rules were NOT mutated.
	if slices.Contains(sub.Rules.Frontmatter.Required, "quarter") {
		t.Fatalf("override merge mutated base collection rules!")
	}
	if got := sub.EffectiveTemplate("2026-Q1.md"); got != "templates/quarterly.md" {
		t.Fatalf("EffectiveTemplate(2026-Q1.md) = %q, want templates/quarterly.md", got)
	}
	if got := sub.EffectiveTemplate("2026.md"); got != "templates/annual.md" {
		t.Fatalf("EffectiveTemplate(2026.md) = %q, want templates/annual.md", got)
	}
	if got := sub.EffectiveTemplate("other.md"); got != "templates/default-sub.md" {
		t.Fatalf("EffectiveTemplate(other.md) = %q, want templates/default-sub.md", got)
	}
	if !sub.MatchesAnyOverride("2026-Q1.md") || sub.MatchesAnyOverride("stray.md") {
		t.Fatalf("MatchesAnyOverride mismatch")
	}
}

func TestRulesIgnoreValidationAndOverrideMerge(t *testing.T) {
	cfg, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["notes/**", "journal/**"]
collections:
  notes:
    path: "notes"
    layout: "tree"
    rules:
      frontmatter:
        ignore_field: "meninx_ignore"
      word_count:
        min: 10
        max: 50
    overrides:
      - match: "archive/**"
        rules:
          ignore: ["orphans", "word_count"]
      - match: "long-note.md"
        rules:
          ignore: ["word_count"]
  journal:
    path: "journal"
    layout: "flat"
    rules:
      ignore: ["orphans"]
`), t.TempDir())
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	notes := cfg.Collections["notes"]
	if notes.Rules.Frontmatter.IgnoreField != "meninx_ignore" {
		t.Fatalf("IgnoreField = %q, want meninx_ignore", notes.Rules.Frontmatter.IgnoreField)
	}
	if notes.EffectiveRules("regular.md").Ignores("word_count") {
		t.Fatalf("regular.md should not ignore word_count")
	}
	archRules := notes.EffectiveRules("archive/2025/old.md")
	if !archRules.Ignores("orphans") || !archRules.Ignores("word_count") || archRules.Ignores("tags") {
		t.Fatalf("unexpected archive ignore rules: %+v", archRules.Ignore)
	}
	if !notes.EffectiveRules("long-note.md").Ignores("word_count") {
		t.Fatalf("long-note.md should ignore word_count")
	}
	if !cfg.Collections["journal"].Rules.Ignores("orphans") {
		t.Fatalf("journal should ignore orphans")
	}

	// Wildcard "*" suppresses every rule.
	starCfg, err := Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["scratch/**"] }
collections:
  scratch:
    path: "scratch"
    layout: "tree"
    rules:
      ignore: ["*"]
`), t.TempDir())
	if err != nil {
		t.Fatalf("Parse wildcard ignore failed: %v", err)
	}
	if !starCfg.Collections["scratch"].Rules.Ignores("word_count") || !starCfg.Collections["scratch"].Rules.Ignores("orphans") {
		t.Fatalf("wildcard ignore must suppress all rules")
	}

	// Unknown rule name must fail validation deterministically.
	_, err = Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      ignore: ["not_a_real_rule"]
`), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "not_a_real_rule") {
		t.Fatalf("expected invalid rule ignore error, got %v", err)
	}
}

func TestServeHomeCollectionsValidation(t *testing.T) {
	cfg, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["notes/**", "inbox.md"]
serve:
  home_collections: ["inbox", "inbox"]
collections:
  notes:
    path: "notes"
    layout: "flat"
  inbox:
    path: "inbox.md"
    layout: "single_file"
`), t.TempDir())
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if !slices.Equal(cfg.Serve.HomeCollections, []string{"inbox"}) {
		t.Fatalf("HomeCollections = %#v, want [inbox] (deduped)", cfg.Serve.HomeCollections)
	}
	if !cfg.IsHomeCollection("inbox") || cfg.IsHomeCollection("notes") {
		t.Fatalf("IsHomeCollection mismatch")
	}

	// Unknown home_collections entry must fail validation.
	_, err = Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
serve:
  home_collections: ["nonexistent"]
collections:
  notes: { path: "notes", layout: "flat" }
`), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "nonexistent") {
		t.Fatalf("expected unknown home_collections error, got %v", err)
	}
}

func TestBuildConfigParsingAndValidation(t *testing.T) {
	t.Run("valid complete build config with defaults and normalizations", func(t *testing.T) {
		cfg, err := Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["posts/**", "pages/**", "about.md"]
collections:
  posts:
    path: "posts"
    layout: "bundle"
    url_prefix: "/log/"
  pages:
    path: "pages"
    layout: "flat"
  about_single:
    path: "about.md"
    layout: "single_file"
build:
  collections: ["posts"]
  base_url: "HTTPS://example.com"
  title: "example.log"
  description: "Synthetic notes."
  author: "Example Author"
  image: "/images/og.webp"
  favicon: "/images/favicon.ico"
  footer: "© 2026 Example Author"
  static_dir: ".config/meninx/site/static"
  stylesheets:
    - ".config/meninx/site/styles/site.css"
  pages:
    - collection: "pages"
      slug: "now"
      url: "/now"
      nav: "Now"
    - collection: "about_single"
      url: "/about.html"
      nav: "About"
  links:
    - label: "GitHub"
      url: "https://github.com/example"
    - label: "Email"
      url: "mailto:author@example.com"
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cfg.Build == nil {
			t.Fatalf("expected non-nil Build")
		}
		if cfg.Build.BaseURL != "https://example.com/" {
			t.Fatalf("BaseURL = %q, want https://example.com/", cfg.Build.BaseURL)
		}
		if cfg.Build.OutDir != DefaultBuildOutDir {
			t.Fatalf("OutDir = %q, want %q", cfg.Build.OutDir, DefaultBuildOutDir)
		}
		if cfg.Build.Language != DefaultBuildLanguage {
			t.Fatalf("Language = %q, want %q", cfg.Build.Language, DefaultBuildLanguage)
		}
		if cfg.Build.EffectivePageSize() != DefaultBuildPageSize {
			t.Fatalf("PageSize = %d, want %d", cfg.Build.EffectivePageSize(), DefaultBuildPageSize)
		}
		if cfg.Build.UsesDefaultTheme() {
			t.Fatalf("expected custom theme mode when build.stylesheets set")
		}
		if !slices.Equal(cfg.Build.StylesheetPaths(), []string{".config/meninx/site/styles/site.css"}) {
			t.Fatalf("unexpected stylesheets: %#v", cfg.Build.StylesheetPaths())
		}
		if len(cfg.Build.Pages) != 2 || cfg.Build.Pages[0].URL != "/now/" || cfg.Build.Pages[1].URL != "/about.html" {
			t.Fatalf("unexpected pages: %+v", cfg.Build.Pages)
		}
	})

	t.Run("build.stylesheets tri-state and page_size zero", func(t *testing.T) {
		omitted, err := Parse([]byte(`
version: 1
scope: { mode: block, patterns: [] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  page_size: 0
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse omitted failed: %v", err)
		}
		if !omitted.Build.UsesDefaultTheme() || omitted.Build.StylesheetPaths() != nil {
			t.Fatalf("omitted build.stylesheets should use default theme")
		}
		if omitted.Build.EffectivePageSize() != 0 {
			t.Fatalf("page_size=0 should disable pagination, got %d", omitted.Build.EffectivePageSize())
		}

		bare, err := Parse([]byte(`
version: 1
scope: { mode: block, patterns: [] }
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  stylesheets: []
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse bare failed: %v", err)
		}
		if bare.Build.UsesDefaultTheme() || bare.Build.StylesheetPaths() == nil || len(bare.Build.StylesheetPaths()) != 0 {
			t.Fatalf("empty build.stylesheets should select bare mode")
		}
	})

	t.Run("rejects invalid build configurations", func(t *testing.T) {
		baseCols := `
version: 1
scope: { mode: block, patterns: [] }
collections:
  posts: { path: "posts", layout: "bundle" }
  pages: { path: "pages", layout: "flat" }
  single: { path: "about.md", layout: "single_file" }
`
		badCases := []struct {
			name    string
			build   string
			wantErr string
		}{
			{
				name:    "empty collections",
				build:   `build: { collections: [], base_url: "https://example.com/" }`,
				wantErr: "build.collections",
			},
			{
				name:    "unknown collection",
				build:   `build: { collections: ["missing"], base_url: "https://example.com/" }`,
				wantErr: "unknown collection",
			},
			{
				name:    "duplicate collection",
				build:   `build: { collections: ["posts", "posts"], base_url: "https://example.com/" }`,
				wantErr: "duplicate",
			},
			{
				name:    "single_file in build.collections",
				build:   `build: { collections: ["single"], base_url: "https://example.com/" }`,
				wantErr: "single_file",
			},
			{
				name:    "missing base_url",
				build:   `build: { collections: ["posts"] }`,
				wantErr: "base_url",
			},
			{
				name:    "base_url with subpath",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/blog/" }`,
				wantErr: "origin-only",
			},
			{
				name:    "base_url with query",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/?x=1" }`,
				wantErr: "query",
			},
			{
				name:    "base_url with fragment",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/#top" }`,
				wantErr: "fragment",
			},
			{
				name:    "base_url with non-http scheme",
				build:   `build: { collections: ["posts"], base_url: "ftp://example.com/" }`,
				wantErr: "scheme",
			},
			{
				name:    "base_url with userinfo",
				build:   `build: { collections: ["posts"], base_url: "https://user:pass@example.com/" }`,
				wantErr: "userinfo",
			},
			{
				name:    "out_dir dot rejected",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", out_dir: "." }`,
				wantErr: "out_dir",
			},
			{
				name:    "out_dir traversal rejected",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", out_dir: "../outside" }`,
				wantErr: "out_dir",
			},
			{
				name:    "out_dir .git rejected",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", out_dir: ".git/site" }`,
				wantErr: ".git",
			},
			{
				name:    "negative page_size",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", page_size: -1 }`,
				wantErr: "page_size",
			},
			{
				name:    "non-css stylesheet",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", stylesheets: ["styles/site.js"] }`,
				wantErr: ".css",
			},
			{
				name:    "static_dir traversal",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", static_dir: "../static" }`,
				wantErr: "static_dir",
			},
			{
				name:    "page referencing build.collections member",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"posts\", slug: \"a\", url: \"/a/\" }\n",
				wantErr: "already listed",
			},
			{
				name:    "page missing slug for non-single_file",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"pages\", url: \"/about/\" }\n",
				wantErr: "slug is required",
			},
			{
				name:    "page URL without leading slash",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"about/\" }\n",
				wantErr: "must start with /",
			},
			{
				name:    "page URL with parent traversal",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/a/../about/\" }\n",
				wantErr: "..",
			},
			{
				name:    "page URL reserved root",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/\" }\n",
				wantErr: "reserved",
			},
			{
				name:    "page URL reserved tags prefix",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/tags/custom/\" }\n",
				wantErr: "reserved",
			},
			{
				name:    "page URL reserved index.xml",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/index.xml\" }\n",
				wantErr: "reserved",
			},
			{
				name:    "page URL reserved sitemap.xml",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/sitemap.xml\" }\n",
				wantErr: "reserved",
			},
			{
				name:    "page URL reserved 404.html",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"single\", url: \"/404.html\" }\n",
				wantErr: "reserved",
			},
			{
				name:    "duplicate page URLs via /about/ and /about/index.html",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  pages:\n    - { collection: \"pages\", slug: \"a\", url: \"/about/\" }\n    - { collection: \"pages\", slug: \"b\", url: \"/about/index.html\" }\n",
				wantErr: "collides",
			},
			{
				name:    "link with javascript scheme",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  links:\n    - { label: \"Bad\", url: \"javascript:alert(1)\" }\n",
				wantErr: "scheme",
			},
			{
				name:    "link with data scheme",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  links:\n    - { label: \"Bad\", url: \"data:text/html,hi\" }\n",
				wantErr: "scheme",
			},
			{
				name:    "link missing label",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  links:\n    - { label: \"\", url: \"https://example.com\" }\n",
				wantErr: "label",
			},
			{
				name:    "unknown key inside build block rejected by KnownFields",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  bogus_key: true\n",
				wantErr: "bogus_key",
			},
			{
				name:    "build.image rejects protocol-relative URL",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", image: "//evil.example/a.png" }`,
				wantErr: "protocol-relative",
			},
			{
				name:    "build.favicon rejects tab-obfuscated javascript scheme",
				build:   "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  favicon: \"java\\tscript:alert(1)\"\n",
				wantErr: "control",
			},
			{
				name:    "build.image rejects file scheme",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", image: "file:` + `//example.com/test.webp" }`,
				wantErr: "disallowed url scheme",
			},
			{
				name:    "build.image rejects blob scheme",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", image: "blob:https://example.com/id" }`,
				wantErr: "disallowed url scheme",
			},
			{
				name:    "build.logo rejects javascript scheme",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", logo: "javascript:alert(1)" }`,
				wantErr: "disallowed url scheme",
			},
			{
				name:    "build.logo rejects protocol-relative URL",
				build:   `build: { collections: ["posts"], base_url: "https://example.com/", logo: "//evil.example/logo.svg" }`,
				wantErr: "protocol-relative",
			},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Parse([]byte(baseCols+tc.build+"\n"), t.TempDir())
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantErr)
				}
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
					t.Fatalf("error %q did not contain %q", err.Error(), tc.wantErr)
				}
			})
		}
	})

	t.Run("rejects malformed collection url_prefix", func(t *testing.T) {
		for _, badPref := range []string{"/log/../evil/", "//evil/", "/log?x=1", "/log#frag", "/log\\bad/"} {
			y := "version: 1\nscope: { mode: block, patterns: [] }\ncollections:\n  posts: { path: \"posts\", layout: \"flat\", url_prefix: \"" + strings.ReplaceAll(badPref, `\`, `\\`) + "\" }\n"
			if _, err := Parse([]byte(y), t.TempDir()); err == nil {
				t.Fatalf("expected url_prefix %q to fail validation", badPref)
			}
		}
	})
}

func TestEffectiveServeTitle(t *testing.T) {
	cortexDir := filepath.Join(t.TempDir(), "my-cortex")
	cfg, err := Parse([]byte(`
version: 1
scope: { mode: block, patterns: [] }
collections: { notes: { path: "notes", layout: "flat" } }
`), cortexDir)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := cfg.EffectiveServeTitle(); got != "my-cortex" {
		t.Fatalf("default EffectiveServeTitle() = %q, want %q", got, "my-cortex")
	}

	cfgExplicit, err := Parse([]byte(`
version: 1
scope: { mode: block, patterns: [] }
serve:
  title: "  Knowledge Base  "
collections: { notes: { path: "notes", layout: "flat" } }
`), cortexDir)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if got := cfgExplicit.EffectiveServeTitle(); got != "Knowledge Base" {
		t.Fatalf("explicit EffectiveServeTitle() = %q, want %q", got, "Knowledge Base")
	}

	emptyRoot := &Config{}
	if got := emptyRoot.EffectiveServeTitle(); got != "meninx" {
		t.Fatalf("fallback EffectiveServeTitle() = %q, want %q", got, "meninx")
	}
}

func TestServeAndBuildLogoValidation(t *testing.T) {
	cortexDir := t.TempDir()
	for _, validLogo := range []string{".config/brand.svg", "assets/logo.webp", "assets/logo.PNG"} {
		y := fmt.Sprintf(`
version: 1
scope: { mode: block, patterns: [] }
serve:
  logo: %q
collections: { posts: { path: "posts", layout: "flat" } }
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  logo: "/images/brand.png"
`, validLogo)
		cfg, err := Parse([]byte(y), cortexDir)
		if err != nil {
			t.Fatalf("expected valid serve.logo=%q to pass, got %v", validLogo, err)
		}
		if cfg.Serve.Logo != validLogo {
			t.Fatalf("Serve.Logo = %q, want %q", cfg.Serve.Logo, validLogo)
		}
		if cfg.Build.Logo != "/images/brand.png" {
			t.Fatalf("Build.Logo = %q, want /images/brand.png", cfg.Build.Logo)
		}
	}

	for _, badLogo := range []string{
		"../escape.svg",
		"/etc/logo.svg",
		".git/logo.svg",
		"assets/.git/logo.svg",
		"assets/logo.html",
		"assets/logo.js",
		"assets/logo.ico",
	} {
		y := fmt.Sprintf(`
version: 1
scope: { mode: block, patterns: [] }
serve:
  logo: %q
collections: { notes: { path: "notes", layout: "flat" } }
`, badLogo)
		if _, err := Parse([]byte(y), cortexDir); err == nil {
			t.Fatalf("expected serve.logo=%q to fail validation", badLogo)
		}
	}
}

func TestBuildAnalyticsCloudflareValidation(t *testing.T) {
	base := `
version: 1
scope: { mode: block, patterns: [] }
collections: { posts: { path: "posts", layout: "flat" } }
`

	t.Run("valid token and endpoint trimmed and exposed", func(t *testing.T) {
		cfg, err := Parse([]byte(base+`
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  analytics:
    cloudflare:
      token: "  SYNTHETIC_TEST_CF_TOKEN_000001  "
      endpoint: "  /cdn-cgi/rum  "
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if got := cfg.Build.CloudflareBeaconToken(); got != "SYNTHETIC_TEST_CF_TOKEN_000001" {
			t.Fatalf("CloudflareBeaconToken() = %q, want SYNTHETIC_TEST_CF_TOKEN_000001", got)
		}
		if got := cfg.Build.CloudflareBeaconEndpoint(); got != "/cdn-cgi/rum" {
			t.Fatalf("CloudflareBeaconEndpoint() = %q, want /cdn-cgi/rum", got)
		}

		httpsCfg, err := Parse([]byte(base+`
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001"
      endpoint: "https://rum.example.com:8443/cdn-cgi/rum"
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse https endpoint failed: %v", err)
		}
		if got := httpsCfg.Build.CloudflareBeaconEndpoint(); got != "https://rum.example.com:8443/cdn-cgi/rum" {
			t.Fatalf("CloudflareBeaconEndpoint() = %q", got)
		}

		ipv6Cfg, err := Parse([]byte(base+`
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001"
      endpoint: "https://[2001:db8::1]:8443/cdn-cgi/rum"
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse ipv6 https endpoint failed: %v", err)
		}
		if got := ipv6Cfg.Build.CloudflareBeaconEndpoint(); got != "https://[2001:db8::1]:8443/cdn-cgi/rum" {
			t.Fatalf("CloudflareBeaconEndpoint() = %q", got)
		}
	})

	t.Run("empty analytics block normalizes to nil", func(t *testing.T) {
		cfg, err := Parse([]byte(base+`
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  analytics: {}
`), t.TempDir())
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		if cfg.Build.Analytics != nil || cfg.Build.CloudflareBeaconToken() != "" {
			t.Fatalf("expected nil Analytics for empty block, got %+v", cfg.Build.Analytics)
		}
	})

	badCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "missing token",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare: {}\n",
			wantErr: "token is required",
		},
		{
			name:    "whitespace token",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"   \"\n",
			wantErr: "token is required",
		},
		{
			name:    "too short token",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"short\"\n",
			wantErr: "8-128",
		},
		{
			name:    "too long token",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"" + strings.Repeat("a", 129) + "\"\n",
			wantErr: "8-128",
		},
		{
			name:    "script breakout characters",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"abcdef01\\\"}'></script><script>alert(1)</script>\"\n",
			wantErr: "8-128",
		},
		{
			name:    "embedded whitespace",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC TOKEN 000001\"\n",
			wantErr: "8-128",
		},
		{
			name:    "unknown analytics provider rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    google:\n      id: \"G-TEST\"\n",
			wantErr: "google",
		},
		{
			name:    "endpoint protocol-relative rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"//evil.example/rum\"\n",
			wantErr: "endpoint",
		},
		{
			name:    "endpoint traversal rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"/cdn-cgi/../rum\"\n",
			wantErr: "endpoint",
		},
		{
			name:    "endpoint javascript scheme rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"javascript:alert(1)\"\n",
			wantErr: "endpoint",
		},
		{
			name:    "endpoint http scheme rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"http://rum.example.com/cdn-cgi/rum\"\n",
			wantErr: "endpoint",
		},
		{
			name:    "endpoint quote breakout rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"/rum\\\"}'></script>\"\n",
			wantErr: "disallowed",
		},
		{
			name:    "endpoint unicode nbsp rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com/cdn-cgi/rum\u00a0x\"\n",
			wantErr: "whitespace",
		},
		{
			name:    "endpoint unicode line separator rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com/cdn-cgi/rum\u2028x\"\n",
			wantErr: "whitespace",
		},
		{
			name:    "endpoint unicode paragraph separator rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com/cdn-cgi/rum\u2029x\"\n",
			wantErr: "whitespace",
		},
		{
			name:    "endpoint port zero rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com:0/cdn-cgi/rum\"\n",
			wantErr: "port",
		},
		{
			name:    "endpoint port out of range rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com:99999/cdn-cgi/rum\"\n",
			wantErr: "port",
		},
		{
			name:    "endpoint empty port rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://rum.example.com:/cdn-cgi/rum\"\n",
			wantErr: "port",
		},
		{
			name:    "endpoint ipv6 port out of range rejected",
			yaml:    "build:\n  collections: [\"posts\"]\n  base_url: \"https://example.com/\"\n  analytics:\n    cloudflare:\n      token: \"SYNTHETIC_TEST_CF_TOKEN_000001\"\n      endpoint: \"https://[2001:db8::1]:65536/cdn-cgi/rum\"\n",
			wantErr: "port",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(base+tc.yaml), t.TempDir())
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantErr)) {
				t.Fatalf("error %q did not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}
