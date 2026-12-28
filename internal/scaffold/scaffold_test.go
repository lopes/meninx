package scaffold

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lopes/meninx/internal/config"
)

func writeTemplate(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScaffoldExclusiveCreateDefaultSlugAndTargetDerivedVars(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "journal/**"
    - "career/**"
collections:
  notes:
    path: "notes"
    layout: "flat"
    template: "templates/note.md"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)+$"
        max_length: 40
      frontmatter:
        max_length:
          title: 20
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    template: "templates/post.md"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)*$"
  journal:
    path: "journal"
    layout: "flat"
    template: "templates/journal.md"
    default_slug: "date:2006-01"
    rules:
      slug:
        pattern: "^(20\\d{2})-(0[1-9]|1[0-2])$"
  checkpoints:
    path: "career/checkpoints"
    layout: "flat"
    strict_overrides: true
    rules:
      slug:
        pattern: "^(20\\d{2})(?:-Q([1-4]))?$"
    overrides:
      - match: "20[0-9][0-9]-Q[1-4].md"
        template: "templates/quarterly.md"
      - match: "20[0-9][0-9].md"
        template: "templates/annual.md"
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatal(err)
	}

	writeTemplate(t, root, "templates/note.md", "---\ntitle: {{.Title}}\n---\nSlug: {{.Slug}}\n")
	writeTemplate(t, root, "templates/post.md", "---\ntitle: \"{{.Title}}\"\ndate: {{.Date}}\n---\n")
	writeTemplate(t, root, "templates/journal.md", "---\ntitle: \"{{.Period}} Journal\"\nperiod: \"{{.Period}}\"\n---\n")
	writeTemplate(t, root, "templates/quarterly.md", "P={{.Period}} Y={{.Year}} NY={{.NextYear}} Q={{.Quarter}} C={{if eq .Quarter \"4\"}}Q4-{{.Year}}{{else}}Q{{.Quarter}}{{end}}\n")
	writeTemplate(t, root, "templates/annual.md", "P={{.Period}} Y={{.Year}} NY={{.NextYear}}\n")

	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("target-derived quarterly checkpoint in 2027 from Dec 2026", func(t *testing.T) {
		res, err := Create(cfg, Options{
			Collection: "checkpoints",
			Target:     "2027-Q1.md", // optional .md stripped
			DryRun:     true,
			Now:        now,
		})
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		if res.RelPath != "career/checkpoints/2027-Q1.md" {
			t.Fatalf("RelPath = %q", res.RelPath)
		}
		want := "P=2027-Q1 Y=2027 NY=2028 Q=1 C=Q1\n"
		if res.Content != want {
			t.Fatalf("Content = %q, want %q", res.Content, want)
		}
		// DryRun must NOT touch disk.
		if _, err := os.Stat(res.AbsPath); !os.IsNotExist(err) {
			t.Fatalf("dry-run should not create file")
		}
	})

	t.Run("target-derived Q4 and annual checkpoints", func(t *testing.T) {
		resQ4, err := Create(cfg, Options{Collection: "checkpoints", Target: "2027-Q4", DryRun: true, Now: now})
		if err != nil {
			t.Fatalf("Q4 Create failed: %v", err)
		}
		if resQ4.Content != "P=2027-Q4 Y=2027 NY=2028 Q=4 C=Q4-2027\n" {
			t.Fatalf("unexpected Q4 content: %q", resQ4.Content)
		}

		resAnn, err := Create(cfg, Options{Collection: "checkpoints", Target: "2027", DryRun: true, Now: now})
		if err != nil {
			t.Fatalf("Annual Create failed: %v", err)
		}
		if resAnn.Content != "P=2027 Y=2027 NY=2028\n" {
			t.Fatalf("unexpected annual content: %q", resAnn.Content)
		}
	})

	t.Run("removed personal TargetWindow variable fails template execution", func(t *testing.T) {
		badRoot := t.TempDir()
		badCfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["quarters/**"] }
collections:
  quarters:
    path: "quarters"
    layout: "flat"
    template: "templates/bad.md"
`), badRoot)
		if err != nil {
			t.Fatal(err)
		}
		writeTemplate(t, badRoot, "templates/bad.md", "{{.TargetWindow}}\n")
		_, err = Create(badCfg, Options{Collection: "quarters", Target: "2027-Q1", DryRun: true, Now: now})
		if !errors.Is(err, ErrTemplate) {
			t.Fatalf("expected ErrTemplate for removed TargetWindow var, got %v", err)
		}
	})

	t.Run("journal expands default_slug date:2006-01", func(t *testing.T) {
		res, err := Create(cfg, Options{Collection: "journal", DryRun: false, Now: now})
		if err != nil {
			t.Fatalf("journal Create failed: %v", err)
		}
		if res.RelPath != "journal/2026-12.md" {
			t.Fatalf("RelPath = %q, want journal/2026-12.md", res.RelPath)
		}
		if !strings.Contains(res.Content, `period: "2026-12"`) {
			t.Fatalf("unexpected journal content: %q", res.Content)
		}
		// Second create MUST fail (O_CREATE|O_EXCL non-mutation).
		if _, err := Create(cfg, Options{Collection: "journal", DryRun: false, Now: now}); err == nil {
			t.Fatalf("expected exclusive create error on existing journal file")
		}
	})

	t.Run("note title auto-truncated to frontmatter.max_length.title and bad slug rejected", func(t *testing.T) {
		if _, err := Create(cfg, Options{Collection: "notes", Target: "singleword", DryRun: true, Now: now}); err == nil {
			t.Fatalf("expected slug validation error for singleword")
		}
		res, err := Create(cfg, Options{Collection: "notes", Target: "very-long-synthetic-note-title", DryRun: true, Now: now})
		if err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		if !strings.Contains(res.Content, "title: Very Long Synthetic\n") && len(strings.Split(res.Content, "\n")[1]) > len("title: ")+20 {
			t.Fatalf("expected title truncated to <=20 chars, got: %q", res.Content)
		}
	})

	t.Run("bundle create makes directory + index.md and fails if bundle dir exists", func(t *testing.T) {
		res, err := Create(cfg, Options{Collection: "posts", Target: "demo-post", DryRun: false, Now: now})
		if err != nil {
			t.Fatalf("bundle Create failed: %v", err)
		}
		if res.RelPath != "posts/demo-post/index.md" {
			t.Fatalf("RelPath = %q", res.RelPath)
		}
		if _, err := os.Stat(res.AbsPath); err != nil {
			t.Fatalf("expected created bundle file: %v", err)
		}
		// Repeating create MUST fail.
		if _, err := Create(cfg, Options{Collection: "posts", Target: "demo-post", DryRun: false, Now: now}); err == nil {
			t.Fatalf("expected failure when bundle directory already exists")
		}
	})

	t.Run("rejects symlinked template and symlinked target directory escaping cortex root", func(t *testing.T) {
		outside := t.TempDir()
		outsideTpl := filepath.Join(outside, "leak.md")
		if err := os.WriteFile(outsideTpl, []byte("OUTSIDE_SECRET"), 0o644); err != nil {
			t.Fatal(err)
		}

		symRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(symRoot, "templates"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideTpl, filepath.Join(symRoot, "templates", "leak.md")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(symRoot, "notes")); err != nil {
			t.Fatal(err)
		}
		symCfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    template: "templates/leak.md"
`), symRoot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Create(symCfg, Options{Collection: "notes", Target: "test-note", DryRun: true, Now: now}); err == nil {
			t.Fatalf("expected symlinked template escape to fail")
		}

		// Now use a valid local template, but collection dir itself is a symlink outside cortex root.
		writeTemplate(t, symRoot, "templates/ok.md", "---\ntitle: {{.Title}}\n---\n")
		symCfg2, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    template: "templates/ok.md"
