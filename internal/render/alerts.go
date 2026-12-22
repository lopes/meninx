package render

import (
	"html"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var KindCallout = ast.NewNodeKind("Callout")

var alertTitles = map[string]string{
	"[!NOTE]":      "Note",
	"[!TIP]":       "Tip",
	"[!IMPORTANT]": "Important",
	"[!WARNING]":   "Warning",
	"[!CAUTION]":   "Caution",
}

// CalloutNode represents a GitHub-style alert blockquote (> [!NOTE], etc.).
type CalloutNode struct {
	ast.BaseBlock
	CalloutType string
	Title       string
}

func (n *CalloutNode) Kind() ast.NodeKind { return KindCallout }
func (n *CalloutNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{
		"Type":  n.CalloutType,
		"Title": n.Title,
	}, nil)
}

type alertTransformer struct{}

func (t *alertTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var quotes []*ast.Blockquote
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if bq, ok := n.(*ast.Blockquote); ok {
				quotes = append(quotes, bq)
			}
		}
		return ast.WalkContinue, nil
	})

	for _, bq := range quotes {
		firstPara, ok := bq.FirstChild().(*ast.Paragraph)
		if !ok {
			continue
		}
		var line0Stop int
		hasLine0 := firstPara.Lines().Len() > 0
		if hasLine0 {
			line0Stop = firstPara.Lines().At(0).Stop
		}
		// Custom alert titles are plain-text only (inline code/emphasis are unsupported);
		// accept *ast.Text alongside Typographer-emitted *ast.String nodes on line 1.
		var lineNodes []ast.Node
		var lineBuf strings.Builder
		valid := true
		for cur := firstPara.FirstChild(); cur != nil; cur = cur.NextSibling() {
			switch node := cur.(type) {
			case *ast.Text:
				if hasLine0 && node.Segment.Start >= line0Stop {
					goto doneLine1
				}
				lineNodes = append(lineNodes, node)
				lineBuf.Write(node.Segment.Value(src))
				if node.SoftLineBreak() || node.HardLineBreak() {
					goto doneLine1
				}
			case *ast.String:
				if hasLine0 && node.Pos() >= 0 && node.Pos() >= line0Stop {
					goto doneLine1
				}
				lineNodes = append(lineNodes, node)
				if node.IsCode() {
					lineBuf.WriteString(html.UnescapeString(string(node.Value)))
				} else {
					lineBuf.Write(node.Value)
				}
			default:
				valid = false
				goto doneLine1
			}
		}
	doneLine1:
		if !valid || len(lineNodes) == 0 {
			continue
		}
		lineText := strings.TrimSpace(lineBuf.String())
		tag, rest, _ := strings.Cut(lineText, " ")
		defaultTitle, matched := alertTitles[strings.ToUpper(tag)]
		if !matched {
			continue
		}
		title := strings.TrimSpace(rest)
		if title == "" {
			title = defaultTitle
		}

		// Strip the marker line nodes (and remove paragraph if now empty).
		for _, n := range lineNodes {
			firstPara.RemoveChild(firstPara, n)
		}
		if firstPara.ChildCount() == 0 {
			bq.RemoveChild(bq, firstPara)
		}

		callout := &CalloutNode{
			CalloutType: strings.ToLower(defaultTitle),
			Title:       title,
		}
		for child := bq.FirstChild(); child != nil; {
			next := child.NextSibling()
			bq.RemoveChild(bq, child)
			callout.AppendChild(callout, child)
			child = next
		}
		if parent := bq.Parent(); parent != nil {
			parent.ReplaceChild(parent, bq, callout)
		}
	}
}

type alertRenderer struct{}

func (r *alertRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(KindCallout, r.render)
}

func (r *alertRenderer) render(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	cn := node.(*CalloutNode)
	if entering {
		_, _ = w.WriteString(`<div class="callout callout-` + html.EscapeString(cn.CalloutType) + `" data-callout="` + html.EscapeString(cn.CalloutType) + `">` + "\n")
		_, _ = w.WriteString(`<div class="callout-header">` + html.EscapeString(cn.Title) + "</div>\n")
		_, _ = w.WriteString("<div class=\"callout-body\">\n")
	} else {
		_, _ = w.WriteString("</div>\n</div>\n")
	}
	return ast.WalkContinue, nil
}

type alertExtension struct{}

func (e alertExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithASTTransformers(util.Prioritized(&alertTransformer{}, 110)),
	)
	m.Renderer().AddOptions(
		renderer.WithNodeRenderers(util.Prioritized(&alertRenderer{}, 100)),
	)
}
