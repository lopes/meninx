package render

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
)

// gitHubIDs implements Goldmark's parser.IDs with Unicode-preserving GitHub-style slugs.
type gitHubIDs struct {
	values map[string]bool
	counts map[string]int
}

func newGitHubIDs() parser.IDs {
	return &gitHubIDs{
		values: make(map[string]bool),
		counts: make(map[string]int),
	}
}

func (g *gitHubIDs) Generate(value []byte, kind ast.NodeKind) []byte {
	var b strings.Builder
	for _, r := range strings.TrimSpace(string(value)) {
		r = unicode.ToLower(r)
		switch {
		case unicode.IsLetter(r), unicode.IsNumber(r), r == '-', r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}

	base := b.String()
	if base == "" {
		if kind == ast.KindHeading {
			base = "heading"
		} else {
			base = "id"
		}
	}

	if !g.values[base] {
		g.values[base] = true
		return []byte(base)
	}
	for i := g.counts[base] + 1; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !g.values[cand] {
			g.values[cand] = true
			g.counts[base] = i
			return []byte(cand)
		}
	}
}

func (g *gitHubIDs) Put(value []byte) {
	g.values[string(value)] = true
}
