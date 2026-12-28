package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/scaffold"
)

type jsonErrorEnvelope struct {
	OK      bool   `json:"ok"`
	Command string `json:"command"`
	Error   string `json:"error"`
}

func assertJSONErrorEnvelope(t *testing.T, stdout, stderr string, gotCode, wantCode int, wantSubstr string) jsonErrorEnvelope {
	t.Helper()
	if gotCode != wantCode {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", gotCode, wantCode, stdout, stderr)
	}
	var env jsonErrorEnvelope
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("stdout is not valid JSON error envelope: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if env.OK {
		t.Fatalf("expected ok=false in JSON error envelope, got %+v", env)
	}
	if strings.TrimSpace(env.Error) == "" {
		t.Fatalf("expected non-empty error field in JSON error envelope, got %+v", env)
	}
	if wantSubstr != "" && !strings.Contains(strings.ToLower(env.Error), strings.ToLower(wantSubstr)) {
		t.Fatalf("JSON error %q does not contain %q", env.Error, wantSubstr)
	}
	return env
}

func TestAdversarialHostileYAMLConfig(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		sentinel error
	}{
		{name: "empty", payload: "", sentinel: config.ErrInvalidYAML},
		{name: "whitespace_only", payload: "   \n\t  ", sentinel: config.ErrInvalidYAML},
		{name: "null_scalar", payload: "null\n", sentinel: config.ErrInvalidYAML},
		{name: "tilde_null", payload: "~\n", sentinel: config.ErrInvalidYAML},
		{name: "bool_scalar", payload: "true\n", sentinel: config.ErrInvalidYAML},
		{name: "int_scalar", payload: "42\n", sentinel: config.ErrInvalidYAML},
		{name: "top_level_sequence", payload: "- item1\n- item2\n", sentinel: config.ErrInvalidYAML},
		{name: "unterminated_flow", payload: "version: [unterminated\n", sentinel: config.ErrInvalidYAML},
		{name: "undefined_alias", payload: "version: *missing_anchor\n", sentinel: config.ErrInvalidYAML},
		{name: "unknown_field", payload: "version: 1\nunknown_key: true\n", sentinel: config.ErrInvalidYAML},
		{name: "unsupported_version", payload: "version: 99\n", sentinel: config.ErrInvalidSchema},
		{name: "null_collection", payload: "version: 1\ncollections:\n  notes: null\n", sentinel: config.ErrInvalidSchema},
		{name: "parent_traversal_path", payload: "version: 1\ncollections:\n  bad:\n    path: \"../outside\"\n    layout: \"flat\"\n", sentinel: config.ErrInvalidSchema},
		{name: "nul_byte_path", payload: "version: 1\ncollections:\n  bad:\n    path: \"notes\\u0000evil\"\n    layout: \"flat\"\n", sentinel: config.ErrInvalidSchema},
		{name: "dotgit_collection_path", payload: "version: 1\ncollections:\n  bad:\n    path: \".git/hooks\"\n    layout: \"flat\"\n", sentinel: config.ErrInvalidSchema},
		{name: "dotgit_template_path", payload: "version: 1\ncollections:\n  bad:\n    path: \"notes\"\n    layout: \"flat\"\n    template: \".git/config\"\n", sentinel: config.ErrInvalidSchema},
		{name: "invalid_scope_mode", payload: "version: 1\nscope:\n  mode: hybrid\n", sentinel: config.ErrInvalidSchema},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, err := config.Parse([]byte(tc.payload), root)
			if err == nil {
				t.Fatalf("config.Parse unexpectedly succeeded on hostile payload %q", tc.payload)
			}
			var cfgErr *config.Error
			if !errors.As(err, &cfgErr) {
				t.Fatalf("expected *config.Error, got %T: %v", err, err)
			}
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("expected errors.Is(..., %v), got: %v", tc.sentinel, err)
			}

			cfgFile := filepath.Join(root, "bad-config.yaml")
			if err := os.WriteFile(cfgFile, []byte(tc.payload), 0o644); err != nil {
				t.Fatal(err)
			}
			var out, errBuf bytes.Buffer
			code := run([]string{"check", "--config", cfgFile, "--json"}, &out, &errBuf, root)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "")
		})
	}
}

