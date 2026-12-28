package tagops_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
	"github.com/lopes/meninx/internal/tagops"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func loadCortex(t *testing.T, root, yamlCfg string) (*config.Config, *cortex.Cortex) {
	t.Helper()
	cfg, err := config.Parse([]byte(yamlCfg), root)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load: %v", err)
	}
	return cfg, v
}

func applyGitPatch(t *testing.T, repoDir, diff string) {
	t.Helper()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Synthetic Test")
	runGit("add", ".")
	runGit("commit", "-q", "--no-gpg-sign", "-m", "baseline")

	check := exec.Command("git", "apply", "--check", "-")
	check.Dir = repoDir
	check.Stdin = strings.NewReader(diff)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("git apply --check failed: %v\noutput:\n%s\ndiff:\n%s", err, string(out), diff)
	}

	apply := exec.Command("git", "apply", "-")
	apply.Dir = repoDir
	apply.Stdin = strings.NewReader(diff)
	if out, err := apply.CombinedOutput(); err != nil {
		t.Fatalf("git apply failed: %v\noutput:\n%s\ndiff:\n%s", err, string(out), diff)
	}
}

func TestFrontmatterBlockAndFlowFormatPreservationAndGitApply(t *testing.T) {
	root := t.TempDir()
	baseCfg := `
version: 1
scope:
  mode: allow
  patterns: ["notes/**"]
tags:
  delimiter: ":"
collections:
  notes:
    path: "notes"
    layout: "flat"
`
	blockNote := "---\n# header comment\ntitle: \"Block Note\" # keep title comment\nauthor: Synthetic\ntags: # keep tags comment\n  - systems:old # inline item comment\n  - \"systems:keep\"\n  - 'systems:old'\n---\n\nBody stays untouched.\n"
	flowSingle := "---\ntitle: Flow Single\ntags: [\"systems:old\", 'other:tag', systems:keep] # flow comment\n---\nBody.\n"
	flowCompact := "---\ntitle: Flow Compact\ntags: [systems:old,systems:new]\n---\nBody.\n"
	flowMultiline := "---\ntitle: Flow Multiline\ntags: [\n  systems:keep,\n  systems:old, # merge target exists\n  systems:new\n]\n---\nBody.\n"
	scalarNote := "---\ntitle: Scalar Tag\ntags: 'systems:old' # scalar comment\n---\nBody.\n"
	crlfBOMNote := "\xef\xbb\xbf---\r\ntitle: CRLF BOM\r\ntags:\r\n  - systems:old\r\n  - systems:keep\r\n---\r\nLine 1\r\nLine 2" // no trailing newline!
	untouchedNote := "---\ntitle: Untouched\ntags: [other:only]\n---\nSame.\n"

	writeTestFile(t, root, "notes/block.md", blockNote)
	writeTestFile(t, root, "notes/flow-single.md", flowSingle)
	writeTestFile(t, root, "notes/flow-compact.md", flowCompact)
	writeTestFile(t, root, "notes/flow-multiline.md", flowMultiline)
	writeTestFile(t, root, "notes/scalar.md", scalarNote)
	writeTestFile(t, root, "notes/crlf-bom.md", crlfBOMNote)
	writeTestFile(t, root, "notes/untouched.md", untouchedNote)

	cfg, v := loadCortex(t, root, baseCfg)
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "systems:old",
		New:    "systems:new",
	})
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.OK {
		t.Fatalf("expected plan.OK=true, got error=%q diags=%+v", plan.Error, plan.ValidationErrors)
	}
	if plan.FilesChanged != 6 {
		t.Fatalf("FilesChanged = %d, want 6 (changes=%+v)", plan.FilesChanged, plan.Changes)
	}
	if plan.Diff == "" {
		t.Fatalf("expected non-empty unified diff")
	}

	applyGitPatch(t, root, plan.Diff)

	wantFiles := map[string]string{
		"notes/block.md":          "---\n# header comment\ntitle: \"Block Note\" # keep title comment\nauthor: Synthetic\ntags: # keep tags comment\n  - systems:new # inline item comment\n  - \"systems:keep\"\n---\n\nBody stays untouched.\n",
		"notes/flow-single.md":    "---\ntitle: Flow Single\ntags: [\"systems:new\", 'other:tag', systems:keep] # flow comment\n---\nBody.\n",
		"notes/flow-compact.md":   "---\ntitle: Flow Compact\ntags: [systems:new]\n---\nBody.\n",
		"notes/flow-multiline.md": "---\ntitle: Flow Multiline\ntags: [\n  systems:keep,\n  systems:new\n]\n---\nBody.\n",
		"notes/scalar.md":         "---\ntitle: Scalar Tag\ntags: 'systems:new' # scalar comment\n---\nBody.\n",
		"notes/crlf-bom.md":       "\xef\xbb\xbf---\r\ntitle: CRLF BOM\r\ntags:\r\n  - systems:new\r\n  - systems:keep\r\n---\r\nLine 1\r\nLine 2",
		"notes/untouched.md":      untouchedNote,
	}
	for rel, want := range wantFiles {
		gotBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if string(gotBytes) != want {
			t.Errorf("%s mismatch:\nGOT:\n%q\nWANT:\n%q", rel, string(gotBytes), want)
		}
	}
}

