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

func TestUnicodeGitHubHeadingIDs(t *testing.T) {
	md := `## Notas e Certificações

## Appendix A: Architecture Overview

## Hi, I'm Example Author

## snake_case_heading

## Duplicate Title

### Duplicate Title

## Duplicate Title

## !!!
`
	res, err := Render(md, Options{})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	wantIDs := []string{
		"notas-e-certificações",
		"appendix-a-architecture-overview",
		"hi-im-example-author",
		"snake_case_heading",
		"duplicate-title",
		"duplicate-title-1",
		"duplicate-title-2",
		"heading",
	}
	if len(res.TOC) != len(wantIDs) {
		t.Fatalf("len(TOC) = %d, want %d (%+v)", len(res.TOC), len(wantIDs), res.TOC)
	}
	for i, want := range wantIDs {
		if res.TOC[i].ID != want {
			t.Errorf("TOC[%d].ID = %q, want %q", i, res.TOC[i].ID, want)
		}
		if !strings.Contains(res.HTML, `id="`+want+`"`) {
			t.Errorf("HTML missing heading id=%q:\n%s", want, res.HTML)
		}
	}
	// Typographer apostrophe in heading text must be unescaped for clean template rendering.
	if res.TOC[2].Text != "Hi, I’m Example Author" {
		t.Errorf("TOC[2].Text = %q, want %q", res.TOC[2].Text, "Hi, I’m Example Author")
	}
}

func TestAlertCustomTitlesWithTypographerAndNestedBlocks(t *testing.T) {
	t.Run("apostrophes quotes and dashes in custom titles", func(t *testing.T) {
		md := "> [!NOTE] Don't Panic -- It's \"Fine\"\n> Body paragraph.\n"
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		wantHeader := `<div class="callout-header">Don’t Panic – It’s “Fine”</div>`
		if !strings.Contains(res.HTML, `class="callout callout-note"`) || !strings.Contains(res.HTML, wantHeader) {
			t.Fatalf("expected callout header %q, got:\n%s", wantHeader, res.HTML)
		}
		if !strings.Contains(res.HTML, "<p>Body paragraph.</p>") {
			t.Fatalf("expected body preserved, got:\n%s", res.HTML)
		}
	})

	t.Run("title ending with ellipsis or dash preserves line-1 boundary", func(t *testing.T) {
		cases := []struct {
			name       string
			md         string
			wantHeader string
			wantBody   string
		}{
			{
				name:       "trailing ellipsis LF",
				md:         "> [!TIP] Wait...\n> Body line two.\n",
				wantHeader: `<div class="callout-header">Wait…</div>`,
				wantBody:   "<p>Body line two.</p>",
			},
			{
				name:       "trailing ellipsis CRLF",
				md:         "> [!TIP] Wait...\r\n> Body line two.\r\n",
				wantHeader: `<div class="callout-header">Wait…</div>`,
				wantBody:   "<p>Body line two.</p>",
			},
			{
				name:       "trailing en-dash before quoted body",
				md:         "> [!WARNING] Caution --\n> \"Quoted\" body.\n",
				wantHeader: `<div class="callout-header">Caution –</div>`,
				wantBody:   "&ldquo;Quoted&rdquo; body.",
			},
			{
				name:       "trailing em-dash at EOF single line",
				md:         "> [!IMPORTANT] Hold ---",
				wantHeader: `<div class="callout-header">Hold —</div>`,
				wantBody:   "",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := Render(tc.md, Options{})
				if err != nil {
					t.Fatalf("Render failed: %v", err)
				}
				if !strings.Contains(res.HTML, tc.wantHeader) {
					t.Fatalf("expected header %q, got:\n%s", tc.wantHeader, res.HTML)
				}
				if tc.wantBody != "" && !strings.Contains(res.HTML, tc.wantBody) {
					t.Fatalf("expected body %q, got:\n%s", tc.wantBody, res.HTML)
				}
				if strings.Contains(res.HTML, "&amp;hellip;") || strings.Contains(res.HTML, "&amp;ndash;") || strings.Contains(res.HTML, "&amp;mdash;") {
					t.Fatalf("HTML entity was double-escaped:\n%s", res.HTML)
				}
			})
		}
	})

	t.Run("inline emphasis on alert line 1 stays plain blockquote", func(t *testing.T) {
		res, err := Render("> [!NOTE] **Bold Title**\n> Body.\n", Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if strings.Contains(res.HTML, `class="callout`) {
			t.Fatalf("formatted inline title should not parse as callout, got:\n%s", res.HTML)
		}
	})

	t.Run("nested fenced code and mermaid blocks inside alerts", func(t *testing.T) {
		md := "> [!TIP] Example Code & Diagram\n>\n> ```go\n> fmt.Println(\"ok\")\n> ```\n>\n> ```mermaid\n> flowchart LR\n>   A --> B\n> ```\n"
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !strings.Contains(res.HTML, `class="callout callout-tip"`) ||
			!strings.Contains(res.HTML, `<div class="callout-header">Example Code &amp; Diagram</div>`) ||
			!strings.Contains(res.HTML, `class="highlight"`) ||
			!strings.Contains(res.HTML, `<pre class="mermaid">`) {
			t.Fatalf("expected nested code and mermaid inside callout, got:\n%s", res.HTML)
		}
		if !res.HasMermaid {
			t.Fatalf("expected HasMermaid=true for mermaid nested inside alert")
		}
		if res.HasMath {
			t.Fatalf("expected HasMath=false")
		}
	})
}

