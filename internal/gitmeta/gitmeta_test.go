package gitmeta

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Synthetic Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Synthetic Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}

func TestGitMetaStagedAndActivity(t *testing.T) {
	t.Run("non-git directory gracefully degrades", func(t *testing.T) {
		dir := t.TempDir()
		act, err := Activity(dir, 30)
		if err != nil {
			t.Fatalf("expected nil error outside git repo, got %v", err)
		}
		if len(act) != 0 {
			t.Fatalf("expected 0 activity points outside git repo, got %+v", act)
		}
		if _, err := StagedFiles(dir); err == nil {
			t.Fatalf("expected error from StagedFiles outside git repo")
		}
	})

	t.Run("reads staged ACMR files and commit activity read-only", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "main")
		runGit(t, dir, "config", "commit.gpgsign", "false")

		if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes", "a.md"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "notes/a.md")
		runGit(t, dir, "commit", "-m", "initial")

		// Stage a new ASCII file, a UTF-8 filename, and a root file.
		if err := os.WriteFile(filepath.Join(dir, "notes", "b.md"), []byte("world\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "notes", "café.md"), []byte("utf8\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "notes/b.md", "notes/café.md", "README.md")

		staged, err := StagedFiles(dir)
		if err != nil {
			t.Fatalf("StagedFiles: %v", err)
		}
		if !slices.Equal(staged, []string{"README.md", "notes/b.md", "notes/café.md"}) {
			t.Fatalf("StagedFiles = %#v, want [README.md notes/b.md notes/café.md]", staged)
		}

		act, err := Activity(dir, 30)
		if err != nil {
			t.Fatalf("Activity: %v", err)
		}
		if len(act) != 1 || act[0].Count != 1 {
			t.Fatalf("Activity = %+v, want 1 commit point", act)
		}
	})
}