func TestFrontmatterRemoveEmptyAndMergeDedup(t *testing.T) {
	root := t.TempDir()
	baseCfg := `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`
	writeTestFile(t, root, "notes/block-last.md", "---\ntitle: Block Last\ntags: # keep comment\n  - legacy:old\n---\nBody.\n")
	writeTestFile(t, root, "notes/flow-last.md", "---\ntitle: Flow Last\ntags: [legacy:old] # flow end\n---\nBody.\n")
	writeTestFile(t, root, "notes/scalar-last.md", "---\ntitle: Scalar Last\ntags: legacy:old # scalar end\n---\nBody.\n")
	writeTestFile(t, root, "notes/flow-tail.md", "---\ntitle: Flow Tail\ntags: [keep:one, legacy:old]\n---\nBody.\n")
	writeTestFile(t, root, "notes/flow-mid.md", "---\ntitle: Flow Mid\ntags: [keep:one, legacy:old, keep:two]\n---\nBody.\n")

	cfg, v := loadCortex(t, root, baseCfg)
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRemove,
		Old:    "legacy:old",
	})
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.OK || plan.FilesChanged != 5 {
		t.Fatalf("unexpected plan: ok=%v changed=%d err=%q", plan.OK, plan.FilesChanged, plan.Error)
	}

	applyGitPatch(t, root, plan.Diff)

	wantFiles := map[string]string{
		"notes/block-last.md":  "---\ntitle: Block Last\ntags: [] # keep comment\n---\nBody.\n",
		"notes/flow-last.md":   "---\ntitle: Flow Last\ntags: [] # flow end\n---\nBody.\n",
		"notes/scalar-last.md": "---\ntitle: Scalar Last\ntags: [] # scalar end\n---\nBody.\n",
		"notes/flow-tail.md":   "---\ntitle: Flow Tail\ntags: [keep:one]\n---\nBody.\n",
		"notes/flow-mid.md":    "---\ntitle: Flow Mid\ntags: [keep:one, keep:two]\n---\nBody.\n",
	}
	for rel, want := range wantFiles {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s mismatch:\nGOT:\n%q\nWANT:\n%q", rel, string(got), want)
		}
	}
}

func TestPrefixRenameBoundaryAndCustomDelimiter(t *testing.T) {
	root := t.TempDir()
	baseCfg := `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
tags:
  delimiter: "/"
collections:
  notes: { path: "notes", layout: "flat" }
`
	writeTestFile(t, root, "notes/doc.md", "---\ntitle: Prefix Test\ntags: [old, old/queues, old/sub/deep, old-v2/queues, new/queues]\n---\nBody.\n")

	cfg, v := loadCortex(t, root, baseCfg)
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "old/", // trailing delimiter normalized
		New:    "new/",
		Prefix: true,
	})
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.OK {
		t.Fatalf("plan not OK: %+v", plan)
	}

	applyGitPatch(t, root, plan.Diff)

	got, err := os.ReadFile(filepath.Join(root, "notes/doc.md"))
	if err != nil {
		t.Fatal(err)
	}
	// old -> new; old/queues deduped against existing new/queues; old/sub/deep -> new/sub/deep; old-v2/queues untouched!
	want := "---\ntitle: Prefix Test\ntags: [new, new/sub/deep, old-v2/queues, new/queues]\n---\nBody.\n"
	if string(got) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", string(got), want)
	}
}

