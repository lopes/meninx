package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func writeCLITestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeSyntheticCLICortex(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeCLITestFile(t, root, ".config/meninx/config.yaml", `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "journal/**"
    - "inbox.md"
tags:
  delimiter: ":"
collections:
  notes:
    path: "notes"
    layout: "flat"
    template: ".config/meninx/templates/note.md"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)+$"
      frontmatter:
        required: ["title", "tags"]
      tags:
        pattern: "^(eng|sec):[a-z0-9]+(-[a-z0-9]+)*$"
        workflow_tags: ["status:draft"]
        draft_tags: ["status:draft"]
        min: 1
      links:
        style: "markdown_only"
        allow_self: false
        require_md_target: true
        allowed_targets: ["notes", "posts"]
      orphans:
        warn: true
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    template: ".config/meninx/templates/post.md"
    rules:
      frontmatter:
        required: ["title", "description", "tags", "image"]
        equals: { image: "og.webp" }
        draft_field: "draft"
      tags:
        allowed_values: ["eng", "sec"]
        min: 1
      assets:
        match_extensions: [".webp", ".png"]
        required: ["og.webp"]
        allowed_extensions: [".webp"]
        max_bytes: 1024
        draft_skip: ["required", "allowed_extensions"]
  journal:
    path: "journal"
    layout: "flat"
    template: ".config/meninx/templates/journal.md"
    default_slug: "date:2006-01"
    rules:
      slug:
        pattern: "^(20\\d{2})-(0[1-9]|1[0-2])$"
      frontmatter:
        required: ["title", "period"]
        match_slug: "period"
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        date_group: 1
        title_group: 2
        validate_calendar_date: true
        require_period_match: true
        order: "asc"
        subheadings_min_level: 3
        inline_tags_prefix: "tags:"
      markers:
        track: ["\\[(NOTE|TODO)\\]"]
  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
    rules:
      frontmatter:
        required: ["title"]
      headings:
        required: ["## Queue"]
`)

	writeCLITestFile(t, root, ".config/meninx/templates/note.md", "---\ntitle: {{.Title}}\ntags: [eng:go, status:draft]\n---\nBody.\n")
	writeCLITestFile(t, root, ".config/meninx/templates/post.md", "---\ntitle: \"{{.Title}}\"\ndate: {{.Date}}\ndescription: \"TODO\"\ntags: [eng]\nimage: og.webp\ndraft: true\n---\n")
	writeCLITestFile(t, root, ".config/meninx/templates/journal.md", "---\ntitle: \"{{.Period}} Journal\"\nperiod: \"{{.Period}}\"\n---\n")

	writeCLITestFile(t, root, "notes/alpha-note.md", "---\ntitle: Alpha Backpressure\ntags: [eng:queues, status:draft]\n---\nSee [Beta](/notes/beta-note.md) and [Post](/posts/sample-post/index.md).\n")
	writeCLITestFile(t, root, "notes/beta-note.md", "---\ntitle: Beta Queue\ntags: [eng:queues, sec:audit]\n---\nBack to [Alpha](/notes/alpha-note.md).\n")
	writeCLITestFile(t, root, "posts/sample-post/index.md", "---\ntitle: Sample Post\ndescription: Synthetic post\ntags: [eng]\nimage: og.webp\ndraft: false\n---\nPublished content on backpressure.\n")
	writeCLITestFile(t, root, "posts/sample-post/og.webp", "SYNTHETIC_WEBP")
	writeCLITestFile(t, root, "journal/2026-12.md", "---\ntitle: \"2026-12 Journal\"\nperiod: \"2026-12\"\n---\n\n## 2026-12-01 — Synthetic event\ntags: eng:queues, lab\n\nInvestigated backpressure [NOTE]. See [Alpha](/notes/alpha-note.md).\n")
	writeCLITestFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n## Queue\n- Task one\n- Task two\n")

	return root
}