func TestConditionalMathAndMermaidFlags(t *testing.T) {
	cases := []struct {
		name        string
		md          string
		wantMath    bool
		wantMermaid bool
	}{
		{
			name:        "plain markdown with currency",
			md:          "Costs $50/month or $100/year.\n\n```go\nvar x = 1\n```\n",
			wantMath:    false,
			wantMermaid: false,
		},
		{
			name:        "math delimiters inside code stay false",
			md:          "Inline `\\(a+b\\)` and:\n\n```\n$$x^2$$\n```\n",
			wantMath:    false,
			wantMermaid: false,
		},
		{
			name:        "inline math sets HasMath",
			md:          "Equation \\(a + b = c\\).\n",
			wantMath:    true,
			wantMermaid: false,
		},
		{
			name:        "block math sets HasMath",
			md:          "$$\n\\sum_{i=1}^n i\n$$\n",
			wantMath:    true,
			wantMermaid: false,
		},
		{
			name:        "mermaid block sets HasMermaid",
			md:          "```mermaid\ngraph TD\n  A --> B\n```\n",
			wantMath:    false,
			wantMermaid: true,
		},
		{
			name:        "both math and mermaid",
			md:          "\\[x=1\\]\n\n```mermaid\ngraph LR\n  A --> B\n```\n",
			wantMath:    true,
			wantMermaid: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Render(tc.md, Options{})
			if err != nil {
				t.Fatalf("Render failed: %v", err)
			}
			if res.HasMath != tc.wantMath || res.HasMermaid != tc.wantMermaid {
				t.Fatalf("got (HasMath=%v, HasMermaid=%v), want (%v, %v)",
					res.HasMath, res.HasMermaid, tc.wantMath, tc.wantMermaid)
			}
		})
	}
}

func TestConsecutiveAndIndentedMathBlocks(t *testing.T) {
	t.Run("consecutive multi-line $$ blocks with 4-space indented equations", func(t *testing.T) {
		md := `Intro paragraph.

$$
    a = b * 8 + c
$$
$$
    c = a \mod 8
$$
$$
    b = \frac{a - c}{8}
$$

Trailing paragraph.

` + "```text\nalpha=1\nbeta=2\n```" + `

Closing line.
`
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !res.HasMath {
			t.Fatalf("expected HasMath=true")
		}
		if got := strings.Count(res.HTML, `<div class="math math-display">`); got != 3 {
			t.Fatalf("expected 3 display math blocks, got %d:\n%s", got, res.HTML)
		}
		for _, want := range []string{
			`<div class="math math-display">$$` + "\n    a = b * 8 + c\n$$</div>",
			`<div class="math math-display">$$` + "\n    c = a \\mod 8\n$$</div>",
			`<div class="math math-display">$$` + "\n    b = \\frac{a - c}{8}\n$$</div>",
			`<p>Trailing paragraph.</p>`,
			`class="language-text" data-lang="text"`,
			`<p>Closing line.</p>`,
		} {
			if !strings.Contains(res.HTML, want) {
				t.Errorf("HTML missing %q:\n%s", want, res.HTML)
			}
		}
		if strings.Contains(res.HTML, "<pre><code>") {
			t.Errorf("indented math lines must not fall through to <pre><code>:\n%s", res.HTML)
		}
	})

	t.Run("consecutive single-line math blocks without blank lines", func(t *testing.T) {
		md := "$$x = 1$$\n$$y = 2$$\n\\[z = 3\\]\nAfter.\n"
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if got := strings.Count(res.HTML, `<div class="math math-display">`); got != 3 {
			t.Fatalf("expected 3 single-line math blocks, got %d:\n%s", got, res.HTML)
		}
		for _, want := range []string{
			`<div class="math math-display">$$x = 1$$</div>`,
			`<div class="math math-display">$$y = 2$$</div>`,
			`<div class="math math-display">\[z = 3\]</div>`,
			`<p>After.</p>`,
		} {
			if !strings.Contains(res.HTML, want) {
				t.Errorf("HTML missing %q:\n%s", want, res.HTML)
			}
		}
	})

	t.Run("4-space indented $$ outside math block stays an indented code block", func(t *testing.T) {
		md := "Example:\n\n    $$\n    x = 1\n    $$\n"
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if res.HasMath {
			t.Fatalf("indented code block must not trigger HasMath:\n%s", res.HTML)
		}
		if !strings.Contains(res.HTML, "<pre><code>") {
			t.Fatalf("expected indented code block, got:\n%s", res.HTML)
		}
	})

	t.Run("math block inside blockquote followed by text", func(t *testing.T) {
		md := "> $$\n>     x = 1\n> $$\n>\n> Quoted follow-up.\n"
		res, err := Render(md, Options{})
		if err != nil {
			t.Fatalf("Render failed: %v", err)
		}
		if !strings.Contains(res.HTML, `<div class="math math-display">$$`+"\n    x = 1\n$$</div>") ||
			!strings.Contains(res.HTML, `<p>Quoted follow-up.</p>`) {
			t.Fatalf("unexpected blockquote math HTML:\n%s", res.HTML)
		}
	})
}
