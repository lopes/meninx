package site

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	AtomNS  string     `xml:"xmlns:atom,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title         string      `xml:"title"`
	Link          string      `xml:"link"`
	Description   string      `xml:"description"`
	Language      string      `xml:"language,omitempty"`
	LastBuildDate string      `xml:"lastBuildDate,omitempty"`
	AtomLink      rssAtomLink `xml:"atom:link"`
	Items         []rssItem   `xml:"item"`
}

type rssAtomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rssItem struct {
	Title       string  `xml:"title"`
	Link        string  `xml:"link"`
	PubDate     string  `xml:"pubDate,omitempty"`
	GUID        rssGUID `xml:"guid"`
	Description string  `xml:"description"`
}

type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod,omitempty"`
}

func renderRSS(plan *sitePlan) ([]byte, error) {
	var maxDate time.Time
	hasMaxDate := false

	items := make([]rssItem, 0, len(plan.Posts))
	for _, p := range plan.Posts {
		absURL := joinBaseURL(plan.BaseURL, p.URL)
		var pubDate string
		if p.HasDate {
			pubDate = p.ParsedDate.Format(time.RFC1123Z)
			if !hasMaxDate || p.ParsedDate.After(maxDate) {
				maxDate = p.ParsedDate
				hasMaxDate = true
			}
		}
		items = append(items, rssItem{
			Title:   p.Doc.Title,
			Link:    absURL,
			PubDate: pubDate,
			GUID: rssGUID{
				IsPermaLink: "true",
				Value:       absURL,
			},
			Description: p.Doc.Description,
		})
	}

	var lastBuildDate string
	if hasMaxDate {
		lastBuildDate = maxDate.Format(time.RFC1123Z)
	}

	feed := rssFeed{
		Version: "2.0",
		AtomNS:  "http://www.w3.org/2005/Atom",
		Channel: rssChannel{
			Title:         plan.Title,
			Link:          plan.BaseURL,
			Description:   plan.Description,
			Language:      plan.Language,
			LastBuildDate: lastBuildDate,
			AtomLink: rssAtomLink{
				Href: joinBaseURL(plan.BaseURL, "/index.xml"),
				Rel:  "self",
				Type: "application/rss+xml",
			},
			Items: items,
		},
	}

	return marshalXMLDocument(feed)
}

func renderSitemap(plan *sitePlan) ([]byte, error) {
	var latestPostLastMod string
	for _, p := range plan.Posts {
		if p.HasDate && p.LastMod != "" {
			if latestPostLastMod == "" || p.LastMod > latestPostLastMod {
				latestPostLastMod = p.LastMod
			}
		}
	}

	urls := make([]sitemapURL, 0, 1+len(plan.Posts)+len(plan.Pages)+len(plan.Tags))
	urls = append(urls, sitemapURL{
		Loc:     plan.BaseURL,
		LastMod: latestPostLastMod,
	})
	for _, p := range plan.Posts {
		urls = append(urls, sitemapURL{
			Loc:     joinBaseURL(plan.BaseURL, p.URL),
			LastMod: p.LastMod,
		})
	}
	for _, pg := range plan.Pages {
		urls = append(urls, sitemapURL{
			Loc:     joinBaseURL(plan.BaseURL, pg.URL),
			LastMod: pg.LastMod,
		})
	}
	for _, tag := range plan.Tags {
		urls = append(urls, sitemapURL{
			Loc:     joinBaseURL(plan.BaseURL, tag.URL),
			LastMod: tag.LastMod,
		})
	}

	sm := sitemapURLSet{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs:  urls,
	}
	return marshalXMLDocument(sm)
}

func marshalXMLDocument(v any) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode xml: %w", err)
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func joinBaseURL(baseURL, rootRel string) string {
	base := strings.TrimRight(baseURL, "/")
	if rootRel == "" || rootRel == "/" {
		return base + "/"
	}
	if !strings.HasPrefix(rootRel, "/") {
		return base + "/" + rootRel
	}
	return base + rootRel
}