func TestCLIVerbsEndToEnd(t *testing.T) {
	root := makeSyntheticCLICortex(t)

	t.Run("check clean exits 0", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"check", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("check exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			OK     bool  `json:"ok"`
			Errors []any `json:"errors"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if !payload.OK || len(payload.Errors) != 0 {
			t.Fatalf("expected clean check, got %+v", payload)
		}
	})

	t.Run("stats --tags --links --json deterministic sorting and excludes workflow_tags", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"stats", "--tags", "--links", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("stats exited %d: stderr=%s", code, errBuf.String())
		}
		var payload struct {
			Summary struct {
				Docs       int `json:"docs"`
				Entries    int `json:"entries"`
				QueueItems int `json:"queue_items"`
			} `json:"summary"`
			Tags []struct {
				Tag   string `json:"tag"`
				Count int    `json:"count"`
			} `json:"tags"`
			Links []struct {
				File  string `json:"file"`
				Total int    `json:"total"`
			} `json:"links"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if payload.Summary.Docs != 5 || payload.Summary.Entries != 1 || payload.Summary.QueueItems != 2 {
			t.Fatalf("unexpected summary: %+v", payload.Summary)
		}
		for _, tc := range payload.Tags {
			if tc.Tag == "status:draft" {
				t.Fatalf("workflow tag status:draft must be excluded from stats --tags")
			}
		}
		if len(payload.Tags) == 0 || payload.Tags[0].Tag != "eng:queues" || payload.Tags[0].Count != 3 {
			t.Fatalf("expected eng:queues (3, including journal entry) first, got %+v", payload.Tags)
		}
		foundEntryOnlyTag := false
		for _, tc := range payload.Tags {
			if tc.Tag == "lab" && tc.Count == 1 {
				foundEntryOnlyTag = true
			}
		}
		if !foundEntryOnlyTag {
			t.Fatalf("expected dated-entry tag lab (1) in stats --tags, got %+v", payload.Tags)
		}
		if len(payload.Links) == 0 || payload.Links[0].File != "notes/alpha-note.md" {
			t.Fatalf("expected notes/alpha-note.md top linked, got %+v", payload.Links)
		}

		// Collection-scoped stats -c posts: 1 doc with 1 inbound link from notes/alpha-note.md and 0 outbound -> avg_links must be 1.0 (not 0.0).
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"stats", "-c", "posts", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("stats -c posts exited %d: stderr=%s", code, errBuf.String())
		}
		var scopedPayload struct {
			Summary struct {
				Docs     int     `json:"docs"`
				AvgLinks float64 `json:"avg_links"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(out.Bytes(), &scopedPayload); err != nil {
			t.Fatalf("invalid scoped stats JSON: %v\n%s", err, out.String())
		}
		if scopedPayload.Summary.Docs != 1 || scopedPayload.Summary.AvgLinks != 1.0 {
			t.Fatalf("scoped stats -c posts avg_links = %.2f (docs=%d), want 1.00", scopedPayload.Summary.AvgLinks, scopedPayload.Summary.Docs)
		}
	})

	t.Run("list -c journal --entries --json matches entry schema", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"list", "-c", "journal", "--entries", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("list exited %d: stderr=%s", code, errBuf.String())
		}
		var entries []struct {
			Collection string   `json:"collection"`
			File       string   `json:"file"`
			Date       string   `json:"date"`
			Title      string   `json:"title"`
			Tags       []string `json:"tags"`
			Markers    []string `json:"markers"`
			Links      []string `json:"links"`
			Body       string   `json:"body"`
			Line       int      `json:"line"`
		}
		if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if len(entries) != 1 || entries[0].Date != "2026-12-01" || entries[0].Collection != "journal" || entries[0].Line != 6 {
			t.Fatalf("unexpected entries: %+v", entries)
		}

		// search --entries --json must also expose line.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"search", "backpressure", "--entries", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("search --entries exited %d: stderr=%s", code, errBuf.String())
		}
		var searchEntries []struct {
			File string `json:"file"`
			Date string `json:"date"`
			Line int    `json:"line"`
		}
		if err := json.Unmarshal(out.Bytes(), &searchEntries); err != nil {
			t.Fatalf("invalid search --entries JSON: %v\n%s", err, out.String())
		}
		if len(searchEntries) != 1 || searchEntries[0].Line != 6 {
			t.Fatalf("expected search --entries line=6, got %+v", searchEntries)
		}
	})

	t.Run("search with positional arg before flags works", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"search", "backpressure", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("search exited %d: stderr=%s", code, errBuf.String())
		}
		var hits []struct {
			File  string  `json:"file"`
			Score float64 `json:"score"`
		}
		if err := json.Unmarshal(out.Bytes(), &hits); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if len(hits) < 2 || hits[0].File != "notes/alpha-note.md" {
			t.Fatalf("unexpected search hits: %+v", hits)
		}
	})

	t.Run("graph --format mermaid, dot, json", func(t *testing.T) {
		for _, format := range []string{"mermaid", "dot", "json"} {
			var out, errBuf bytes.Buffer
			code := run([]string{"graph", "--format", format}, &out, &errBuf, root)
			if code != 0 {
				t.Fatalf("graph %s exited %d: stderr=%s", format, code, errBuf.String())
			}
			s := out.String()
			switch format {
			case "mermaid":
				if !strings.Contains(s, "flowchart LR") || !strings.Contains(s, "-->") {
					t.Fatalf("unexpected mermaid output:\n%s", s)
				}
			case "dot":
				if !strings.Contains(s, "digraph") || !strings.Contains(s, "->") {
					t.Fatalf("unexpected dot output:\n%s", s)
				}
			case "json":
				if !strings.Contains(s, `"edges"`) || !strings.Contains(s, `"clusters"`) {
					t.Fatalf("unexpected json graph output:\n%s", s)
				}
			}
		}
	})

	t.Run("new --dry-run works with flags after positional args", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"new", "notes", "synthetic-test-slug", "--dry-run"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("new exited %d: stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "notes/synthetic-test-slug.md") || !strings.Contains(out.String(), "title: Synthetic Test Slug") {
			t.Fatalf("unexpected new --dry-run output:\n%s", out.String())
		}
	})

	t.Run("serve --dry-run resolves cortex root, collection dir, doc file, and zero-config folder", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"serve", "notes/alpha-note.md", "--dry-run"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("serve --dry-run failed: code=%d stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "http://127.0.0.1:1313/doc/notes/alpha-note") || !strings.Contains(out.String(), "theme: default") {
			t.Fatalf("unexpected serve --dry-run output:\n%s", out.String())
		}

		// Zero-config plain folder works with default theme.
		plain := t.TempDir()
		writeCLITestFile(t, plain, "hello.md", "# Hello Plain Folder\n\nSynthetic content.\n")
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"serve", plain, "--port", "1414", "--dry-run"}, &out, &errBuf, t.TempDir()); code != 0 {
			t.Fatalf("zero-config serve --dry-run failed: code=%d stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "http://127.0.0.1:1414/") || !strings.Contains(out.String(), "config: defaults") || !strings.Contains(out.String(), "theme: default") {
			t.Fatalf("unexpected zero-config serve output:\n%s", out.String())
		}
	})
}

func TestCLICheckStagedSemantics(t *testing.T) {
	root := makeSyntheticCLICortex(t)

	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Synthetic",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Synthetic",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-b", "main")
	git("config", "commit.gpgsign", "false")
	git("add", ".")
	git("commit", "-m", "initial")

	// Introduce an unstaged broken note in working tree.
	writeCLITestFile(t, root, "notes/broken-unstaged.md", "---\ntitle: Broken\n---\nNo tags.\n")

	// Stage ONLY a non-cortex file README.md -> check --staged MUST exit 0 (0 cortex files staged).
	writeCLITestFile(t, root, "README.md", "# Out of scope\n")
	git("add", "README.md")
	var out, errBuf bytes.Buffer
	if code := run([]string{"check", "--staged"}, &out, &errBuf, root); code != 0 {
		t.Fatalf("expected check --staged with 0 cortex files to exit 0, got %d: %s %s", code, out.String(), errBuf.String())
	}

	// Stage an oversized asset inside posts/sample-post/ -> maps to owning bundle posts/sample-post/index.md and fails!
	writeCLITestFile(t, root, "posts/sample-post/og.webp", strings.Repeat("A", 2048))
	git("add", "posts/sample-post/og.webp")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "--staged", "--json"}, &out, &errBuf, root); code != 1 {
		t.Fatalf("expected check --staged to fail on oversized staged bundle asset, got %d: %s %s", code, out.String(), errBuf.String())
	}
	// Must report posts/sample-post/index.md error, NOT notes/broken-unstaged.md!
	if strings.Contains(out.String(), "broken-unstaged.md") {
		t.Fatalf("check --staged leaked unstaged violation: %s", out.String())
	}
	if !strings.Contains(out.String(), "posts/sample-post/index.md") {
		t.Fatalf("expected staged bundle asset error mapped to posts/sample-post/index.md: %s", out.String())
	}

	// Stage BOTH posts/sample-post/index.md AND valid posts/sample-post/og.webp -> checked_files must deduplicate to 1!
	writeCLITestFile(t, root, "posts/sample-post/og.webp", "SYNTHETIC_WEBP_VALID")
	writeCLITestFile(t, root, "posts/sample-post/index.md", "---\ntitle: Sample Post Updated\ndescription: Synthetic post\ntags: [eng]\nimage: og.webp\ndraft: false\n---\nPublished content on backpressure.\n")
	git("add", "posts/sample-post/index.md", "posts/sample-post/og.webp")
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"check", "--staged", "--json"}, &out, &errBuf, root); code != 0 {
		t.Fatalf("expected clean check --staged on valid bundle + asset, got %d: %s %s", code, out.String(), errBuf.String())
	}
	var stagedPayload struct {
		OK           bool `json:"ok"`
		CheckedFiles int  `json:"checked_files"`
	}
	if err := json.Unmarshal(out.Bytes(), &stagedPayload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if !stagedPayload.OK || stagedPayload.CheckedFiles != 1 {
		t.Fatalf("expected checked_files=1 for staged bundle index + companion asset, got %+v", stagedPayload)
	}
}

func TestCLIStatsAndListRespectOrphanIgnores(t *testing.T) {
	root := t.TempDir()
	writeCLITestFile(t, root, ".config/meninx/config.yaml", `
version: 1
scope:
  mode: allow
  patterns: ["notes/**", "inbox.md"]
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      orphans:
        warn: true
        exempt_tags: ["random:*"]
  inbox:
    path: "inbox.md"
    layout: "single_file"
    rules:
      ignore: ["orphans"]
`)
	writeCLITestFile(t, root, "notes/unlinked-note.md", "---\ntitle: Unlinked\ntags: [eng:go]\n---\nBody.\n")
	writeCLITestFile(t, root, "notes/random-note.md", "---\ntitle: Random\ntags: [random:quote]\n---\nBody.\n")
	writeCLITestFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n- Queue item\n")

	var out, errBuf bytes.Buffer
	if code := run([]string{"stats", "--json"}, &out, &errBuf, root); code != 0 {
		t.Fatalf("stats exited %d: %s", code, errBuf.String())
	}
	var st struct {
		Summary struct {
			Orphans int `json:"orphans"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(out.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Summary.Orphans != 1 {
		t.Fatalf("Summary.Orphans = %d, want 1 (inbox ignored, random:* exempt)", st.Summary.Orphans)
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"list", "--orphan", "--json"}, &out, &errBuf, root); code != 0 {
		t.Fatalf("list --orphan exited %d: %s", code, errBuf.String())
	}
	var rows []struct {
		File string `json:"file"`
	}
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].File != "notes/unlinked-note.md" {
		t.Fatalf("list --orphan = %+v, want only notes/unlinked-note.md", rows)
	}
}

func TestCLIInspectConfigStatsInsightsAndListFilters(t *testing.T) {
	root := makeSyntheticCLICortex(t)

	t.Run("inspect resolves by path, bundle dir, collection/slug, and bare slug", func(t *testing.T) {
		for _, target := range []string{
			"notes/alpha-note.md",
			"notes/alpha-note",
			"alpha-note",
		} {
			var out, errBuf bytes.Buffer
			if code := run([]string{"inspect", target, "--json"}, &out, &errBuf, root); code != 0 {
				t.Fatalf("inspect %q exited %d: stdout=%s stderr=%s", target, code, out.String(), errBuf.String())
			}
			var doc struct {
				Collection string `json:"collection"`
				File       string `json:"file"`
				Title      string `json:"title"`
				Draft      bool   `json:"draft"`
				Inbound    []struct {
					File string `json:"file"`
				} `json:"inbound"`
				Outbound []struct {
					File string `json:"file"`
				} `json:"outbound"`
				Frontmatter map[string]any `json:"frontmatter"`
			}
			if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
				t.Fatalf("inspect %q invalid JSON: %v\n%s", target, err, out.String())
			}
			if doc.Collection != "notes" || doc.File != "notes/alpha-note.md" || doc.Title != "Alpha Backpressure" || !doc.Draft {
				t.Fatalf("inspect %q unexpected doc: %+v", target, doc)
			}
			if len(doc.Inbound) != 2 || len(doc.Outbound) != 2 {
				t.Fatalf("inspect %q expected 2 inbound (beta, journal) & 2 outbound (beta, sample-post), got in=%+v out=%+v", target, doc.Inbound, doc.Outbound)
			}
			if doc.Frontmatter["title"] != "Alpha Backpressure" {
				t.Fatalf("inspect %q missing frontmatter title: %+v", target, doc.Frontmatter)
			}
		}

		// Bundle directory resolution + bundle_files + plain-text output.
		var out, errBuf bytes.Buffer
		if code := run([]string{"inspect", "posts/sample-post", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("inspect posts/sample-post exited %d: %s", code, errBuf.String())
		}
		var postDoc struct {
			File        string `json:"file"`
			Description string `json:"description"`
			Image       string `json:"image"`
			BundleFiles []struct {
				Name string `json:"name"`
			} `json:"bundle_files"`
		}
		if err := json.Unmarshal(out.Bytes(), &postDoc); err != nil {
			t.Fatal(err)
		}
		if postDoc.File != "posts/sample-post/index.md" || postDoc.Description != "Synthetic post" || postDoc.Image != "og.webp" || len(postDoc.BundleFiles) != 1 {
			t.Fatalf("unexpected bundle inspect: %+v", postDoc)
		}

		out.Reset()
		errBuf.Reset()
		if code := run([]string{"inspect", "posts/sample-post"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("plain inspect exited %d: %s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "Sample Post") || !strings.Contains(out.String(), "Inbound (1):") {
			t.Fatalf("unexpected plain inspect output:\n%s", out.String())
		}
	})

	t.Run("inspect detects ambiguous bare slug across collections", func(t *testing.T) {
		ambRoot := t.TempDir()
		writeCLITestFile(t, ambRoot, ".config/meninx/config.yaml", `
version: 1
scope: { mode: allow, patterns: ["notes/**", "posts/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
  posts: { path: "posts", layout: "bundle", index_file: "index.md" }
`)
		writeCLITestFile(t, ambRoot, "notes/shared-slug.md", "---\ntitle: Note Copy\n---\nBody.\n")
		writeCLITestFile(t, ambRoot, "posts/shared-slug/index.md", "---\ntitle: Post Copy\n---\nBody.\n")

		var out, errBuf bytes.Buffer
		code := run([]string{"inspect", "shared-slug", "--json"}, &out, &errBuf, ambRoot)
		if code != 1 {
			t.Fatalf("expected exit 1 on ambiguous slug, got %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "ambiguous") || !strings.Contains(out.String(), "notes/shared-slug.md") {
			t.Fatalf("expected actionable ambiguous error listing candidates: %s", out.String())
		}
	})

	t.Run("config --json and scoped -c report active schema and collections", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"config", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("config exited %d: %s", code, errBuf.String())
		}
		var cfgResp struct {
			Version     int    `json:"version"`
			Source      string `json:"source"`
			CortexRoot  string `json:"cortex_root"`
			Collections []struct {
				Name   string `json:"name"`
				Layout string `json:"layout"`
				Rules  struct {
					Frontmatter struct {
						Required []string `json:"required"`
					} `json:"frontmatter"`
				} `json:"rules"`
			} `json:"collections"`
		}
		if err := json.Unmarshal(out.Bytes(), &cfgResp); err != nil {
			t.Fatalf("invalid config JSON: %v\n%s", err, out.String())
		}
		if cfgResp.Version != 1 || cfgResp.Source != "repo" || cfgResp.CortexRoot == "" || len(cfgResp.Collections) != 4 {
			t.Fatalf("unexpected config output: %+v", cfgResp)
		}
		if cfgResp.Collections[0].Name != "notes" || len(cfgResp.Collections[0].Rules.Frontmatter.Required) != 2 {
			t.Fatalf("unexpected notes collection schema: %+v", cfgResp.Collections[0])
		}

		// Collection-scoped config + plain text.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"config", "-c", "posts"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("config -c posts exited %d: %s", code, errBuf.String())
		}
		_, tablePart, found := strings.Cut(out.String(), "COLLECTION")
		if !found || !strings.Contains(tablePart, "posts") || strings.Contains(tablePart, "journal") {
			t.Fatalf("unexpected scoped config text:\n%s", out.String())
		}
	})

	t.Run("stats --insights --json exposes dashboard insights matching HTTP API", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"stats", "--insights", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("stats --insights exited %d: %s", code, errBuf.String())
		}
		var st struct {
			Summary struct {
				Docs         int     `json:"docs"`
				Connected    int     `json:"connected"`
				ConnectedPct float64 `json:"connected_pct"`
				MedianWords  int     `json:"median_words"`
				AvgWords     int     `json:"avg_words"`
			} `json:"summary"`
			Domains []struct {
				Tag   string `json:"tag"`
				Count int    `json:"count"`
			} `json:"domains"`
			TopHubs []struct {
				File   string `json:"file"`
				Degree int    `json:"degree"`
			} `json:"top_hubs"`
			WeakLinks []struct {
				File string `json:"file"`
			} `json:"weak_links"`
			LongestDocs []struct {
				File string `json:"file"`
			} `json:"longest_docs"`
		}
		if err := json.Unmarshal(out.Bytes(), &st); err != nil {
			t.Fatalf("invalid stats --insights JSON: %v\n%s", err, out.String())
		}
		if st.Summary.Docs != 5 || st.Summary.Connected != 4 || st.Summary.ConnectedPct != 80.0 {
			t.Fatalf("unexpected insights summary: %+v", st.Summary)
		}
		if len(st.TopHubs) == 0 || st.TopHubs[0].File != "notes/alpha-note.md" {
			t.Fatalf("expected alpha-note as top hub, got %+v", st.TopHubs)
		}
		if len(st.Domains) < 2 || len(st.LongestDocs) == 0 {
			t.Fatalf("expected domains and longest_docs populated: domains=%+v longest=%+v", st.Domains, st.LongestDocs)
		}

		// Plain text --insights renders cleanly.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"stats", "--insights"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("plain stats --insights exited %d: %s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "Top Connected Hubs:") || !strings.Contains(out.String(), "Alpha Backpressure") {
			t.Fatalf("expected hubs section in plain stats --insights:\n%s", out.String())
		}
	})

	t.Run("list supports --limit, --min-links, --max-links, --has-warnings, and description in JSON", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := run([]string{"list", "--sort", "links", "--limit", "2", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("list --limit exited %d: %s", code, errBuf.String())
		}
		var rows []struct {
			File        string `json:"file"`
			Description string `json:"description"`
			Links       int    `json:"links"`
		}
		if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].File != "notes/alpha-note.md" {
			t.Fatalf("expected top 2 linked docs starting with alpha-note, got %+v", rows)
		}

		out.Reset()
		errBuf.Reset()
		if code := run([]string{"list", "-c", "posts", "--min-links", "1", "--max-links", "1", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("list --min-links/--max-links exited %d: %s", code, errBuf.String())
		}
		rows = nil
		if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].File != "posts/sample-post/index.md" || rows[0].Description != "Synthetic post" {
			t.Fatalf("expected sample-post with description, got %+v", rows)
		}

		// Add an orphan warning note to verify --has-warnings.
		writeCLITestFile(t, root, "notes/lonely-note.md", "---\ntitle: Lonely Note\ntags: [eng:go]\n---\nIsolated note.\n")
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"list", "--has-warnings", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("list --has-warnings exited %d: %s", code, errBuf.String())
		}
		rows = nil
		if err := json.Unmarshal(out.Bytes(), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].File != "notes/lonely-note.md" {
			t.Fatalf("expected only notes/lonely-note.md with warning, got %+v", rows)
		}
	})
}

