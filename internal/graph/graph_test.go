package graph

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/vault"
)

func writeGraphFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGraphLinkResolutionDeduplicationAndClusters(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "journal/**"
collections:
  notes:
    path: "notes"
    layout: "flat"
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    rules:
      links:
        ignore_prefixes: ["/decks/"]
  journal:
    path: "journal"
    layout: "flat"
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatal(err)
	}

	// Note A links to Note B twice (sibling + vault-root), to Post 1 via /log/ and via /posts/,
	// to itself (self-link excluded from edges), to an external URL (ignored), and to a broken target.
	writeGraphFile(t, root, "notes/note-a.md", `---
title: Note A
---
Links to [B sibling](note-b.md) and [B root](/notes/note-b.md#heading).
Links to [Post via prefix](/log/first-post/) and [Self](note-a.md).
Links to [External](https://example.com) and [Anchor](#top) and [Broken](/notes/does-not-exist.md).
Image ![ignored](missing.webp).
`)
	// Note B links to Note A via wikilink and to Post 1 via ../ traversal.
	writeGraphFile(t, root, "notes/note-b.md", `---
title: Note B
---
Back to [[note-a]] and relative [Post](../posts/first-post/index.md).
`)
	// Post 1 links to ignored prefix /decks/talk-1 and has no other links.
	writeGraphFile(t, root, "posts/first-post/index.md", `---
title: First Post
---
See [Slides](/decks/sample-deck/).
`)
	// Isolated orphan note.
	writeGraphFile(t, root, "notes/orphan-note.md", `---
title: Orphan Note
---
No links here.
`)

	v, err := vault.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	g := Build(v)

	// Deduplicated outbound from note-a: note-b and first-post (NO self-link, NO duplicate note-b).
	wantOutA := []string{"notes/note-b.md", "posts/first-post/index.md"}
	if got := g.Outbound["notes/note-a.md"]; !slices.Equal(got, wantOutA) {
		t.Fatalf("Outbound[note-a] = %#v, want %#v", got, wantOutA)
	}

	// Inbound to first-post: both note-a (via /log/first-post/) and note-b (via ../posts/first-post/index.md).
	wantInPost := []string{"notes/note-a.md", "notes/note-b.md"}
	if got := g.Inbound["posts/first-post/index.md"]; !slices.Equal(got, wantInPost) {
		t.Fatalf("Inbound[first-post] = %#v, want %#v", got, wantInPost)
	}

	// Wikilink from note-b resolved to note-a.
	if got := g.Inbound["notes/note-a.md"]; !slices.Equal(got, []string{"notes/note-b.md"}) {
		t.Fatalf("Inbound[note-a] = %#v, want [notes/note-b.md]", got)
	}

	// Ignored /decks/ link on first-post must NOT appear in ResolvedLinks.
	if len(g.ResolvedLinks["posts/first-post/index.md"]) != 0 {
		t.Fatalf("expected /decks/ to be ignored, got %+v", g.ResolvedLinks["posts/first-post/index.md"])
	}

	// Verify self-link, broken link, parent traversal, and wikilink metadata captured for rule engine.
	var sawSelf, sawBroken, sawPrefix bool
	for _, rl := range g.ResolvedLinks["notes/note-a.md"] {
		if rl.IsSelf {
			sawSelf = true
		}
		if !rl.Resolved {
			sawBroken = true
		}
		if rl.MatchedURLPrefix && rl.TargetDoc != nil && rl.TargetDoc.RelPath == "posts/first-post/index.md" {
			sawPrefix = true
		}
	}
	if !sawSelf || !sawBroken || !sawPrefix {
		t.Fatalf("missing link flags on note-a: self=%v broken=%v prefix=%v (%+v)", sawSelf, sawBroken, sawPrefix, g.ResolvedLinks["notes/note-a.md"])
	}

	var sawParentTrav, sawWiki bool
	for _, rl := range g.ResolvedLinks["notes/note-b.md"] {
		if rl.HasParentTraversal {
			sawParentTrav = true
		}
		if rl.IsWikilink && rl.Resolved {
			sawWiki = true
		}
	}
	if !sawParentTrav || !sawWiki {
		t.Fatalf("missing link flags on note-b: parentTrav=%v wiki=%v", sawParentTrav, sawWiki)
	}

	// Orphan check.
	if !g.IsOrphan("notes/orphan-note.md") {
		t.Fatalf("expected orphan-note to be orphan")
	}
	if g.IsOrphan("posts/first-post/index.md") {
		t.Fatalf("first-post has inbound links, must not be orphan")
	}

	// Connected clusters: {note-a, note-b, first-post} (size 3) and {orphan-note} (size 1).
	clusters := g.Clusters()
	if len(clusters) != 2 || len(clusters[0]) != 3 || len(clusters[1]) != 1 {
		t.Fatalf("unexpected clusters: %#v", clusters)
	}
}
