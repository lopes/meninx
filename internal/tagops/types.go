package tagops

import (
	"errors"
	"fmt"

	"github.com/lopes/meninx/internal/rules"
)

// Action identifies a supported bulk tag refactoring operation.
type Action string

const (
	ActionRename Action = "rename"
	ActionRemove Action = "remove"
)

var (
	// ErrInvalidOp indicates invalid operation arguments or flags (maps to CLI exit 2).
	ErrInvalidOp = errors.New("invalid tag operation")
	// ErrRewriteVerification indicates a defensive post-edit parse check failed.
	ErrRewriteVerification = errors.New("rewrite verification failed")
)

// Error is a typed tag refactoring error.
type Error struct {
	Op  Action
	Err error
}

func (e *Error) Error() string {
	if e.Op != "" {
		return fmt.Sprintf("tag %s: %v", e.Op, e.Err)
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error {
	return e.Err
}

// Options configures a read-only bulk tag refactoring plan.
type Options struct {
	Action     Action
	Old        string
	New        string // Required for ActionRename; must be empty for ActionRemove.
	Prefix     bool   // Match <old> and all <old><delimiter>* descendants.
	Collection string // Optional collection name filter.
	Force      bool   // Keep Diff populated and OK=true even when newly introduced rule errors exist.
}

// TagEdit describes one surgical tag change inside a document.
type TagEdit struct {
	Location string `json:"location"` // "frontmatter" | "entry"
	Line     int    `json:"line"`
	From     string `json:"from"`
	To       string `json:"to,omitempty"`
	Kind     string `json:"kind"` // "rename" | "dedup" | "remove"
}

// FileChange groups all planned tag edits for a single cortex document.
type FileChange struct {
	File       string    `json:"file"`
	Collection string    `json:"collection"`
	Edits      []TagEdit `json:"edits"`
}

// ConfigDrift records a stale or mismatched tag reference in config.yaml.
// Meninx never auto-patches config.yaml; callers review and update it manually.
type ConfigDrift struct {
	Collection string `json:"collection"`
	Override   string `json:"override,omitempty"`
	Field      string `json:"field"`
	Value      string `json:"value"`
	Message    string `json:"message"`
}

// ManualWarning flags a tag occurrence or YAML construct that Meninx refuses to rewrite automatically.
type ManualWarning struct {
	File       string `json:"file"`
	Collection string `json:"collection"`
	Line       int    `json:"line,omitempty"`
	Kind       string `json:"kind"`
	Tag        string `json:"tag,omitempty"`
	Message    string `json:"message"`
}

// Plan is the deterministic, strictly read-only output of BuildPlan.
type Plan struct {
	OK                 bool               `json:"ok"`
	Command            string             `json:"command"`
	Error              string             `json:"error,omitempty"`
	Operation          Action             `json:"operation"`
	Old                string             `json:"old"`
	New                string             `json:"new,omitempty"`
	Prefix             bool               `json:"prefix"`
	Collection         string             `json:"collection,omitempty"`
	Force              bool               `json:"force"`
	FilesScanned       int                `json:"files_scanned"`
	FilesChanged       int                `json:"files_changed"`
	TagsChanged        int                `json:"tags_changed"`
	Changes            []FileChange       `json:"changes"`
	ValidationErrors   []rules.Diagnostic `json:"validation_errors"`
	ValidationWarnings []rules.Diagnostic `json:"validation_warnings"`
	ConfigDrift        []ConfigDrift      `json:"config_drift"`
	ManualWarnings     []ManualWarning    `json:"manual_warnings"`
	Diff               string             `json:"diff"`
}