func TestJournalInlineTagsPrefixAndFencedCodeSafety(t *testing.T) {
	root := t.TempDir()
	baseCfg := `
version: 1
scope: { mode: allow, patterns: ["journal/**"] }
tags:
  delimiter: ":"
collections:
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        inline_tags_prefix: "tags:"
`
	journalDoc := "---\ntitle: 2026-04 Journal\nperiod: 2026-04\ntags: [old:top]\n---\n\n## 2026-04-01 — Rename & Dedup\ntags: old:queues, new:queues, other\n\nBody text.\n\n```md\n## 2026-04-02 — Fenced\ntags: old:queues\n```\n\n## 2026-04-03 — Only Old\n  tags: old:only\n\nStill here.\n"
	writeTestFile(t, root, "journal/2026-04.md", journalDoc)

	cfg, v := loadCortex(t, root, baseCfg)

	// 1. Prefix rename old -> new
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "old",
		New:    "new",
		Prefix: true,
	})
	if err != nil {
		t.Fatalf("BuildPlan rename failed: %v", err)
	}
	if !plan.OK {
		t.Fatalf("rename plan not OK: %+v", plan)
	}
	applyGitPatch(t, root, plan.Diff)

	got, err := os.ReadFile(filepath.Join(root, "journal/2026-04.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "---\ntitle: 2026-04 Journal\nperiod: 2026-04\ntags: [new:top]\n---\n\n## 2026-04-01 — Rename & Dedup\ntags: new:queues, other\n\nBody text.\n\n```md\n## 2026-04-02 — Fenced\ntags: old:queues\n```\n\n## 2026-04-03 — Only Old\n  tags: new:only\n\nStill here.\n"
	if string(got) != want {
		t.Fatalf("after rename:\nGOT:\n%q\nWANT:\n%q", string(got), want)
	}

	// 2. Remove new:only deletes the single inline_tags_prefix line cleanly!
	v2, err := cortex.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	plan2, err := tagops.BuildPlan(cfg, v2, tagops.Options{
		Action: tagops.ActionRemove,
		Old:    "new:only",
	})
	if err != nil {
		t.Fatalf("BuildPlan remove failed: %v", err)
	}
	if !plan2.OK {
		t.Fatalf("remove plan not OK: %+v", plan2)
	}
	check := exec.Command("git", "apply", "-")
	check.Dir = root
	check.Stdin = strings.NewReader(plan2.Diff)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("git apply remove failed: %v\n%s\n%s", err, string(out), plan2.Diff)
	}
	got2, err := os.ReadFile(filepath.Join(root, "journal/2026-04.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got2), "tags: new:only") || strings.Contains(string(got2), "  tags:") {
		t.Fatalf("expected empty entry tags line to be deleted, got:\n%s", string(got2))
	}
	if !strings.Contains(string(got2), "## 2026-04-03 — Only Old\n\nStill here.\n") {
		t.Fatalf("surrounding lines damaged:\n%q", string(got2))
	}
}

func TestProseInlineHashtagsNeverPatchedAndWarnWhenEnabled(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "notes/prose.md", "---\ntitle: Prose\ntags: [eng:old]\n---\nLook at #eng:old in prose.\n\n`#eng:old`\n")

	// When inline_hashtags: false -> zero manual warnings, prose untouched.
	cfgOff, vOff := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
tags: { delimiter: ":", inline_hashtags: false }
collections:
  notes: { path: "notes", layout: "flat" }
`)
	pOff, err := tagops.BuildPlan(cfgOff, vOff, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "eng:old",
		New:    "eng:new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pOff.ManualWarnings) != 0 {
		t.Fatalf("expected 0 manual warnings when inline_hashtags=false, got %+v", pOff.ManualWarnings)
	}
	if strings.Contains(pOff.Diff, "#eng:new") {
		t.Fatalf("prose hashtag must NEVER be patched:\n%s", pOff.Diff)
	}

	// When inline_hashtags: true -> prose still NEVER patched, emits manual_warning with exact line!
	cfgOn, vOn := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
tags: { delimiter: ":", inline_hashtags: true }
collections:
  notes: { path: "notes", layout: "flat" }
`)
	pOn, err := tagops.BuildPlan(cfgOn, vOn, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "eng:old",
		New:    "eng:new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pOn.Diff, "#eng:new") {
		t.Fatalf("prose hashtag must NEVER be patched even when inline_hashtags=true:\n%s", pOn.Diff)
	}
	if len(pOn.ManualWarnings) != 1 {
		t.Fatalf("expected 1 manual warning for prose hashtag, got %+v", pOn.ManualWarnings)
	}
	if pOn.ManualWarnings[0].Kind != "inline_hashtag" || pOn.ManualWarnings[0].Line != 5 || pOn.ManualWarnings[0].Tag != "eng:old" {
		t.Fatalf("unexpected manual warning: %+v", pOn.ManualWarnings[0])
	}
}

