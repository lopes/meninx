package tagops

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/cortex"
	"go.yaml.in/yaml/v3"
)

type byteEdit struct {
	start       int
	end         int
	replacement string
}

type scalarSpan struct {
	start    int
	end      int
	line     int // 1-based inside fmBytes
	fileLine int // 1-based inside full document
	value    string
	style    yaml.Style
}

func rewriteFrontmatterTags(doc *cortex.Document, raw []byte, m tagMatcher) ([]byte, []TagEdit, []ManualWarning, error) {
	if doc.FrontmatterErr != nil {
		return raw, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       1,
			Kind:       "frontmatter_error",
			Message:    fmt.Sprintf("skipped frontmatter rewrite due to invalid YAML frontmatter: %v", doc.FrontmatterErr),
		}}, nil
	}

	fmStart, fmEnd, _, _, hasFM := cortex.SplitFrontmatterBounds(raw)
	if !hasFM || fmEnd <= fmStart {
		return raw, nil, nil, nil
	}
	fmBytes := raw[fmStart:fmEnd]
	if len(bytes.TrimSpace(fmBytes)) == 0 {
		return raw, nil, nil, nil
	}

	var root yaml.Node
	if err := yaml.Unmarshal(fmBytes, &root); err != nil {
		return raw, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       1,
			Kind:       "frontmatter_error",
			Message:    fmt.Sprintf("skipped frontmatter rewrite: %v", err),
		}}, nil
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return raw, nil, nil, nil
	}
	mapping := root.Content[0]

	var keyNodes []*yaml.Node
	var valNodes []*yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == "tags" {
			keyNodes = append(keyNodes, mapping.Content[i])
			valNodes = append(valNodes, mapping.Content[i+1])
		}
	}
	if len(keyNodes) == 0 {
		// Detect tags inherited via YAML merge keys (<<: *defaults) so they are never silently ignored.
		for _, inheritedTag := range cortex.ExtractYAMLTags(doc.Frontmatter["tags"]) {
			if _, ok := m.match(inheritedTag); ok {
				return raw, nil, []ManualWarning{{
					File:       doc.RelPath,
					Collection: doc.Collection,
					Line:       1,
					Kind:       "yaml_alias",
					Tag:        inheritedTag,
					Message:    fmt.Sprintf("skipped frontmatter rewrite: tag %q is inherited via YAML merge key (<<)", inheritedTag),
				}}, nil
			}
		}
		return raw, nil, nil, nil
	}
	if len(keyNodes) > 1 {
		return raw, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       keyNodes[1].Line + 1,
			Kind:       "yaml_duplicate_key",
			Message:    "skipped frontmatter rewrite: duplicate \"tags\" key in YAML frontmatter",
		}}, nil
	}

	keyNode := keyNodes[0]
	valNode := valNodes[0]

	// Reject aliases, anchors, or explicit custom YAML tags to avoid corrupting YAML semantics.
	if hasUnsafeYAMLNode(valNode) {
		return raw, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       valNode.Line + 1,
			Kind:       "yaml_alias",
			Message:    "skipped frontmatter rewrite: \"tags\" uses YAML alias, anchor, or custom tag",
		}}, nil
	}

	// Null or mapping values produce zero tags in ExtractYAMLTags.
	if valNode.Kind == yaml.MappingNode || (valNode.Kind == yaml.ScalarNode && valNode.Tag == "!!null") {
		return raw, nil, nil, nil
	}

	lineStarts := computeLineStartsBytes(fmBytes)
	rootInFlow := mapping.Style&yaml.FlowStyle != 0

	var (
		newFM    []byte
		edits    []TagEdit
		warnings []ManualWarning
		expected []string
		changed  bool
	)

	switch valNode.Kind {
	case yaml.ScalarNode:
		newFM, edits, warnings, expected, changed = rewriteScalarTags(doc, fmBytes, lineStarts, valNode, rootInFlow, m)
	case yaml.SequenceNode:
		if valNode.Style == yaml.FlowStyle {
			newFM, edits, warnings, expected, changed = rewriteFlowSequenceTags(doc, fmBytes, lineStarts, valNode, m)
		} else {
			newFM, edits, warnings, expected, changed = rewriteBlockSequenceTags(doc, fmBytes, lineStarts, keyNode, valNode, m)
		}
	default:
		return raw, nil, nil, nil
	}

	if !changed {
		return raw, nil, warnings, nil
	}

	newRaw := make([]byte, 0, len(raw)-len(fmBytes)+len(newFM))
	newRaw = append(newRaw, raw[:fmStart]...)
	newRaw = append(newRaw, newFM...)
	newRaw = append(newRaw, raw[fmEnd:]...)

	// Mandatory defensive post-rewrite verification: guarantee valid YAML and exact expected tags.
	if err := verifyFrontmatterRewrite(doc, newRaw, expected); err != nil {
		return raw, nil, nil, &Error{Op: m.action, Err: fmt.Errorf("%w in %q: %v", ErrRewriteVerification, doc.RelPath, err)}
	}
	return newRaw, edits, warnings, nil
}

