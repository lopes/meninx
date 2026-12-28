package tagops

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
	"github.com/lopes/meninx/internal/rules"
)

// BuildPlan computes a strictly read-only bulk tag refactoring plan over an already-loaded Cortex.
// It never reads or writes files on disk: all rewrites, pre-flight rule validation, config drift
// checks, and unified diff generation run purely in memory.
func BuildPlan(cfg *config.Config, v *cortex.Cortex, opts Options) (*Plan, error) {
	if cfg == nil || v == nil {
		return nil, &Error{Op: opts.Action, Err: fmt.Errorf("%w: nil config or cortex", ErrInvalidOp)}
	}
	if opts.Collection != "" {
		if _, ok := cfg.Collections[opts.Collection]; !ok {
			return nil, &Error{Op: opts.Action, Err: fmt.Errorf("%w: unknown collection %q", ErrInvalidOp, opts.Collection)}
		}
	}

	m, err := newTagMatcher(cfg, opts)
	if err != nil {
		return nil, err
	}

	plan := &Plan{
		OK:                 true,
		Command:            "tag",
		Operation:          opts.Action,
		Old:                m.oldTag,
		New:                m.newTag,
		Prefix:             opts.Prefix,
		Collection:         opts.Collection,
		Force:              opts.Force,
		Changes:            []FileChange{},
		ValidationErrors:   []rules.Diagnostic{},
		ValidationWarnings: []rules.Diagnostic{},
		ConfigDrift:        []ConfigDrift{},
		ManualWarnings:     []ManualWarning{},
	}

	// Collect candidate documents in deterministic sorted RelPath order.
	candidates := v.Docs
	if opts.Collection != "" {
		candidates = v.ByCollection[opts.Collection]
	}
	plan.FilesScanned = len(candidates)

	changedDocs := make(map[string]*cortex.Document)
	touchedOldTags := make(map[string]map[string]bool) // col -> set of matched old tags
	rewrittenPairs := make(map[string]map[string]string)
	var diffBuf strings.Builder

	for _, doc := range candidates {
		curRaw := doc.RawContent
		var docEdits []TagEdit

		// 1. YAML frontmatter tags:
		afterFM, fmEdits, fmWarns, err := rewriteFrontmatterTags(doc, curRaw, m)
		if err != nil {
			return nil, err
		}
		curRaw = afterFM
		docEdits = append(docEdits, fmEdits...)
		plan.ManualWarnings = append(plan.ManualWarnings, fmWarns...)

		// 2. Configured journal entries.inline_tags_prefix lines:
		afterEntries, entryEdits, entryWarns := rewriteEntryInlineTags(doc, curRaw, m)
		curRaw = afterEntries
		docEdits = append(docEdits, entryEdits...)
		plan.ManualWarnings = append(plan.ManualWarnings, entryWarns...)

		// 3. Prose #hashtags: NEVER auto-patched; emit file:line manual warnings only when enabled.
		if cfg.Tags.InlineHashtags {
			for _, hit := range cortex.FindInlineHashtags(doc.Body, doc.BodyLineOffset) {
				if _, ok := m.match(hit.Tag); ok {
					plan.ManualWarnings = append(plan.ManualWarnings, ManualWarning{
						File:       doc.RelPath,
						Collection: doc.Collection,
						Line:       hit.Line,
						Kind:       "inline_hashtag",
						Tag:        hit.Tag,
						Message:    fmt.Sprintf("matching prose hashtag #%s is not auto-patched; review manually", hit.Tag),
					})
				}
			}
		}

		for _, ed := range docEdits {
			if touchedOldTags[doc.Collection] == nil {
				touchedOldTags[doc.Collection] = make(map[string]bool)
			}
			touchedOldTags[doc.Collection][ed.From] = true
			if ed.To != "" {
				if rewrittenPairs[doc.Collection] == nil {
					rewrittenPairs[doc.Collection] = make(map[string]string)
				}
				rewrittenPairs[doc.Collection][ed.From] = ed.To
			}
		}

		if bytes.Equal(curRaw, doc.RawContent) {
			continue
		}

		reindexed, err := cortex.ReindexDocument(cfg, doc, curRaw)
		if err != nil {
			return nil, &Error{Op: opts.Action, Err: fmt.Errorf("%w: reindex %q: %v", ErrRewriteVerification, doc.RelPath, err)}
		}
		changedDocs[doc.RelPath] = reindexed

		plan.Changes = append(plan.Changes, FileChange{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Edits:      docEdits,
		})
		plan.TagsChanged += len(docEdits)

		fileDiff := UnifiedDiff(doc.RelPath, doc.RawContent, curRaw)
		diffBuf.WriteString(fileDiff)
	}

	plan.FilesChanged = len(plan.Changes)

	// 4. Pre-flight in-memory validation against full cortex rules (diffed vs baseline).
	if len(changedDocs) > 0 {
		baseRep := rules.Evaluate(v, graph.Build(v))
		simV := buildSimulatedCortex(v, changedDocs)
		simRep := rules.Evaluate(simV, graph.Build(simV))

		if opts.Collection != "" {
			baseRep = baseRep.FilterCollection(opts.Collection)
			simRep = simRep.FilterCollection(opts.Collection)
		}

		plan.ValidationErrors = diffDiagnostics(simRep.Errors, baseRep.Errors)
		plan.ValidationWarnings = diffDiagnostics(simRep.Warnings, baseRep.Warnings)
	}

	// 5. Advisory config.yaml drift detection (never mutates config.yaml).
	plan.ConfigDrift = detectConfigDrift(cfg, m, opts.Collection, touchedOldTags, rewrittenPairs)

	sortManualWarnings(plan.ManualWarnings)

	// 6. Gate diff output on newly introduced rule errors unless --force is set.
	if len(plan.ValidationErrors) > 0 && !opts.Force {
		plan.OK = false
		plan.Error = fmt.Sprintf("refactor introduces %d new rule error(s); pass --force to emit patch anyway", len(plan.ValidationErrors))
		plan.Diff = ""
	} else {
		plan.OK = true
		plan.Diff = diffBuf.String()
	}

	return plan, nil
}