func TestAdversarialHostileFrontmatter(t *testing.T) {
	cases := []struct {
		name     string
		raw      []byte
		sentinel error
		validUTF bool
	}{
		{name: "unterminated_flow", raw: []byte("---\ntitle: [unterminated\n---\nBody.\n"), sentinel: cortex.ErrInvalidFrontmatter, validUTF: true},
		{name: "null_frontmatter", raw: []byte("---\nnull\n---\nBody.\n"), sentinel: cortex.ErrInvalidFrontmatter, validUTF: true},
		{name: "bool_frontmatter", raw: []byte("---\ntrue\n---\nBody.\n"), sentinel: cortex.ErrInvalidFrontmatter, validUTF: true},
		{name: "int_frontmatter", raw: []byte("---\n42\n---\nBody.\n"), sentinel: cortex.ErrInvalidFrontmatter, validUTF: true},
		{name: "sequence_frontmatter", raw: []byte("---\n- item1\n- item2\n---\nBody.\n"), sentinel: cortex.ErrInvalidFrontmatter, validUTF: true},
		{name: "invalid_utf8_frontmatter", raw: append([]byte("---\ntitle: "), append([]byte{0xff, 0xfe, 0x80}, []byte("\n---\nBody.\n")...)...), sentinel: cortex.ErrInvalidUTF8, validUTF: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, err := cortex.ParseFrontmatter(tc.raw)
			if err == nil {
				t.Fatalf("ParseFrontmatter unexpectedly succeeded on %q", tc.name)
			}
			var vErr *cortex.Error
			if !errors.As(err, &vErr) {
				t.Fatalf("expected *cortex.Error, got %T: %v", err, err)
			}
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("expected errors.Is(..., %v), got: %v", tc.sentinel, err)
			}

			if !tc.validUTF {
				return
			}
			root := makeSyntheticCLICortex(t)
			writeCLITestFile(t, root, "notes/hostile-fm.md", string(tc.raw))
			var out, errBuf bytes.Buffer
			code := run([]string{"check", "--json"}, &out, &errBuf, root)
			if code != 1 {
				t.Fatalf("expected exit 1 on malformed frontmatter, got %d\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
			}
			var payload struct {
				OK     bool `json:"ok"`
				Errors []struct {
					Rule string `json:"rule"`
					File string `json:"file"`
				} `json:"errors"`
			}
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("invalid JSON from check: %v\n%s", err, out.String())
			}
			if payload.OK || len(payload.Errors) == 0 {
				t.Fatalf("expected frontmatter diagnostic error, got %+v", payload)
			}
		})
	}
}

func TestAdversarialInvalidUTF8(t *testing.T) {
	badBytes := []byte{0xff, 0xfe, 0x00, 0x80, 'i', 'n', 'v', 'a', 'l', 'i', 'd'}

	t.Run("invalid UTF-8 config file", func(t *testing.T) {
		root := t.TempDir()
		cfgFile := filepath.Join(root, "corrupt.yaml")
		if err := os.WriteFile(cfgFile, badBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := config.Load(config.LoadOptions{StartDir: root, ConfigPath: cfgFile})
		var cfgErr *config.Error
		if !errors.As(err, &cfgErr) || !errors.Is(err, config.ErrInvalidUTF8) {
			t.Fatalf("expected *config.Error wrapping ErrInvalidUTF8, got %T: %v", err, err)
		}

		for _, cmd := range [][]string{
			{"check", "--config", cfgFile, "--json"},
			{"list", "--config", cfgFile, "--json"},
			{"stats", "--config", cfgFile, "--json"},
			{"search", "--config", cfgFile, "--json", "query"},
			{"graph", "--config", cfgFile, "--format", "json"},
		} {
			var out, errBuf bytes.Buffer
			code := run(cmd, &out, &errBuf, root)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "utf-8")
		}
	})

	t.Run("invalid UTF-8 markdown document", func(t *testing.T) {
		root := makeSyntheticCLICortex(t)
		badDoc := filepath.Join(root, "notes", "corrupt-doc.md")
		if err := os.WriteFile(badDoc, badBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		cfg, err := config.Load(config.LoadOptions{StartDir: root})
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		_, err = cortex.Load(cfg)
		var vErr *cortex.Error
		if !errors.As(err, &vErr) || !errors.Is(err, cortex.ErrInvalidUTF8) {
			t.Fatalf("expected *cortex.Error wrapping ErrInvalidUTF8, got %T: %v", err, err)
		}

		for _, cmd := range [][]string{
			{"check", "--json"},
			{"list", "--json"},
			{"stats", "--json"},
			{"search", "--json", "backpressure"},
			{"graph", "--format", "json"},
		} {
			var out, errBuf bytes.Buffer
			code := run(cmd, &out, &errBuf, root)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "utf-8")
		}
	})

	t.Run("invalid UTF-8 scaffold template and slug", func(t *testing.T) {
		root := makeSyntheticCLICortex(t)
		tplPath := filepath.Join(root, ".config", "meninx", "templates", "note.md")
		if err := os.WriteFile(tplPath, badBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		cfg, err := config.Load(config.LoadOptions{StartDir: root})
		if err != nil {
			t.Fatalf("config.Load: %v", err)
		}
		_, err = scaffold.Create(cfg, scaffold.Options{Collection: "notes", Target: "valid-slug"})
		var scafErr *scaffold.Error
		if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrInvalidUTF8) {
			t.Fatalf("expected *scaffold.Error wrapping ErrInvalidUTF8, got %T: %v", err, err)
		}

		var out, errBuf bytes.Buffer
		code := run([]string{"new", "notes", "valid-slug", "--json"}, &out, &errBuf, root)
		assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "utf-8")

		_, err = scaffold.Create(cfg, scaffold.Options{Collection: "notes", Target: string(badBytes)})
		if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrInvalidUTF8) {
			t.Fatalf("expected ErrInvalidUTF8 for bad slug, got %T: %v", err, err)
		}
	})
}