func TestPreFlightRuleGateBaselineDiffingAndForce(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
tags: { delimiter: ":" }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      frontmatter:
        required: ["title", "tags"]
      tags:
        pattern: "^(eng|sec):[a-z0-9-]+$"
        workflow_tags: ["status:draft"]
        min: 1
      word_count:
        min: 20
      orphans:
        warn: true
        exempt_tags: ["eng:hub"]
`
	// Note already violates word_count.min (only 3 words), which MUST NOT block a valid tag rename!
	writeTestFile(t, root, "notes/short-note.md", "---\ntitle: Short\ntags: [eng:old, eng:hub]\n---\nToo short body.\n")

	cfg, v := loadCortex(t, root, cfgYAML)

	// 1. Valid rename (eng:old -> eng:new) succeeds despite pre-existing word_count error!
	okPlan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "eng:old",
		New:    "eng:new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !okPlan.OK || len(okPlan.ValidationErrors) != 0 || okPlan.Diff == "" {
		t.Fatalf("expected valid rename to ignore pre-existing word_count error: ok=%v errs=%+v", okPlan.OK, okPlan.ValidationErrors)
	}

	// 2. Pattern-violating rename (eng:old -> invalid:new) is BLOCKED without --force (Diff empty, OK=false).
	badPlan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "eng:old",
		New:    "invalid:new",
	})
	if err != nil {
		t.Fatal(err)
	}
	if badPlan.OK {
		t.Fatalf("expected badPlan.OK=false on pattern violation")
	}
	if badPlan.Diff != "" {
		t.Fatalf("expected suppressed diff when blocked without --force, got:\n%s", badPlan.Diff)
	}
	if len(badPlan.ValidationErrors) == 0 || badPlan.ValidationErrors[0].Rule != "tags" {
		t.Fatalf("expected new tags validation error, got %+v", badPlan.ValidationErrors)
	}
	if len(badPlan.ConfigDrift) == 0 {
		t.Fatalf("expected config_drift advisory for tags.pattern mismatch")
	}

	// 3. Same pattern-violating rename with Force=true succeeds and emits Diff while still surfacing ValidationErrors!
	forcedPlan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "eng:old",
		New:    "invalid:new",
		Force:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !forcedPlan.OK || forcedPlan.Diff == "" || len(forcedPlan.ValidationErrors) == 0 {
		t.Fatalf("expected Force=true to emit diff alongside validation errors: ok=%v diffLen=%d errs=%+v",
			forcedPlan.OK, len(forcedPlan.Diff), forcedPlan.ValidationErrors)
	}

	// 4. Removing orphan-exempt tag eng:hub surfaces new orphan warning without blocking!
	orphanPlan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRemove,
		Old:    "eng:hub",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !orphanPlan.OK {
		t.Fatalf("orphan warning must not block plan: %+v", orphanPlan)
	}
	if len(orphanPlan.ValidationWarnings) != 1 || orphanPlan.ValidationWarnings[0].Rule != "orphans" {
		t.Fatalf("expected new orphans warning, got %+v", orphanPlan.ValidationWarnings)
	}
	// Config drift must also flag orphans.exempt_tags!
	foundExemptDrift := false
	for _, cd := range orphanPlan.ConfigDrift {
		if cd.Field == "rules.orphans.exempt_tags" && cd.Value == "eng:hub" {
			foundExemptDrift = true
		}
	}
	if !foundExemptDrift {
		t.Fatalf("expected config_drift for rules.orphans.exempt_tags, got %+v", orphanPlan.ConfigDrift)
	}
}

func TestConfigDriftAllFieldsAndOverrides(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["notes/**", "posts/**"] }
tags: { delimiter: ":" }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      tags:
        allowed_values: ["eng:old", "eng:keep"]
        workflow_tags: ["status:old"]
        draft_tags: ["status:old"]
      orphans:
        exempt_tags: ["eng:*"]
    overrides:
      - match: "special-*.md"
        rules:
          tags:
            allowed_values: ["eng:old"]
  posts:
    path: "posts"
    layout: "flat"
    rules:
      tags:
        allowed_values: ["eng:old"]
`
	writeTestFile(t, root, "notes/a.md", "---\ntitle: A\ntags: [eng:old]\n---\nBody.\n")
	writeTestFile(t, root, "posts/p.md", "---\ntitle: P\ntags: [eng:old]\n---\nBody.\n")

	cfg, v := loadCortex(t, root, cfgYAML)

	// Scoped to notes only: posts drift must NOT appear!
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action:     tagops.ActionRename,
		Old:        "eng:old",
		New:        "infra:new",
		Collection: "notes",
		Force:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.FilesChanged != 1 || plan.Changes[0].File != "notes/a.md" {
		t.Fatalf("collection filter failed: %+v", plan.Changes)
	}
	for _, cd := range plan.ConfigDrift {
		if cd.Collection == "posts" {
			t.Fatalf("posts drift leaked under -c notes: %+v", plan.ConfigDrift)
		}
	}
	var fields []string
	for _, cd := range plan.ConfigDrift {
		fields = append(fields, cd.Collection+"|"+cd.Override+"|"+cd.Field)
	}
	for _, want := range []string{
		"notes||rules.tags.allowed_values",
		"notes|special-*.md|rules.tags.allowed_values",
		"notes||rules.orphans.exempt_tags",
	} {
		if !slices.Contains(fields, want) {
			t.Fatalf("missing expected drift %q in %v", want, fields)
		}
	}

	// Renaming a tag listed in both workflow_tags and draft_tags surfaces drift on both fields.
	draftPlan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action:     tagops.ActionRename,
		Old:        "status:old",
		New:        "status:new",
		Collection: "notes",
		Force:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var wfDrift, draftDrift bool
	for _, cd := range draftPlan.ConfigDrift {
		if cd.Field == "rules.tags.workflow_tags" && cd.Value == "status:old" {
			wfDrift = true
			if strings.Contains(cd.Message, "draft status") {
				t.Fatalf("workflow_tags drift should not mention draft status: %q", cd.Message)
			}
		}
		if cd.Field == "rules.tags.draft_tags" && cd.Value == "status:old" {
			draftDrift = true
		}
	}
	if !wfDrift || !draftDrift {
		t.Fatalf("expected both workflow_tags and draft_tags drift, got %+v", draftPlan.ConfigDrift)
	}
}