func hasUnsafeYAMLNode(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return true
	}
	if n.Style&yaml.TaggedStyle != 0 {
		return true
	}
	for _, child := range n.Content {
		if hasUnsafeYAMLNode(child) {
			return true
		}
	}
	return false
}

func coerceYAMLNodeTag(node *yaml.Node) (string, bool) {
	if node == nil || node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return "", false
	}
	var decoded any
	if err := node.Decode(&decoded); err != nil {
		return "", false
	}
	return cortex.CoerceScalar(decoded)
}

func planSequenceNodes(items []*yaml.Node, m tagMatcher) (plans []itemPlan, expected []string, remainingNodes int, changed bool) {
	type coercedItem struct {
		val string
		ok  bool
	}
	coerced := make([]coercedItem, len(items))
	emitted := make(map[string]bool, len(items))
	for i, item := range items {
		v, ok := coerceYAMLNodeTag(item)
		coerced[i] = coercedItem{val: v, ok: ok}
		if ok {
			if _, matched := m.match(v); !matched {
				emitted[v] = true
			}
		}
	}

	plans = make([]itemPlan, len(items))
	expected = make([]string, 0, len(items))

	for i, ci := range coerced {
		if !ci.ok {
			// Null or empty/whitespace scalar ignored by ExtractYAMLTags: preserve untouched.
			plans[i] = itemPlan{action: itemKeep}
			remainingNodes++
			continue
		}
		repl, ok := m.match(ci.val)
		if !ok {
			plans[i] = itemPlan{action: itemKeep, from: ci.val, to: ci.val}
			expected = append(expected, ci.val)
			remainingNodes++
			continue
		}
		changed = true
		if m.action == ActionRemove {
			plans[i] = itemPlan{action: itemDelete, from: ci.val, kind: "remove"}
			continue
		}
		if emitted[repl] {
			plans[i] = itemPlan{action: itemDelete, from: ci.val, kind: "dedup"}
			continue
		}
		emitted[repl] = true
		plans[i] = itemPlan{action: itemReplace, from: ci.val, to: repl, kind: "rename"}
		expected = append(expected, repl)
		remainingNodes++
	}

	return plans, expected, remainingNodes, changed
}

func rewriteScalarTags(
	doc *cortex.Document,
	fmBytes []byte,
	lineStarts []int,
	valNode *yaml.Node,
	inFlow bool,
	m tagMatcher,
) ([]byte, []TagEdit, []ManualWarning, []string, bool) {
	tagVal, hasTag := coerceYAMLNodeTag(valNode)
	if !hasTag {
		return fmBytes, nil, nil, nil, false
	}
	plans, expected, _, changed := planSequenceNodes([]*yaml.Node{valNode}, m)
	if !changed {
		return fmBytes, nil, nil, nil, false
	}

	span, ok := locateScalarSpan(fmBytes, lineStarts, valNode, inFlow)
	if !ok {
		return fmBytes, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       valNode.Line + 1,
			Kind:       "yaml_multiline_tag",
			Tag:        tagVal,
			Message:    "skipped frontmatter rewrite: \"tags\" scalar spans multiple lines or uses block scalar style",
		}}, nil, false
	}

	p := plans[0]
	var repl string
	if p.action == itemDelete {
		repl = "[]"
	} else {
		repl = formatYAMLScalar(p.to, span.style, inFlow)
	}
	newFM := applyByteEdits(fmBytes, []byteEdit{{
		start:       span.start,
		end:         span.end,
		replacement: repl,
	}})
	edits := []TagEdit{{
		Location: "frontmatter",
		Line:     span.fileLine,
		From:     p.from,
		To:       p.to,
		Kind:     p.kind,
	}}
	return newFM, edits, nil, expected, true
}

