package tagops

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/cortex"
)

func rewriteEntryInlineTags(doc *cortex.Document, raw []byte, m tagMatcher) ([]byte, []TagEdit, []ManualWarning) {
	entryRules := doc.EffectiveRules.Entries
	if !entryRules.Enabled() || entryRules.InlineTagsPrefix == "" {
		return raw, nil, nil
	}

	_, _, bodyStart, _, _ := cortex.SplitFrontmatterBounds(raw)
	body := string(raw[bodyStart:])
	// Report line numbers against the original unmodified file (doc.BodyLineOffset),
	// while keeping byte ranges relative to curRaw's bodyStart.
	lines := cortex.FindEntryInlineTagLines(body, doc.BodyLineOffset, entryRules)
	if len(lines) == 0 {
		return raw, nil, nil
	}

	var bEdits []byteEdit
	var tEdits []TagEdit
	var warnings []ManualWarning

	for _, ln := range lines {
		if len(ln.Tags) == 0 {
			continue
		}
		plans, expected, changed := planTagList(ln.Tags, m)
		if !changed {
			continue
		}

		// Protect comma-delimited entry tags from silent splitting if target contains ','.
		hasCommaTarget := false
		for _, p := range plans {
			if p.action == itemReplace && strings.ContainsRune(p.to, ',') {
				hasCommaTarget = true
				warnings = append(warnings, ManualWarning{
					File:       doc.RelPath,
					Collection: doc.Collection,
					Line:       ln.Line,
					Kind:       "entry_comma_tag",
					Tag:        p.from,
					Message:    fmt.Sprintf("skipped journal entry tag rewrite %q -> %q: target tag contains comma delimiter", p.from, p.to),
				})
				break
			}
		}
		if hasCommaTarget {
			continue
		}

		for _, p := range plans {
			if p.action == itemKeep {
				continue
			}
			tEdits = append(tEdits, TagEdit{
				Location: "entry",
				Line:     ln.Line,
				From:     p.from,
				To:       p.to,
				Kind:     p.kind,
			})
		}

		if len(expected) == 0 {
			// Delete the entire inline_tags_prefix line cleanly.
			bEdits = append(bEdits, byteEdit{
				start:       bodyStart + ln.StartByte,
				end:         bodyStart + ln.LineEnd,
				replacement: "",
			})
			continue
		}

		prefixSeg, sep := extractEntryTagPrefixAndSep(ln.RawLine, entryRules.InlineTagsPrefix)
		newLine := prefixSeg + strings.Join(expected, sep)
		bEdits = append(bEdits, byteEdit{
			start:       bodyStart + ln.StartByte,
			end:         bodyStart + ln.EndByte,
			replacement: newLine,
		})
	}

	if len(bEdits) == 0 {
		return raw, nil, warnings
	}
	return applyByteEdits(raw, bEdits), tEdits, warnings
}

// extractEntryTagPrefixAndSep preserves leading indentation (including Unicode whitespace),
// literal InlineTagsPrefix, whitespace between the prefix and the first tag, and the comma
// separator style (", " vs ",").
func extractEntryTagPrefixAndSep(rawLine, prefix string) (string, string) {
	idx := strings.Index(rawLine, prefix)
	if idx < 0 {
		return rawLine, ", "
	}
	afterPrefix := idx + len(prefix)
	wsEnd := afterPrefix
	for wsEnd < len(rawLine) {
		r, size := utf8.DecodeRuneInString(rawLine[wsEnd:])
		if !unicode.IsSpace(r) {
			break
		}
		wsEnd += size
	}
	prefixSeg := rawLine[:wsEnd]
	if wsEnd == afterPrefix && !strings.HasSuffix(prefix, " ") && !strings.HasSuffix(prefix, "\t") {
		prefixSeg += " "
	}

	rest := rawLine[wsEnd:]
	sep := ", "
	if commaIdx := strings.IndexByte(rest, ','); commaIdx != -1 {
		if commaIdx+1 < len(rest) {
			r, _ := utf8.DecodeRuneInString(rest[commaIdx+1:])
			if !unicode.IsSpace(r) {
				sep = ","
			}
		}
	}
	return prefixSeg, sep
}
