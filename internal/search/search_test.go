package search

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/vault"
)

func writeSearchFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadSyntheticSearchVault(t *testing.T) *vault.Vault {
	t.Helper()
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
collections:
  notes:
    path: "notes"
    layout: "flat"
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        date_group: 1
        title_group: 2
        inline_tags_prefix: "tags:"
      markers:
        track: ["\\[(NOTE|TODO)\\]"]
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatal(err)
	}

	writeSearchFile(t, root, "notes/backpressure-queues.md", `---
title: Backpressure in Bounded Queues
tags: [engineering:queues, systems:reliability]
date: 2026-11-10
---
## Overview
Bounded channels propagate backpressure upstream before memory is exhausted.
`)
	writeSearchFile(t, root, "notes/queue-sizing.md", `---
title: Queue Sizing Heuristics
tags: [engineering:queues]
date: 2026-10-01
---
## Notes
Mentioning backpressure once in body text alongside latency targets at 192.0.2.5.
`)
	writeSearchFile(t, root, "notes/dns-caching.md", `---
title: DNS TTL Caching
tags: [networking:dns]
date: 2026-12-01
---
Unrelated note about example.com resolvers and ERR_4201 codes.
`)
	writeSearchFile(t, root, "journal/2026-12.md", `---
title: "2026-12 Journal"
period: "2026-12"
---
## 2026-12-05 — Queue backpressure benchmark
tags: engineering:queues, lab

Measured queue backpressure under synthetic burst load [NOTE].

## 2026-12-12 — DNS cache audit
tags: networking:dns

Checked example.com resolver TTL behavior.
`)

	v, err := vault.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSearchFieldWeightedBM25Ranking(t *testing.T) {
	v := loadSyntheticSearchVault(t)
	idx := Build(v)

	hits, err := idx.SearchDocs("backpressure", Options{})
	if err != nil {
		t.Fatalf("SearchDocs: %v", err)
	}
	if len(hits) < 2 {
		t.Fatalf("expected >= 2 hits for backpressure, got %+v", hits)
	}
	// Title + slug match must outrank body-only match.
	if hits[0].Doc.RelPath != "notes/backpressure-queues.md" {
		t.Fatalf("expected title/slug match first, got %q (score=%.3f) vs %q", hits[0].Doc.RelPath, hits[0].Score, hits[1].Doc.RelPath)
	}
	if hits[0].Snippet == "" {
		t.Fatalf("expected non-empty snippet")
	}
}

func TestSearchInlineOperatorsFiltersAndRegex(t *testing.T) {
	v := loadSyntheticSearchVault(t)
	idx := Build(v)

	// Inline operator: in:notes tag:engineering:queues since:2026-11-01
	hits, err := idx.SearchDocs("in:notes tag:engineering:queues since:2026-11-01 backpressure", Options{})
	if err != nil {
		t.Fatalf("SearchDocs: %v", err)
	}
	if len(hits) != 1 || hits[0].Doc.RelPath != "notes/backpressure-queues.md" {
		t.Fatalf("unexpected operator-filtered hits: %+v", hits)
	}

	// Regex mode matches exact error code.
	regHits, err := idx.SearchDocs(`ERR_\d{4}`, Options{Regex: true})
	if err != nil {
		t.Fatalf("SearchDocs regex: %v", err)
	}
	if len(regHits) != 1 || regHits[0].Doc.RelPath != "notes/dns-caching.md" {
		t.Fatalf("unexpected regex hits: %+v", regHits)
	}

	// Invalid regex returns error.
	if _, err := idx.SearchDocs(`[invalid`, Options{Regex: true}); err == nil {
		t.Fatalf("expected error on invalid regex")
	}
}

func TestSearchEntriesWithDateAndTagFilters(t *testing.T) {
	v := loadSyntheticSearchVault(t)
	idx := Build(v)

	hits, err := idx.SearchEntries("backpressure", Options{
		Collection: "journal",
		Since:      "2026-12-01",
		Until:      "2026-12-10",
		Tag:        "engineering:queues",
	})
	if err != nil {
		t.Fatalf("SearchEntries: %v", err)
	}
	if len(hits) != 1 || hits[0].Entry.Date != "2026-12-05" {
		t.Fatalf("unexpected entry hits: %+v", hits)
	}
}