func buildSimulatedCortex(orig *cortex.Cortex, overrides map[string]*cortex.Document) *cortex.Cortex {
	sim := &cortex.Cortex{
		Config:       orig.Config,
		Docs:         make([]*cortex.Document, len(orig.Docs)),
		ByRelPath:    make(map[string]*cortex.Document, len(orig.Docs)),
		ByCollection: make(map[string][]*cortex.Document, len(orig.ByCollection)),
		LayoutIssues: orig.LayoutIssues,
	}
	for i, d := range orig.Docs {
		doc := d
		if repl, ok := overrides[d.RelPath]; ok {
			doc = repl
		}
		sim.Docs[i] = doc
		sim.ByRelPath[doc.RelPath] = doc
		sim.ByCollection[doc.Collection] = append(sim.ByCollection[doc.Collection], doc)
	}
	return sim
}

// diagKey intentionally omits Line so pre-existing diagnostics shifted vertically by
// valid line deletions (block tags, multiline flow tags, removed entry lines) do not
// falsely trigger new pre-flight errors.
type diagKey struct {
	file       string
	collection string
	rule       string
	severity   rules.Severity
	message    string
}

func diffDiagnostics(after, before []rules.Diagnostic) []rules.Diagnostic {
	baseCounts := make(map[diagKey]int, len(before))
	for _, d := range before {
		k := diagKey{d.File, d.Collection, d.Rule, d.Severity, d.Message}
		baseCounts[k]++
	}
	out := make([]rules.Diagnostic, 0)
	for _, d := range after {
		k := diagKey{d.File, d.Collection, d.Rule, d.Severity, d.Message}
		if baseCounts[k] > 0 {
			baseCounts[k]--
			continue
		}
		out = append(out, d)
	}
	return out
}