func TestAdversarialSymlinkEscapeAndExclusiveCreate(t *testing.T) {
	outside := t.TempDir()
	outsideSecret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(outsideSecret, []byte("---\ntitle: Secret\ntags: [eng:test]\n---\nSYNTHETIC_OUTSIDE_SECRET_000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideAsset := filepath.Join(outside, "escape.webp")
	if err := os.WriteFile(outsideAsset, []byte("SYNTHETIC_OUTSIDE_ASSET_000000"), 0o644); err != nil {
		t.Fatal(err)
	}

	root := makeSyntheticCLICortex(t)

	// 1. Escaped markdown symlink must never be indexed or read.
	if err := os.Symlink(outsideSecret, filepath.Join(root, "notes", "escaped-note.md")); err != nil {
		t.Fatal(err)
	}
	// 2. Escaped bundle companion asset symlink must never be included in BundleFiles.
	if err := os.Symlink(outsideAsset, filepath.Join(root, "posts", "sample-post", "escape.webp")); err != nil {
		t.Fatal(err)
	}
	// 3. Symlinked .md pointing to an in-cortex directory must not crash cortex.Load.
	inCortexDir := filepath.Join(root, "notes", ".sub")
	if err := os.MkdirAll(inCortexDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(inCortexDir, filepath.Join(root, "notes", "dir-link.md")); err != nil {
		t.Fatal(err)
	}
	// 3b. In-cortex symlinks to .git/** or out-of-scope files must be rejected.
	writeCLITestFile(t, root, ".git/config", "SYNTHETIC_GIT_CONFIG_SECRET_000000\n")
	writeCLITestFile(t, root, ".env", "SYNTHETIC_ENV_SECRET_000000\n")
	if err := os.Symlink(filepath.Join(root, ".git", "config"), filepath.Join(root, "notes", "git-leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "notes", "env-leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".git", "config"), filepath.Join(root, "posts", "sample-post", "git-leak.webp")); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(config.LoadOptions{StartDir: root})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	v, err := cortex.Load(cfg)
	if err != nil {
		t.Fatalf("cortex.Load failed on adversarial symlinks: %v", err)
	}
	for _, doc := range v.Docs {
		if strings.Contains(doc.Body, "SYNTHETIC_OUTSIDE_SECRET_000000") ||
			strings.Contains(doc.Body, "SYNTHETIC_GIT_CONFIG_SECRET_000000") ||
			strings.Contains(doc.Body, "SYNTHETIC_ENV_SECRET_000000") {
			t.Fatalf("cortex.Load leaked content across symlink/scope boundary in %s", doc.RelPath)
		}
		if doc.RelPath == "posts/sample-post/index.md" {
			for _, bf := range doc.BundleFiles {
				if bf.Name == "escape.webp" || bf.Name == "git-leak.webp" {
					t.Fatalf("cortex.Load included symlink-escaped bundle asset %+v", bf)
				}
			}
		}
	}

	// 4. Scaffold template symlink escaping cortex root returns ErrPathEscape and valid JSON error.
	tplLink := filepath.Join(root, ".config", "meninx", "templates", "note.md")
	if err := os.Remove(tplLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, tplLink); err != nil {
		t.Fatal(err)
	}
	_, err = scaffold.Create(cfg, scaffold.Options{Collection: "notes", Target: "escape-test"})
	var scafErr *scaffold.Error
	if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrPathEscape) {
		t.Fatalf("expected *scaffold.Error wrapping ErrPathEscape, got %T: %v", err, err)
	}
	var out, errBuf bytes.Buffer
	code := run([]string{"new", "notes", "escape-test", "--json"}, &out, &errBuf, root)
	assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "escapes cortex root")

	// 5. Scaffold target escaping via symlinked collection directory returns ErrPathEscape.
	root2 := makeSyntheticCLICortex(t)
	if err := os.RemoveAll(filepath.Join(root2, "notes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root2, "notes")); err != nil {
		t.Fatal(err)
	}
	cfg2, err := config.Load(config.LoadOptions{StartDir: root2})
	if err != nil {
		t.Fatal(err)
	}
	_, err = scaffold.Create(cfg2, scaffold.Options{Collection: "notes", Target: "outside-write"})
	if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrPathEscape) {
		t.Fatalf("expected *scaffold.Error wrapping ErrPathEscape for target dir symlink, got %T: %v", err, err)
	}
	out.Reset()
	errBuf.Reset()
	code = run([]string{"new", "notes", "outside-write", "--json"}, &out, &errBuf, root2)
	assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "outside cortex root")

	// 5b. Scaffold target escaping into .git/hooks via in-cortex symlink returns ErrPathEscape.
	rootGit := makeSyntheticCLICortex(t)
	gitHooks := filepath.Join(rootGit, ".git", "hooks")
	if err := os.MkdirAll(gitHooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(rootGit, "notes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitHooks, filepath.Join(rootGit, "notes")); err != nil {
		t.Fatal(err)
	}
	cfgGit, err := config.Load(config.LoadOptions{StartDir: rootGit})
	if err != nil {
		t.Fatal(err)
	}
	_, err = scaffold.Create(cfgGit, scaffold.Options{Collection: "notes", Target: "evil-hook"})
	if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrPathEscape) {
		t.Fatalf("expected *scaffold.Error wrapping ErrPathEscape for .git symlink, got %T: %v", err, err)
	}

	// 6. Existing target triggers ErrAlreadyExists and valid JSON error.
	root3 := makeSyntheticCLICortex(t)
	cfg3, err := config.Load(config.LoadOptions{StartDir: root3})
	if err != nil {
		t.Fatal(err)
	}
	_, err = scaffold.Create(cfg3, scaffold.Options{Collection: "notes", Target: "alpha-note"})
	if !errors.As(err, &scafErr) || !errors.Is(err, scaffold.ErrAlreadyExists) {
		t.Fatalf("expected *scaffold.Error wrapping ErrAlreadyExists, got %T: %v", err, err)
	}
	out.Reset()
	errBuf.Reset()
	code = run([]string{"new", "notes", "alpha-note", "--json"}, &out, &errBuf, root3)
	assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "exists")
}