func hasSameLineBlockDash(fmBytes []byte, lineStarts []int, sp scalarSpan) bool {
	lStart, _ := lineByteRange(fmBytes, lineStarts, sp.line)
	prefix := fmBytes[lStart:sp.start]
	i := 0
	for i < len(prefix) && (prefix[i] == ' ' || prefix[i] == '\t') {
		i++
	}
	if i >= len(prefix) || prefix[i] != '-' {
		return false
	}
	i++
	if i >= len(prefix) || (prefix[i] != ' ' && prefix[i] != '\t') {
		return false
	}
	for i < len(prefix) {
		if prefix[i] != ' ' && prefix[i] != '\t' {
			return false
		}
		i++
	}
	return true
}

func rewriteBlockSequenceTags(
	doc *cortex.Document,
	fmBytes []byte,
	lineStarts []int,
	keyNode *yaml.Node,
	valNode *yaml.Node,
	m tagMatcher,
) ([]byte, []TagEdit, []ManualWarning, []string, bool) {
	if len(valNode.Content) == 0 {
		return fmBytes, nil, nil, nil, false
	}

	spans := make([]scalarSpan, 0, len(valNode.Content))
	for _, item := range valNode.Content {
		if item.Kind != yaml.ScalarNode {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       item.Line + 1,
				Kind:       "yaml_multiline_tag",
				Message:    "skipped frontmatter rewrite: non-scalar item inside \"tags\" sequence",
			}}, nil, false
		}
		// Null items (e.g. bare "-" with no scalar text) are never edited; keep placeholder span.
		if item.Tag == "!!null" && item.Style == 0 && item.Value == "" {
			spans = append(spans, scalarSpan{line: item.Line, fileLine: item.Line + 1})
			continue
		}
		sp, ok := locateScalarSpan(fmBytes, lineStarts, item, false)
		if !ok || !hasSameLineBlockDash(fmBytes, lineStarts, sp) {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       item.Line + 1,
				Kind:       "yaml_multiline_tag",
				Message:    "skipped frontmatter rewrite: multiline, block scalar, or split-line item inside \"tags\" sequence",
			}}, nil, false
		}
		spans = append(spans, sp)
	}

	plans, expected, remainingNodes, changed := planSequenceNodes(valNode.Content, m)
	if !changed {
		return fmBytes, nil, nil, nil, false
	}

	var bEdits []byteEdit
	var tEdits []TagEdit

	for i, p := range plans {
		sp := spans[i]
		switch p.action {
		case itemReplace:
			bEdits = append(bEdits, byteEdit{
				start:       sp.start,
				end:         sp.end,
				replacement: formatYAMLScalar(p.to, sp.style, false),
			})
			tEdits = append(tEdits, TagEdit{
				Location: "frontmatter",
				Line:     sp.fileLine,
				From:     p.from,
				To:       p.to,
				Kind:     p.kind,
			})
		case itemDelete:
			lStart, lEnd := lineByteRange(fmBytes, lineStarts, sp.line)
			bEdits = append(bEdits, byteEdit{
				start:       lStart,
				end:         lEnd,
				replacement: "",
			})
			tEdits = append(tEdits, TagEdit{
				Location: "frontmatter",
				Line:     sp.fileLine,
				From:     p.from,
				Kind:     p.kind,
			})
		}
	}

	// If every block item was removed, insert " []" right after "tags:" on the key line
	// (preserving any inline comment on that line).
	if remainingNodes == 0 {
		keyLineStart, keyLineEnd := lineByteRange(fmBytes, lineStarts, keyNode.Line)
		keyLineContentEnd := trimLineBreakEnd(fmBytes, keyLineStart, keyLineEnd)
		keyColByte, ok := lineColToByte(fmBytes, lineStarts, keyNode.Line, keyNode.Column)
		if !ok {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       keyNode.Line + 1,
				Kind:       "frontmatter_error",
				Message:    "skipped frontmatter rewrite: could not locate \"tags:\" key position",
			}}, nil, false
		}
		colonIdx := findKeyColon(fmBytes, keyColByte, keyLineContentEnd)
		if colonIdx < 0 {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       keyNode.Line + 1,
				Kind:       "frontmatter_error",
				Message:    "skipped frontmatter rewrite: could not locate ':' after \"tags\" key",
			}}, nil, false
		}
		afterColon := fmBytes[colonIdx+1 : keyLineContentEnd]
		if len(bytes.TrimSpace(afterColon)) == 0 {
			// Replace trailing horizontal whitespace after ':' cleanly with " []".
			bEdits = append(bEdits, byteEdit{
				start:       colonIdx + 1,
				end:         keyLineContentEnd,
				replacement: " []",
			})
		} else {
			// Inline comment (or trailing text) follows ':' — insert " []" immediately after ':'.
			bEdits = append(bEdits, byteEdit{
				start:       colonIdx + 1,
				end:         colonIdx + 1,
				replacement: " []",
			})
		}
	}

	newFM := applyByteEdits(fmBytes, bEdits)
	return newFM, tEdits, nil, expected, true
}

