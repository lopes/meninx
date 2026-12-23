package cortex

import (
	"bytes"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// KindWikilink is the Goldmark AST NodeKind for [[wikilinks]].
var KindWikilink = ast.NewNodeKind("Wikilink")

// WikilinkNode represents a [[target]] or [[target|label]] wikilink in the Goldmark AST.
type WikilinkNode struct {
	ast.BaseInline
	Target      string
	Label       string
	StartOffset int
}

func (n *WikilinkNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{
		"Target": n.Target,
		"Label":  n.Label,
	}, nil)
}

func (n *WikilinkNode) Kind() ast.NodeKind {
	return KindWikilink
}

type wikilinkParser struct{}

func (p *wikilinkParser) Trigger() []byte {
	return []byte{'['}
}

func (p *wikilinkParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, seg := block.PeekLine()
	if len(line) < 5 || line[0] != '[' || line[1] != '[' {
		return nil
	}
	// Ignore Obsidian-style image embeds ![[...]].
	src := block.Source()
	if seg.Start > 0 && src[seg.Start-1] == '!' {
		return nil
	}

	// Scan for closing ]] on the same line without any nested '[' or standalone ']'.
	// This guarantees Markdown footnote links like [[1](/url)] are never parsed as wikilinks.
	closeIdx := -1
	for i := 2; i < len(line); i++ {
		switch line[i] {
		case '\n', '\r', '[':
			return nil
		case ']':
			if i+1 < len(line) && line[i+1] == ']' {
				closeIdx = i
			} else {
				return nil
			}
		}
		if closeIdx != -1 {
			break
		}
	}
	if closeIdx <= 2 {
		return nil
	}

	inner := strings.TrimSpace(string(line[2:closeIdx]))
	if inner == "" {
		return nil
	}
	target := inner
	label := inner
	if pipe := strings.IndexByte(inner, '|'); pipe != -1 {
		target = strings.TrimSpace(inner[:pipe])
		label = strings.TrimSpace(inner[pipe+1:])
		if label == "" {
			label = target
		}
	}
	if target == "" {
		return nil
	}

	block.Advance(closeIdx + 2)
	return &WikilinkNode{
		Target:      target,
		Label:       label,
		StartOffset: seg.Start,
	}
}

// WikilinkExtension registers the [[wikilink]] inline parser in Goldmark.
type WikilinkExtension struct{}

func (e WikilinkExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithInlineParsers(
			util.Prioritized(&wikilinkParser{}, 199),
		),
	)
}

var astMarkdown = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		WikilinkExtension{},
	),
)

// Heading represents an ATX/Setext heading extracted from the Goldmark AST.
type Heading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
	Raw   string `json:"raw"`
	Line  int    `json:"line"`
}

// RawLink represents a link extracted strictly from ast.Link or WikilinkNode.
type RawLink struct {
	RawTarget  string `json:"raw_target"`
	Target     string `json:"target"`   // Cleaned destination without <...> or #fragment
	Fragment   string `json:"fragment"` // Optional #fragment (without #)
	Text       string `json:"text"`
	IsWikilink bool   `json:"is_wikilink"`
	Line       int    `json:"line"`
}

// MarkerMatch represents a configured marker pattern matched outside code blocks/spans.
type MarkerMatch struct {
	Text string `json:"text"`
	Line int    `json:"line"`
}

// InlineHashtagHit records a prose #hashtag occurrence outside code/HTML/images.
type InlineHashtagHit struct {
	Tag  string
	Line int
}

// ASTInfo holds all structural information extracted from a Markdown body.
type ASTInfo struct {
	Headings          []Heading
	Links             []RawLink
	Markers           []MarkerMatch
	InlineHashtags    []string
	InlineHashtagHits []InlineHashtagHit
	SectionListItems  map[string]int
}

var inlineHashtagRe = regexp.MustCompile(`(?:^|[\s(\[{])#([A-Za-z][A-Za-z0-9_/:.-]*)`)

// FindInlineHashtags walks the Goldmark AST identically to ExtractMarkdownAST
// and returns every matching prose #hashtag with its 1-based file line number.
func FindInlineHashtags(body string, bodyLineOffset int) []InlineHashtagHit {
	return ExtractMarkdownAST(body, bodyLineOffset, nil, true).InlineHashtagHits
}

