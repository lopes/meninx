package gitmeta

import (
	"bytes"
	"fmt"
	"os/exec"
	"path"
	"sort"
	"strings"
)

// ActivityPoint aggregates commit counts for a single ISO date (YYYY-MM-DD).
type ActivityPoint struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// StagedFiles returns cortex-relative POSIX paths for staged files (ACMR) read-only via git diff --cached.
func StagedFiles(cortexRoot string) ([]string, error) {
	prefixBytes, err := runGitReadOnly(cortexRoot, "-c", "core.quotepath=false", "rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("git rev-parse in %q: %w", cortexRoot, err)
	}
	prefix := strings.TrimSpace(string(prefixBytes))

	out, err := runGitReadOnly(cortexRoot, "-c", "core.quotepath=false", "diff", "--cached", "--name-only", "--diff-filter=ACMR", "-z")
	if err != nil {
		return nil, fmt.Errorf("git diff --cached in %q: %w", cortexRoot, err)
	}

	var staged []string
	for _, rawEntry := range bytes.Split(out, []byte{0}) {
		line := string(rawEntry)
		if line == "" {
			continue
		}
		if prefix != "" {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			line = strings.TrimPrefix(line, prefix)
		}
		cleaned := strings.TrimPrefix(path.Clean(line), "/")
		if cleaned != "" && cleaned != "." {
			staged = append(staged, cleaned)
		}
	}
	sort.Strings(staged)
	return staged, nil
}

// Activity reads daily commit counts from git log read-only.
// Gracefully returns an empty slice and nil error outside a Git repository or with no commits.
func Activity(cortexRoot string, maxDays int) ([]ActivityPoint, error) {
	out, err := runGitReadOnly(cortexRoot, "log", "--format=%ad", "--date=short")
	if err != nil {
		return nil, nil
	}

	counts := make(map[string]int)
	for _, rawLine := range strings.Split(string(out), "\n") {
		d := strings.TrimSpace(rawLine)
		if len(d) == 10 {
			counts[d]++
		}
	}
	if len(counts) == 0 {
		return nil, nil
	}

	points := make([]ActivityPoint, 0, len(counts))
	for d, c := range counts {
		points = append(points, ActivityPoint{Date: d, Count: c})
	}
	sort.Slice(points, func(i, j int) bool {
		return points[i].Date < points[j].Date
	})
	if maxDays > 0 && len(points) > maxDays {
		points = points[len(points)-maxDays:]
	}
	return points, nil
}

func runGitReadOnly(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}
