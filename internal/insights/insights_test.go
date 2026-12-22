package insights

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
)

func writeTestDoc(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestComputeCortexAndScopedInsights(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `version: 1
scope:
  mode: allow
  patterns: ["notes/**", "posts/**"]
tags:
  delimiter: ":"
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      frontmatter:
        required: ["title", "tags"]
      orphans:
        warn: true
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    rules:
      ignore: ["orphans"]
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	writeTestDoc(t, root, "notes/hub-note.md", "---\ntitle: Hub Note\ntags: [eng:go, sec:rules]\n---\nLinks [Weak](weak-note.md) and [Post](/posts/demo-post/index.md).\n")
	writeTestDoc(t, root, "notes/weak-note.md", "---\ntitle: Weak Note\ntags: [eng:go]\n---\nShort body.\n")
	writeTestDoc(t, root, "notes/orphan-note.md", "---\ntitle: Orphan Note\ntags: [sec:triage]\n---\nIsolated note with enough words to distinguish longest from shortest document easily here.\n")
	writeTestDoc(t, root, "posts/demo-post/index.md", "---\ntitle: Demo Post\ntags: [eng]\n---\nBack to [Hub](/notes/hub-note.md).\n")

	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	g := graph.Build(v)
	rep := rules.Evaluate(v, g)

	full := Compute(v, g, rep, "")
	if full.Summary.Docs != 4 || full.Summary.Connected != 3 || full.Summary.Orphans != 1 || full.Summary.Isolated != 1 {
		t.Fatalf("unexpected full summary: %+v", full.Summary)
	}
	if full.Summary.ConnectedPct != 75.0 || full.Summary.Clusters != 1 {
		t.Fatalf("unexpected connected_pct/clusters: %+v", full.Summary)
	}
	if len(full.TopHubs) == 0 || full.TopHubs[0].File != "notes/hub-note.md" {
		t.Fatalf("expected hub-note as top hub, got %+v", full.TopHubs)
	}
	if full.WeakLinksTotal != 1 || full.WeakLinks[0].File != "notes/weak-note.md" {
		t.Fatalf("expected weak-note as 1-link weak doc, got total=%d rows=%+v", full.WeakLinksTotal, full.WeakLinks)
	}
	if full.OrphansTotal != 1 || full.Orphans[0].File != "notes/orphan-note.md" {
		t.Fatalf("expected orphan-note in orphans, got total=%d rows=%+v", full.OrphansTotal, full.Orphans)
	}
	if len(full.Domains) != 2 || full.Domains[0].Tag != "eng" {
		t.Fatalf("unexpected tag domains: %+v", full.Domains)
	}
	if len(full.LongestDocs) == 0 || full.LongestDocs[0].File != "notes/orphan-note.md" {
		t.Fatalf("unexpected longest docs: %+v", full.LongestDocs)
	}

	scoped := Compute(v, g, rep, "notes")
	if scoped.Collection != "notes" || scoped.Summary.Docs != 3 || len(scoped.Collections) != 1 || scoped.Collections[0].Name != "notes" {
		t.Fatalf("unexpected scoped report: %+v", scoped)
	}
}
