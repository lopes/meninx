package site

import (
	"bytes"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"sync"

	"github.com/lopes/meninx/internal/config"
	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/render"
	"github.com/lopes/meninx/web"
)

type siteTemplates struct {
	listing *template.Template
	single  *template.Template
	notFnd  *template.Template
}

var (
	tmplOnce sync.Once
	tmpls    siteTemplates
	tmplErr  error
)

func loadSiteTemplates() (siteTemplates, error) {
	tmplOnce.Do(func() {
		tmpls.listing, tmplErr = template.ParseFS(web.FS, "site_templates/base.html", "site_templates/listing.html")
		if tmplErr != nil {
			tmplErr = fmt.Errorf("parse site listing template: %w", tmplErr)
			return
		}
		tmpls.single, tmplErr = template.ParseFS(web.FS, "site_templates/base.html", "site_templates/single.html")
		if tmplErr != nil {
			tmplErr = fmt.Errorf("parse site single template: %w", tmplErr)
			return
		}
		tmpls.notFnd, tmplErr = template.ParseFS(web.FS, "site_templates/base.html", "site_templates/404.html")
		if tmplErr != nil {
			tmplErr = fmt.Errorf("parse site 404 template: %w", tmplErr)
			return
		}
	})
	return tmpls, tmplErr
}

type navItem struct {
	Label string
	URL   string
	Slug  string
}

type baseTemplateData struct {
	Lang             string
	SiteTitle        string
	PageTitle        string
	Description      string
	Author           string
	CanonicalURL     string
	RSSURL           string
	Favicon          string
	Logo             string
	Footer           string
	OGTitle          string
	OGType           string
	OGImage          string
	PublishedISO     string
	IsHome           bool
	Is404            bool
	CurrentURL       string
	NavPages         []navItem
	NavLinks         []navItem
	Stylesheets      []string
	ThemeInitURL     string
	SiteJSURL        string
	HasMath          bool
	HasMermaid       bool
	KaTeXCSSURL      string
	KaTeXJSURL       string
	KaTeXAutoURL     string
	MermaidJSURL     string
	CFBeaconToken    string
	CFBeaconEndpoint string
}

type cardView struct {
	Title       string
	URL         string
	Date        string
	DateISO     string
	Description string
	ThumbURL    string
	Tags        []builtTagRef
}

type pageLinkView struct {
	Num    int
	URL    string
	Active bool
}

type tagSidebarView struct {
	Label string
	Slug  string
	URL   string
	Count int
}

type listingTemplateData struct {
	baseTemplateData
	FeedTitle     string
	FeedMeta      string
	Posts         []cardView
	TotalPosts    int
	TotalPages    int
	PrevURL       string
	NextURL       string
	PageLinks     []pageLinkView
	AllTags       []tagSidebarView
	ActiveTagSlug string
}

type tocNode struct {
	ID       string
	Text     string
	Children []tocNode
}

type postNavLink struct {
	Title string
	URL   string
}

type singleTemplateData struct {
	baseTemplateData
	IsPost        bool
	Title         string
	ArticleDesc   string
	Date          string
	DateISO       string
	WordCount     string
	ArticleAuthor string
	HeroURL       string
	Tags          []builtTagRef
	TOC           []tocNode
	BodyHTML      template.HTML
	Prev          *postNavLink
	Next          *postNavLink
}

type notFoundTemplateData struct {
	baseTemplateData
}

