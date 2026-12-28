package cortex

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lopes/meninx/internal/config"
)

func writeCortexFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestFrontmatterParsingAndScalarCoercion(t *testing.T) {
	raw := []byte("---\ntitle: \"Synthetic Checkpoint\"\nperiod: 2026-Q1\nyear: 2026\nquarter: 1\nupdated: 2026-03-15\ndraft: true\ntags:\n  - alpha:beta\n  - status:draft\n---\n\nBody text here.\n")

	fm, body, offset, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("ParseFrontmatter failed: %v", err)
	}
	if offset != 12 {
		t.Fatalf("BodyLineOffset = %d, want 12", offset)
	}
	if body != "\nBody text here.\n" {
		t.Fatalf("unexpected body: %q", body)
	}

	checks := map[string]string{
		"title":   "Synthetic Checkpoint",
		"period":  "2026-Q1",
		"year":    "2026",
		"quarter": "1",
		"updated": "2026-03-15",
		"draft":   "true",
	}
	for k, want := range checks {
		got, ok := CoerceScalar(fm[k])
		if !ok || got != want {
			t.Fatalf("CoerceScalar(%q) = (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}

	tags := ExtractYAMLTags(fm["tags"])
	if !slices.Equal(tags, []string{"alpha:beta", "status:draft"}) {
		t.Fatalf("ExtractYAMLTags = %#v", tags)
	}
}

func TestFrontmatterInlineTagsAndNoFrontmatter(t *testing.T) {
	raw := []byte("---\ntitle: Inline Tags\ntags: [one:two, three:four]\n---\nHello world.\n")
	fm, _, _, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got := ExtractYAMLTags(fm["tags"]); !slices.Equal(got, []string{"one:two", "three:four"}) {
		t.Fatalf("tags = %#v", got)
	}

	// File without frontmatter must succeed with nil map.
	fm2, body2, offset2, err := ParseFrontmatter([]byte("# Just a heading\n\nParagraph.\n"))
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if fm2 != nil || offset2 != 1 || body2 != "# Just a heading\n\nParagraph.\n" {
		t.Fatalf("unexpected no-frontmatter parse: fm=%v offset=%d body=%q", fm2, offset2, body2)
	}
}

func TestGoldmarkASTExtractionIgnoresCodeImagesAndFootnoteLinks(t *testing.T) {
	md := `## Intro

Regular link to [Note One](/notes/note-one.md#sec) and sibling [Note Two](note-two.md).
Angle link [Angle](<spaced note.md>).
External [Example](https://example.com/page) and [Mail](mailto:test@example.com) and [Anchor](#intro).
Image should be ignored: ![Diagram](diagram.webp).
Footnote-style link MUST NOT be mistaken for wikilink: [[1](https://example.com/ref)].
Real wikilink: [[target-slug]] and aliased [[alpha_beta_gamma|Display Label]].
Inline code ignored: ` + "`[Fake](/notes/fake.md)` `[[fake-wiki]]` `[TODO: ignored]`" + `.

` + "```bash\n# Not a heading\n## Also not a heading\n[FakeCode](/notes/fake-code.md)\n[[fake-code-wiki]]\n[VERIFY: ignored in code]\n```" + `

Marker outside code: [VERIFY: check synthetic metric].

## Queue
- First item
- Second item
  - Nested item

## Sources
- [Source Link](/posts/sample-post/index.md)
`
	astInfo := ExtractMarkdownAST(md, 1, []string{`\[VERIFY:[^\]]*\]`, `\[TODO:[^\]]*\]`}, false)

	// Headings: must NOT include # comments from fenced code block.
	var gotHeadings []string
	for _, h := range astInfo.Headings {
		gotHeadings = append(gotHeadings, h.Raw)
	}
	wantHeadings := []string{"## Intro", "## Queue", "## Sources"}
	if !slices.Equal(gotHeadings, wantHeadings) {
		t.Fatalf("Headings = %#v, want %#v", gotHeadings, wantHeadings)
	}

	// Links: ast.Link + Wikilinks only; NO ast.Image, NO code spans/blocks, NO footnote false wikilinks.
	var gotLinks []string
	var gotWiki []string
	for _, l := range astInfo.Links {
		if l.IsWikilink {
			gotWiki = append(gotWiki, l.Target)
		} else {
			gotLinks = append(gotLinks, l.RawTarget)
		}
	}
	wantLinks := []string{
		"/notes/note-one.md#sec",
		"note-two.md",
		"spaced note.md",
		"https://example.com/page",
		"mailto:test@example.com",
		"#intro",
		"https://example.com/ref",
		"/posts/sample-post/index.md",
	}
	if !slices.Equal(gotLinks, wantLinks) {
		t.Fatalf("Markdown links = %#v, want %#v", gotLinks, wantLinks)
	}
	wantWiki := []string{"target-slug", "alpha_beta_gamma"}
	if !slices.Equal(gotWiki, wantWiki) {
		t.Fatalf("Wikilinks = %#v, want %#v", gotWiki, wantWiki)
	}

	// Markers: only outside code spans/blocks.
	if len(astInfo.Markers) != 1 || astInfo.Markers[0].Text != "[VERIFY: check synthetic metric]" {
		t.Fatalf("Markers = %#v, want single VERIFY marker", astInfo.Markers)
	}

	// List section count for "## Queue".
	if got := astInfo.SectionListItems["## Queue"]; got != 3 {
		t.Fatalf("SectionListItems[## Queue] = %d, want 3", got)
	}

	// Word count with exclude_sections: "## Sources" excluded.
	wcAll := CountProseWords("## Intro\n\none two three four\n\n## Sources\n\nfive six seven\n", nil)
	wcExcl := CountProseWords("## Intro\n\none two three four\n\n## Sources\n\nfive six seven\n", []string{"## Sources"})
	if wcAll != 11 || wcExcl != 6 {
		t.Fatalf("CountProseWords all=%d excl=%d, want 11 and 6", wcAll, wcExcl)
	}
}

func TestEntriesParserValidationAndInlineTags(t *testing.T) {
	trueVal := true
	dateGrp := 1
	titleGrp := 2
	minLevel := 3
	rules := config.EntryRules{
		HeadingPattern:       `^## (20\d{2}-\d{2}-\d{2})(?: — (.+))?$`,
		DateGroup:            &dateGrp,
		TitleGroup:           &titleGrp,
		ValidateCalendarDate: &trueVal,
		RequirePeriodMatch:   &trueVal,
		Order:                "asc",
		SubheadingsMinLevel:  &minLevel,
		InlineTagsPrefix:     "tags:",
	}

	t.Run("valid chronological entries with inline tags and code fence", func(t *testing.T) {
		body := `## 2026-12-01 — First synthetic log
tags: engineering:go, homelab

Checked synthetic packet filter at 192.0.2.10 [NOTE].
See [sample note](/notes/sample-note.md).

` + "```markdown\n## 2099-99-99 — Fake heading in code block\n```" + `

### Details
Subheading level 3 is allowed.

## 2026-12-01 — Same day second entry
No inline tags here.

## 2026-12-16
Body without title.
`
		entries, issues := ParseEntries(body, 5, "2026-12", "journal", "journal/2026-12.md", rules, []string{`\[(NOTE|TODO|VERIFY)(?::[^\]]*)?\]`}, false, nil)
		if len(issues) != 0 {
			t.Fatalf("expected 0 entry issues, got %+v", issues)
		}
		if len(entries) != 3 {
			t.Fatalf("len(entries) = %d, want 3", len(entries))
		}
		if entries[0].Date != "2026-12-01" || entries[0].Title != "First synthetic log" {
			t.Fatalf("unexpected entry[0]: %+v", entries[0])
		}
		if !slices.Equal(entries[0].Tags, []string{"engineering:go", "homelab"}) {
			t.Fatalf("entry[0].Tags = %#v", entries[0].Tags)
		}
		if !slices.Equal(entries[0].Markers, []string{"[NOTE]"}) {
			t.Fatalf("entry[0].Markers = %#v", entries[0].Markers)
		}
		if !slices.Equal(entries[0].Links, []string{"/notes/sample-note.md"}) {
			t.Fatalf("entry[0].Links = %#v", entries[0].Links)
		}
		if entries[2].Date != "2026-12-16" || entries[2].Title != "" {
			t.Fatalf("unexpected entry[2]: %+v", entries[2])
		}
	})

	t.Run("detects bad calendar date, period mismatch, bad order, and non-entry H2", func(t *testing.T) {
		body := `## 2026-12-15 — Mid month
First entry.

## 2026-12-10 — Out of order
Earlier date violates asc.

## 2026-02-30 — Invalid date
Not a real calendar day.

## 2026-11-20 — Wrong period
Wrong month for 2026-12.

## Random Non-Entry Heading
Should fail subheadings_min_level: 3.
`
		_, issues := ParseEntries(body, 5, "2026-12", "journal", "journal/2026-12.md", rules, nil, false, nil)
		for _, iss := range issues {
			if iss.Line < 5 {
				t.Fatalf("expected file-relative line >= 5 with bodyLineOffset=5, got %+v", iss)
			}
		}
		if len(issues) < 4 {
			t.Fatalf("expected >= 4 entry issues (order, calendar date, period, non-entry H2), got %+v", issues)
		}
	})

	t.Run("mixed topic and dated H2 closes open dated entry cleanly when subheadings_min_level omitted", func(t *testing.T) {
		mixedRules := config.EntryRules{
			HeadingPattern:       `^## (20\d{2}-\d{2}-\d{2})(?: — (.+))?$`,
			DateGroup:            &dateGrp,
			TitleGroup:           &titleGrp,
			ValidateCalendarDate: &trueVal,
			RequirePeriodMatch:   &trueVal,
			Order:                "asc",
			InlineTagsPrefix:     "tags:",
		}
		body := `## Topic Alpha
Intro notes before any dated entry [NOTE].

### Topic Alpha Sub
More non-entry content.

## 2026-12-02 — First Dated Entry
tags: eng:go

Body of first dated entry.

### Sub Under First
Still belongs to first dated entry.

## Topic Beta
Must NOT be swallowed into first dated entry [TODO].
See [ignored](/notes/should-not-leak.md).

` + "```text\n## 2026-12-99 — Fake inside topic code block\n```" + `

## 2026-12-10 — Second Dated Entry
Body of second dated entry.
`
		entries, issues := ParseEntries(body, 4, "2026-12", "journal", "journal/2026-12.md", mixedRules, []string{`\[(NOTE|TODO)\]`}, false, nil)
		if len(issues) != 0 {
			t.Fatalf("expected 0 issues in mixed mode, got %+v", issues)
		}
		if len(entries) != 2 {
			t.Fatalf("len(entries) = %d, want 2", len(entries))
		}
		if entries[0].Date != "2026-12-02" || entries[0].Title != "First Dated Entry" {
			t.Fatalf("unexpected entry[0]: %+v", entries[0])
		}
		if strings.Contains(entries[0].Body, "Topic Beta") || strings.Contains(entries[0].Body, "Must NOT be swallowed") {
			t.Fatalf("entry[0].Body swallowed following non-entry H2 section:\n%s", entries[0].Body)
		}
		if !strings.Contains(entries[0].Body, "Sub Under First") {
			t.Fatalf("entry[0].Body missing valid H3 subsection:\n%s", entries[0].Body)
		}
		if len(entries[0].Markers) != 0 || len(entries[0].Links) != 0 {
			t.Fatalf("entry[0] leaked markers/links from following topic section: markers=%v links=%v", entries[0].Markers, entries[0].Links)
		}
		if entries[1].Date != "2026-12-10" || entries[1].Body != "Body of second dated entry." {
			t.Fatalf("unexpected entry[1]: %+v", entries[1])
		}
	})
}

func TestEntriesHonorInlineHashtagsIgnorePrefixesAndPeriodGuard(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["journal/**"]
tags:
  delimiter: ":"
  inline_hashtags: true
collections:
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## ([0-9-]+)(?: — (.+))?$"
        date_group: 1
        title_group: 2
        validate_calendar_date: false
        require_period_match: true
        inline_tags_prefix: "tags:"
      links:
        ignore_prefixes: ["/decks/", "/static/"]
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	writeCortexFile(t, root, "journal/2026-12.md", `---
title: "2026-12 Journal"
period: "2026-12"
---
## 2026-12-05 — Hashtags and Links
tags: eng:go

Investigated #sec:triage and #eng:go behavior.
Links: [Valid](/notes/a.md), [IgnoredDeck](/decks/slide-1/), [IgnoredStatic](/static/ref.pdf), [Ext](https://example.com).

## 2026 — Too Short For Period
Should still fail require_period_match even with validate_calendar_date=false.
`)

	v, err := Load(cfg)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	doc := v.ByRelPath["journal/2026-12.md"]
	if doc == nil {
		t.Fatalf("journal/2026-12.md not loaded")
	}
	if len(doc.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(doc.Entries))
	}
	if !slices.Equal(doc.Entries[0].Tags, []string{"eng:go", "sec:triage"}) {
		t.Fatalf("entry[0].Tags = %#v, want [eng:go sec:triage]", doc.Entries[0].Tags)
	}
	if !slices.Equal(doc.Entries[0].Links, []string{"/notes/a.md"}) {
		t.Fatalf("entry[0].Links = %#v, want [/notes/a.md] (ignoring /decks/ and /static/)", doc.Entries[0].Links)
	}
	if len(doc.EntryIssues) != 1 || !strings.Contains(doc.EntryIssues[0].Message, "does not match file period") {
		t.Fatalf("expected 1 period mismatch issue for short date '2026' when validate_calendar_date=false, got %+v", doc.EntryIssues)
	}
}

func TestLoadCortexScopeLayoutsAndNestedCollections(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "career/**"
    - "inbox.md"
collections:
  notes:
    path: "notes"
    layout: "flat"
  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    allow_auxiliary_md_pattern: "^_.*\\.md$"
    forbidden_extensions: [".qmd"]
  career:
    path: "career"
    layout: "flat"
    required_files: ["plan.md"]
  checkpoints:
    path: "career/checkpoints"
    layout: "flat"
  inbox:
    path: "inbox.md"
    layout: "single_file"
    count_list_section: "## Queue"
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	// Out-of-scope file must be ignored completely.
	writeCortexFile(t, root, "README.md", "# Ignored readme\n")
	writeCortexFile(t, root, ".git/HEAD", "ref: refs/heads/main\n")

	// Flat collection with valid file + non-md file (ignored) + undeclared subdir (layout issue).
	writeCortexFile(t, root, "notes/sample-note.md", "---\ntitle: Sample Note\ntags: [eng:go]\n---\nHello.\n")
	writeCortexFile(t, root, "notes/scratch.txt", "ignored non-md")
	writeCortexFile(t, root, "notes/stray-dir/bad.md", "---\ntitle: Bad\n---\n")

	// Bundle collection with valid bundle + auxiliary _notes.md + companion asset + invalid extra md + forbidden .qmd + loose root md + missing index dir.
	writeCortexFile(t, root, "posts/hello-world/index.md", "---\ntitle: Hello\ndraft: true\n---\nBody.\n")
	writeCortexFile(t, root, "posts/hello-world/_notes.md", "auxiliary draft notes")
	writeCortexFile(t, root, "posts/hello-world/og.webp", "SYNTHETIC_WEBP_BYTES")
	writeCortexFile(t, root, "posts/hello-world/extra.md", "disallowed extra md")
	writeCortexFile(t, root, "posts/hello-world/legacy.qmd", "forbidden qmd")
	writeCortexFile(t, root, "posts/loose.md", "disallowed loose root md")
	writeCortexFile(t, root, "posts/empty-bundle/photo.webp", "missing index.md")

	// Nested flat collection: career/checkpoints is allowed under career; career/stray is rejected.
	writeCortexFile(t, root, "career/plan.md", "---\ntitle: Plan\n---\nPlan body.\n")
	writeCortexFile(t, root, "career/checkpoints/2026-Q1.md", "---\ntitle: 2026 Q1\nperiod: 2026-Q1\n---\nCheckpoint.\n")
	writeCortexFile(t, root, "career/stray/nope.md", "bad subdir")

	// Single file collection.
	writeCortexFile(t, root, "inbox.md", "---\ntitle: Inbox\n---\n## Queue\n- Item one\n- Item two\n")

	v, err := Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}

	// Verify ownership & loaded docs.
	if _, ok := v.ByRelPath["README.md"]; ok {
		t.Fatalf("README.md should be excluded by allow scope")
	}
	if doc := v.ByRelPath["career/checkpoints/2026-Q1.md"]; doc == nil || doc.Collection != "checkpoints" {
		t.Fatalf("expected checkpoints ownership, got %+v", doc)
	}
	if doc := v.ByRelPath["career/plan.md"]; doc == nil || doc.Collection != "career" {
		t.Fatalf("expected career ownership, got %+v", doc)
	}
	if doc := v.ByRelPath["posts/hello-world/index.md"]; doc == nil || doc.Slug != "hello-world" || len(doc.BundleFiles) != 1 || doc.BundleFiles[0].Name != "og.webp" {
		t.Fatalf("unexpected bundle doc: %+v", doc)
	}
	if _, ok := v.ByRelPath["posts/hello-world/_notes.md"]; ok {
		t.Fatalf("auxiliary _notes.md must not be indexed as a document")
	}
	if doc := v.ByRelPath["inbox.md"]; doc == nil || doc.ListSectionCount != 2 {
		t.Fatalf("expected inbox ListSectionCount=2, got %+v", doc)
	}

	// Expect layout issues for: notes/stray-dir, posts/hello-world/extra.md, posts/hello-world/legacy.qmd,
	// posts/loose.md, posts/empty-bundle, career/stray.
	// career/checkpoints must NOT produce a layout issue on career!
	var issuePaths []string
	for _, iss := range v.LayoutIssues {
		issuePaths = append(issuePaths, iss.Path)
	}
	for _, want := range []string{
		"notes/stray-dir",
		"posts/hello-world/extra.md",
		"posts/hello-world/legacy.qmd",
		"posts/loose.md",
		"posts/empty-bundle",
		"career/stray",
	} {
		if !slices.Contains(issuePaths, want) {
			t.Fatalf("missing expected layout issue for %q; got %#v", want, v.LayoutIssues)
		}
	}
	if slices.Contains(issuePaths, "career/checkpoints") {
		t.Fatalf("declared child collection career/checkpoints must not be flagged as stray subdir")
	}
}

