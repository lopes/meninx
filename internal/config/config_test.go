package config

import (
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
		if cfg.VaultRoot != root {
			t.Fatalf("VaultRoot = %q, want %q", cfg.VaultRoot, root)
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
		if cfg.VaultRoot != root {
			t.Fatalf("VaultRoot = %q, want %q", cfg.VaultRoot, root)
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
		repo := filepath.Join(outer, "vault")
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
		if cfg.Source != SourceRepo || cfg.Serve.Port != 2003 || cfg.VaultRoot != repo {
			t.Fatalf("got source=%q port=%d root=%q", cfg.Source, cfg.Serve.Port, cfg.VaultRoot)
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
		if cfg.Serve.Port != 2001 || cfg.VaultRoot != repo {
			t.Fatalf("expected .config/meninx/config.yaml priority, got port=%d root=%q", cfg.Serve.Port, cfg.VaultRoot)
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