func renderAllHTML(cfg *config.Config, plan *sitePlan, addFile func(relOut string, data []byte) error) error {
	t, err := loadSiteTemplates()
	if err != nil {
		return err
	}

	var navPages []navItem
	for _, pg := range plan.Pages {
		if pg.Nav != "" {
			navPages = append(navPages, navItem{Label: pg.Nav, URL: pg.URL})
		}
	}
	var navLinks []navItem
	if cfg != nil && cfg.Build != nil {
		for _, l := range cfg.Build.Links {
			navLinks = append(navLinks, navItem{
				Label: l.Label,
				URL:   l.URL,
				Slug:  normalizeTagSlug(l.Label),
			})
		}
	}

	allTags := make([]tagSidebarView, 0, len(plan.Tags))
	for _, tag := range plan.Tags {
		allTags = append(allTags, tagSidebarView{
			Label: tag.Label,
			Slug:  tag.Slug,
			URL:   tag.URL,
			Count: len(tag.Posts),
		})
	}

	siteOGImage := resolveOGImageURL(plan.BaseURL, "/", "", plan.Image)
	rssURL := joinBaseURL(plan.BaseURL, "/index.xml")

	newBase := func(lang, pageTitle, ogTitle, ogType, desc, currentURL, canonicalURL, ogImage, publishedISO string, isHome, is404, hasMath, hasMermaid bool) baseTemplateData {
		if lang == "" {
			lang = plan.Language
		}
		var cfBeacon, cfEndpoint string
		if !is404 {
			cfBeacon = plan.CFBeaconToken
			cfEndpoint = plan.CFBeaconEndpoint
		}
		return baseTemplateData{
			Lang:             lang,
			SiteTitle:        plan.Title,
			PageTitle:        pageTitle,
			Description:      desc,
			Author:           plan.Author,
			CanonicalURL:     canonicalURL,
			RSSURL:           rssURL,
			Favicon:          plan.Favicon,
			Logo:             plan.Logo,
			Footer:           plan.Footer,
			OGTitle:          ogTitle,
			OGType:           ogType,
			OGImage:          ogImage,
			PublishedISO:     publishedISO,
			IsHome:           isHome,
			Is404:            is404,
			CurrentURL:       currentURL,
			NavPages:         navPages,
			NavLinks:         navLinks,
			Stylesheets:      plan.Assets.StylesheetURLs,
			ThemeInitURL:     plan.Assets.ThemeInitURL,
			SiteJSURL:        plan.Assets.SiteJSURL,
			HasMath:          hasMath,
			HasMermaid:       hasMermaid,
			KaTeXCSSURL:      plan.Assets.KaTeXCSSURL,
			KaTeXJSURL:       plan.Assets.KaTeXJSURL,
			KaTeXAutoURL:     plan.Assets.KaTeXAutoURL,
			MermaidJSURL:     plan.Assets.MermaidJSURL,
			CFBeaconToken:    cfBeacon,
			CFBeaconEndpoint: cfEndpoint,
		}
	}

	execTmpl := func(tmpl *template.Template, outFile string, data any) error {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
			return fmt.Errorf("execute template for %s: %w", outFile, err)
		}
		return addFile(outFile, buf.Bytes())
	}

	// 1. Homepage & paginated feed pages.
	homeChunks := paginatePosts("/", plan.Posts, plan.PageSize)
	for _, chunk := range homeChunks {
		pageTitle := plan.Title
		feedTitle := plan.Description
		if feedTitle == "" {
			feedTitle = plan.Title
		}
		if chunk.PageNum > 1 {
			pageTitle = fmt.Sprintf("Page %d — %s", chunk.PageNum, plan.Title)
			feedTitle = "" // Hide homepage intro header on /page/2+.
		}
		data := listingTemplateData{
			baseTemplateData: newBase(
				plan.Language,
				pageTitle,
				pageTitle,
				"website",
				plan.Description,
				chunk.URL,
				joinBaseURL(plan.BaseURL, chunk.URL),
				siteOGImage,
				"",
				true,
				false,
				false,
				false,
			),
			FeedTitle:  feedTitle,
			Posts:      toCardViews(chunk.Posts),
			TotalPosts: len(plan.Posts),
			TotalPages: chunk.TotalPages,
			PrevURL:    chunk.PrevURL,
			NextURL:    chunk.NextURL,
			PageLinks:  buildPageLinks(homeChunks, chunk.PageNum),
			AllTags:    allTags,
		}
		if err := execTmpl(t.listing, chunk.OutFile, data); err != nil {
			return err
		}
	}

	// 2. Tag archives & pagination.
	for _, tag := range plan.Tags {
		tagChunks := paginatePosts(tag.URL, tag.Posts, plan.PageSize)
		postWord := "posts"
		if len(tag.Posts) == 1 {
			postWord = "post"
		}
		for _, chunk := range tagChunks {
			pageTitle := fmt.Sprintf("#%s — %s", tag.Label, plan.Title)
			if chunk.PageNum > 1 {
				pageTitle = fmt.Sprintf("#%s (Page %d) — %s", tag.Label, chunk.PageNum, plan.Title)
			}
			desc := fmt.Sprintf("%d %s tagged %s on %s.", len(tag.Posts), postWord, tag.Label, plan.Title)
			data := listingTemplateData{
				baseTemplateData: newBase(
					plan.Language,
					pageTitle,
					pageTitle,
					"website",
					desc,
					chunk.URL,
					joinBaseURL(plan.BaseURL, chunk.URL),
					siteOGImage,
					"",
					false,
					false,
					false,
					false,
				),
				FeedTitle:     "#" + tag.Label,
				FeedMeta:      fmt.Sprintf("%d %s", len(tag.Posts), postWord),
				Posts:         toCardViews(chunk.Posts),
				TotalPosts:    len(plan.Posts),
				TotalPages:    chunk.TotalPages,
				PrevURL:       chunk.PrevURL,
				NextURL:       chunk.NextURL,
				PageLinks:     buildPageLinks(tagChunks, chunk.PageNum),
				AllTags:       allTags,
				ActiveTagSlug: tag.Slug,
			}
			if err := execTmpl(t.listing, chunk.OutFile, data); err != nil {
				return err
			}
		}
	}

	// 3. Feed posts.
	for _, p := range plan.Posts {
		lang := docLanguage(p.Doc, plan.Language)
		desc := p.Doc.Description
		if desc == "" {
			desc = plan.Description
		}
		var publishedISO, displayDate string
		if p.HasDate {
			publishedISO = p.ParsedDate.UTC().Format("2006-01-02")
			displayDate = p.LastMod
		}
		var toc []tocNode
		if !p.Doc.HideTOC {
			toc = buildSiteTOCTree(p.Rendered.TOC)
		}
		var prevLink, nextLink *postNavLink
		if p.Prev != nil {
			prevLink = &postNavLink{Title: p.Prev.Doc.Title, URL: p.Prev.URL}
		}
		if p.Next != nil {
			nextLink = &postNavLink{Title: p.Next.Doc.Title, URL: p.Next.URL}
		}

		data := singleTemplateData{
			baseTemplateData: newBase(
				lang,
				fmt.Sprintf("%s — %s", p.Doc.Title, plan.Title),
				p.Doc.Title,
				"article",
				desc,
				p.URL,
				joinBaseURL(plan.BaseURL, p.URL),
				p.OGImage,
				publishedISO,
				false,
				false,
				p.Rendered.HasMath,
				p.Rendered.HasMermaid,
			),
			IsPost:        true,
			Title:         p.Doc.Title,
			ArticleDesc:   p.Doc.Description,
			Date:          displayDate,
			DateISO:       publishedISO,
			WordCount:     formatWordCount(p.Doc.WordCount),
			ArticleAuthor: plan.Author,
			HeroURL:       p.ThumbURL,
			Tags:          p.Tags,
			TOC:           toc,
			BodyHTML:      template.HTML(p.Rendered.HTML),
			Prev:          prevLink,
			Next:          nextLink,
		}
		if err := execTmpl(t.single, p.OutFile, data); err != nil {
			return err
		}
	}

	// 4. Standalone pages (omit .article-meta, .article-hero, and .post-nav).
	for _, pg := range plan.Pages {
		lang := docLanguage(pg.Doc, plan.Language)
		desc := pg.Doc.Description
		if desc == "" {
			desc = plan.Description
		}
		var toc []tocNode
		if !pg.Doc.HideTOC {
			toc = buildSiteTOCTree(pg.Rendered.TOC)
		}
		data := singleTemplateData{
			baseTemplateData: newBase(
				lang,
				fmt.Sprintf("%s — %s", pg.Doc.Title, plan.Title),
				pg.Doc.Title,
				"website",
				desc,
				pg.URL,
				joinBaseURL(plan.BaseURL, pg.URL),
				pg.OGImage,
				"",
				false,
				false,
				pg.Rendered.HasMath,
				pg.Rendered.HasMermaid,
			),
			IsPost:      false,
			Title:       pg.Doc.Title,
			ArticleDesc: pg.Doc.Description,
			TOC:         toc,
			BodyHTML:    template.HTML(pg.Rendered.HTML),
		}
		if err := execTmpl(t.single, pg.OutFile, data); err != nil {
			return err
		}
	}

	// 5. 404 page.
	return execTmpl(t.notFnd, "404.html", notFoundTemplateData{
		baseTemplateData: newBase(
			plan.Language,
			"404 — "+plan.Title,
			"404",
			"website",
			"",
			"/404.html",
			"",
			"",
			"",
			false,
			true,
			false,
			false,
		),
	})
}

