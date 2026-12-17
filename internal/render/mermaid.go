package render

import (
	"bytes"
	"html"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var KindMermaidBlock = ast.NewNodeKind("MermaidBlock")

// MermaidBlock preserves ```mermaid fenced blocks so Chroma does not highlight them.
type MermaidBlock struct {
	ast.BaseBlock
	Source string
}

func (n *MermaidBlock) Kind() ast.NodeKind { return KindMermaidBlock }
func (n *MermaidBlock) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Source": n.Source}, nil)
}

type mermaidTransformer struct{}

func (t *mermaidTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var targets []*ast.FencedCodeBlock
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if fcb, ok := n.(*ast.FencedCodeBlock); ok {
			lang := strings.ToLower(strings.TrimSpace(string(fcb.Language(src))))
			if lang == "mermaid" {
				targets = append(targets, fcb)
			}
		}
		return ast.WalkContinue, nil
	})

	for _, fcb := range targets {
		var buf bytes.Buffer
		lines := fcb.Lines()
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			buf.Write(seg.Value(src))
		}
		mb := &MermaidBlock{Source: buf.String()}
		if parent := fcb.Parent(); parent != nil {
			parent.ReplaceChild(parent, fcb, mb)
		}
	}
}

type mermaidRenderer struct{}

func (r *mermaidRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindMermaidBlock, r.render)
}

func (r *mermaidRenderer) render(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	mb := node.(*MermaidBlock)
	_, _ = w.WriteString(`<div class="mermaid-container"><pre class="mermaid">`)
	_, _ = w.WriteString(html.EscapeString(mb.Source))
	_, _ = w.WriteString("</pre></div>\n")
	return ast.WalkSkipChildren, nil
}

type mermaidExtension struct{}

func (e mermaidExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithASTTransformers(util.Prioritized(&mermaidTransformer{}, 100)),
	)
	m.Renderer().AddOptions(
		renderer.WithNodeRenderers(util.Prioritized(&mermaidRenderer{}, 100)),
	)
}