func makeSyntheticBuildCortex(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeCLITestFile(t, root, ".config/meninx/config.yaml", `
version: 1
scope:
  mode: allow
  patterns:
    - "posts/**"
    - "pages/**"
    - "notes/**"
collections:
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    rules:
      frontmatter:
        draft_field: "draft"
  pages:
    path: "pages"
    layout: "flat"
  notes:
    path: "notes"
    layout: "flat"
build:
  collections: ["posts"]
  base_url: "https://example.com/"
  out_dir: ".cache/site"
  title: "example.log"
  description: "Synthetic static site"
  author: "Example Author"
  static_dir: "static"
  pages:
    - collection: "pages"
      slug: "about"
      url: "/about/"
      nav: "About"
`)
	writeCLITestFile(t, root, "posts/first-post/index.md", "---\ntitle: First Post\ndate: 2026-02-01\ntags: [eng]\n---\nHello \\(x+1\\).\n")
	writeCLITestFile(t, root, "posts/draft-post/index.md", "---\ntitle: Draft Post\ndate: 2026-03-01\ndraft: true\ntags: [eng]\n---\nDraft.\n")
	writeCLITestFile(t, root, "pages/about.md", "---\ntitle: About\n---\nAbout [First](/log/first-post/).\n")
	writeCLITestFile(t, root, "notes/private.md", "---\ntitle: Private\n---\nSecret.\n")
	writeCLITestFile(t, root, "static/robots.txt", "User-agent: *\nAllow: /\n")
	return root
}