func toCardViews(posts []*builtPost) []cardView {
	out := make([]cardView, 0, len(posts))
	for _, p := range posts {
		out = append(out, cardView{
			Title:       p.Doc.Title,
			URL:         p.URL,
			Date:        p.LastMod,
			DateISO:     p.LastMod,
			Description: p.Doc.Description,
			ThumbURL:    p.ThumbURL,
			Tags:        p.Tags,
		})
	}
	return out
}

func buildPageLinks(chunks []paginationChunk, current int) []pageLinkView {
	out := make([]pageLinkView, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, pageLinkView{
			Num:    c.PageNum,
			URL:    c.URL,
			Active: c.PageNum == current,
		})
	}
	return out
}

// buildSiteTOCTree constructs a nested H2 -> H3 TOC tree for site articles.
// Documents with zero H2-H3 headings return nil (triggering .no-toc).
func buildSiteTOCTree(items []render.TOCItem) []tocNode {
	var nodes []tocNode
	for _, it := range items {
		if it.Level < 2 || it.Level > 3 || it.ID == "" {
			continue
		}
		if it.Level == 2 || len(nodes) == 0 {
			nodes = append(nodes, tocNode{
				ID:   it.ID,
				Text: it.Text,
			})
		} else {
			last := &nodes[len(nodes)-1]
			last.Children = append(last.Children, tocNode{
				ID:   it.ID,
				Text: it.Text,
			})
		}
	}
	return nodes
}

func docLanguage(doc *cortex.Document, fallback string) string {
	if doc != nil && doc.Frontmatter != nil {
		for _, key := range []string{"lang", "language"} {
			if raw, ok := doc.Frontmatter[key]; ok {
				if s, ok := cortex.CoerceScalar(raw); ok && !strings.ContainsAny(s, "\r\n\x00") {
					return s
				}
			}
		}
	}
	return fallback
}

func formatWordCount(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