func TestAdversarialBrokenPathsAndCLIJSONErrorEnvelope(t *testing.T) {
	root := makeSyntheticCLICortex(t)
	missingCfg := filepath.Join(root, "does-not-exist.yaml")

	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantSubstr string
	}{
		{
			name:       "unknown_subcommand_leading_json",
			args:       []string{"--json", "nonexistent-subcmd"},
			wantCode:   2,
			wantSubstr: "unknown command",
		},
		{
			name:       "check_missing_config",
			args:       []string{"check", "--config", missingCfg, "--json"},
			wantCode:   2,
			wantSubstr: "config",
		},
		{
			name:       "check_directory_as_config",
			args:       []string{"check", "--config", root, "--json"},
			wantCode:   2,
			wantSubstr: "config",
		},
		{
			name:       "check_unknown_flag",
			args:       []string{"check", "--json", "--nonexistent-flag"},
			wantCode:   2,
			wantSubstr: "nonexistent-flag",
		},
		{
			name:       "check_unknown_collection",
			args:       []string{"check", "-c", "nonexistent", "--json"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "check_staged_outside_git",
			args:       []string{"check", "--staged", "--json"},
			wantCode:   2,
			wantSubstr: "git",
		},
		{
			name:       "list_unknown_flag",
			args:       []string{"list", "--json", "--bogus-flag"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
		{
			name:       "list_invalid_sort",
			args:       []string{"list", "--sort", "bogus", "--json"},
			wantCode:   2,
			wantSubstr: "invalid --sort",
		},
		{
			name:       "list_unknown_collection",
			args:       []string{"list", "-c", "nonexistent", "--json"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "stats_unknown_flag",
			args:       []string{"stats", "--json", "--bogus-flag"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
		{
			name:       "stats_unknown_collection",
			args:       []string{"stats", "-c", "nonexistent", "--json"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "search_missing_query",
			args:       []string{"search", "--json"},
			wantCode:   2,
			wantSubstr: "query required",
		},
		{
			name:       "search_invalid_regex",
			args:       []string{"search", "[unclosed", "--regex", "--json"},
			wantCode:   2,
			wantSubstr: "regex",
		},
		{
			name:       "search_unknown_flag",
			args:       []string{"search", "--json", "--bogus-flag"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
		{
			name:       "graph_json_unknown_collection",
			args:       []string{"graph", "--format", "json", "-c", "nonexistent"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "graph_json_unknown_flag",
			args:       []string{"graph", "--format=json", "--bogus-flag"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
		{
			name:       "new_missing_args",
			args:       []string{"new", "--json"},
			wantCode:   2,
			wantSubstr: "usage",
		},
		{
			name:       "new_unknown_flag",
			args:       []string{"new", "--json", "--bogus-flag"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
		{
			name:       "new_parent_traversal_target",
			args:       []string{"new", "notes", "../escape-target", "--json"},
			wantCode:   1,
			wantSubstr: "invalid target",
		},
		{
			name:       "new_unknown_collection",
			args:       []string{"new", "nonexistent", "some-slug", "--json"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "leading_json_flag_propagates_to_subcommand",
			args:       []string{"--json", "list", "--sort", "bogus"},
			wantCode:   2,
			wantSubstr: "invalid --sort",
		},
		{
			name:       "list_negative_limit",
			args:       []string{"list", "--limit", "-1", "--json"},
			wantCode:   2,
			wantSubstr: "--limit",
		},
		{
			name:       "list_invalid_link_bounds",
			args:       []string{"list", "--min-links", "5", "--max-links", "2", "--json"},
			wantCode:   2,
			wantSubstr: "--min-links",
		},
		{
			name:       "inspect_missing_arg",
			args:       []string{"inspect", "--json"},
			wantCode:   2,
			wantSubstr: "usage",
		},
		{
			name:       "inspect_unknown_target",
			args:       []string{"inspect", "notes/does-not-exist.md", "--json"},
			wantCode:   1,
			wantSubstr: "not found",
		},
		{
			name:       "config_unknown_collection",
			args:       []string{"config", "-c", "nonexistent", "--json"},
			wantCode:   2,
			wantSubstr: "unknown collection",
		},
		{
			name:       "config_unknown_flag",
			args:       []string{"config", "--bogus-flag", "--json"},
			wantCode:   2,
			wantSubstr: "bogus-flag",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(tc.args, &out, &errBuf, root)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, tc.wantCode, tc.wantSubstr)
		})
	}

	t.Run("serve broken path exits 2 without panic", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run([]string{"serve", filepath.Join(root, "missing-target.md"), "--dry-run"}, &out, &errBuf, root)
		if code != 2 {
			t.Fatalf("expected exit 2 on broken serve path, got %d (stderr=%s)", code, errBuf.String())
		}
	})

	t.Run("subcommand --help exits 0", func(t *testing.T) {
		for _, sub := range []string{"check", "list", "stats", "search", "graph", "inspect", "config", "new", "build", "serve", "tag"} {
			var out, errBuf bytes.Buffer
			code := run([]string{sub, "--help"}, &out, &errBuf, root)
			if code != 0 {
				t.Fatalf("%s --help exited %d, want 0 (stderr=%s)", sub, code, errBuf.String())
			}
		}
	})

	t.Run("build and serve --site adversarial exit codes and JSON envelopes", func(t *testing.T) {
		// 1. Cortex without build: block -> exit 2 + JSON error envelope.
		var out, errBuf bytes.Buffer
		code := run([]string{"build", "--json"}, &out, &errBuf, root)
		assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "build configuration is required")

		// 2. serve --site without build: block -> exit 2.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"serve", "--site", "--dry-run"}, &out, &errBuf, root); code != 2 {
			t.Fatalf("serve --site without build: exited %d, want 2 (stderr=%s)", code, errBuf.String())
		}

		// 3. serve --drafts without --site -> exit 2.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"serve", "--drafts", "--dry-run"}, &out, &errBuf, root); code != 2 {
			t.Fatalf("serve --drafts without --site exited %d, want 2 (stderr=%s)", code, errBuf.String())
		}

		// 4. build with invalid flags, positional arg, or non-origin --base-url -> exit 2.
		buildRoot := makeSyntheticBuildCortex(t)
		for _, badArgs := range [][]string{
			{"build", "--bogus-flag", "--json"},
			{"build", "unexpected-arg", "--json"},
			{"build", "--base-url", "https://example.com/subpath/", "--json"},
		} {
			out.Reset()
			errBuf.Reset()
			code := run(badArgs, &out, &errBuf, buildRoot)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "")
		}

		// 5. serve --site with positional target argument -> exit 2.
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"serve", "--site", "posts", "--dry-run"}, &out, &errBuf, buildRoot); code != 2 {
			t.Fatalf("serve --site with positional arg exited %d, want 2", code)
		}

		// 6. build with unsafe --out (cortex root / collection dir) -> exit 1 + JSON error envelope.
		for _, unsafeOut := range []string{buildRoot, filepath.Join(buildRoot, "posts")} {
			out.Reset()
			errBuf.Reset()
			code := run([]string{"build", "--out", unsafeOut, "--clean", "--json"}, &out, &errBuf, buildRoot)
			assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "")
		}

		// 7. build with private link leak -> exit 1 + JSON error envelope.
		writeCLITestFile(t, buildRoot, "posts/first-post/index.md", "---\ntitle: First Post\ndate: 2026-02-01\ntags: [eng]\n---\nLeak [Secret](/notes/private.md).\n")
		out.Reset()
		errBuf.Reset()
		code = run([]string{"build", "--json"}, &out, &errBuf, buildRoot)
		env := assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "private link leak")
		if env.Command != "build" {
			t.Fatalf("expected command=build in JSON envelope, got %+v", env)
		}

		// 8. serve --site with private link leak -> exit 1 (plain and --json).
		out.Reset()
		errBuf.Reset()
		if code := run([]string{"serve", "--site", "--dry-run"}, &out, &errBuf, buildRoot); code != 1 {
			t.Fatalf("serve --site on private link leak exited %d, want 1", code)
		}
		out.Reset()
		errBuf.Reset()
		code = run([]string{"--json", "serve", "--site", "--dry-run"}, &out, &errBuf, buildRoot)
		env = assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 1, "private link leak")
		if env.Command != "serve" {
			t.Fatalf("expected command=serve in JSON envelope, got %+v", env)
		}

		// 9. serve --json without --dry-run -> exit 2 + JSON error envelope.
		out.Reset()
		errBuf.Reset()
		code = run([]string{"serve", "--json"}, &out, &errBuf, root)
		assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "--dry-run")

		// 10. --json serve --site --dry-run without build: block -> exit 2 + JSON error envelope.
		out.Reset()
		errBuf.Reset()
		code = run([]string{"--json", "serve", "--site", "--dry-run"}, &out, &errBuf, root)
		assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, 2, "build configuration is required")
	})

	t.Run("tag adversarial flags, validation gating, and JSON envelopes", func(t *testing.T) {
		badTagCases := []struct {
			name       string
			args       []string
			wantCode   int
			wantSubstr string
		}{
			{name: "missing_action", args: []string{"tag", "--json"}, wantCode: 2, wantSubstr: "usage"},
			{name: "unknown_action", args: []string{"tag", "merge", "a", "b", "--json"}, wantCode: 2, wantSubstr: "unknown tag action"},
			{name: "rename_missing_new", args: []string{"tag", "rename", "eng:queues", "--json"}, wantCode: 2, wantSubstr: "usage"},
			{name: "remove_extra_arg", args: []string{"tag", "remove", "eng:queues", "extra", "--json"}, wantCode: 2, wantSubstr: "usage"},
			{name: "diff_and_json_conflict", args: []string{"tag", "rename", "eng:queues", "eng:new", "--diff", "--json"}, wantCode: 2, wantSubstr: "--diff and --json"},
			{name: "unknown_collection", args: []string{"tag", "rename", "eng:queues", "eng:new", "-c", "ghost", "--json"}, wantCode: 2, wantSubstr: "unknown collection"},
			{name: "identical_tags", args: []string{"tag", "rename", "eng:queues", "eng:queues", "--json"}, wantCode: 2, wantSubstr: "identical"},
			{name: "dangling_delimiter_prefix", args: []string{"tag", "rename", "--prefix", ":", "eng", "--json"}, wantCode: 2, wantSubstr: "empty"},
			{name: "invalid_utf8_arg", args: []string{"tag", "rename", string([]byte{0xff, 0xfe}), "eng:new", "--json"}, wantCode: 2, wantSubstr: "UTF-8"},
			{name: "preflight_rule_violation_blocked", args: []string{"tag", "rename", "eng:queues", "bad:queues", "--json"}, wantCode: 1, wantSubstr: "rule error"},
			{name: "remove_last_required_tag_blocked", args: []string{"tag", "remove", "eng:queues", "-c", "notes", "--json"}, wantCode: 1, wantSubstr: "rule error"},
		}
		for _, tc := range badTagCases {
			t.Run(tc.name, func(t *testing.T) {
				var out, errBuf bytes.Buffer
				code := run(tc.args, &out, &errBuf, root)
				env := assertJSONErrorEnvelope(t, out.String(), errBuf.String(), code, tc.wantCode, tc.wantSubstr)
				if env.Command != "tag" {
					t.Fatalf("expected command=tag, got %+v", env)
				}
			})
		}

		// Pre-flight failure in --diff mode MUST emit 0 bytes on stdout and exit 1!
		var out, errBuf bytes.Buffer
		code := run([]string{"tag", "rename", "eng:queues", "bad:queues", "--diff"}, &out, &errBuf, root)
		if code != 1 {
			t.Fatalf("expected exit 1 on blocked --diff, got %d (stderr=%s)", code, errBuf.String())
		}
		if out.Len() != 0 {
			t.Fatalf("blocked --diff must emit 0 bytes on stdout, got:\n%s", out.String())
		}
		if !strings.Contains(errBuf.String(), "--force") {
			t.Fatalf("expected --force hint on stderr, got:\n%s", errBuf.String())
		}

		// Same refactor with --force --diff emits pure patch on stdout and exits 0!
		out.Reset()
		errBuf.Reset()
		code = run([]string{"tag", "rename", "eng:queues", "bad:queues", "--diff", "--force"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("expected exit 0 with --force --diff, got %d (stderr=%s)", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "diff --git a/notes/alpha-note.md") {
			t.Fatalf("expected unified diff on stdout with --force, got:\n%s", out.String())
		}
		if !strings.Contains(errBuf.String(), "ERROR [tags]") {
			t.Fatalf("expected rule diagnostic warning on stderr with --force, got:\n%s", errBuf.String())
		}

		// Subcommand help works for rename and remove actions too.
		for _, helpArgs := range [][]string{
			{"tag", "rename", "--help"},
			{"tag", "remove", "--help"},
		} {
			out.Reset()
			errBuf.Reset()
			if c := run(helpArgs, &out, &errBuf, root); c != 0 {
				t.Fatalf("%v exited %d, want 0 (stderr=%s)", helpArgs, c, errBuf.String())
			}
		}

		// Symlink escaping cortex root is excluded by cortex.Load confinement.
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "escape.md"), []byte("---\ntitle: Escape\ntags: [eng:queues]\n---\nSecret.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "escape.md"), filepath.Join(root, "notes", "escaped-note.md")); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		errBuf.Reset()
		code = run([]string{"tag", "rename", "eng:queues", "eng:safe", "--diff"}, &out, &errBuf, root)
		if code != 0 {
			t.Fatalf("expected exit 0 with confined symlink, got %d (stderr=%s)", code, errBuf.String())
		}
		if strings.Contains(out.String(), "escaped-note.md") {
			t.Fatalf("escaped symlink must never appear in tag diff:\n%s", out.String())
		}
	})
}
