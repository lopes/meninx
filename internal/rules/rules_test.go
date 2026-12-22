package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
)

func writeRuleFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func repeatWords(n int) string {
	words := make([]string, n)
	for i := range words {
		words[i] = "word"
	}
	return strings.Join(words, " ")
}

func TestRulesEngineCleanAndViolations(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "posts/**"
    - "career/**"
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)+$"
        max_length: 32
      frontmatter:
        required: ["title", "tags"]
        max_length:
          title: 40
      tags:
        pattern: "^(eng|sec|random):[a-z0-9]+(-[a-z0-9]+)*$"
        workflow_tags: ["status:draft"]
        min: 1
        max: 2
      word_count:
        min: 10
        max: 50
        target_max: 25
        exclude_sections: ["## Sources"]
      headings:
        required: ["## Sources"]
        forbidden: ["## Related"]
      links:
        style: "markdown_only"
        allow_parent_traversal: false
        allow_self: false
        require_md_target: true
        allowed_targets: ["notes", "posts"]
      orphans:
        warn: true
        exempt_tags: ["random:*"]

  posts:
    path: "posts"
    layout: "bundle"
    index_file: "index.md"
    url_prefix: "/log/"
    rules:
      slug:
        pattern: "^[a-z0-9]+(-[a-z0-9]+)*$"
      frontmatter:
        required: ["title", "description", "tags", "image"]
        equals:
          image: "og.webp"
        draft_field: "draft"
      tags:
        allowed_values: ["eng", "sec"]
        min: 1
      links:
        style: "markdown_only"
        allowed_targets: ["posts"]
        ignore_prefixes: ["/decks/"]
      assets:
        match_extensions: [".webp", ".png", ".jpg"]
        required: ["og.webp"]
        allowed_extensions: [".webp"]
        max_bytes: 50
        max_name_length: 20
        draft_skip: ["required", "allowed_extensions"]

  checkpoints:
    path: "career/checkpoints"
    layout: "flat"
    strict_overrides: true
    rules:
      slug:
        pattern: "^(20\\d{2})(?:-Q([1-4]))?$"
      frontmatter:
        required: ["title", "period", "year"]
        match_slug: "period"
        match_slug_groups:
          year: 1
      headings:
        forbidden_patterns: ["(?i)^##\\s+Draft Appendix\\b"]
    overrides:
      - match: "20[0-9][0-9]-Q[1-4].md"
        rules:
          frontmatter:
            required: ["quarter"]
            match_slug_groups:
              quarter: 2
          headings:
            required: ["## Objectives"]