func rewriteFlowSequenceTags(
	doc *cortex.Document,
	fmBytes []byte,
	lineStarts []int,
	valNode *yaml.Node,
	m tagMatcher,
) ([]byte, []TagEdit, []ManualWarning, []string, bool) {
	if len(valNode.Content) == 0 {
		return fmBytes, nil, nil, nil, false
	}

	openBracket, ok := lineColToByte(fmBytes, lineStarts, valNode.Line, valNode.Column)
	if !ok || openBracket >= len(fmBytes) || fmBytes[openBracket] != '[' {
		return fmBytes, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       valNode.Line + 1,
			Kind:       "frontmatter_error",
			Message:    "skipped frontmatter rewrite: could not locate opening '[' of flow \"tags\" sequence",
		}}, nil, false
	}

	spans := make([]scalarSpan, 0, len(valNode.Content))
	for _, item := range valNode.Content {
		if item.Kind != yaml.ScalarNode {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       item.Line + 1,
				Kind:       "yaml_multiline_tag",
				Message:    "skipped frontmatter rewrite: non-scalar item inside flow \"tags\" sequence",
			}}, nil, false
		}
		sp, ok := locateScalarSpan(fmBytes, lineStarts, item, true)
		if !ok {
			return fmBytes, nil, []ManualWarning{{
				File:       doc.RelPath,
				Collection: doc.Collection,
				Line:       item.Line + 1,
				Kind:       "yaml_multiline_tag",
				Message:    "skipped frontmatter rewrite: multiline scalar item inside flow \"tags\" sequence",
			}}, nil, false
		}
		spans = append(spans, sp)
	}

	closeBracket := findClosingFlowBracketAfter(fmBytes, spans[len(spans)-1].end)
	if closeBracket < 0 {
		return fmBytes, nil, []ManualWarning{{
			File:       doc.RelPath,
			Collection: doc.Collection,
			Line:       valNode.Line + 1,
			Kind:       "frontmatter_error",
			Message:    "skipped frontmatter rewrite: could not locate closing ']' of flow \"tags\" sequence",
		}}, nil, false
	}

	plans, expected, remainingNodes, changed := planSequenceNodes(valNode.Content, m)
	if !changed {
		return fmBytes, nil, nil, nil, false
	}

	var tEdits []TagEdit
	for i, p := range plans {
		if p.action == itemKeep {
			continue
		}
		tEdits = append(tEdits, TagEdit{
			Location: "frontmatter",
			Line:     spans[i].fileLine,
			From:     p.from,
			To:       p.to,
			Kind:     p.kind,
		})
	}

	// If every item is removed, replace [...] with [] (preserving any comment after ']').
	if remainingNodes == 0 {
		newFM := applyByteEdits(fmBytes, []byteEdit{{
			start:       openBracket,
			end:         closeBracket + 1,
			replacement: "[]",
		}})
		return newFM, tEdits, nil, expected, true
	}

	var bEdits []byteEdit

	// 1. Add in-place scalar replacements for surviving replaced items.
	for i, p := range plans {
		if p.action == itemReplace {
			bEdits = append(bEdits, byteEdit{
				start:       spans[i].start,
				end:         spans[i].end,
				replacement: formatYAMLScalar(p.to, spans[i].style, true),
			})
		}
	}

	// 2. Group contiguous runs of deleted items so deletion spans never overlap surviving items.
	n := len(plans)
	for i := 0; i < n; {
		if plans[i].action != itemDelete {
			i++
			continue
		}
		runStart := i
		for i < n && plans[i].action == itemDelete {
			i++
		}
		runEnd := i - 1

		allStandaloneLines := true
		for k := runStart; k <= runEnd; k++ {
			standalone, hasComma := isStandaloneFlowItemLine(fmBytes, lineStarts, spans[k], openBracket, closeBracket)
			// Non-final items MUST have their trailing comma on the same line to safely delete by line;
			// leading-comma multiline styles fall through to exact span deletion below.
			if !standalone || (k < n-1 && !hasComma) {
				allStandaloneLines = false
				break
			}
		}

		if allStandaloneLines {
			for k := runStart; k <= runEnd; k++ {
				lStart, lEnd := lineByteRange(fmBytes, lineStarts, spans[k].line)
				bEdits = append(bEdits, byteEdit{
					start:       lStart,
					end:         lEnd,
					replacement: "",
				})
			}
			// If this run deleted the tail of the sequence, strip any trailing comma immediately
			// after the previous surviving item so output has clean YAML formatting.
			if runEnd == n-1 && runStart > 0 {
				if commaIdx := findNextFlowComma(fmBytes, spans[runStart-1].end, spans[runStart].start); commaIdx >= 0 {
					bEdits = append(bEdits, byteEdit{
						start:       commaIdx,
						end:         commaIdx + 1,
						replacement: "",
					})
				}
			}
		} else {
			if runEnd < n-1 {
				// Delete from start of first deleted item up to start of next surviving item.
				bEdits = append(bEdits, byteEdit{
					start:       spans[runStart].start,
					end:         spans[runEnd+1].start,
					replacement: "",
				})
			} else {
				// Deleted run reaches the end; delete from end of previous surviving item through end of last deleted item.
				bEdits = append(bEdits, byteEdit{
					start:       spans[runStart-1].end,
					end:         spans[runEnd].end,
					replacement: "",
				})
			}
		}
	}

	newFM := applyByteEdits(fmBytes, bEdits)
	return newFM, tEdits, nil, expected, true
}