`), symRoot)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Create(symCfg2, Options{Collection: "notes", Target: "escape-write", DryRun: false, Now: now}); err == nil {
			t.Fatalf("expected writing through symlinked collection dir outside root to fail")
		}
		if _, err := os.Stat(filepath.Join(outside, "escape-write.md")); !os.IsNotExist(err) {
			t.Fatalf("file must not be created outside cortex root")
		}
	})

	t.Run("validates layout tree max_depth upfront before touching disk", func(t *testing.T) {
		treeRoot := t.TempDir()
		treeCfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["docs/**"] }
collections:
  docs:
    path: "docs"
    layout: "tree"
    max_depth: 2
`), treeRoot)
		if err != nil {
			t.Fatal(err)
		}

		// Depth 2 ("guides/intro.md") is within max_depth: 2 -> succeeds.
		res, err := Create(treeCfg, Options{Collection: "docs", Target: "guides/intro", DryRun: true, Now: now})
		if err != nil {
			t.Fatalf("expected depth 2 to succeed, got: %v", err)
		}
		if res.RelPath != "docs/guides/intro.md" {
			t.Fatalf("RelPath = %q, want docs/guides/intro.md", res.RelPath)
		}

		// Depth 3 ("guides/deep/too-far.md") exceeds max_depth: 2 -> fails upfront with ErrInvalidTarget.
		if _, err := Create(treeCfg, Options{Collection: "docs", Target: "guides/deep/too-far", DryRun: false, Now: now}); err == nil {
			t.Fatalf("expected max_depth violation error for depth 3 target")
		} else if !errors.Is(err, ErrInvalidTarget) || !strings.Contains(err.Error(), "max_depth") {
			t.Fatalf("expected ErrInvalidTarget max_depth error, got: %v", err)
		}
		if _, err := os.Stat(filepath.Join(treeRoot, "docs", "guides", "deep", "too-far.md")); !os.IsNotExist(err) {
			t.Fatalf("file exceeding max_depth must not be created on disk")
		}
	})
}