func TestAutoQuotingYAMLSpecialValuesAndHostileYAML(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`
	writeTestFile(t, root, "notes/plain.md", "---\ntitle: Plain\ntags:\n  - old\n---\nBody.\n")
	writeTestFile(t, root, "notes/alias.md", "---\ntitle: Alias\nbase: &ref\n  - old\ntags: *ref\n---\nBody.\n")
	writeTestFile(t, root, "notes/malformed.md", "---\ntitle: [unterminated\n---\nBody.\n")

	cfg, v := loadCortex(t, root, cfgYAML)

	// Renaming plain tag to "true" (YAML bool literal) must auto-quote so it stays a string scalar!
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "old",
		New:    "true",
	})
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.OK {
		t.Fatalf("expected OK=true, got %+v", plan)
	}
	if plan.FilesChanged != 1 || plan.Changes[0].File != "notes/plain.md" {
		t.Fatalf("only plain.md should be rewritten, got %+v", plan.Changes)
	}
	if !strings.Contains(plan.Diff, `+"  - \"true\""`[1:]) && !strings.Contains(plan.Diff, "+  - \"true\"") {
		t.Fatalf("expected YAML bool literal 'true' to be auto-quoted in diff:\n%s", plan.Diff)
	}

	var kinds []string
	for _, w := range plan.ManualWarnings {
		kinds = append(kinds, w.File+":"+w.Kind)
	}
	if !slices.Contains(kinds, "notes/alias.md:yaml_alias") || !slices.Contains(kinds, "notes/malformed.md:frontmatter_error") {
		t.Fatalf("expected yaml_alias and frontmatter_error manual warnings, got %+v", plan.ManualWarnings)
	}

	// Verify git apply + post-apply rules.Evaluate cleanly reads "true" as tag!
	applyGitPatch(t, root, plan.Diff)
	vAfter, err := cortex.Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	doc := vAfter.ByRelPath["notes/plain.md"]
	if doc == nil || !slices.Equal(doc.Tags, []string{"true"}) {
		t.Fatalf("expected post-apply tag [true], got %+v", doc.Tags)
	}
	_ = rules.Evaluate(vAfter, graph.Build(vAfter))
}

func TestInvalidOptionsRejectedWithTypedError(t *testing.T) {
	root := t.TempDir()
	cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`)
	badCases := []tagops.Options{
		{Action: "unknown", Old: "a", New: "b"},
		{Action: tagops.ActionRename, Old: "", New: "b"},
		{Action: tagops.ActionRename, Old: "a", New: ""},
		{Action: tagops.ActionRename, Old: "a", New: "a"},
		{Action: tagops.ActionRename, Old: "a\nb", New: "c"},
		{Action: tagops.ActionRename, Old: "a", New: "b\x00c"},
		{Action: tagops.ActionRename, Old: " a", New: "b"},
		{Action: tagops.ActionRename, Old: ":", New: "new", Prefix: true},
		{Action: tagops.ActionRename, Old: "old:", New: "old", Prefix: true},
		{Action: tagops.ActionRemove, Old: "a", New: "unexpected"},
		{Action: tagops.ActionRemove, Old: "::", Prefix: true},
		{Action: tagops.ActionRename, Old: string([]byte{0xff, 0xfe}), New: "valid"},
	}
	for _, tc := range badCases {
		_, err := tagops.BuildPlan(cfg, v, tc)
		if err == nil {
			t.Errorf("expected error for %+v, got nil", tc)
			continue
		}
		var opErr *tagops.Error
		if !errors.As(err, &opErr) || !errors.Is(err, tagops.ErrInvalidOp) {
			t.Errorf("expected *tagops.Error wrapping ErrInvalidOp for %+v, got %T: %v", tc, err, err)
		}
	}
}

