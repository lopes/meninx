package config

import (
	"errors"
	"path"
	"testing"
)

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern string
		name    string
		want    bool
	}{
		// Exact and single-segment wildcards
		{pattern: "inbox.md", name: "inbox.md", want: true},
		{pattern: "inbox.md", name: "notes/inbox.md", want: false},
		{pattern: "*.md", name: "readme.md", want: true},
		{pattern: "*.md", name: "notes/readme.md", want: false},
		{pattern: "20[0-9][0-9]-Q[1-4].md", name: "2026-Q1.md", want: true},
		{pattern: "20[0-9][0-9]-Q[1-4].md", name: "2026-Q5.md", want: false},
		{pattern: "20[0-9][0-9].md", name: "2026.md", want: true},
		{pattern: "random:*", name: "random:books", want: true},
		{pattern: "random:*", name: "systems:queues", want: false},

		// Trailing **
		{pattern: "notes/**", name: "notes/alpha.md", want: true},
		{pattern: "notes/**", name: "notes/sub/deep/alpha.md", want: true},
		{pattern: "notes/**", name: "notes", want: true},
		{pattern: "notes/**", name: "notes-extra/alpha.md", want: false},
		{pattern: ".git/**", name: ".git/config", want: true},
		{pattern: ".*/**", name: ".obsidian/app.json", want: true},
		{pattern: ".*/**", name: "notes/.hidden/file.md", want: false},

		// Leading & middle **
		{pattern: "**/*.md", name: "readme.md", want: true},
		{pattern: "**/*.md", name: "a/b/c.md", want: true},
		{pattern: "**/*.md", name: "a/b/c.txt", want: false},
		{pattern: "**/.*/**", name: ".git/config", want: true},
		{pattern: "**/.*/**", name: "a/.hidden/file.md", want: true},
		{pattern: "**/.*/**", name: "a/b/.cache/sub/x.md", want: true},
		{pattern: "**/.*/**", name: "a/b/visible.md", want: false},
		{pattern: "docs/**/index.md", name: "docs/index.md", want: true},
		{pattern: "docs/**/index.md", name: "docs/a/b/index.md", want: true},
		{pattern: "docs/**/index.md", name: "docs/a/other.md", want: false},

		// Repeated ** must stay linear and match properly
		{pattern: "**/**/**/**/target.md", name: "a/b/c/d/target.md", want: true},
		{pattern: "**/**/**/**/target.md", name: "a/b/c/d/miss.md", want: false},

		// Empty
		{pattern: "", name: "", want: true},
		{pattern: "", name: "a", want: false},
	}

	for _, tc := range cases {
		got, err := MatchGlob(tc.pattern, tc.name)
		if err != nil {
			t.Errorf("MatchGlob(%q, %q) unexpected error: %v", tc.pattern, tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("MatchGlob(%q, %q) = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}

	// Malformed patterns must always return path.ErrBadPattern even behind **.
	for _, bad := range []string{"[unclosed", "a/**/[unclosed", "notes/[a-"} {
		_, err := MatchGlob(bad, "notes/file.md")
		if !errors.Is(err, path.ErrBadPattern) {
			t.Errorf("MatchGlob(%q, ...) err = %v, want path.ErrBadPattern", bad, err)
		}
	}
}

func TestMatchGlobDirPrefix(t *testing.T) {
	cases := []struct {
		pattern string
		dir     string
		want    bool
	}{
		// Non-leading wildcards and filename constraints
		{pattern: "posts/**/index.md", dir: "posts", want: true},
		{pattern: "posts/**/index.md", dir: "posts/alpha", want: true},
		{pattern: "posts/**/index.md", dir: "posts/alpha/nested", want: true},
		{pattern: "posts/**/index.md", dir: "other", want: false},

		{pattern: "posts/*/index.md", dir: "posts", want: true},
		{pattern: "posts/*/index.md", dir: "posts/alpha", want: true},
		{pattern: "posts/*/index.md", dir: "posts/alpha/nested", want: false},

		{pattern: "docs/*/sub/**", dir: "docs", want: true},
		{pattern: "docs/*/sub/**", dir: "docs/team-a", want: true},
		{pattern: "docs/*/sub/**", dir: "docs/team-a/sub", want: true},
		{pattern: "docs/*/sub/**", dir: "docs/team-a/sub/deep", want: true},
		{pattern: "docs/*/sub/**", dir: "docs/team-a/other", want: false},

		// Trailing ** and single-level globs
		{pattern: "posts/**", dir: "posts", want: true},
		{pattern: "posts/**", dir: "posts/a/b", want: true},
		{pattern: "posts/**", dir: ".cache/site", want: false},
		{pattern: "posts/*.md", dir: "posts", want: true},
		{pattern: "posts/*.md", dir: "posts/sub", want: false},

		// Leading ** and root-level patterns
		{pattern: "**/*.md", dir: "any/dir", want: true},
		{pattern: "**", dir: "any/dir", want: true},
		{pattern: "inbox.md", dir: "inbox.md", want: false},
		{pattern: "inbox.md", dir: "notes", want: false},
		{pattern: "posts/**", dir: ".", want: true},
		{pattern: "", dir: "posts", want: false},
	}

	for _, tc := range cases {
		got, err := MatchGlobDirPrefix(tc.pattern, tc.dir)
		if err != nil {
			t.Errorf("MatchGlobDirPrefix(%q, %q) unexpected error: %v", tc.pattern, tc.dir, err)
			continue
		}
		if got != tc.want {
			t.Errorf("MatchGlobDirPrefix(%q, %q) = %v, want %v", tc.pattern, tc.dir, got, tc.want)
		}
	}

	for _, bad := range []string{"[unclosed", "a/**/[unclosed", "docs/[a-/sub/**"} {
		_, err := MatchGlobDirPrefix(bad, "docs/a")
		if !errors.Is(err, path.ErrBadPattern) {
			t.Errorf("MatchGlobDirPrefix(%q, ...) err = %v, want path.ErrBadPattern", bad, err)
		}
	}
}