func TestCortexLoadConfinesSymlinksInsideRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "outside.md")
	if err := os.WriteFile(secretPath, []byte("---\ntitle: Outside Secret\n---\nDO_NOT_READ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCortexFile(t, root, "notes/legit.md", "---\ntitle: Legit\n---\nOK.\n")
	if err := os.Symlink(secretPath, filepath.Join(root, "notes", "escaped.md")); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`), root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.ByRelPath["notes/escaped.md"]; ok {
		t.Fatalf("symlink escaping cortex root must not be indexed")
	}
	if _, ok := v.ByRelPath["notes/legit.md"]; !ok {
		t.Fatalf("legit document should still be indexed")
	}
}

func TestSplitFrontmatterBounds(t *testing.T) {
	t.Run("UTF-8 BOM and CRLF", func(t *testing.T) {
		raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte("---\r\ntitle: Bom\r\ntags: [a, b]\r\n---\r\nBody.\r\n")...)
		fmStart, fmEnd, bodyStart, bodyLine, hasFM := SplitFrontmatterBounds(raw)
		if !hasFM {
			t.Fatalf("expected hasFM=true")
		}
		if got := string(raw[fmStart:fmEnd]); got != "title: Bom\r\ntags: [a, b]\r\n" {
			t.Fatalf("fm slice = %q", got)
		}
		if got := string(raw[bodyStart:]); got != "Body.\r\n" {
			t.Fatalf("body slice = %q", got)
		}
		if bodyLine != 5 {
			t.Fatalf("bodyLine = %d, want 5", bodyLine)
		}
	})

	t.Run("closing delimiter at EOF without trailing newline", func(t *testing.T) {
		raw := []byte("---\ntags: [a]\n---")
		fmStart, fmEnd, bodyStart, bodyLine, hasFM := SplitFrontmatterBounds(raw)
		if !hasFM {
			t.Fatalf("expected hasFM=true")
		}
		if got := string(raw[fmStart:fmEnd]); got != "tags: [a]\n" {
			t.Fatalf("fm slice = %q", got)
		}
		if bodyStart != len(raw) {
			t.Fatalf("bodyStart = %d, want %d", bodyStart, len(raw))
		}
		if bodyLine != 4 {
			t.Fatalf("bodyLine = %d, want 4", bodyLine)
		}
	})

	t.Run("no frontmatter", func(t *testing.T) {
		raw := []byte("# Heading\nBody\n")
		_, _, bodyStart, bodyLine, hasFM := SplitFrontmatterBounds(raw)
		if hasFM || bodyStart != 0 || bodyLine != 1 {
			t.Fatalf("unexpected bounds: hasFM=%v bodyStart=%d bodyLine=%d", hasFM, bodyStart, bodyLine)
		}
	})
}

func TestFindEntryInlineTagLines(t *testing.T) {
	body := "\n## 2026-04-01 — Alpha\r\ntags: eng:queues, lab\r\n\r\nNotes.\r\n\r\n```md\r\n## 2026-04-02 — Inside Fence\r\ntags: ignored:tag\r\n```\r\n\r\n## 2026-04-03 — Beta\r\n\r\n  tags: sec:audit\r\nBody\r\n"
	rules := config.EntryRules{
		HeadingPattern:   `^## (20\d{2}-\d{2}-\d{2})(?: — (.+))?$`,
		InlineTagsPrefix: "tags:",
	}
	got := FindEntryInlineTagLines(body, 5, rules)
	if len(got) != 2 {
		t.Fatalf("got %d inline tag lines, want 2: %+v", len(got), got)
	}
	if got[0].EntryDate != "2026-04-01" || got[0].Line != 7 || got[0].RawLine != "tags: eng:queues, lab" || got[0].LineBreak != "\r\n" {
		t.Fatalf("unexpected first line: %+v", got[0])
	}
	if body[got[0].StartByte:got[0].EndByte] != got[0].RawLine {
		t.Fatalf("byte slice mismatch: %q vs %q", body[got[0].StartByte:got[0].EndByte], got[0].RawLine)
	}
	if got[1].EntryDate != "2026-04-03" || got[1].Line != 18 || got[1].RawLine != "  tags: sec:audit" {
		t.Fatalf("unexpected second line: %+v", got[1])
	}
	if !slices.Equal(got[0].Tags, []string{"eng:queues", "lab"}) || !slices.Equal(got[1].Tags, []string{"sec:audit"}) {
		t.Fatalf("unexpected tags: %+v / %+v", got[0].Tags, got[1].Tags)
	}
}

func TestFindInlineHashtags(t *testing.T) {
	body := "First line with #eng:go and #sec:audit.\n\n`#ignored:inline`\n\n```\n#ignored:fenced\n```\n\n![alt](#ignored:img)\n\nSecond #eng:go line.\n"
	hits := FindInlineHashtags(body, 5)
	if len(hits) != 3 {
		t.Fatalf("got %d hits, want 3: %+v", len(hits), hits)
	}
	if hits[0] != (InlineHashtagHit{Tag: "eng:go", Line: 5}) ||
		hits[1] != (InlineHashtagHit{Tag: "sec:audit", Line: 5}) ||
		hits[2] != (InlineHashtagHit{Tag: "eng:go", Line: 15}) {
		t.Fatalf("unexpected hits: %+v", hits)
	}
}

func TestReindexDocument(t *testing.T) {
	root := t.TempDir()
	writeCortexFile(t, root, "notes/sample-note.md", "---\ntitle: Sample\ntags: [eng:old, status:draft]\n---\nBody.\n")
	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      tags:
        workflow_tags: ["status:draft"]
        draft_tags: ["status:draft"]
`), root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	orig := v.ByRelPath["notes/sample-note.md"]
	if orig == nil || !orig.IsDraft {
		t.Fatalf("expected original draft doc, got %+v", orig)
	}
	reindexed, err := ReindexDocument(cfg, orig, []byte("---\ntitle: Sample\ntags: [eng:new]\n---\nBody.\n"))
	if err != nil {
		t.Fatalf("ReindexDocument failed: %v", err)
	}
	if reindexed.IsDraft {
		t.Fatalf("expected reindexed doc to no longer be draft")
	}
	if !slices.Equal(reindexed.TopicTags, []string{"eng:new"}) {
		t.Fatalf("TopicTags = %#v, want [eng:new]", reindexed.TopicTags)
	}
	if reindexed.RelPath != orig.RelPath || reindexed.Collection != orig.Collection || reindexed.Slug != orig.Slug {
		t.Fatalf("metadata not preserved: %+v", reindexed)
	}
}

func TestDraftTagsDecoupledFromWorkflowTagsAndNoHardcodedDraft(t *testing.T) {
	root := t.TempDir()
	// 1. Default config (no draft_tags): "status:draft" must NOT hardcode IsDraft=true (Invariant #1).
	writeCortexFile(t, root, "notes/hardcoded-check.md", "---\ntitle: Hardcoded Check\ntags: [eng:go, status:draft]\n---\nBody.\n")
	// 2. Non-draft workflow tag (status:evergreen) must exclude from TopicTags without marking IsDraft=true.
	writeCortexFile(t, root, "posts/evergreen.md", "---\ntitle: Evergreen\ntags: [eng:go, status:evergreen]\n---\nBody.\n")
	// 3. Explicit draft_tags marks IsDraft=true (both collection-level and override-merged).
	writeCortexFile(t, root, "posts/wip-tag.md", "---\ntitle: WIP\ntags: [eng:go, status:wip]\n---\nBody.\n")
	writeCortexFile(t, root, "posts/special-override.md", "---\ntitle: Special Override\ntags: [eng:go, review:hold]\n---\nBody.\n")

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: allow, patterns: ["notes/**", "posts/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
  posts:
    path: "posts"
    layout: "flat"
    rules:
      tags:
        workflow_tags: ["status:evergreen", "status:wip"]
        draft_tags: ["status:wip"]
    overrides:
      - match: "special-*.md"
        rules:
          tags:
            draft_tags: ["review:hold"]
`), root)
	if err != nil {
		t.Fatalf("config.Parse failed: %v", err)
	}
	v, err := Load(cfg)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if d := v.ByRelPath["notes/hardcoded-check.md"]; d == nil || d.IsDraft {
		t.Fatalf("status:draft without configured draft_tags must not mark doc as draft: %+v", d)
	}
	evergreen := v.ByRelPath["posts/evergreen.md"]
	if evergreen == nil || evergreen.IsDraft {
		t.Fatalf("non-draft workflow tag status:evergreen must not mark doc as draft: %+v", evergreen)
	}
	if !slices.Equal(evergreen.TopicTags, []string{"eng:go"}) || !slices.Equal(evergreen.WorkflowTags, []string{"status:evergreen"}) {
		t.Fatalf("unexpected tags on evergreen: topic=%v workflow=%v", evergreen.TopicTags, evergreen.WorkflowTags)
	}
	if wip := v.ByRelPath["posts/wip-tag.md"]; wip == nil || !wip.IsDraft {
		t.Fatalf("configured draft_tags status:wip must mark doc as draft: %+v", wip)
	}
	if sp := v.ByRelPath["posts/special-override.md"]; sp == nil || !sp.IsDraft {
		t.Fatalf("override-merged draft_tags review:hold must mark doc as draft: %+v", sp)
	}
}