func TestEdgeCasesMultilineFlowMultiHunkUnicodeAndHostileStructures(t *testing.T) {
	root := t.TempDir()
	cfgYAML := `
version: 1
scope: { mode: allow, patterns: ["notes/**", "journal/**"] }
tags: { delimiter: ":" }
collections:
  notes: { path: "notes", layout: "flat" }
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        inline_tags_prefix: "tags:"
`
	// Multiline flow removing last item (must strip dangling comma on previous surviving item).
	writeTestFile(t, root, "notes/ml-tail.md", "---\ntitle: ML Tail\ndate: 2026-04-01\ntags: [\n  systems:keep,\n  systems:old\n]\n---\nBody.\n")
	// Duplicate tags key -> manual warning, zero crash.
	writeTestFile(t, root, "notes/dup-key.md", "---\ntitle: Dup\ntags: [systems:old]\ntags: [other]\n---\nBody.\n")
	// Block literal scalar tag -> manual warning, zero crash.
	writeTestFile(t, root, "notes/literal-tag.md", "---\ntitle: Literal\ntags:\n  - |\n    systems:old\n---\nBody.\n")
	// Empty frontmatter & null/map tags -> untouched, zero crash.
	writeTestFile(t, root, "notes/empty-fm.md", "---\n---\nBody.\n")
	writeTestFile(t, root, "notes/map-tags.md", "---\ntitle: Map Tags\ntags:\n  a: 1\n---\nBody.\n")
	// Filename with spaces & Unicode + single-quoted tag + flow auto-quote target.
	writeTestFile(t, root, "notes/café note.md", "---\ntitle: Café\ntags: [systems:old, keep:tag]\n---\nBody.\n")
	// Multi-hunk file (frontmatter at line 3 + journal entry far below line 20).
	multiHunk := "---\ntitle: Multi Hunk\nperiod: 2026-04\ntags: [systems:old]\n---\n\nLine 1\nLine 2\nLine 3\nLine 4\nLine 5\nLine 6\nLine 7\nLine 8\nLine 9\nLine 10\n\n## 2026-04-01 — Far Entry\ntags: systems:old, other\n\nBody.\n"
	writeTestFile(t, root, "journal/2026-04.md", multiHunk)

	cfg, v := loadCortex(t, root, cfgYAML)

	// 1. Remove systems:old (tests ml-tail comma stripping, multi-hunk git apply, unicode/space filename).
	plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
		Action: tagops.ActionRemove,
		Old:    "systems:old",
	})
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if !plan.OK {
		t.Fatalf("expected OK=true, got %+v", plan)
	}
	if strings.Count(plan.Diff, "@@ ") < 4 {
		t.Fatalf("expected at least 4 hunks across ml-tail, café note, and multi-hunk journal:\n%s", plan.Diff)
	}

	var warnKinds []string
	for _, w := range plan.ManualWarnings {
		warnKinds = append(warnKinds, w.File+":"+w.Kind)
	}
	if !slices.Contains(warnKinds, "notes/dup-key.md:frontmatter_error") {
		t.Fatalf("missing frontmatter_error warning for duplicate tags key: %+v", plan.ManualWarnings)
	}
	if !slices.Contains(warnKinds, "notes/literal-tag.md:yaml_multiline_tag") {
		t.Fatalf("missing yaml_multiline_tag warning: %+v", plan.ManualWarnings)
	}

	applyGitPatch(t, root, plan.Diff)

	mlGot, err := os.ReadFile(filepath.Join(root, "notes/ml-tail.md"))
	if err != nil {
		t.Fatal(err)
	}
	wantML := "---\ntitle: ML Tail\ndate: 2026-04-01\ntags: [\n  systems:keep\n]\n---\nBody.\n"
	if string(mlGot) != wantML {
		t.Fatalf("ml-tail mismatch:\nGOT:\n%q\nWANT:\n%q", string(mlGot), wantML)
	}

	// 2. Comma-containing target tag warns safely on journal entry while quoting properly in YAML flow.
	root2 := t.TempDir()
	writeTestFile(t, root2, "notes/flow.md", "---\ntitle: Flow\ntags: [old, keep]\n---\nBody.\n")
	writeTestFile(t, root2, "journal/2026-04.md", "---\ntitle: J\nperiod: 2026-04\n---\n\n## 2026-04-01 — Entry\ntags: old, keep\n\nBody.\n")
	cfg2, v2 := loadCortex(t, root2, cfgYAML)
	pComma, err := tagops.BuildPlan(cfg2, v2, tagops.Options{
		Action: tagops.ActionRename,
		Old:    "old",
		New:    "a,b",
	})
	if err != nil {
		t.Fatalf("BuildPlan comma failed: %v", err)
	}
	foundEntryCommaWarn := false
	for _, w := range pComma.ManualWarnings {
		if w.Kind == "entry_comma_tag" && w.File == "journal/2026-04.md" {
			foundEntryCommaWarn = true
		}
	}
	if !foundEntryCommaWarn {
		t.Fatalf("expected entry_comma_tag warning, got %+v", pComma.ManualWarnings)
	}
	if !strings.Contains(pComma.Diff, `tags: ["a,b", keep]`) {
		t.Fatalf("expected flow tag with comma to be auto-quoted:\n%s", pComma.Diff)
	}
	applyGitPatch(t, root2, pComma.Diff)
}

