package render

import (
	"bytes"
	"html"
	"strings"

	"github.com/alecthomas/chroma/v2"
	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

type chromaRenderer struct {
	formatter *chromahtml.Formatter
}

func newChromaRenderer() *chromaRenderer {
	return &chromaRenderer{
		formatter: chromahtml.New(chromahtml.WithClasses(true)),
	}
}

func (r *chromaRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindFencedCodeBlock, r.renderFencedCodeBlock)
}

func (r *chromaRenderer) renderFencedCodeBlock(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	fcb := node.(*ast.FencedCodeBlock)
	lang := strings.TrimSpace(string(fcb.Language(source)))

	var code bytes.Buffer
	lines := fcb.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		code.Write(seg.Value(source))
	}

	var lexer chroma.Lexer
	if lang != "" {
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		if lang != "" {
			_, _ = w.WriteString(`<pre><code class="language-` + html.EscapeString(lang) + `">`)
		} else {
			_, _ = w.WriteString("<pre><code>")
		}
		_, _ = w.WriteString(html.EscapeString(code.String()))
		_, _ = w.WriteString("</code></pre>\n")
		return ast.WalkSkipChildren, nil
	}

	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, code.String())
	if err != nil {
		_, _ = w.WriteString("<pre><code>")
		_, _ = w.WriteString(html.EscapeString(code.String()))
		_, _ = w.WriteString("</code></pre>\n")
		return ast.WalkSkipChildren, nil
	}
	var formatted bytes.Buffer
	if err := r.formatter.Format(&formatted, styles.Fallback, it); err != nil {
		return ast.WalkStop, err
	}
	// Wrap Chroma output in Hugo-compatible <div class="highlight"> and add
	// language metadata to <code> so Hugo/Goldmark themes style blocks identically.
	escLang := html.EscapeString(lang)
	out := formatted.String()
	if escLang != "" {
		out = strings.Replace(out, "<code>", `<code class="language-`+escLang+`" data-lang="`+escLang+`">`, 1)
	}
	_, _ = w.WriteString(`<div class="highlight">`)
	_, _ = w.WriteString(out)
	_, _ = w.WriteString("</div>\n")
	return ast.WalkSkipChildren, nil
}

type chromaExtension struct{}

func (e chromaExtension) Extend(m goldmark.Markdown) {
	m.Renderer().AddOptions(
		renderer.WithNodeRenderers(util.Prioritized(newChromaRenderer(), 200)),
	)
}
