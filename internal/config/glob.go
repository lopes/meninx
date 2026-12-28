package config

import (
	"path"
	"strings"
)

// MatchGlob matches a POSIX-style slash-separated path (or single-segment tag)
// against a glob pattern supporting stdlib path.Match wildcards (*, ?, [...])
// plus "**" segments matching zero or more path segments.
//
// Matching runs in O(len(patternSegments) * len(nameSegments)) time without
// backtracking, and validates every pattern segment upfront so malformed
// character classes always return path.ErrBadPattern.
func MatchGlob(pattern, name string) (bool, error) {
	if pattern == "" {
		return name == "", nil
	}

	patSegs := strings.Split(pattern, "/")
	for _, seg := range patSegs {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false, err
		}
	}

	nameSegs := strings.Split(name, "/")
	n := len(nameSegs)

	dp := make([]bool, n+1)
	next := make([]bool, n+1)
	dp[0] = true

	for _, p := range patSegs {
		clear(next)
		if p == "**" {
			next[0] = dp[0]
			for j := 1; j <= n; j++ {
				next[j] = dp[j] || next[j-1]
			}
		} else {
			for j := 1; j <= n; j++ {
				if !dp[j-1] {
					continue
				}
				ok, err := path.Match(p, nameSegs[j-1])
				if err != nil {
					return false, err
				}
				if ok {
					next[j] = true
				}
			}
		}
		dp, next = next, dp
	}

	return dp[n], nil
}

// MatchGlobDirPrefix reports whether the POSIX directory path dir could contain
// at least one descendant path (dir + "/" + <one or more segments>) matching pattern.
// Matching runs in O(len(patternSegments) * len(dirSegments)) time without backtracking
// and validates every pattern segment upfront.
func MatchGlobDirPrefix(pattern, dir string) (bool, error) {
	if pattern == "" {
		return false, nil
	}

	patSegs := strings.Split(pattern, "/")
	for _, seg := range patSegs {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false, err
		}
	}

	hasMatchable := func(segs []string) bool {
		for _, s := range segs {
			if s != "" {
				return true
			}
		}
		return false
	}

	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return hasMatchable(patSegs), nil
	}

	dirSegs := strings.Split(dir, "/")
	n := len(dirSegs)

	dp := make([]bool, n+1)
	next := make([]bool, n+1)
	dp[0] = true

	for i, p := range patSegs {
		clear(next)
		if p == "**" {
			next[0] = dp[0]
			for j := 1; j <= n; j++ {
				next[j] = dp[j] || next[j-1]
			}
		} else {
			for j := 1; j <= n; j++ {
				if !dp[j-1] {
					continue
				}
				ok, err := path.Match(p, dirSegs[j-1])
				if err != nil {
					return false, err
				}
				if ok {
					next[j] = true
				}
			}
		}
		dp, next = next, dp

		if dp[n] && (p == "**" || hasMatchable(patSegs[i+1:])) {
			return true, nil
		}
	}

	return false, nil
}
