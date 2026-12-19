package render

import (
	"strings"
	"testing"
)

func TestRenderGFMChromaMermaidAlertsMathAndUnsafeHTML(t *testing.T) {
	md := `# Main Title

## Section One

| Key | Val |
| --- | --- |
| A   | B<br>C |

> [!NOTE]
> Synthetic alert body with **bold**.

> [!WARNING]
> Be careful with $50/month and $100/year currency.

Inline math \(x_1 + y_2 = z\) and display math:

$$
\sum_{i=1}^{n} x_i^2
$$

And bracket display math: \[a_1 + b_2\]

` + "```go\npackage main\nfunc main() {}\n```" + `

` + "```mermaid\nflowchart LR\n  A --> B\n```" + `

Link to [Target](/notes/sample.md#sec) and wikilink [[sample|Sample Alias]] and image ![Chart](chart.webp).
`

	t.Run("safe mode strips raw HTML, emits Chroma classes, Mermaid, Callouts, Math, TOC, rewritten links", func(t *testing.T) {
		res, err := Render(md, Options{
			AllowUnsafeHTML: false,
			ResolveLink: func(raw string, isWiki bool) (string, bool) {
				if isWiki && raw == "sample" {
					return "/doc/notes/sample", true
				}
				if raw == "/notes/sample.md#sec" {
					return "/doc/notes/sample#sec", true
				}
				return "", false
			},
			ResolveImage: func(raw string) (string, bool) {
				if raw == "chart.webp" {
					return "/assets/doc/posts/demo/chart.webp", true
				}
				return "", false
			},
		})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}

		// Safe mode: raw <br> must NOT appear verbatim.
		if strings.Contains(res.HTML, "B<br>C") {
			t.Fatalf("expected raw <br> to be blocked when AllowUnsafeHTML=false; got:\n%s", res.HTML)
		}

		// TOC extracted with deterministic Goldmark IDs.
		if len(res.TOC) != 2 || res.TOC[0].ID != "main-title" || res.TOC[1].ID != "section-one" {
			t.Fatalf("unexpected TOC: %+v", res.TOC)
		}

		// GitHub Alerts callouts.
		if !strings.Contains(res.HTML, `class="callout callout-note"`) || !strings.Contains(res.HTML, `class="callout callout-warning"`) {
			t.Fatalf("missing callout classes in HTML:\n%s", res.HTML)
		}

		// Single $ currency MUST NOT be wrapped in math tags.
		if !strings.Contains(res.HTML, "$50/month and $100/year") {
			t.Fatalf("currency text was unexpectedly modified:\n%s", res.HTML)
		}

		// KaTeX delimiters preserved intact without emphasis/backslash mangling.
		for _, want := range []string{
			`\(x_1 + y_2 = z\)`,
			`\sum_{i=1}^{n} x_i^2`,
			`\[a_1 + b_2\]`,
		} {
			if !strings.Contains(res.HTML, want) {
				t.Fatalf("expected math %q preserved intact in HTML:\n%s", want, res.HTML)
			}
		}

		// Chroma CSS classes (html.WithClasses(true)) wrapped in Hugo-compatible .highlight container.
		if !strings.Contains(res.HTML, `<div class="highlight">`) ||
			!strings.Contains(res.HTML, `class="chroma"`) ||
			!strings.Contains(res.HTML, `class="language-go" data-lang="go"`) {
			t.Fatalf("expected Hugo-compatible Chroma highlight output in HTML:\n%s", res.HTML)
		}

		// Mermaid preserved in <pre class="mermaid"> without Chroma mangling.
		if !strings.Contains(res.HTML, `<pre class="mermaid">`) || !strings.Contains(res.HTML, `A --&gt; B`) {
			t.Fatalf("expected Mermaid block preserved cleanly in HTML:\n%s", res.HTML)
		}

		// Rewritten internal link, wikilink, and local image.
		if !strings.Contains(res.HTML, `href="/doc/notes/sample#sec"`) {
			t.Fatalf("expected rewritten link href in HTML:\n%s", res.HTML)
		}
		if !strings.Contains(res.HTML, `<a href="/doc/notes/sample">Sample Alias</a>`) {
			t.Fatalf("expected rendered wikilink in HTML:\n%s", res.HTML)
		}
		if !strings.Contains(res.HTML, `src="/assets/doc/posts/demo/chart.webp"`) {
			t.Fatalf("expected rewritten image src in HTML:\n%s", res.HTML)
		}
	})

	t.Run("allow_unsafe_html permits <br> inside tables", func(t *testing.T) {
		res, err := Render("| A |\n| --- |\n| X<br>Y |\n", Options{AllowUnsafeHTML: true})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !strings.Contains(res.HTML, "X<br>Y") {
			t.Fatalf("expected <br> rendered when AllowUnsafeHTML=true; got:\n%s", res.HTML)
		}
	})

	t.Run("math delimiters inside code blocks and code spans are untouched", func(t *testing.T) {
		codeMD := "Inline `\\(not_math\\)` and `$$not_block$$`.\n\n```\n\\[code_block\\]\n```\n"
		res, err := Render(codeMD, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if strings.Contains(res.HTML, `class="math`) {
			t.Fatalf("code span/block must not trigger math passthrough:\n%s", res.HTML)
		}
	})

	t.Run("unknown language fence escapes language class safely", func(t *testing.T) {
		raw := "```not-a-real-lang\"><script>alert(1)</script>\nplain <tag>\n```\n"
		res, err := Render(raw, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if strings.Contains(res.HTML, "<script>") || strings.Contains(res.HTML, "plain <tag>") {
			t.Fatalf("untrusted code/lang was not HTML-escaped:\n%s", res.HTML)
		}
		if !strings.Contains(res.HTML, "plain &lt;tag&gt;") {
			t.Fatalf("expected escaped code body in HTML:\n%s", res.HTML)
		}
	})

	t.Run("callout supports custom alert titles", func(t *testing.T) {
		res, err := Render("> [!TIP] Custom Heading\n> Body copy.\n", Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !strings.Contains(res.HTML, `class="callout callout-tip"`) ||
			!strings.Contains(res.HTML, `<div class="callout-header">Custom Heading</div>`) {
			t.Fatalf("expected custom callout title, got:\n%s", res.HTML)
		}
	})

	t.Run("typographer applies smart punctuation outside code spans", func(t *testing.T) {
		res, err := Render("It's \"quoted\" -- `it's \"raw\" --`.\n", Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !strings.Contains(res.HTML, "&rsquo;") || !strings.Contains(res.HTML, "&ldquo;") || !strings.Contains(res.HTML, "&ndash;") {
			t.Fatalf("expected typographer entities in prose, got:\n%s", res.HTML)
		}
		if !strings.Contains(res.HTML, `<code>it&#39;s &#34;raw&#34; --</code>`) && !strings.Contains(res.HTML, `<code>it's &quot;raw&quot; --</code>`) {
			t.Fatalf("code span must remain raw ASCII punctuation, got:\n%s", res.HTML)
		}
	})
}
