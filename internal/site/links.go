package site

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/lopes/meninx/internal/cortex"
	"github.com/lopes/meninx/internal/graph"
)

var externalLinkSchemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

type linkContext struct {
	graph         *graph.Graph
	publishedURLs map[string]string // doc.RelPath -> public URL
	excludedURLs  map[string]string // normalized public URL -> excluded doc.RelPath
	includeDrafts bool
}

// validateDocLinks enforces unconditional private-collection and unpublished-draft isolation
// by iterating doc.Links directly via g.ResolveLink (never g.ResolvedLinks, which drops ignore_prefixes).
func (lc *linkContext) validateDocLinks(doc *cortex.Document, docPubURL string) error {
	for _, raw := range doc.Links {
		if _, _, err := lc.resolveAndCheck(doc, docPubURL, raw); err != nil {
			return err
		}
	}
	return nil
}

// makeRenderResolver builds a render.Options.ResolveLink callback that both rewrites
// published internal links to public permalinks and enforces the same isolation rules
// across the complete rendered Goldmark AST (including footnotes and nested blocks).
func (lc *linkContext) makeRenderResolver(doc *cortex.Document, docPubURL string, firstErr *error) func(rawTarget string, isWikilink bool) (string, bool) {
	return func(rawTarget string, isWikilink bool) (string, bool) {
		target, frag := splitLinkFragment(rawTarget)
		raw := cortex.RawLink{
			RawTarget:  rawTarget,
			Target:     target,
			Fragment:   frag,
			IsWikilink: isWikilink,
		}
		href, rewrite, err := lc.resolveAndCheck(doc, docPubURL, raw)
		if err != nil {
			if *firstErr == nil {
				*firstErr = err
			}
			return "", false
		}
		return href, rewrite
	}
}

func (lc *linkContext) resolveAndCheck(doc *cortex.Document, docPubURL string, raw cortex.RawLink) (href string, rewrite bool, err error) {
	target := strings.TrimSpace(raw.Target)
	if target == "" {
		if raw.IsWikilink {
			return "", false, &Error{
				Path: doc.RelPath,
				Line: raw.Line,
				Err:  fmt.Errorf("unresolved empty wikilink %q", raw.RawTarget),
			}
		}
		// Pure in-page #anchor or empty destination.
		return "", false, nil
	}

	if !raw.IsWikilink && (externalLinkSchemeRe.MatchString(target) || strings.HasPrefix(target, "//")) {
		return "", false, nil
	}

	rl := lc.graph.ResolveLink(doc, raw)
	if rl.Resolved && rl.TargetDoc != nil {
		pubURL, ok := lc.publishedURLs[rl.TargetDoc.RelPath]
		if !ok {
			if rl.TargetDoc.IsDraft && !lc.includeDrafts {
				return "", false, &Error{
					Path: doc.RelPath,
					Line: raw.Line,
					Err:  fmt.Errorf("private link leak: %q resolves to excluded draft %q", raw.RawTarget, rl.TargetDoc.RelPath),
				}
			}
			return "", false, &Error{
				Path: doc.RelPath,
				Line: raw.Line,
				Err:  fmt.Errorf("private link leak: %q resolves to non-published collection %q (%q)", raw.RawTarget, rl.TargetDoc.Collection, rl.TargetDoc.RelPath),
			}
		}
		out := pubURL
		if raw.Fragment != "" {
			out += "#" + raw.Fragment
		}
		return out, true, nil
	}

	if raw.IsWikilink {
		return "", false, &Error{
			Path: doc.RelPath,
			Line: raw.Line,
			Err:  fmt.Errorf("unresolved wikilink [[%s]]", raw.RawTarget),
		}
	}

	// Strip query BEFORE PathUnescape so malformed % escapes in query params cannot abort
	// path unescaping, then strip query again in case %3f decoded into a query delimiter.
	targetNoQuery := target
	if q := strings.IndexByte(targetNoQuery, '?'); q != -1 {
		targetNoQuery = targetNoQuery[:q]
	}
	if unescaped, uerr := url.PathUnescape(targetNoQuery); uerr == nil {
		targetNoQuery = unescaped
	}
	if q := strings.IndexByte(targetNoQuery, '?'); q != -1 {
		targetNoQuery = targetNoQuery[:q]
	}

	if strings.HasSuffix(strings.ToLower(targetNoQuery), ".md") {
		return "", false, &Error{
			Path: doc.RelPath,
			Line: raw.Line,
			Err:  fmt.Errorf("unresolved markdown link %q", raw.RawTarget),
		}
	}

	// Check normalized root-relative path against all excluded draft / private public routes.
	if strings.HasPrefix(targetNoQuery, "/") {
		norm := normalizeRouteLookup(targetNoQuery)
		if excludedRel, excluded := lc.excludedURLs[norm]; excluded {
			return "", false, &Error{
				Path: doc.RelPath,
				Line: raw.Line,
				Err:  fmt.Errorf("private link leak: %q targets excluded draft or private route %q", raw.RawTarget, excludedRel),
			}
		}
		// Unresolved root-relative non-.md site paths (e.g., /decks/talk/, /images/foo.webp) pass through verbatim.
		return "", false, nil
	}

	// Check relative non-.md links resolved against the document's public URL directory
	// so ../../draft/ or ../secret-page/ cannot bypass excluded route checks.
	if docPubURL != "" {
		resolvedPub := path.Clean(urlDirPrefix(docPubURL) + targetNoQuery)
		if strings.HasPrefix(resolvedPub, "/") {
			norm := normalizeRouteLookup(resolvedPub)
			if excludedRel, excluded := lc.excludedURLs[norm]; excluded {
				return "", false, &Error{
					Path: doc.RelPath,
					Line: raw.Line,
					Err:  fmt.Errorf("private link leak: %q targets excluded draft or private route %q", raw.RawTarget, excludedRel),
				}
			}
		}
	}

	// Relative non-.md paths (e.g., sibling bundle PDFs or local assets) pass through verbatim.
	return "", false, nil
}

func splitLinkFragment(raw string) (string, string) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") && len(s) >= 2 {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if idx := strings.IndexByte(s, '#'); idx != -1 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

func normalizeRouteLookup(p string) string {
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	if strings.HasSuffix(strings.ToLower(cleaned), "/index.html") {
		cleaned = cleaned[:len(cleaned)-len("index.html")]
		if cleaned == "" {
			cleaned = "/"
		}
	}
	if cleaned == "/" {
		return "/"
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".html") && !strings.HasSuffix(cleaned, "/") {
		cleaned += "/"
	}
	return cleaned
}