`
	cfg, err := config.Parse([]byte(cfgYAML), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	// 1. Clean note with workflow tag status:draft (must NOT fail tag pattern/count),
	//    word count in target_max..max range (emits warning, NOT error), linked to post.
	writeRuleFile(t, root, "notes/clean-note.md", "---\ntitle: Clean Synthetic Note\ntags: [eng:go, status:draft]\n---\n\n"+repeatWords(30)+"\nSee [Post](/posts/pub-post/index.md).\n\n## Sources\n- "+repeatWords(40)+"\n")

	// 2. Random exempt orphan note (clean, no orphan warning because random:* exempt).
	writeRuleFile(t, root, "notes/random-thought.md", "---\ntitle: Random Thought\ntags: [random:misc]\n---\n\n"+repeatWords(15)+"\n\n## Sources\n- Example\n")

	// 3. Non-exempt orphan note (clean errors, emits orphan warning).
	writeRuleFile(t, root, "notes/lonely-note.md", "---\ntitle: Lonely Note\ntags: [sec:triage]\n---\n\n"+repeatWords(15)+"\n\n## Sources\n- Example\n")

	// 4. Published post (clean: has og.webp <= 50 bytes, ignores /decks/).
	writeRuleFile(t, root, "posts/pub-post/index.md", "---\ntitle: Published Post\ndescription: Short synthetic summary.\ntags: [eng]\nimage: og.webp\ndraft: false\n---\n\nCheck [Deck](/decks/demo/).\n")
	writeRuleFile(t, root, "posts/pub-post/og.webp", "SYNTHETIC_WEBP")

	// 5. Draft post: missing og.webp + has .png (both waived by draft_skip!),
	//    BUT oversized file > 50 bytes AND name > 20 chars MUST STILL FAIL!
	writeRuleFile(t, root, "posts/draft-post/index.md", "---\ntitle: Draft Post\ndescription: Draft summary.\ntags: [sec]\nimage: og.webp\ndraft: true\n---\n\nDraft body.\n")
	writeRuleFile(t, root, "posts/draft-post/very-long-synthetic-image-name.png", strings.Repeat("X", 60))

	// 6. Clean quarterly checkpoint matching override + slug capture groups.
	writeRuleFile(t, root, "career/checkpoints/2026-Q2.md", "---\ntitle: 2026-Q2 Review\nperiod: 2026-Q2\nyear: 2026\nquarter: 2\n---\n\n## Objectives\nDone.\n")

	// 7. Bad note triggering multiple errors: bad slug, forbidden heading, missing Sources, wikilink, parent traversal, self-link, non-md target, disallowed tag.
	writeRuleFile(t, root, "notes/badslug.md", "---\ntitle: This Title Is Definitely Longer Than Forty Characters Allowed\ntags: [bad:tag, eng:one, eng:two, eng:three]\n---\n\nToo short [[clean-note]] [Self](badslug.md) [Parent](../posts/pub-post/index.md) [NoMD](/posts/pub-post/).\n\n## Related\nNope.\n")

	// 8. Stray checkpoint failing strict_overrides + mismatched year/quarter + forbidden heading pattern.
	writeRuleFile(t, root, "career/checkpoints/2026-Q3.md", "---\ntitle: Mismatched\nperiod: 2026-Q3\nyear: 2025\nquarter: 4\n---\n\n## Objectives\n\n## draft appendix\nBad.\n")
	writeRuleFile(t, root, "career/checkpoints/stray.md", "---\ntitle: Stray\nperiod: stray\nyear: 2026\n---\n")

	// 9. Public isolation violation: post linking to private note!
	writeRuleFile(t, root, "posts/leaky-post/index.md", "---\ntitle: Leaky Post\ndescription: Leaks private link.\ntags: [eng]\nimage: wrong.png\ndraft: false\n---\n\nSee [Private](/notes/clean-note.md).\n")

	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	g := graph.Build(v)
	rep := Evaluate(v, g)

	// Verify zero errors on clean files.
	for _, cleanPath := range []string{
		"notes/clean-note.md",
		"notes/random-thought.md",
		"notes/lonely-note.md",
		"posts/pub-post/index.md",
		"career/checkpoints/2026-Q2.md",
	} {
		if errs := rep.ErrorsForPath(cleanPath); len(errs) != 0 {
			t.Fatalf("expected 0 errors for clean file %q, got %+v", cleanPath, errs)
		}
	}

	// Verify advisory warnings:
	// - notes/clean-note.md exceeds target_max (25) -> word_count warning.
	// - notes/lonely-note.md is non-exempt orphan -> orphans warning.
	// - notes/random-thought.md is exempt -> 0 warnings!
	if !hasDiag(rep.Warnings, "notes/clean-note.md", "word_count") {
		t.Fatalf("expected word_count target_max warning on notes/clean-note.md; got %+v", rep.Warnings)
	}
	if !hasDiag(rep.Warnings, "notes/lonely-note.md", "orphans") {
		t.Fatalf("expected orphans warning on notes/lonely-note.md; got %+v", rep.Warnings)
	}
	if hasDiag(rep.Warnings, "notes/random-thought.md", "orphans") {
		t.Fatalf("random-thought.md should be exempt from orphan warning")
	}

	// Verify draft-post assets: waived required & allowed_extensions, STILL enforced max_bytes & max_name_length!
	draftErrs := rep.ErrorsForPath("posts/draft-post/index.md")
	var sawMaxBytes, sawMaxName, sawRequired, sawAllowedExt bool
	for _, d := range draftErrs {
		if strings.Contains(d.Message, "max_bytes") || strings.Contains(d.Message, "bytes") {
			sawMaxBytes = true
		}
		if strings.Contains(d.Message, "max_name_length") || strings.Contains(d.Message, "name length") {
			sawMaxName = true
		}
		if strings.Contains(d.Message, "og.webp") {
			sawRequired = true
		}
		if strings.Contains(d.Message, "allowed_extensions") || strings.Contains(d.Message, "extension") {
			sawAllowedExt = true
		}
	}
	if !sawMaxBytes || !sawMaxName || sawRequired || sawAllowedExt {
		t.Fatalf("unexpected draft asset errors: %+v", draftErrs)
	}

	// Verify badslug errors.
	for _, ruleName := range []string{"slug", "frontmatter", "tags", "word_count", "headings", "links"} {
		if !hasDiag(rep.Errors, "notes/badslug.md", ruleName) {
			t.Fatalf("expected %q error on notes/badslug.md; got %+v", ruleName, rep.ErrorsForPath("notes/badslug.md"))
		}
	}

	// Verify checkpoints errors.
	if !hasDiag(rep.Errors, "career/checkpoints/2026-Q3.md", "frontmatter") || !hasDiag(rep.Errors, "career/checkpoints/2026-Q3.md", "headings") {
		t.Fatalf("expected frontmatter & headings errors on 2026-Q3.md; got %+v", rep.ErrorsForPath("career/checkpoints/2026-Q3.md"))
	}
	if !hasDiag(rep.Errors, "career/checkpoints/stray.md", "strict_overrides") {
		t.Fatalf("expected strict_overrides error on stray.md; got %+v", rep.ErrorsForPath("career/checkpoints/stray.md"))
	}

	// Verify leaky-post public isolation + frontmatter equals + missing required og.webp.
	if !hasDiag(rep.Errors, "posts/leaky-post/index.md", "links") ||
		!hasDiag(rep.Errors, "posts/leaky-post/index.md", "frontmatter") ||
		!hasDiag(rep.Errors, "posts/leaky-post/index.md", "assets") {
		t.Fatalf("expected links, frontmatter, and assets errors on leaky-post; got %+v", rep.ErrorsForPath("posts/leaky-post/index.md"))
	}
}

func hasDiag(diags []Diagnostic, path, rule string) bool {
	for _, d := range diags {
		if d.File == path && d.Rule == rule {
			return true
		}
	}
	return false
}

func TestRulesIgnoreCollectionOverridesAndFrontmatter(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns:
    - "notes/**"
    - "journal/**"
collections:
  notes:
    path: "notes"
    layout: "tree"
    rules:
      frontmatter:
        required: ["title", "tags"]
        ignore_field: "meninx_ignore"
      word_count:
        min: 10
        max: 20
      headings:
        required: ["## Sources"]
      orphans:
        warn: true
    overrides:
      - match: "archive/**"
        rules:
          ignore: ["*"]
      - match: "override-long.md"
        rules:
          ignore: ["word_count", "orphans"]
  journal:
    path: "journal"
    layout: "flat"
    rules:
      ignore: ["orphans"]
      orphans:
        warn: true
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	// 1. Long note waived via frontmatter ignore_field (word_count + orphans), still enforces headings!
	writeRuleFile(t, root, "notes/fm-long.md", "---\ntitle: Long Note\ntags: [eng:go]\nmeninx_ignore: [word_count, orphans]\n---\n\n"+repeatWords(40)+"\n\n## Sources\n- Example\n")

	// 2. Long note waived via frontmatter for word_count ONLY -> still fails missing ## Sources and warns orphan.
	writeRuleFile(t, root, "notes/fm-partial.md", "---\ntitle: Partial Ignore\ntags: [eng:go]\nmeninx_ignore: word_count\n---\n\n"+repeatWords(40)+"\n")

	// 3. Typo in frontmatter ignore_field -> surfaces frontmatter error so typos never silently pass.
	writeRuleFile(t, root, "notes/fm-typo.md", "---\ntitle: Typo Ignore\ntags: [eng:go]\nmeninx_ignore: [wordcount]\n---\n\n"+repeatWords(15)+"\n\n## Sources\n- Example\n")

	// 4. Folder-level wildcard ignore via overrides ("archive/**") suppresses every violation.
	writeRuleFile(t, root, "notes/archive/legacy.md", "No frontmatter, too short, no sources, orphan.\n")

	// 5. File-level override ignore ("override-long.md").
	writeRuleFile(t, root, "notes/override-long.md", "---\ntitle: Override Long\ntags: [eng:go]\n---\n\n"+repeatWords(40)+"\n\n## Sources\n- Example\n")

	// 6. Collection-level ignore ("journal" ignores orphans even with warn: true).
	writeRuleFile(t, root, "journal/2026-12.md", "---\ntitle: 2026-12 Journal\n---\nEntry.\n")

	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	g := graph.Build(v)
	rep := Evaluate(v, g)

	for _, clean := range []string{"notes/fm-long.md", "notes/archive/legacy.md", "notes/override-long.md", "journal/2026-12.md"} {
		if errs := rep.ErrorsForPath(clean); len(errs) != 0 {
			t.Fatalf("expected 0 errors for %q, got %+v", clean, errs)
		}
		if warns := rep.WarningsForPath(clean); len(warns) != 0 {
			t.Fatalf("expected 0 warnings for %q, got %+v", clean, warns)
		}
	}

	// fm-partial ignored word_count, so NO word_count error, BUT headings error and orphans warning remain.
	if hasDiag(rep.Errors, "notes/fm-partial.md", "word_count") {
		t.Fatalf("word_count should be ignored on fm-partial.md")
	}
	if !hasDiag(rep.Errors, "notes/fm-partial.md", "headings") {
		t.Fatalf("expected headings error on fm-partial.md; got %+v", rep.ErrorsForPath("notes/fm-partial.md"))
	}
	if !hasDiag(rep.Warnings, "notes/fm-partial.md", "orphans") {
		t.Fatalf("expected orphans warning on fm-partial.md; got %+v", rep.WarningsForPath("notes/fm-partial.md"))
	}

	// fm-typo must emit a frontmatter error naming the unknown rule.
	typoErrs := rep.ErrorsForPath("notes/fm-typo.md")
	if !hasDiag(typoErrs, "notes/fm-typo.md", "frontmatter") || !strings.Contains(typoErrs[0].Message, "wordcount") {
		t.Fatalf("expected frontmatter unknown-rule error on fm-typo.md, got %+v", typoErrs)
	}
}

func TestFrontmatterMatchSlugAndGroupsWhenFieldOrFrontmatterMissing(t *testing.T) {
	root := t.TempDir()
	cfg, err := config.Parse([]byte(`