func TestAdversarialReviewRegressions(t *testing.T) {
	t.Run("split-line block dash warns cleanly without corrupting or aborting", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/split-dash.md", "---\ntitle: Split Dash\ntags:\n  -\n    old\n  - keep\n---\nBody.\n")
		writeTestFile(t, root, "notes/normal.md", "---\ntitle: Normal\ntags:\n  - old\n  - keep\n---\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRemove, Old: "old"})
		if err != nil {
			t.Fatalf("BuildPlan aborted: %v", err)
		}
		if !plan.OK || plan.FilesChanged != 1 || plan.Changes[0].File != "notes/normal.md" {
			t.Fatalf("expected only normal.md changed, got ok=%v changes=%+v", plan.OK, plan.Changes)
		}
		if len(plan.ManualWarnings) != 1 || plan.ManualWarnings[0].File != "notes/split-dash.md" || plan.ManualWarnings[0].Kind != "yaml_multiline_tag" {
			t.Fatalf("expected yaml_multiline_tag warning on split-dash.md, got %+v", plan.ManualWarnings)
		}
		applyGitPatch(t, root, plan.Diff)
	})

	t.Run("coerced and null YAML sibling tags preserve untouched bytes", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/mixed.md", "---\ntitle: Mixed\ntags:\n  - \"\"\n  - null\n  - ~\n  - True\n  - 1.0\n  - 0x10\n  - 2026-04-01\n  - old\n---\nBody.\n")
		writeTestFile(t, root, "notes/null-and-old.md", "---\ntitle: NullAndOld\ntags: [null, old]\n---\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRemove, Old: "old"})
		if err != nil {
			t.Fatalf("BuildPlan failed on coerced/null siblings: %v", err)
		}
		if !plan.OK || plan.FilesChanged != 2 {
			t.Fatalf("unexpected plan: ok=%v changed=%d", plan.OK, plan.FilesChanged)
		}
		applyGitPatch(t, root, plan.Diff)

		gotNull, err := os.ReadFile(filepath.Join(root, "notes/null-and-old.md"))
		if err != nil {
			t.Fatal(err)
		}
		if string(gotNull) != "---\ntitle: NullAndOld\ntags: [null]\n---\nBody.\n" {
			t.Fatalf("unexpected null-and-old result: %q", string(gotNull))
		}
	})

	t.Run("pre-existing broken link shifted by block tag deletion does not falsely block", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/shifted-link.md", "---\ntitle: Shifted\ntags:\n  - old\n  - keep\n---\nBroken [Missing](/notes/missing.md) link.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      links:
        style: "markdown_only"
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRemove, Old: "old"})
		if err != nil {
			t.Fatalf("BuildPlan failed: %v", err)
		}
		if !plan.OK || len(plan.ValidationErrors) != 0 {
			t.Fatalf("pre-existing shifted broken link falsely blocked refactor: ok=%v errs=%+v", plan.OK, plan.ValidationErrors)
		}
	})

	t.Run("unquoted apostrophe in flow tags and leading-comma multiline flow", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/apostrophe.md", "---\ntitle: Apo\ntags: [don't, old]\nsummary: it's ] done\n---\nBody.\n")
		writeTestFile(t, root, "notes/leading-comma.md", "---\ntitle: LeadComma\ntags: [\n  old\n  , keep\n]\n---\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRemove, Old: "old"})
		if err != nil {
			t.Fatalf("BuildPlan failed: %v", err)
		}
		if !plan.OK || plan.FilesChanged != 2 {
			t.Fatalf("expected 2 changed files, got ok=%v changed=%d warns=%+v", plan.OK, plan.FilesChanged, plan.ManualWarnings)
		}
		applyGitPatch(t, root, plan.Diff)

		gotApo, _ := os.ReadFile(filepath.Join(root, "notes/apostrophe.md"))
		if string(gotApo) != "---\ntitle: Apo\ntags: [don't]\nsummary: it's ] done\n---\nBody.\n" {
			t.Fatalf("apostrophe mismatch: %q", string(gotApo))
		}
		gotLead, _ := os.ReadFile(filepath.Join(root, "notes/leading-comma.md"))
		if string(gotLead) != "---\ntitle: LeadComma\ntags: [\n  keep\n]\n---\nBody.\n" {
			t.Fatalf("leading-comma mismatch: %q", string(gotLead))
		}
	})

	t.Run("git C-style path quoting with quote and NBSP applies cleanly", func(t *testing.T) {
		root := t.TempDir()
		rel := "notes/a\"b\u00a0c.md"
		writeTestFile(t, root, rel, "---\ntitle: Tricky Path\ntags: [old]\n---\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRename, Old: "old", New: "new"})
		if err != nil {
			t.Fatalf("BuildPlan failed: %v", err)
		}
		if strings.Contains(plan.Diff, `\u00a0`) || strings.Contains(plan.Diff, `\x`) {
			t.Fatalf("diff used Go escapes unsupported by git apply:\n%s", plan.Diff)
		}
		applyGitPatch(t, root, plan.Diff)
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "tags: [new]") {
			t.Fatalf("expected renamed tag after git apply, got:\n%s", string(got))
		}
	})

	t.Run("flow root frontmatter, merge-key tags warning, Unicode NBSP entry prefix, and original line numbers", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/flow-root.md", "---\n{title: FlowRoot, tags: old}\n---\nBody.\n")
		writeTestFile(t, root, "notes/merge-key.md", "---\ndefaults: &def\n  tags: [old]\n<<: *def\ntitle: Merged\n---\nBody.\n")
		// Block frontmatter deletes a line AND journal entry has leading NBSP before "tags:".
		writeTestFile(t, root, "journal/2026-04.md", "---\ntitle: J\nperiod: 2026-04\ntags:\n  - old\n  - keep\n---\n\n## 2026-04-01 — Entry\n\u00a0tags: old, other\n\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**", "journal/**"] }