func TestCLIBuildAndServeSiteEndToEnd(t *testing.T) {
	root := makeSyntheticBuildCortex(t)

	t.Run("build --json writes deterministic site to default out_dir", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"build", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("build exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			OK             bool   `json:"ok"`
			OutDir         string `json:"out_dir"`
			BaseURL        string `json:"base_url"`
			Posts          int    `json:"posts"`
			Pages          int    `json:"pages"`
			Tags           int    `json:"tags"`
			Assets         int    `json:"assets"`
			FilesWritten   int    `json:"files_written"`
			HasMath        bool   `json:"has_math"`
			HasMermaid     bool   `json:"has_mermaid"`
			DraftsIncluded bool   `json:"drafts_included"`
			DurationMs     int64  `json:"duration_ms"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid build JSON: %v\n%s", err, out.String())
		}
		if !payload.OK || payload.OutDir != ".cache/site" || payload.BaseURL != "https://example.com/" ||
			payload.Posts != 1 || payload.Pages != 1 || payload.Tags != 1 || !payload.HasMath || payload.HasMermaid || payload.DraftsIncluded || payload.FilesWritten == 0 {
			t.Fatalf("unexpected build JSON payload: %+v", payload)
		}
		if _, err := os.Stat(filepath.Join(root, ".cache", "site", "log", "first-post", "index.html")); err != nil {
			t.Fatalf("missing generated post HTML: %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, ".cache", "site", "log", "draft-post", "index.html")); !os.IsNotExist(err) {
			t.Fatalf("draft post must not exist without --drafts")
		}
	})

	t.Run("build --out external dir with --clean --drafts --base-url", func(t *testing.T) {
		extOut := filepath.Join(t.TempDir(), "public")
		writeCLITestFile(t, extOut, "stale.html", "remove me")

		var out, errBuf bytes.Buffer
		code := run([]string{"build", "--out", extOut, "--clean", "--drafts", "--base-url", "https://preview.example.com", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("build exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			OK             bool   `json:"ok"`
			BaseURL        string `json:"base_url"`
			Posts          int    `json:"posts"`
			DraftsIncluded bool   `json:"drafts_included"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if !payload.OK || payload.BaseURL != "https://preview.example.com/" || payload.Posts != 2 || !payload.DraftsIncluded {
			t.Fatalf("unexpected external build payload: %+v", payload)
		}
		if _, err := os.Stat(filepath.Join(extOut, "stale.html")); !os.IsNotExist(err) {
			t.Fatalf("expected --clean to remove stale.html")
		}
		if _, err := os.Stat(filepath.Join(extOut, "log", "draft-post", "index.html")); err != nil {
			t.Fatalf("expected draft post emitted with --drafts: %v", err)
		}
	})

	t.Run("build plain text output and config --json includes build section", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"build"}, &out, &errBuf, root)
		if code != 0 || !strings.Contains(out.String(), "built ") || !strings.Contains(out.String(), ".cache/site") {
			t.Fatalf("unexpected plain build output (code=%d): stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}

		out.Reset()
		errBuf.Reset()
		if code := run([]string{"config", "--json"}, &out, &errBuf, root); code != 0 {
			t.Fatalf("config --json exited %d: %s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), `"build"`) || !strings.Contains(out.String(), `"https://example.com/"`) {
			t.Fatalf("config --json missing build section:\n%s", out.String())
		}
	})

	t.Run("serve --site --dry-run runs in RAM without writing out_dir", func(t *testing.T) {
		freshRoot := makeSyntheticBuildCortex(t)
		var out, errBuf bytes.Buffer
		code := run([]string{"serve", "--site", "--port", "1415", "--dry-run"}, &out, &errBuf, freshRoot)
		if code != 0 {
			t.Fatalf("serve --site --dry-run exited %d: stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "mode: site") || !strings.Contains(out.String(), "http://127.0.0.1:1415/") || !strings.Contains(out.String(), "posts: 1") {
			t.Fatalf("unexpected serve --site --dry-run output:\n%s", out.String())
		}
		if _, err := os.Stat(filepath.Join(freshRoot, ".cache", "site")); !os.IsNotExist(err) {
			t.Fatalf("serve --site must never write files to disk")
		}

		out.Reset()
		errBuf.Reset()
		code = run([]string{"serve", "--site", "--drafts", "--dry-run"}, &out, &errBuf, freshRoot)
		if code != 0 || !strings.Contains(out.String(), "posts: 2") || !strings.Contains(out.String(), "drafts: true") {
			t.Fatalf("unexpected serve --site --drafts output (code=%d):\n%s\n%s", code, out.String(), errBuf.String())
		}

		// Leading and trailing --json on serve --dry-run (workspace & --site).
		for _, args := range [][]string{
			{"--json", "serve", "--dry-run", "--port", "1416"},
			{"serve", "--dry-run", "--port", "1416", "--json"},
		} {
			out.Reset()
			errBuf.Reset()
			if code := run(args, &out, &errBuf, freshRoot); code != 0 {
				t.Fatalf("%v exited %d: stdout=%s stderr=%s", args, code, out.String(), errBuf.String())
			}
			var payload struct {
				OK   bool   `json:"ok"`
				Mode string `json:"mode"`
				URL  string `json:"url"`
				Docs int    `json:"docs"`
			}
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("%v invalid JSON: %v\n%s", args, err, out.String())
			}
			if !payload.OK || payload.Mode != "workspace" || payload.URL != "http://127.0.0.1:1416/" || payload.Docs == 0 {
				t.Fatalf("%v unexpected payload: %+v", args, payload)
			}
		}

		for _, args := range [][]string{
			{"--json", "serve", "--site", "--drafts", "--dry-run", "--port", "1417"},
			{"serve", "--site", "--drafts", "--dry-run", "--port", "1417", "--json"},
		} {
			out.Reset()
			errBuf.Reset()
			if code := run(args, &out, &errBuf, freshRoot); code != 0 {
				t.Fatalf("%v exited %d: stdout=%s stderr=%s", args, code, out.String(), errBuf.String())
			}
			var payload struct {
				OK     bool   `json:"ok"`
				Mode   string `json:"mode"`
				URL    string `json:"url"`
				Posts  int    `json:"posts"`
				Pages  int    `json:"pages"`
				Files  int    `json:"files"`
				Drafts bool   `json:"drafts"`
			}
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("%v invalid JSON: %v\n%s", args, err, out.String())
			}
			if !payload.OK || payload.Mode != "site" || payload.URL != "http://127.0.0.1:1417/" || payload.Posts != 2 || payload.Pages != 1 || payload.Files == 0 || !payload.Drafts {
				t.Fatalf("%v unexpected site payload: %+v", args, payload)
			}
		}
	})

	t.Run("build --no-analytics suppresses beacon and config surfaces endpoint", func(t *testing.T) {
		analyticsRoot := makeSyntheticBuildCortex(t)
		cfgPath := filepath.Join(analyticsRoot, ".config", "meninx", "config.yaml")
		origCfg, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		withAnalytics := string(origCfg) + `  analytics:
    cloudflare:
      token: "SYNTHETIC_TEST_CF_TOKEN_000001"
      endpoint: "/cdn-cgi/rum"
`
		if err := os.WriteFile(cfgPath, []byte(withAnalytics), 0o644); err != nil {
			t.Fatal(err)
		}

		// meninx config text output must surface analytics provider and endpoint.
		var out, errBuf bytes.Buffer
		if code := run([]string{"config"}, &out, &errBuf, analyticsRoot); code != 0 {
			t.Fatalf("config exited %d: %s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "analytics=cloudflare endpoint=/cdn-cgi/rum") {
			t.Fatalf("config text output missing analytics endpoint:\n%s", out.String())
		}

		// Default build emits beacon with spa:false and send.to.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"build", "--clean", "--json"}, &out, &errBuf, analyticsRoot); code != 0 {
			t.Fatalf("build exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var defaultPayload struct {
			OK                bool `json:"ok"`
			AnalyticsDisabled bool `json:"analytics_disabled"`
		}
		if err := json.Unmarshal(out.Bytes(), &defaultPayload); err != nil {
			t.Fatal(err)
		}
		if !defaultPayload.OK || defaultPayload.AnalyticsDisabled {
			t.Fatalf("unexpected default build payload: %+v", defaultPayload)
		}
		indexHTML, err := os.ReadFile(filepath.Join(analyticsRoot, ".cache", "site", "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		wantBeacon := `data-cf-beacon='{"token":"SYNTHETIC_TEST_CF_TOKEN_000001","spa":false,"send":{"to":"/cdn-cgi/rum"}}'`
		if !strings.Contains(string(indexHTML), wantBeacon) {
			t.Fatalf("default build index.html missing expected beacon %q:\n%s", wantBeacon, string(indexHTML))
		}

		// build --no-analytics suppresses beacon across all HTML files and reports analytics_disabled in JSON.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"build", "--clean", "--no-analytics", "--json"}, &out, &errBuf, analyticsRoot); code != 0 {
			t.Fatalf("build --no-analytics exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var noAnalyticsPayload struct {
			OK                bool `json:"ok"`
			AnalyticsDisabled bool `json:"analytics_disabled"`
		}
		if err := json.Unmarshal(out.Bytes(), &noAnalyticsPayload); err != nil {
			t.Fatal(err)
		}
		if !noAnalyticsPayload.OK || !noAnalyticsPayload.AnalyticsDisabled {
			t.Fatalf("expected analytics_disabled=true in JSON payload, got %+v", noAnalyticsPayload)
		}
		noAnalyticsHTML, err := os.ReadFile(filepath.Join(analyticsRoot, ".cache", "site", "index.html"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(noAnalyticsHTML), "cloudflareinsights.com") || strings.Contains(string(noAnalyticsHTML), "data-cf-beacon") {
			t.Fatalf("build --no-analytics leaked beacon into index.html:\n%s", string(noAnalyticsHTML))
		}
	})
}

func TestCLITagRefactorE2E(t *testing.T) {
	root := makeSyntheticCLICortex(t)

	// Record original bytes of alpha-note.md to prove read-only commands never mutate disk.
	alphaPath := filepath.Join(root, "notes", "alpha-note.md")
	origAlpha, err := os.ReadFile(alphaPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("default preview summary does not mutate disk", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"tag", "rename", "eng:queues", "eng:pipelines"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("tag rename exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), "notes/alpha-note.md") ||
			!strings.Contains(out.String(), "notes/beta-note.md") ||
			!strings.Contains(out.String(), "journal/2026-12.md") ||
			!strings.Contains(out.String(), "eng:queues -> eng:pipelines") {
			t.Fatalf("unexpected preview output:\n%s", out.String())
		}
		afterAlpha, err := os.ReadFile(alphaPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(origAlpha, afterAlpha) {
			t.Fatalf("meninx tag mutated files on disk!")
		}
	})

	t.Run("--json returns complete structured plan with diff", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"tag", "rename", "eng:queues", "eng:pipelines", "-c", "notes", "--json"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("tag rename --json exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			OK           bool   `json:"ok"`
			Operation    string `json:"operation"`
			Collection   string `json:"collection"`
			FilesChanged int    `json:"files_changed"`
			TagsChanged  int    `json:"tags_changed"`
			Diff         string `json:"diff"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if !payload.OK || payload.Operation != "rename" || payload.Collection != "notes" || payload.FilesChanged != 2 || payload.TagsChanged != 2 {
			t.Fatalf("unexpected JSON plan: %+v", payload)
		}
		if !strings.Contains(payload.Diff, "diff --git a/notes/alpha-note.md b/notes/alpha-note.md") {
			t.Fatalf("missing diff in JSON payload:\n%s", payload.Diff)
		}
		if strings.Contains(payload.Diff, "journal/2026-12.md") {
			t.Fatalf("-c notes leaked journal file into diff:\n%s", payload.Diff)
		}
	})

	t.Run("--diff pipes cleanly into git apply and passes meninx check", func(t *testing.T) {
		// Initialize git repo for git apply verification.
		runGit := func(args ...string) {
			cmd := exec.Command("git", args...)
			cmd.Dir = root
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
			}
		}
		runGit("init", "-q")
		runGit("config", "user.email", "test@example.com")
		runGit("config", "user.name", "Synthetic Test")
		runGit("add", ".")
		runGit("commit", "-q", "--no-gpg-sign", "-m", "baseline")

		var out, errBuf bytes.Buffer
		code := run([]string{"tag", "rename", "--prefix", "eng", "sec", "--diff"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("tag rename --prefix --diff exited %d: stderr=%s", code, errBuf.String())
		}
		if out.Len() == 0 {
			t.Fatalf("expected non-empty unified diff")
		}

		applyCmd := exec.Command("git", "apply", "-")
		applyCmd.Dir = root
		applyCmd.Stdin = bytes.NewReader(out.Bytes())
		if applyOut, err := applyCmd.CombinedOutput(); err != nil {
			t.Fatalf("git apply failed: %v\n%s\ndiff:\n%s", err, string(applyOut), out.String())
		}

		// After applying valid eng -> sec rename, meninx check must pass with 0 errors!
		out.Reset()
		errBuf.Reset()
		checkCode := run([]string{"check", "--json"}, &out, &errBuf, root)
		if checkCode != 0 {
			t.Fatalf("meninx check failed after applying patch (code=%d):\n%s\n%s", checkCode, out.String(), errBuf.String())
		}
	})

	t.Run("remove tag with -- and no-op returns exit 0", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"tag", "remove", "--json", "--", "-nonexistent-tag"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("no-op tag remove exited %d: stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			OK           bool   `json:"ok"`
			FilesChanged int    `json:"files_changed"`
			Diff         string `json:"diff"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON: %v\n%s", err, out.String())
		}
		if !payload.OK || payload.FilesChanged != 0 || payload.Diff != "" {
			t.Fatalf("unexpected no-op payload: %+v", payload)
		}
	})
}

func TestResolveVersionFallback(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		bi   *debug.BuildInfo
		ok   bool
		want string
	}{
		{
			name: "ldflags override wins over build info",
			raw:  "v0.4.2",
			bi:   &debug.BuildInfo{Main: debug.Module{Version: "v0.4.1"}},
			ok:   true,
			want: "v0.4.2",
		},
		{
			name: "go install module version used when version is default",
			raw:  defaultVersion,
			bi:   &debug.BuildInfo{Main: debug.Module{Version: "v0.4.1"}},
			ok:   true,
			want: "v0.4.1",
		},
		{
			name: "devel build falls back to clean vcs revision",
			raw:  defaultVersion,
			bi: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abcdef1234567890"},
					{Key: "vcs.modified", Value: "false"},
				},
			},
			ok:   true,
			want: defaultVersion + "+abcdef1",
		},
		{
			name: "devel build marks dirty vcs revision",
			raw:  defaultVersion,
			bi: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abcdef1234567890"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			ok:   true,
			want: defaultVersion + "+abcdef1-dirty",
		},
		{
			name: "missing build info falls back to default",
			raw:  defaultVersion,
			bi:   nil,
			ok:   false,
			want: defaultVersion,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveVersion(tc.raw, tc.bi, tc.ok); got != tc.want {
				t.Fatalf("resolveVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}