func TestCoerceScalarPreservesUnquotedYAMLTimeOfDay(t *testing.T) {
	raw := []byte("---\ntitle: Timestamps\ndate_only: 2026-03-15\nutc_ts: 2026-03-15T14:30:00Z\noffset_ts: 2026-03-15T09:15:45-03:00\nmidnight_offset: 2026-03-15T00:00:00+02:00\n---\nBody.\n")
	fm, _, _, err := ParseFrontmatter(raw)
	if err != nil {
		t.Fatalf("ParseFrontmatter failed: %v", err)
	}

	cases := map[string]string{
		"date_only":       "2026-03-15",
		"utc_ts":          "2026-03-15T14:30:00Z",
		"offset_ts":       "2026-03-15T09:15:45-03:00",
		"midnight_offset": "2026-03-15T00:00:00+02:00",
	}
	for k, want := range cases {
		got, ok := CoerceScalar(fm[k])
		if !ok || got != want {
			t.Errorf("CoerceScalar(%q) = (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}
}

func TestScanTreeFollowsConfinedSymlinkedCollectionDir(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeCortexFile(t, root, "shared/docs/sub/guide.md", "---\ntitle: Confined Guide\n---\nBody.\n")
	if err := os.WriteFile(filepath.Join(outside, "leak.md"), []byte("---\ntitle: Leak\n---\nSecret.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "shared", "docs"), filepath.Join(root, "docs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escaped")); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Parse([]byte(`
version: 1
scope: { mode: block, patterns: [".git/**"] }
collections:
  docs:
    path: "docs"
    layout: "tree"
  escaped:
    path: "escaped"
    layout: "tree"
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	v, err := Load(cfg)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if doc := v.ByRelPath["docs/sub/guide.md"]; doc == nil || doc.Title != "Confined Guide" || doc.RelSlug != "sub/guide" {
		t.Fatalf("expected symlinked tree collection doc docs/sub/guide.md, got %+v (all=%v)", doc, v.ByRelPath)
	}
	if len(v.ByCollection["escaped"]) != 0 {
		t.Fatalf("escaping symlinked collection dir must index 0 docs, got %+v", v.ByCollection["escaped"])
	}

	// Confined symlink pointing to a scope-blocked directory must neither index files nor emit LayoutIssues.
	writeCortexFile(t, root, "private/docs/bad.qmd", "blocked forbidden ext\n")
	writeCortexFile(t, root, "private/docs/a/b/c/deep.md", "---\ntitle: Deep Blocked\n---\nBlocked.\n")
	if err := os.Symlink(filepath.Join(root, "private", "docs"), filepath.Join(root, "blocked-link")); err != nil {
		t.Fatal(err)
	}
	cfgBlocked, err := config.Parse([]byte(`
version: 1
scope: { mode: block, patterns: [".git/**", "private/**"] }
collections:
  blocked:
    path: "blocked-link"
    layout: "tree"
    max_depth: 1
    forbidden_extensions: [".qmd"]
`), root)
	if err != nil {
		t.Fatalf("config.Parse(blocked): %v", err)
	}
	vb, err := Load(cfgBlocked)
	if err != nil {
		t.Fatalf("Load(blocked): %v", err)
	}
	if len(vb.ByCollection["blocked"]) != 0 || len(vb.LayoutIssues) != 0 {
		t.Fatalf("scope-blocked symlink target leaked docs=%v issues=%+v", vb.ByCollection["blocked"], vb.LayoutIssues)
	}
}