// ExtractMarkdownAST parses body with Goldmark and extracts headings, links, wikilinks,
// markers (outside code), optional inline hashtags, and per-section list item counts.
func ExtractMarkdownAST(body string, bodyLineOffset int, markerPatterns []string, extractHashtags bool) ASTInfo {
	src := []byte(body)
	root := astMarkdown.Parser().Parse(text.NewReader(src))
	lineStarts := computeLineStarts(src)

	var markerRes []*regexp.Regexp
	for _, pat := range markerPatterns {
		if re, err := regexp.Compile(pat); err == nil {
			markerRes = append(markerRes, re)
		}
	}

	info := ASTInfo{
		SectionListItems: make(map[string]int),
	}

	// Track active heading sections for SectionListItems.
	var activeSections []Heading
	for child := root.FirstChild(); child != nil; child = child.NextSibling() {
		if h, ok := child.(*ast.Heading); ok {
			hText := extractNodePlainText(h, src)
			raw := strings.Repeat("#", h.Level) + " " + hText
			line := bodyLineOffset
			if h.Lines().Len() > 0 {
				line = offsetToLine(lineStarts, h.Lines().At(0).Start, bodyLineOffset)
			}
			hd := Heading{
				Level: h.Level,
				Text:  hText,
				Raw:   raw,
				Line:  line,
			}
			info.Headings = append(info.Headings, hd)
			for len(activeSections) > 0 && activeSections[len(activeSections)-1].Level >= h.Level {
				activeSections = activeSections[:len(activeSections)-1]
			}
			activeSections = append(activeSections, hd)
			continue
		}
		if len(activeSections) > 0 {
			count := countListItemsInSubtree(child)
			if count > 0 {
				for _, sec := range activeSections {
					info.SectionListItems[sec.Raw] += count
				}
			}
		}
	}

	// Walk AST for links, wikilinks, markers, and inline hashtags, strictly skipping code & images.
	var currentLine = bodyLineOffset
	var textBuf strings.Builder
	var textBufLine = bodyLineOffset

	flushTextBuf := func() {
		if textBuf.Len() == 0 {
			return
		}
		chunk := textBuf.String()
		textBuf.Reset()
		for _, re := range markerRes {
			for _, m := range re.FindAllString(chunk, -1) {
				info.Markers = append(info.Markers, MarkerMatch{
					Text: m,
					Line: textBufLine,
				})
			}
		}
		if extractHashtags {
			for _, sub := range inlineHashtagRe.FindAllStringSubmatch(chunk, -1) {
				if len(sub) > 1 {
					tag := strings.TrimRight(sub[1], ".,;:!?")
					if tag != "" {
						info.InlineHashtagHits = append(info.InlineHashtagHits, InlineHashtagHit{
							Tag:  tag,
							Line: textBufLine,
						})
						if !slices.Contains(info.InlineHashtags, tag) {
							info.InlineHashtags = append(info.InlineHashtags, tag)
						}
					}
				}
			}
		}
	}

	// Skip text accumulation completely when neither markers nor inline hashtags are requested.
	needTextScan := len(markerRes) > 0 || extractHashtags

	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch node := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.CodeSpan, *ast.HTMLBlock, *ast.RawHTML:
			if entering {
				if needTextScan {
					flushTextBuf()
				}
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		case *ast.Image:
			// Explicitly ignore ast.Image from link extraction and marker/hashtag scans.
			if entering {
				if needTextScan {
					flushTextBuf()
				}
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		case *ast.Heading, *ast.Paragraph, *ast.TextBlock, *ast.ListItem:
			if entering {
				if needTextScan {
					flushTextBuf()
				}
				if node.Lines().Len() > 0 {
					currentLine = offsetToLine(lineStarts, node.Lines().At(0).Start, bodyLineOffset)
				}
				textBufLine = currentLine
			} else if needTextScan {
				flushTextBuf()
			}
		case *ast.Link:
			if entering {
				rawDest := strings.TrimSpace(string(node.Destination))
				target, frag := cleanLinkTarget(rawDest)
				linkLine := currentLine
				if off, ok := firstTextOffset(node); ok {
					linkLine = offsetToLine(lineStarts, off, bodyLineOffset)
				}
				info.Links = append(info.Links, RawLink{
					RawTarget:  rawDest,
					Target:     target,
					Fragment:   frag,
					Text:       extractNodePlainText(node, src),
					IsWikilink: false,
					Line:       linkLine,
				})
				if needTextScan {
					flushTextBuf()
				}
			} else if needTextScan {
				flushTextBuf()
			}
		case *WikilinkNode:
			if entering {
				if needTextScan {
					flushTextBuf()
				}
				target, frag := cleanLinkTarget(node.Target)
				info.Links = append(info.Links, RawLink{
					RawTarget:  node.Target,
					Target:     target,
					Fragment:   frag,
					Text:       node.Label,
					IsWikilink: true,
					Line:       offsetToLine(lineStarts, node.StartOffset, bodyLineOffset),
				})
				return ast.WalkSkipChildren, nil
			}
		case *ast.Text:
			if entering && needTextScan {
				seg := node.Segment
				if textBuf.Len() == 0 {
					textBufLine = offsetToLine(lineStarts, seg.Start, bodyLineOffset)
				}
				textBuf.Write(seg.Value(src))
				if node.SoftLineBreak() || node.HardLineBreak() {
					flushTextBuf()
					currentLine = offsetToLine(lineStarts, seg.Stop, bodyLineOffset) + 1
					textBufLine = currentLine
				}
			}
		case *ast.String:
			if entering && needTextScan {
				textBuf.Write(node.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	if needTextScan {
		flushTextBuf()
	}

	return info
}

func cleanLinkTarget(raw string) (target, fragment string) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") && len(s) >= 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if idx := strings.IndexByte(s, '#'); idx != -1 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

func countListItemsInSubtree(n ast.Node) int {
	count := 0
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if _, ok := cur.(*ast.ListItem); ok {
				count++
			}
		}
		return ast.WalkContinue, nil
	})
	return count
}

func extractNodePlainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := cur.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(t.Value)
		case *WikilinkNode:
			b.WriteString(t.Label)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

func firstTextOffset(n ast.Node) (int, bool) {
	var found int
	var ok bool
	_ = ast.Walk(n, func(cur ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || ok {
			return ast.WalkContinue, nil
		}
		if t, isText := cur.(*ast.Text); isText {
			found = t.Segment.Start
			ok = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found, ok
}

func computeLineStarts(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func offsetToLine(lineStarts []int, offset, baseLine int) int {
	idx := sort.Search(len(lineStarts), func(i int) bool {
		return lineStarts[i] > offset
	}) - 1
	if idx < 0 {
		idx = 0
	}
	return baseLine + idx
}

// CountProseWords counts whitespace-delimited words in body after stripping any
// heading section listed in excludeSections (from the matched heading line until
// the next heading of equal or higher level, or EOF). Fenced code blocks are respected.
func CountProseWords(body string, excludeSections []string) int {
	if len(excludeSections) == 0 {
		return countFields(body)
	}
	exclSet := make(map[string]bool, len(excludeSections))
	for _, s := range excludeSections {
		if t := strings.TrimSpace(s); t != "" {
			exclSet[t] = true
		}
	}

	var fenceChar byte
	var fenceLen int
	skipLevel := 0
	words := 0

	rem := body
	for {
		rawLine, after, hasNL := strings.Cut(rem, "\n")
		line := strings.TrimRight(rawLine, "\r")
		if ch, n, isFence := parseCodeFence(line); isFence {
			if fenceLen == 0 {
				fenceChar = ch
				fenceLen = n
			} else if ch == fenceChar && n >= fenceLen && isClosingFence(line, ch, n) {
				fenceChar = 0
				fenceLen = 0
			}
			if skipLevel == 0 {
				words += countFields(line)
			}
		} else {
			if fenceLen == 0 {
				if level, normalized, isHeading := parseATXHeading(line); isHeading {
					if skipLevel > 0 && level <= skipLevel {
						skipLevel = 0
					}
					if skipLevel == 0 && exclSet[normalized] {
						skipLevel = level
						if !hasNL {
							break
						}
						rem = after
						continue
					}
				}
			}
			if skipLevel == 0 {
				words += countFields(line)
			}
		}
		if !hasNL {
			break
		}
		rem = after
	}
	return words
}

// countFields counts whitespace-separated tokens identically to len(strings.Fields(s))
// without allocating a slice of strings.
func countFields(s string) int {
	n := 0
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x80 {
			isSpace := c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
			if isSpace {
				inWord = false
			} else if !inWord {
				inWord = true
				n++
			}
			continue
		}
		// Fallback to stdlib for non-ASCII whitespace.
		return len(strings.Fields(s))
	}
	return n
}

func parseCodeFence(line string) (byte, int, bool) {
	// CommonMark allows 0..3 leading spaces before a code fence.
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, false
	}
	ch := line[i]
	start := i
	for i < len(line) && line[i] == ch {
		i++
	}
	n := i - start
	if n < 3 {
		return 0, 0, false
	}
	// Backtick info strings cannot contain backticks.
	if ch == '`' && bytes.IndexByte([]byte(line[i:]), '`') != -1 {
		return 0, 0, false
	}
	return ch, n, true
}

func isClosingFence(line string, ch byte, _ int) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	for i < len(line) && line[i] == ch {
		i++
	}
	return strings.TrimSpace(line[i:]) == ""
}

func parseATXHeading(line string) (int, string, bool) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	start := i
	for i < len(line) && line[i] == '#' {
		i++
	}
	level := i - start
	if level < 1 || level > 6 {
		return 0, "", false
	}
	if i < len(line) && line[i] != ' ' && line[i] != '\t' {
		return 0, "", false
	}
	rest := strings.TrimSpace(line[i:])
	// Trim optional closing sequence of '#' preceded by space.
	trimmedRight := strings.TrimRight(rest, "#")
	if len(trimmedRight) < len(rest) && (trimmedRight == "" || strings.HasSuffix(trimmedRight, " ") || strings.HasSuffix(trimmedRight, "\t")) {
		rest = strings.TrimSpace(trimmedRight)
	}
	return level, strings.Repeat("#", level) + " " + rest, true
}