func isStandaloneFlowItemLine(fmBytes []byte, lineStarts []int, sp scalarSpan, openBracket, closeBracket int) (standalone, hasComma bool) {
	lStart, lEnd := lineByteRange(fmBytes, lineStarts, sp.line)
	if openBracket >= lStart && openBracket < lEnd {
		return false, false
	}
	if closeBracket >= lStart && closeBracket < lEnd {
		return false, false
	}
	// Nothing except spaces/tabs before the scalar on its line.
	for i := lStart; i < sp.start; i++ {
		if fmBytes[i] != ' ' && fmBytes[i] != '\t' {
			return false, false
		}
	}
	// Nothing after the scalar on its line except optional spaces/tabs, optional single comma,
	// optional spaces/tabs, and optional '# ...' comment.
	contentEnd := trimLineBreakEnd(fmBytes, lStart, lEnd)
	i := sp.end
	for i < contentEnd && (fmBytes[i] == ' ' || fmBytes[i] == '\t') {
		i++
	}
	if i < contentEnd && fmBytes[i] == ',' {
		hasComma = true
		i++
	}
	for i < contentEnd && (fmBytes[i] == ' ' || fmBytes[i] == '\t') {
		i++
	}
	if i < contentEnd && fmBytes[i] == '#' {
		return true, hasComma
	}
	return i == contentEnd, hasComma
}

func findNextFlowComma(fmBytes []byte, from, limit int) int {
	inComment := false
	for i := from; i < limit && i < len(fmBytes); i++ {
		b := fmBytes[i]
		if inComment {
			if b == '\n' {
				inComment = false
			}
			continue
		}
		if b == '#' {
			inComment = true
			continue
		}
		if b == ',' {
			return i
		}
	}
	return -1
}

