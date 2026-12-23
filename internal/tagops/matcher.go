package tagops

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lopes/meninx/internal/config"
)

type tagMatcher struct {
	action    Action
	oldTag    string // Normalized (trailing delimiter stripped in prefix mode)
	newTag    string // Normalized (trailing delimiter stripped in prefix mode)
	prefix    bool
	delimiter string
}

func newTagMatcher(cfg *config.Config, opts Options) (tagMatcher, error) {
	if opts.Action != ActionRename && opts.Action != ActionRemove {
		return tagMatcher{}, &Error{Op: opts.Action, Err: fmt.Errorf("%w: unsupported action %q (expected rename or remove)", ErrInvalidOp, opts.Action)}
	}
	if err := validateTagArg("source tag", opts.Old); err != nil {
		return tagMatcher{}, &Error{Op: opts.Action, Err: err}
	}

	delim := config.DefaultTagDelimiter
	if cfg != nil && cfg.Tags.Delimiter != "" {
		delim = cfg.Tags.Delimiter
	}

	oldNorm := opts.Old
	newNorm := opts.New

	switch opts.Action {
	case ActionRename:
		if err := validateTagArg("target tag", opts.New); err != nil {
			return tagMatcher{}, &Error{Op: opts.Action, Err: err}
		}
		if opts.Prefix {
			var err error
			oldNorm, err = normalizePrefixArg("source prefix", opts.Old, delim)
			if err != nil {
				return tagMatcher{}, &Error{Op: opts.Action, Err: err}
			}
			newNorm, err = normalizePrefixArg("target prefix", opts.New, delim)
			if err != nil {
				return tagMatcher{}, &Error{Op: opts.Action, Err: err}
			}
		}
		if oldNorm == newNorm {
			return tagMatcher{}, &Error{Op: opts.Action, Err: fmt.Errorf("%w: source and target tags are identical (%q)", ErrInvalidOp, oldNorm)}
		}
	case ActionRemove:
		if opts.New != "" {
			return tagMatcher{}, &Error{Op: opts.Action, Err: fmt.Errorf("%w: remove does not accept a target tag", ErrInvalidOp)}
		}
		if opts.Prefix {
			var err error
			oldNorm, err = normalizePrefixArg("prefix", opts.Old, delim)
			if err != nil {
				return tagMatcher{}, &Error{Op: opts.Action, Err: err}
			}
		}
	}

	return tagMatcher{
		action:    opts.Action,
		oldTag:    oldNorm,
		newTag:    newNorm,
		prefix:    opts.Prefix,
		delimiter: delim,
	}, nil
}

func validateTagArg(label, s string) error {
	if s == "" {
		return fmt.Errorf("%w: %s cannot be empty", ErrInvalidOp, label)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s contains invalid UTF-8 bytes", ErrInvalidOp, label)
	}
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("%w: %s %q cannot have leading or trailing whitespace", ErrInvalidOp, label, s)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %s %q contains disallowed control character", ErrInvalidOp, label, s)
		}
	}
	return nil
}

func normalizePrefixArg(label, s, delim string) (string, error) {
	if delim == "" {
		return s, nil
	}
	norm := strings.TrimSuffix(s, delim)
	if norm == "" {
		return "", fmt.Errorf("%w: %s %q cannot be empty after stripping delimiter %q", ErrInvalidOp, label, s, delim)
	}
	if strings.HasSuffix(norm, delim) {
		return "", fmt.Errorf("%w: %s %q contains repeated trailing delimiter %q", ErrInvalidOp, label, s, delim)
	}
	return norm, nil
}

// match reports whether tag matches the operation and returns its rewritten replacement
// (empty string when action is ActionRemove).
func (m tagMatcher) match(tag string) (replacement string, matched bool) {
	if !m.prefix {
		if tag != m.oldTag {
			return "", false
		}
		if m.action == ActionRemove {
			return "", true
		}
		return m.newTag, true
	}

	if tag == m.oldTag {
		if m.action == ActionRemove {
			return "", true
		}
		return m.newTag, true
	}
	pref := m.oldTag + m.delimiter
	if m.delimiter != "" && strings.HasPrefix(tag, pref) {
		if m.action == ActionRemove {
			return "", true
		}
		rest := strings.TrimPrefix(tag, pref)
		return m.newTag + m.delimiter + rest, true
	}
	return "", false
}

type itemActionKind int

const (
	itemKeep itemActionKind = iota
	itemReplace
	itemDelete
)

type itemPlan struct {
	action itemActionKind
	from   string
	to     string
	kind   string // "rename" | "dedup" | "remove" (empty for keep)
}

// planTagList computes minimal-diff per-item actions with merge deduplication.
// Existing untouched tags are preserved in place; matching items whose target
// already exists (or was already emitted earlier) are marked delete ("dedup").
func planTagList(items []string, m tagMatcher) (plans []itemPlan, expected []string, changed bool) {
	emitted := make(map[string]bool, len(items))
	for _, item := range items {
		if _, ok := m.match(item); !ok {
			emitted[item] = true
		}
	}

	plans = make([]itemPlan, len(items))
	expected = make([]string, 0, len(items))

	for i, item := range items {
		repl, ok := m.match(item)
		if !ok {
			plans[i] = itemPlan{action: itemKeep, from: item, to: item}
			expected = append(expected, item)
			continue
		}
		changed = true
		if m.action == ActionRemove {
			plans[i] = itemPlan{action: itemDelete, from: item, kind: "remove"}
			continue
		}
		if emitted[repl] {
			plans[i] = itemPlan{action: itemDelete, from: item, kind: "dedup"}
			continue
		}
		emitted[repl] = true
		plans[i] = itemPlan{action: itemReplace, from: item, to: repl, kind: "rename"}
		expected = append(expected, repl)
	}

	return plans, expected, changed
}