collections:
  notes: { path: "notes", layout: "flat" }
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        inline_tags_prefix: "tags:"
`)
		// 1. Flow-root rename to comma-containing value auto-quotes properly.
		pFlow, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRename, Old: "old", New: "a,b", Collection: "notes"})
		if err != nil {
			t.Fatalf("flow-root BuildPlan failed: %v", err)
		}
		if !strings.Contains(pFlow.Diff, `{title: FlowRoot, tags: "a,b"}`) {
			t.Fatalf("expected auto-quoted flow-root scalar:\n%s", pFlow.Diff)
		}
		// Merge-key inherited tag must emit yaml_alias manual warning.
		foundMergeWarn := false
		for _, w := range pFlow.ManualWarnings {
			if w.File == "notes/merge-key.md" && w.Kind == "yaml_alias" {
				foundMergeWarn = true
			}
		}
		if !foundMergeWarn {
			t.Fatalf("expected yaml_alias warning for merge-key.md, got %+v", pFlow.ManualWarnings)
		}

		// 2. Journal NBSP prefix preserved & original file line number (line 10, not shifted line 9) reported!
		pJour, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRemove, Old: "old", Collection: "journal"})
		if err != nil {
			t.Fatalf("journal BuildPlan failed: %v", err)
		}
		if len(pJour.Changes) != 1 || len(pJour.Changes[0].Edits) != 2 {
			t.Fatalf("expected 2 edits (frontmatter + entry), got %+v", pJour.Changes)
		}
		entryEdit := pJour.Changes[0].Edits[1]
		if entryEdit.Location != "entry" || entryEdit.Line != 10 {
			t.Fatalf("expected original file line 10 for entry edit after frontmatter deletion, got %+v", entryEdit)
		}
		if !strings.Contains(pJour.Diff, "+\u00a0tags: other\n") {
			t.Fatalf("Unicode NBSP prefix corrupted:\n%q", pJour.Diff)
		}
		applyGitPatch(t, root, pJour.Diff)
	})

	t.Run("unrelated collections do not produce config drift noise and overrides inherit workflow_tags", func(t *testing.T) {
		root := t.TempDir()
		writeTestFile(t, root, "notes/a.md", "---\ntitle: A\ntags: [eng:old]\n---\nBody.\n")
		writeTestFile(t, root, "books/b.md", "---\ntitle: B\ntags: [genre:scifi]\n---\nBody.\n")
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["notes/**", "books/**"] }
collections:
  notes:
    path: "notes"
    layout: "flat"
    rules:
      tags:
        pattern: "^eng:[a-z]+$"
        workflow_tags: ["status:draft"]
    overrides:
      - match: "*.md"
        rules:
          tags:
            allowed_values: ["eng:old", "eng:new"]
  books:
    path: "books"
    layout: "flat"
    rules:
      tags:
        pattern: "^genre:[a-z]+$"
        allowed_values: ["genre:scifi"]
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{
			Action: tagops.ActionRename,
			Old:    "eng:old",
			New:    "status:draft",
			Force:  true,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, cd := range plan.ConfigDrift {
			if cd.Collection == "books" {
				t.Fatalf("unrelated books collection leaked into config_drift: %+v", plan.ConfigDrift)
			}
			if cd.Collection == "notes" && cd.Override == "*.md" && cd.Value == "status:draft" {
				t.Fatalf("override failed to inherit collection workflow_tags: %+v", cd)
			}
		}
	})

	t.Run("large file diff trims prefix/suffix and applies cleanly", func(t *testing.T) {
		root := t.TempDir()
		var sb strings.Builder
		sb.WriteString("---\ntitle: Large\nperiod: 2026-04\ntags: [old]\n---\n\n")
		for i := 0; i < 2000; i++ {
			sb.WriteString("Filler line for large journal file.\n")
		}
		sb.WriteString("\n## 2026-04-01 — Tail Entry\ntags: old, keep\n\nEnd.\n")
		writeTestFile(t, root, "journal/2026-04.md", sb.String())
		cfg, v := loadCortex(t, root, `
version: 1
scope: { mode: allow, patterns: ["journal/**"] }
collections:
  journal:
    path: "journal"
    layout: "flat"
    rules:
      entries:
        heading_pattern: "^## (20\\d{2}-\\d{2}-\\d{2})(?: — (.+))?$"
        inline_tags_prefix: "tags:"
`)
		plan, err := tagops.BuildPlan(cfg, v, tagops.Options{Action: tagops.ActionRename, Old: "old", New: "new"})
		if err != nil {
			t.Fatal(err)
		}
		if !plan.OK || plan.TagsChanged != 2 {
			t.Fatalf("unexpected large file plan: ok=%v tags=%d", plan.OK, plan.TagsChanged)
		}
		applyGitPatch(t, root, plan.Diff)
	})
}