// findClosingFlowBracketAfter scans from immediately after the last parsed flow item
// to the closing ']', skipping only whitespace, at most one optional trailing comma,
// and YAML comments. Because yaml/v3 already parsed all preceding items, unquoted
// quotes/apostrophes inside earlier items (e.g. don't) can never desync scanning.
func findClosingFlowBracketAfter(fmBytes []byte, afterLastItem int) int {
	inComment := false
	seenComma := false
	for i := afterLastItem; i < len(fmBytes); i++ {
		b := fmBytes[i]
		if inComment {
			if b == '\n' {
				inComment = false
			}
			continue
		}
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		case '#':
			inComment = true
		case ',':
			if seenComma {
				return -1
			}
			seenComma = true
		case ']':
			return i
		default:
			return -1
		}
	}
	return -1
}

func locateScalarSpan(fmBytes []byte, lineStarts []int, node *yaml.Node, inFlow bool) (scalarSpan, bool) {
	if node == nil || node.Kind != yaml.ScalarNode {
		return scalarSpan{}, false
	}
	if node.Style == yaml.LiteralStyle || node.Style == yaml.FoldedStyle {
		return scalarSpan{}, false
	}
	start, ok := lineColToByte(fmBytes, lineStarts, node.Line, node.Column)
	if !ok || start >= len(fmBytes) {
		return scalarSpan{}, false
	}
	lStart, lEnd := lineByteRange(fmBytes, lineStarts, node.Line)
	contentEnd := trimLineBreakEnd(fmBytes, lStart, lEnd)

	switch node.Style {
	case yaml.DoubleQuotedStyle:
		if fmBytes[start] != '"' {
			return scalarSpan{}, false
		}
		for i := start + 1; i < contentEnd; i++ {
			if fmBytes[i] == '\\' {
				i++
				continue
			}
			if fmBytes[i] == '"' {
				return scalarSpan{
					start:    start,
					end:      i + 1,
					line:     node.Line,
					fileLine: node.Line + 1,
					value:    node.Value,
					style:    node.Style,
				}, true
			}
		}
		return scalarSpan{}, false

	case yaml.SingleQuotedStyle:
		if fmBytes[start] != '\'' {
			return scalarSpan{}, false
		}
		for i := start + 1; i < contentEnd; i++ {
			if fmBytes[i] == '\'' {
				if i+1 < contentEnd && fmBytes[i+1] == '\'' {
					i++
					continue
				}
				return scalarSpan{
					start:    start,
					end:      i + 1,
					line:     node.Line,
					fileLine: node.Line + 1,
					value:    node.Value,
					style:    node.Style,
				}, true
			}
		}
		return scalarSpan{}, false

	case 0:
		// Plain scalar: scan to comment, flow separator (if inFlow), or end of line.
		end := start
		for end < contentEnd {
			b := fmBytes[end]
			if inFlow && (b == ',' || b == ']' || b == '}') {
				break
			}
			if b == '#' && end > start && (fmBytes[end-1] == ' ' || fmBytes[end-1] == '\t') {
				break
			}
			end++
		}
		for end > start && (fmBytes[end-1] == ' ' || fmBytes[end-1] == '\t') {
			end--
		}
		if end <= start {
			return scalarSpan{}, false
		}
		rawToken := string(fmBytes[start:end])
		// Reject multiline plain scalars where the single-line token does not match node.Value.
		if rawToken != node.Value {
			return scalarSpan{}, false
		}
		return scalarSpan{
			start:    start,
			end:      end,
			line:     node.Line,
			fileLine: node.Line + 1,
			value:    node.Value,
			style:    0,
		}, true

	default:
		return scalarSpan{}, false
	}
}

func formatYAMLScalar(val string, origStyle yaml.Style, inFlow bool) string {
	switch origStyle {
	case yaml.DoubleQuotedStyle:
		return strconv.Quote(val)
	case yaml.SingleQuotedStyle:
		return "'" + strings.ReplaceAll(val, "'", "''") + "'"
	default:
		if canEmitPlainYAMLScalar(val, inFlow) {
			return val
		}
		return strconv.Quote(val)
	}
}