func detectConfigDrift(
	cfg *config.Config,
	m tagMatcher,
	filterCol string,
	touchedOld map[string]map[string]bool,
	rewrittenPairs map[string]map[string]string,
) []ConfigDrift {
	var out []ConfigDrift
	seen := make(map[string]bool)

	add := func(d ConfigDrift) {
		key := d.Collection + "\x00" + d.Override + "\x00" + d.Field + "\x00" + d.Value + "\x00" + d.Message
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, d)
	}

	inspectRules := func(colName, overrideMatch string, r config.RulesConfig, inheritedWorkflow []string) {
		effectiveWorkflow := make([]string, 0, len(inheritedWorkflow)+len(r.Tags.WorkflowTags))
		effectiveWorkflow = append(effectiveWorkflow, inheritedWorkflow...)
		for _, wt := range r.Tags.WorkflowTags {
			if !slices.Contains(effectiveWorkflow, wt) {
				effectiveWorkflow = append(effectiveWorkflow, wt)
			}
		}

		// 1. rules.tags.allowed_values
		ruleMentionsOld := false
		for _, val := range r.Tags.AllowedValues {
			if repl, ok := m.match(val); ok {
				ruleMentionsOld = true
				var msg string
				if m.action == ActionRemove {
					msg = fmt.Sprintf("config lists removed tag %q in rules.tags.allowed_values", val)
				} else {
					msg = fmt.Sprintf("config lists old tag %q in rules.tags.allowed_values (consider updating to %q)", val, repl)
				}
				add(ConfigDrift{
					Collection: colName,
					Override:   overrideMatch,
					Field:      "rules.tags.allowed_values",
					Value:      val,
					Message:    msg,
				})
			}
		}

		// 2. rules.tags.workflow_tags
		for _, wf := range r.Tags.WorkflowTags {
			if repl, ok := m.match(wf); ok {
				ruleMentionsOld = true
				var msg string
				if m.action == ActionRemove {
					msg = fmt.Sprintf("config lists removed tag %q in rules.tags.workflow_tags", wf)
				} else {
					msg = fmt.Sprintf("config lists old tag %q in rules.tags.workflow_tags (consider updating to %q)", wf, repl)
				}
				add(ConfigDrift{
					Collection: colName,
					Override:   overrideMatch,
					Field:      "rules.tags.workflow_tags",
					Value:      wf,
					Message:    msg,
				})
			}
		}

		// 2b. rules.tags.draft_tags
		for _, dt := range r.Tags.DraftTags {
			if repl, ok := m.match(dt); ok {
				ruleMentionsOld = true
				var msg string
				if m.action == ActionRemove {
					msg = fmt.Sprintf("config lists removed tag %q in rules.tags.draft_tags (may change draft status)", dt)
				} else {
					msg = fmt.Sprintf("config lists old tag %q in rules.tags.draft_tags (consider updating to %q; affects draft status)", dt, repl)
				}
				add(ConfigDrift{
					Collection: colName,
					Override:   overrideMatch,
					Field:      "rules.tags.draft_tags",
					Value:      dt,
					Message:    msg,
				})
			}
		}

		// Gate target-tag allowed_values / pattern checks on this collection or rule actually
		// being affected so unrelated collections with disjoint taxonomies produce zero noise.
		colAffected := len(touchedOld[colName]) > 0 || ruleMentionsOld

		if colAffected && m.action == ActionRename && len(r.Tags.AllowedValues) > 0 {
			if !m.prefix {
				if !slices.Contains(r.Tags.AllowedValues, m.newTag) && !slices.Contains(effectiveWorkflow, m.newTag) {
					add(ConfigDrift{
						Collection: colName,
						Override:   overrideMatch,
						Field:      "rules.tags.allowed_values",
						Value:      m.newTag,
						Message:    fmt.Sprintf("target tag %q is not listed in rules.tags.allowed_values", m.newTag),
					})
				}
			} else {
				for _, target := range sortedMapValues(rewrittenPairs[colName]) {
					if !slices.Contains(r.Tags.AllowedValues, target) && !slices.Contains(effectiveWorkflow, target) {
						add(ConfigDrift{
							Collection: colName,
							Override:   overrideMatch,
							Field:      "rules.tags.allowed_values",
							Value:      target,
							Message:    fmt.Sprintf("rewritten tag %q is not listed in rules.tags.allowed_values", target),
						})
					}
				}
			}
		}

		// 3. rules.tags.pattern
		if colAffected && m.action == ActionRename && r.Tags.Pattern != "" {
			if re, err := regexp.Compile(r.Tags.Pattern); err == nil {
				if !m.prefix {
					if !slices.Contains(effectiveWorkflow, m.newTag) && !re.MatchString(m.newTag) {
						add(ConfigDrift{
							Collection: colName,
							Override:   overrideMatch,
							Field:      "rules.tags.pattern",
							Value:      r.Tags.Pattern,
							Message:    fmt.Sprintf("target tag %q does not match rules.tags.pattern %q", m.newTag, r.Tags.Pattern),
						})
					}
				} else {
					for _, target := range sortedMapValues(rewrittenPairs[colName]) {
						if !slices.Contains(effectiveWorkflow, target) && !re.MatchString(target) {
							add(ConfigDrift{
								Collection: colName,
								Override:   overrideMatch,
								Field:      "rules.tags.pattern",
								Value:      r.Tags.Pattern,
								Message:    fmt.Sprintf("rewritten tag %q does not match rules.tags.pattern %q", target, r.Tags.Pattern),
							})
							break
						}
					}
				}
			}
		}

		// 4. rules.orphans.exempt_tags (glob patterns)
		for _, pat := range r.Orphans.ExemptTags {
			affected := false
			if _, ok := m.match(pat); ok {
				affected = true
			} else if ok, err := config.MatchGlob(pat, m.oldTag); err == nil && ok {
				if m.action == ActionRemove {
					affected = true
				} else if newOK, err := config.MatchGlob(pat, m.newTag); err == nil && !newOK {
					affected = true
				}
			} else if len(touchedOld[colName]) > 0 {
				for oldTag := range touchedOld[colName] {
					if ok, err := config.MatchGlob(pat, oldTag); err == nil && ok {
						if m.action == ActionRemove {
							affected = true
							break
						}
						if target, hasTarget := rewrittenPairs[colName][oldTag]; hasTarget {
							if newOK, err := config.MatchGlob(pat, target); err == nil && !newOK {
								affected = true
								break
							}
						}
					}
				}
			}
			if affected {
				var msg string
				if m.action == ActionRemove {
					msg = fmt.Sprintf("orphan exemption pattern %q matches removed tag %q", pat, m.oldTag)
				} else {
					msg = fmt.Sprintf("orphan exemption pattern %q matches old tag %q but may not cover renamed tag %q", pat, m.oldTag, m.newTag)
				}
				add(ConfigDrift{
					Collection: colName,
					Override:   overrideMatch,
					Field:      "rules.orphans.exempt_tags",
					Value:      pat,
					Message:    msg,
				})
			}
		}
	}

	for _, colName := range cfg.CollectionOrder {
		if filterCol != "" && colName != filterCol {
			continue
		}
		col := cfg.Collections[colName]
		if col == nil {
			continue
		}
		inspectRules(colName, "", col.Rules, nil)
		for _, ov := range col.Overrides {
			inspectRules(colName, ov.Match, ov.Rules, col.Rules.Tags.WorkflowTags)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Collection != out[j].Collection {
			return out[i].Collection < out[j].Collection
		}
		if out[i].Override != out[j].Override {
			return out[i].Override < out[j].Override
		}
		if out[i].Field != out[j].Field {
			return out[i].Field < out[j].Field
		}
		return out[i].Value < out[j].Value
	})

	if out == nil {
		return []ConfigDrift{}
	}
	return out
}

func sortedMapValues(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(m))
	out := make([]string, 0, len(m))
	for _, v := range m {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func sortManualWarnings(ws []ManualWarning) {
	sort.Slice(ws, func(i, j int) bool {
		if ws[i].File != ws[j].File {
			return ws[i].File < ws[j].File
		}
		if ws[i].Line != ws[j].Line {
			return ws[i].Line < ws[j].Line
		}
		if ws[i].Kind != ws[j].Kind {
			return ws[i].Kind < ws[j].Kind
		}
		return ws[i].Tag < ws[j].Tag
	})
}
