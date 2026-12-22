package cortex

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lopes/meninx/internal/config"
)

// Entry represents a dated H2 section inside an entries-enabled document.
type Entry struct {
	Collection string   `json:"collection"`
	File       string   `json:"file"`
	Date       string   `json:"date"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	Markers    []string `json:"markers"`
	Links      []string `json:"links"`
	Body       string   `json:"body"`
	Line       int      `json:"-"`
}

// EntryIssue describes a validation violation inside an entries-enabled document.
type EntryIssue struct {
	Line    int
	Message string
}

// ParseEntries splits body into dated entries per EntryRules and returns both entries and issues.
// bodyLineOffset is the 1-based file line number where body begins (values <= 1 default to 1).
func ParseEntries(
	body string,
	bodyLineOffset int,
	period string,
	collection string,
	fileRelPath string,
	rules config.EntryRules,
	markerPatterns []string,
	inlineHashtags bool,
	ignoreLinkPrefixes []string,
) ([]Entry, []EntryIssue) {
	if !rules.Enabled() {
		return nil, nil
	}
	lineOffset := 0
	if bodyLineOffset > 1 {
		lineOffset = bodyLineOffset - 1
	}
	headingRe, err := regexp.Compile(rules.HeadingPattern)
	if err != nil {
		return nil, []EntryIssue{{Line: 1 + lineOffset, Message: fmt.Sprintf("invalid entries.heading_pattern: %v", err)}}
	}

	dateGroup := 1
	if rules.DateGroup != nil {
		dateGroup = *rules.DateGroup
	}
	titleGroup := 2
	if rules.TitleGroup != nil {
		titleGroup = *rules.TitleGroup
	}
	validateDate := rules.ValidateCalendarDate != nil && *rules.ValidateCalendarDate
	requirePeriod := rules.RequirePeriodMatch != nil && *rules.RequirePeriodMatch
	minSubLevel := 0
	if rules.SubheadingsMinLevel != nil {
		minSubLevel = *rules.SubheadingsMinLevel
	}

	lines := strings.Split(body, "\n")
	type rawEntry struct {
		date     string
		title    string
		line     int
		bodyLine int
		lines    []string
	}

	var rawEntries []rawEntry
	var issues []EntryIssue
	var fenceChar byte
	var fenceLen int
	inEntry := false

	for idx, rawLine := range lines {
		lineNum := idx + 1 + lineOffset
		line := strings.TrimRight(rawLine, "\r")

		if ch, n, isFence := parseCodeFence(line); isFence {
			if fenceLen == 0 {
				fenceChar = ch
				fenceLen = n
			} else if ch == fenceChar && n >= fenceLen && isClosingFence(line, ch, n) {
				fenceChar = 0
				fenceLen = 0
			}
			if inEntry {
				rawEntries[len(rawEntries)-1].lines = append(rawEntries[len(rawEntries)-1].lines, line)
			}
			continue
		}

		if fenceLen == 0 {
			if level, normalized, isHeading := parseATXHeading(line); isHeading {
				if level == 2 {
					if m := headingRe.FindStringSubmatch(normalized); m != nil {
						dateStr := ""
						if dateGroup > 0 && dateGroup < len(m) {
							dateStr = strings.TrimSpace(m[dateGroup])
						}
						titleStr := ""
						if titleGroup > 0 && titleGroup < len(m) {
							titleStr = strings.TrimSpace(m[titleGroup])
						}
						rawEntries = append(rawEntries, rawEntry{
							date:     dateStr,
							title:    titleStr,
							line:     lineNum,
							bodyLine: lineNum + 1,
						})
						inEntry = true
						continue
					}
					inEntry = false
					if minSubLevel > 2 {
						issues = append(issues, EntryIssue{
							Line:    lineNum,
							Message: fmt.Sprintf("non-entry H2 heading %q violates subheadings_min_level %d", normalized, minSubLevel),
						})
					}
					continue
				} else if level == 1 {
					if inEntry && minSubLevel > 0 && level < minSubLevel {
						issues = append(issues, EntryIssue{
							Line:    lineNum,
							Message: fmt.Sprintf("heading %q (level %d) violates subheadings_min_level %d", normalized, level, minSubLevel),
						})
					}
					inEntry = false
					continue
				} else if inEntry && minSubLevel > 0 && level < minSubLevel {
					issues = append(issues, EntryIssue{
						Line:    lineNum,
						Message: fmt.Sprintf("heading %q (level %d) violates subheadings_min_level %d", normalized, level, minSubLevel),
					})
				}
			}
		}

		if inEntry {
			rawEntries[len(rawEntries)-1].lines = append(rawEntries[len(rawEntries)-1].lines, line)
		}
	}

	entries := make([]Entry, 0, len(rawEntries))
	prevValidDate := ""

	for _, re := range rawEntries {
		dateValid := true
		if validateDate {
			if _, err := time.Parse("2006-01-02", re.date); err != nil {
				dateValid = false
				issues = append(issues, EntryIssue{
					Line:    re.line,
					Message: fmt.Sprintf("invalid calendar date %q in entry heading", re.date),
				})
			}
		}
		if requirePeriod && period != "" {
			if re.date != period && !strings.HasPrefix(re.date, period+"-") {
				issues = append(issues, EntryIssue{
					Line:    re.line,
					Message: fmt.Sprintf("entry date %q does not match file period %q", re.date, period),
				})
			}
		}
		if dateValid && re.date != "" && prevValidDate != "" {
			switch rules.Order {
			case "asc":
				if re.date < prevValidDate {
					issues = append(issues, EntryIssue{
						Line:    re.line,
						Message: fmt.Sprintf("entry date %q is out of ascending order after %q", re.date, prevValidDate),
					})
				}
			case "desc":
				if re.date > prevValidDate {
					issues = append(issues, EntryIssue{
						Line:    re.line,
						Message: fmt.Sprintf("entry date %q is out of descending order after %q", re.date, prevValidDate),
					})
				}
			}
		}
		if dateValid && re.date != "" {
			prevValidDate = re.date
		}

		// Extract optional inline tags from the first non-empty line under H2.
		var tags []string
		bodyLines := re.lines
		if rules.InlineTagsPrefix != "" {
			for i, l := range re.lines {
				trimmed := strings.TrimSpace(l)
				if trimmed == "" {
					continue
				}
				if strings.HasPrefix(trimmed, rules.InlineTagsPrefix) {
					rest := strings.TrimSpace(strings.TrimPrefix(trimmed, rules.InlineTagsPrefix))
					for _, part := range strings.Split(rest, ",") {
						if t := strings.TrimSpace(part); t != "" && !slices.Contains(tags, t) {
							tags = append(tags, t)
						}
					}
					bodyLines = append(slices.Clone(re.lines[:i]), re.lines[i+1:]...)
				}
				break
			}
		}

		entryBody := strings.TrimSpace(strings.Join(bodyLines, "\n"))
		astInfo := ExtractMarkdownAST(entryBody, re.bodyLine, markerPatterns, inlineHashtags)
		for _, ht := range astInfo.InlineHashtags {
			if !slices.Contains(tags, ht) {
				tags = append(tags, ht)
			}
		}

		markers := make([]string, 0, len(astInfo.Markers))
		for _, m := range astInfo.Markers {
			markers = append(markers, m.Text)
		}
		links := make([]string, 0, len(astInfo.Links))
		for _, l := range astInfo.Links {
			if isIgnoredOrExternalLink(l, ignoreLinkPrefixes) {
				continue
			}
			if !slices.Contains(links, l.RawTarget) {
				links = append(links, l.RawTarget)
			}
		}
		if tags == nil {
			tags = []string{}
		}

		entries = append(entries, Entry{
			Collection: collection,
			File:       fileRelPath,
			Date:       re.date,
			Title:      re.title,
			Tags:       tags,
			Markers:    markers,
			Links:      links,
			Body:       entryBody,
			Line:       re.line,
		})
	}

	return entries, issues
}

var externalSchemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)

func isIgnoredOrExternalLink(l RawLink, ignorePrefixes []string) bool {
	target := strings.TrimSpace(l.Target)
	if target == "" {
		return true
	}
	if !l.IsWikilink && externalSchemeRe.MatchString(target) {
		return true
	}
	for _, pref := range ignorePrefixes {
		if pref != "" && strings.HasPrefix(target, pref) {
			return true
		}
	}
	return false
}
