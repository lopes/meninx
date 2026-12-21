package site

import (
	"bytes"
	"fmt"
	"html/template"

	"github.com/lopes/meninx/internal/config"
)

// Minimal Phase 2 HTML renderer (replaced by embedded web/site_templates/*.html in Phase 3).
var phase2PageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}">
<head>
  <meta charset="utf-8">
  <title>{{.Title}}</title>
  {{- if .Canonical}}
  <link rel="canonical" href="{{.Canonical}}">
  {{- end}}
  <script src="{{.ThemeInitURL}}" data-storage-key="meninx-site-theme"></script>
  {{- range .Stylesheets}}
  <link rel="stylesheet" href="{{.}}">
  {{- end}}
  {{- if .HasMath}}
  <link rel="stylesheet" href="{{.KaTeXCSSURL}}">
  {{- end}}
</head>
<body>
  <main class="site-main">{{.Body}}</main>
  {{- if .HasMath}}
  <script defer src="{{.KaTeXJSURL}}"></script>
  <script defer src="{{.KaTeXAutoURL}}"></script>
  {{- end}}
  {{- if .HasMermaid}}
  <script defer src="{{.MermaidJSURL}}"></script>
  {{- end}}
  <script defer src="{{.SiteJSURL}}"></script>
</body>
</html>
`))

type phase2PageData struct {
	Lang         string
	Title        string
	Canonical    string
	Stylesheets  []string
	ThemeInitURL string
	SiteJSURL    string
	HasMath      bool
	HasMermaid   bool
	KaTeXCSSURL  string
	KaTeXJSURL   string
	KaTeXAutoURL string
	MermaidJSURL string
	Body         template.HTML
}

func renderAllHTML(_ *config.Config, plan *sitePlan, addFile func(relOut string, data []byte) error) error {
	emit := func(outFile, title, canonical string, hasMath, hasMermaid bool, body template.HTML) error {
		var buf bytes.Buffer
		err := phase2PageTmpl.Execute(&buf, phase2PageData{
			Lang:         plan.Language,
			Title:        title,
			Canonical:    canonical,
			Stylesheets:  plan.Assets.StylesheetURLs,
			ThemeInitURL: plan.Assets.ThemeInitURL,
			SiteJSURL:    plan.Assets.SiteJSURL,
			HasMath:      hasMath,
			HasMermaid:   hasMermaid,
			KaTeXCSSURL:  plan.Assets.KaTeXCSSURL,
			KaTeXJSURL:   plan.Assets.KaTeXJSURL,
			KaTeXAutoURL: plan.Assets.KaTeXAutoURL,
			MermaidJSURL: plan.Assets.MermaidJSURL,
			Body:         body,
		})
		if err != nil {
			return fmt.Errorf("render %s: %w", outFile, err)
		}
		return addFile(outFile, buf.Bytes())
	}

	// Home & paginated feed pages.
	for _, chunk := range paginatePosts("/", plan.Posts, plan.PageSize) {
		var b bytes.Buffer
		for _, p := range chunk.Posts {
			fmt.Fprintf(&b, `<article><a href="%s">%s</a></article>`, template.HTMLEscapeString(p.URL), template.HTMLEscapeString(p.Doc.Title))
		}
		if chunk.PrevURL != "" {
			fmt.Fprintf(&b, `<a rel="prev" href="%s">Prev</a>`, template.HTMLEscapeString(chunk.PrevURL))
		}
		if chunk.NextURL != "" {
			fmt.Fprintf(&b, `<a rel="next" href="%s">Next</a>`, template.HTMLEscapeString(chunk.NextURL))
		}
		if err := emit(chunk.OutFile, plan.Title, joinBaseURL(plan.BaseURL, chunk.URL), false, false, template.HTML(b.String())); err != nil {
			return err
		}
	}

	// Tag archives & pagination.
	for _, tag := range plan.Tags {
		for _, chunk := range paginatePosts(tag.URL, tag.Posts, plan.PageSize) {
			var b bytes.Buffer
			for _, p := range chunk.Posts {
				fmt.Fprintf(&b, `<article><a href="%s">%s</a></article>`, template.HTMLEscapeString(p.URL), template.HTMLEscapeString(p.Doc.Title))
			}
			if err := emit(chunk.OutFile, tag.Label+" | "+plan.Title, joinBaseURL(plan.BaseURL, chunk.URL), false, false, template.HTML(b.String())); err != nil {
				return err
			}
		}
	}

	// Feed posts.
	for _, p := range plan.Posts {
		var nav bytes.Buffer
		if p.Prev != nil {
			fmt.Fprintf(&nav, `<a class="post-nav-prev" href="%s">%s</a>`, template.HTMLEscapeString(p.Prev.URL), template.HTMLEscapeString(p.Prev.Doc.Title))
		}
		if p.Next != nil {
			fmt.Fprintf(&nav, `<a class="post-nav-next" href="%s">%s</a>`, template.HTMLEscapeString(p.Next.URL), template.HTMLEscapeString(p.Next.Doc.Title))
		}
		body := template.HTML(p.Rendered.HTML + nav.String())
		if err := emit(p.OutFile, p.Doc.Title+" | "+plan.Title, joinBaseURL(plan.BaseURL, p.URL), p.Rendered.HasMath, p.Rendered.HasMermaid, body); err != nil {
			return err
		}
	}

	// Standalone pages.
	for _, pg := range plan.Pages {
		if err := emit(pg.OutFile, pg.Doc.Title+" | "+plan.Title, joinBaseURL(plan.BaseURL, pg.URL), pg.Rendered.HasMath, pg.Rendered.HasMermaid, template.HTML(pg.Rendered.HTML)); err != nil {
			return err
		}
	}

	// 404 page.
	return emit("404.html", "404 | "+plan.Title, "", false, false, template.HTML(`<div class="not-found">404</div>`))
}