version: 1
scope:
  mode: allow
  patterns: ["logs/**"]
collections:
  logs:
    path: "logs"
    layout: "flat"
    rules:
      slug:
        pattern: "^(20\\d{2})-(0[1-9]|1[0-2])$"
      frontmatter:
        match_slug: "period"
        match_slug_groups:
          year: 1
          month: 2
`), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}

	// 1. Frontmatter present, but match_slug field ("period") is absent (and not listed in required).
	writeRuleFile(t, root, "logs/2026-05.md", "---\ntitle: May Log\nyear: 2026\nmonth: \"05\"\n---\nBody.\n")
	// 2. No frontmatter block at all (doc.Frontmatter == nil) -> both match_slug and match_slug_groups must fail cleanly.
	writeRuleFile(t, root, "logs/2026-06.md", "# June Log\n\nNo frontmatter block.\n")
	// 3. Complete valid document.
	writeRuleFile(t, root, "logs/2026-07.md", "---\ntitle: July Log\nperiod: \"2026-07\"\nyear: 2026\nmonth: \"07\"\n---\nBody.\n")

	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	g := graph.Build(v)
	rep := Evaluate(v, g)

	if errs := rep.ErrorsForPath("logs/2026-07.md"); len(errs) != 0 {
		t.Fatalf("expected 0 errors on valid logs/2026-07.md, got %+v", errs)
	}

	mayErrs := rep.ErrorsForPath("logs/2026-05.md")
	if len(mayErrs) != 1 || mayErrs[0].Rule != "frontmatter" || !strings.Contains(mayErrs[0].Message, "period") {
		t.Fatalf("expected missing match_slug 'period' error on logs/2026-05.md, got %+v", mayErrs)
	}

	juneErrs := rep.ErrorsForPath("logs/2026-06.md")
	var sawPeriod, sawYear, sawMonth bool
	for _, d := range juneErrs {
		if d.Rule != "frontmatter" {
			continue
		}
		if strings.Contains(d.Message, "period") {
			sawPeriod = true
		}
		if strings.Contains(d.Message, "year") {
			sawYear = true
		}
		if strings.Contains(d.Message, "month") {
			sawMonth = true
		}
	}
	if !sawPeriod || !sawYear || !sawMonth {
		t.Fatalf("expected match_slug + match_slug_groups errors when Frontmatter==nil on logs/2026-06.md, got %+v", juneErrs)
	}
}
