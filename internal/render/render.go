package render

import (
	"bytes"
	"html"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"

	"github.com/lopes/meninx/internal/cortex"
)

// TOCItem represents a heading entry extracted from the Goldmark AST.
type TOCItem struct {
	ID    string `json:"id"`
	Level int    `json:"level"`
	Text  string `json:"text"`
}

// Options configures a single Markdown-to-HTML render call.
type Options struct {
	AllowUnsafeHTML bool
	ResolveLink     func(rawTarget string, isWikilink bool) (href string, ok bool)
	ResolveImage    func(rawTarget string) (src string, ok bool)
}

// Result holds rendered HTML, extracted TOC headings, and conditional asset flags.
type Result struct {
	HTML       string
	TOC        []TOCItem
	HasMath    bool
	HasMermaid bool
}

var (
	safeOnce   sync.Once
	safeMD     goldmark.Markdown
	unsafeOnce sync.Once
	unsafeMD   goldmark.Markdown
)

func getMarkdown(allowUnsafe bool) goldmark.Markdown {
	if allowUnsafe {
		unsafeOnce.Do(func() { unsafeMD = newGoldmark(true) })
		return unsafeMD
	}
	safeOnce.Do(func() { safeMD = newGoldmark(false) })
	return safeMD
}

func newGoldmark(allowUnsafe bool) goldmark.Markdown {
	opts := []goldmark.Option{
		goldmark.WithExtensions(
			extension.GFM,
			extension.Footnote,
			extension.Typographer,
			cortex.WikilinkExtension{},
			mathExtension{},
			mermaidExtension{},
			alertExtension{},
			chromaExtension{},
		),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
		),
	}
	if allowUnsafe {
		opts = append(opts, goldmark.WithRendererOptions(gmhtml.WithUnsafe()))
	}
	return goldmark.New(opts...)
}

// Render converts Markdown body into semantic HTML plus a scroll-spy TOC.
func Render(body string, opts Options) (Result, error) {
	md := getMarkdown(opts.AllowUnsafeHTML)

	src := []byte(body)
	pc := parser.NewContext(parser.WithIDs(newGitHubIDs()))
	doc := md.Parser().Parse(text.NewReader(src), parser.WithContext(pc))

	var toc []TOCItem
	var wikilinks []*cortex.WikilinkNode
	var hasMath, hasMermaid bool

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.Heading:
			idVal, _ := node.AttributeString("id")
			var idStr string
			switch v := idVal.(type) {
			case []byte:
				idStr = string(v)
			case string:
				idStr = v
			}
			toc = append(toc, TOCItem{
				ID:    idStr,
				Level: node.Level,
				Text:  extractHeadingText(node, src),
			})
		case *ast.Link:
			if opts.ResolveLink != nil {
				raw := string(node.Destination)
				if href, ok := opts.ResolveLink(raw, false); ok && href != "" {
					node.Destination = []byte(href)
				}
			}
		case *ast.Image:
			if opts.ResolveImage != nil {
				raw := string(node.Destination)
				if resolved, ok := opts.ResolveImage(raw); ok && resolved != "" {
					node.Destination = []byte(resolved)
				}
			}
		case *cortex.WikilinkNode:
			wikilinks = append(wikilinks, node)
		case *MathBlock, *MathInline:
			hasMath = true
		case *MermaidBlock:
			hasMermaid = true
		}
		return ast.WalkContinue, nil
	})

	// Replace WikilinkNode instances with standard ast.Link (or plain text if unresolved).
	for _, wn := range wikilinks {
		parent := wn.Parent()
		if parent == nil {
			continue
		}
		if opts.ResolveLink != nil {
			if href, ok := opts.ResolveLink(wn.Target, true); ok && href != "" {
				link := ast.NewLink()
				link.Destination = []byte(href)
				link.AppendChild(link, ast.NewString([]byte(wn.Label)))
				parent.ReplaceChild(parent, wn, link)
				continue
			}
		}
		parent.ReplaceChild(parent, wn, ast.NewString([]byte("[["+wn.Label+"]]")))
	}

	var buf bytes.Buffer
	if err := md.Renderer().Render(&buf, src, doc); err != nil {
		return Result{}, err
	}
	return Result{
		HTML:       buf.String(),
		TOC:        toc,
		HasMath:    hasMath,
		HasMermaid: hasMermaid,
	}, nil
}

func extractHeadingText(h *ast.Heading, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := n.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			if t.IsCode() {
				b.WriteString(html.UnescapeString(string(t.Value)))
			} else {
				b.Write(t.Value)
			}
		case *cortex.WikilinkNode:
			b.WriteString(t.Label)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}
