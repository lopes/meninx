package cortex

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// SplitFrontmatterBounds locates optional YAML frontmatter delimited by --- at the start of raw
// without modifying raw.
// When hasFM is true:
//   - raw[fmStart:fmEnd] is the exact YAML frontmatter payload between delimiters
//   - raw[bodyStart:] is the document body
//   - bodyLineOffset is the 1-based file line number where body begins
//
// When hasFM is false, raw[bodyStart:] skips any leading UTF-8 BOM and bodyLineOffset is 1.
func SplitFrontmatterBounds(raw []byte) (fmStart, fmEnd, bodyStart, bodyLineOffset int, hasFM bool) {
	baseOffset := 0
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		baseOffset = 3
	}

	rest, openLen, ok := matchOpeningDelimiter(raw[baseOffset:])
	if !ok {
		return 0, 0, baseOffset, 1, false
	}
	fmStart = baseOffset + openLen

	// Scan line by line for closing "---" or "...".
	lineNum := 2
	pos := 0
	for pos <= len(rest) {
		nl := bytes.IndexByte(rest[pos:], '\n')
		var line []byte
		var nextPos int
		if nl == -1 {
			line = rest[pos:]
			nextPos = len(rest)
		} else {
			line = rest[pos : pos+nl]
			nextPos = pos + nl + 1
		}
		trimmed := bytes.TrimRight(line, "\r \t")
		if bytes.Equal(trimmed, []byte("---")) || bytes.Equal(trimmed, []byte("...")) {
			return fmStart, fmStart + pos, fmStart + nextPos, lineNum + 1, true
		}
		if nl == -1 {
			break
		}
		pos = nextPos
		lineNum++
	}

	// Unclosed "---" is treated as normal Markdown content (e.g. thematic break).
	return 0, 0, baseOffset, 1, false
}

// ParseFrontmatter splits optional YAML frontmatter delimited by --- at the start of raw.
// Returns (frontmatterMap, body, bodyStartLine1Based, error).
// When no frontmatter is present, returns (nil, string(raw), 1, nil).
func ParseFrontmatter(raw []byte) (map[string]any, string, int, error) {
	fmStart, fmEnd, bodyStart, bodyLineOffset, hasFM := SplitFrontmatterBounds(raw)
	if !hasFM {
		return nil, string(raw[bodyStart:]), 1, nil
	}

	fmBytes := raw[fmStart:fmEnd]
	body := string(raw[bodyStart:])
	fm := make(map[string]any)
	if len(bytes.TrimSpace(fmBytes)) > 0 {
		if !utf8.Valid(fmBytes) {
			return nil, body, bodyLineOffset, &Error{Err: fmt.Errorf("%w: frontmatter contains invalid UTF-8 bytes", ErrInvalidUTF8)}
		}
		var root yaml.Node
		if err := yaml.Unmarshal(fmBytes, &root); err != nil {
			return nil, body, bodyLineOffset, &Error{Err: fmt.Errorf("%w: %w", ErrInvalidFrontmatter, err)}
		}
		if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
			return nil, body, bodyLineOffset, &Error{Err: fmt.Errorf("%w: frontmatter must be a YAML mapping", ErrInvalidFrontmatter)}
		}
		if err := yaml.Unmarshal(fmBytes, &fm); err != nil {
			return nil, body, bodyLineOffset, &Error{Err: fmt.Errorf("%w: %w", ErrInvalidFrontmatter, err)}
		}
	}
	return fm, body, bodyLineOffset, nil
}

func matchOpeningDelimiter(raw []byte) ([]byte, int, bool) {
	if !bytes.HasPrefix(raw, []byte("---")) {
		return nil, 0, false
	}
	rest := raw[3:]
	// Allow trailing spaces/tabs before newline on opening delimiter line.
	i := 0
	for i < len(rest) && (rest[i] == ' ' || rest[i] == '\t') {
		i++
	}
	if i < len(rest) && rest[i] == '\r' {
		i++
	}
	if i < len(rest) && rest[i] == '\n' {
		consumed := 3 + i + 1
		return raw[consumed:], consumed, true
	}
	return nil, 0, false
}

// CoerceScalar converts a YAML v3 scalar value into a trimmed string representation.
// Returns ("", false) for nil, empty/whitespace strings, or non-scalar values (slices/maps).
func CoerceScalar(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	switch val := v.(type) {
	case string:
		s := strings.TrimSpace(val)
		if s == "" {
			return "", false
		}
		return s, true
	case int:
		return strconv.Itoa(val), true
	case int64:
		return strconv.FormatInt(val, 10), true
	case uint64:
		return strconv.FormatUint(val, 10), true
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(val), true
	case time.Time:
		_, offset := val.Zone()
		if val.Hour() == 0 && val.Minute() == 0 && val.Second() == 0 && val.Nanosecond() == 0 && offset == 0 {
			return val.Format("2006-01-02"), true
		}
		return val.Format(time.RFC3339Nano), true
	default:
		return "", false
	}
}

// ExtractYAMLTags extracts tag strings from a YAML frontmatter field (sequence or single scalar).
func ExtractYAMLTags(v any) []string {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case []any:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := CoerceScalar(item); ok {
				out = append(out, s)
			}
		}
		return out
	case []string:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		if s, ok := CoerceScalar(v); ok {
			return []string{s}
		}
		return nil
	}
}

// IsTruthyDraft reports whether a YAML frontmatter draft_field value signifies a draft.
// Accepts YAML bool true or case-insensitive "true", "yes", "1".
func IsTruthyDraft(v any) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	s, ok := CoerceScalar(v)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "yes", "1":
		return true
	default:
		return false
	}
}
