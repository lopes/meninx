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

var (
	KindMathBlock  = ast.NewNodeKind("MathBlock")
	KindMathInline = ast.NewNodeKind("MathInline")
)

type MathBlock struct {
	ast.BaseBlock
	Content string

	closeDelim string
	lines      []string
	closed     bool
}

func (n *MathBlock) Kind() ast.NodeKind { return KindMathBlock }
func (n *MathBlock) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Content": n.Content}, nil)
}

type MathInline struct {
	ast.BaseInline
	Display bool
	Content string
}

func (n *MathInline) Kind() ast.NodeKind { return KindMathInline }
func (n *MathInline) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Content": n.Content}, nil)
}

// mathBlockParser preserves $$...$$ and \[...\] display math blocks verbatim.
// Single $...$ is strictly NOT supported.
type mathBlockParser struct{}

func (p *mathBlockParser) Trigger() []byte {
	return []byte{'$', '\\'}
}

func (p *mathBlockParser) Open(_ ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	trimmed := strings.TrimSpace(string(line))

	var openDelim, closeDelim string
	switch {
	case strings.HasPrefix(trimmed, "$$"):
		openDelim, closeDelim = "$$", "$$"
	case strings.HasPrefix(trimmed, `\[`):
		openDelim, closeDelim = `\[`, `\]`
	default:
		return nil, parser.NoChildren
	}

	// Single-line block form: $$...$$ or \[...\] on its own line.
	rest := trimmed[len(openDelim):]
	if strings.HasSuffix(rest, closeDelim) && len(trimmed) > len(openDelim)+len(closeDelim) {
		reader.AdvanceToEOL()
		return &MathBlock{Content: trimmed, closed: true}, parser.NoChildren
	}

	// Multi-line block form only if the opening line is just the delimiter.
	if rest != "" {
		// Let inline parser handle inline $$ or \[ embedded inside a paragraph line.
		return nil, parser.NoChildren
	}

	reader.AdvanceToEOL()
	return &MathBlock{
		closeDelim: closeDelim,
		lines:      []string{openDelim},
	}, parser.NoChildren
}

func (p *mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	mb, ok := node.(*MathBlock)
	if !ok || mb.closed {
		return parser.Close
	}
	line, _ := reader.PeekLine()
	raw := strings.TrimRight(string(line), "\r\n")
	mb.lines = append(mb.lines, raw)
	reader.AdvanceToEOL()
	if strings.TrimSpace(raw) == mb.closeDelim {
		mb.Content = strings.Join(mb.lines, "\n")
		mb.closed = true
		return parser.Close
	}
	return parser.Continue | parser.NoChildren
}

func (p *mathBlockParser) Close(node ast.Node, _ text.Reader, _ parser.Context) {
	if mb, ok := node.(*MathBlock); ok && mb.Content == "" {
		mb.Content = strings.Join(mb.lines, "\n")
	}
}

func (p *mathBlockParser) CanInterruptParagraph() bool { return true }
func (p *mathBlockParser) CanAcceptIndentedLine() bool { return false }

// mathInlineParser preserves inline $$...$$, \[...\], and \(...\) verbatim.
// Single $...$ is strictly NOT matched.
type mathInlineParser struct{}

func (p *mathInlineParser) Trigger() []byte {
	return []byte{'$', '\\'}
}

func (p *mathInlineParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	if len(line) < 4 {
		return nil
	}

	var openDelim, closeDelim []byte
	var display bool
	switch {
	case bytes.HasPrefix(line, []byte("$$")):
		openDelim = []byte("$$")
		closeDelim = []byte("$$")
		display = true
	case bytes.HasPrefix(line, []byte(`\[`)):
		openDelim = []byte(`\[`)
		closeDelim = []byte(`\]`)
		display = true
	case bytes.HasPrefix(line, []byte(`\(`)):
		openDelim = []byte(`\(`)
		closeDelim = []byte(`\)`)
		display = false
	default:
		return nil
	}

	after := line[len(openDelim):]
	endIdx := bytes.Index(after, closeDelim)
	if endIdx <= 0 {
		return nil
	}
	totalLen := len(openDelim) + endIdx + len(closeDelim)
	content := string(line[:totalLen])
	block.Advance(totalLen)
	return &MathInline{
		Display: display,
		Content: content,
	}
}

type mathRenderer struct{}

func (r *mathRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindMathBlock, r.renderBlock)
	reg.Register(KindMathInline, r.renderInline)
}

func (r *mathRenderer) renderBlock(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	mb := node.(*MathBlock)
	_, _ = w.WriteString(`<div class="math math-display">`)
	_, _ = w.WriteString(html.EscapeString(mb.Content))
	_, _ = w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}

func (r *mathRenderer) renderInline(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	mi := node.(*MathInline)
	if mi.Display {
		_, _ = w.WriteString(`<span class="math math-display">`)
	} else {
		_, _ = w.WriteString(`<span class="math math-inline">`)
	}
	_, _ = w.WriteString(html.EscapeString(mi.Content))
	_, _ = w.WriteString(`</span>`)
	return ast.WalkSkipChildren, nil
}

type mathExtension struct{}

func (e mathExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithBlockParsers(util.Prioritized(&mathBlockParser{}, 50)),
		parser.WithInlineParsers(util.Prioritized(&mathInlineParser{}, 190)),
	)
	m.Renderer().AddOptions(
		renderer.WithNodeRenderers(util.Prioritized(&mathRenderer{}, 100)),
	)
}