func canEmitPlainYAMLScalar(val string, inFlow bool) bool {
	if val == "" || strings.TrimSpace(val) != val {
		return false
	}
	if strings.ContainsAny(val, "\r\n\t") {
		return false
	}
	// Leading YAML indicator characters must be quoted.
	switch val[0] {
	case '-', '?', ':', ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		return false
	}
	if strings.Contains(val, ": ") || strings.HasSuffix(val, ":") || strings.Contains(val, " #") {
		return false
	}
	if inFlow && strings.ContainsAny(val, ",[]{}") {
		return false
	}

	// Verify with yaml/v3 itself that the plain token parses back as an identical !!str scalar
	// (catches YAML bools like true/false/yes/no/on/off, null/~, ints, floats, and dates).
	var probe yaml.Node
	if err := yaml.Unmarshal([]byte(val), &probe); err != nil {
		return false
	}
	if len(probe.Content) != 1 {
		return false
	}
	sc := probe.Content[0]
	return sc.Kind == yaml.ScalarNode && sc.Tag == "!!str" && sc.Value == val
}

func findKeyColon(fmBytes []byte, start, end int) int {
	inSingle := false
	inDouble := false
	for i := start; i < end; i++ {
		b := fmBytes[i]
		if inSingle {
			if b == '\'' {
				if i+1 < end && fmBytes[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if b == '\\' {
				i++
				continue
			}
			if b == '"' {
				inDouble = false
			}
			continue
		}
		switch b {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ':':
			return i
		}
	}
	return -1
}

func computeLineStartsBytes(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func lineByteRange(src []byte, lineStarts []int, line1 int) (int, int) {
	idx := line1 - 1
	if idx < 0 || idx >= len(lineStarts) {
		return 0, 0
	}
	start := lineStarts[idx]
	if idx+1 < len(lineStarts) {
		return start, lineStarts[idx+1]
	}
	return start, len(src)
}

func trimLineBreakEnd(src []byte, start, end int) int {
	if end > start && src[end-1] == '\n' {
		end--
	}
	if end > start && src[end-1] == '\r' {
		end--
	}
	return end
}

func lineColToByte(src []byte, lineStarts []int, line1, col1 int) (int, bool) {
	if line1 < 1 || col1 < 1 || line1 > len(lineStarts) {
		return 0, false
	}
	pos := lineStarts[line1-1]
	limit := len(src)
	if line1 < len(lineStarts) {
		limit = lineStarts[line1]
	}
	for c := 1; c < col1; c++ {
		if pos >= limit {
			return 0, false
		}
		_, size := utf8.DecodeRune(src[pos:limit])
		if size <= 0 {
			return 0, false
		}
		pos += size
	}
	return pos, true
}

func applyByteEdits(src []byte, edits []byteEdit) []byte {
	if len(edits) == 0 {
		return src
	}
	ordered := slices.Clone(edits)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].start != ordered[j].start {
			return ordered[i].start > ordered[j].start
		}
		return ordered[i].end > ordered[j].end
	})

	out := slices.Clone(src)
	for _, e := range ordered {
		next := make([]byte, 0, len(out)-(e.end-e.start)+len(e.replacement))
		next = append(next, out[:e.start]...)
		next = append(next, e.replacement...)
		next = append(next, out[e.end:]...)
		out = next
	}
	return out
}

func verifyFrontmatterRewrite(origDoc *cortex.Document, newRaw []byte, expectedTags []string) error {
	newFM, _, _, err := cortex.ParseFrontmatter(newRaw)
	if err != nil {
		return fmt.Errorf("post-edit frontmatter failed to parse: %w", err)
	}
	if newFM == nil {
		return fmt.Errorf("post-edit frontmatter disappeared")
	}
	gotTags := cortex.ExtractYAMLTags(newFM["tags"])
	if !slices.Equal(gotTags, expectedTags) {
		return fmt.Errorf("post-edit tags = %v, expected %v", gotTags, expectedTags)
	}
	// Verify every non-"tags" frontmatter key/value remained unchanged.
	for k, origVal := range origDoc.Frontmatter {
		if k == "tags" {
			continue
		}
		newVal, exists := newFM[k]
		if !exists || !reflect.DeepEqual(origVal, newVal) {
			return fmt.Errorf("unrelated frontmatter field %q changed during tag rewrite", k)
		}
	}
	for k := range newFM {
		if k == "tags" {
			continue
		}
		if _, exists := origDoc.Frontmatter[k]; !exists {
			return fmt.Errorf("unexpected frontmatter field %q introduced during tag rewrite", k)
		}
	}
	return nil
}
