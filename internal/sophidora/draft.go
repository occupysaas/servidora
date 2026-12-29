package sophidora

import (
	"errors"
	"html"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	maxTitleLen = 255
	maxURLLen   = 2000
	maxBodyPart = 32000
)

// IncidentSnapshot holds the incident fields the caller is permitted to read.
type IncidentSnapshot struct {
	ID               string
	Number           string
	ShortDescription string
	Description      string
	Category         string
	Subcategory      string
	State            string
	CloseCode        string
	CloseNotes       string
}

// Resolved reports whether the incident is Resolved (6) or Closed (7).
func (inc IncidentSnapshot) Resolved() bool {
	return inc.State == "6" || inc.State == "7"
}

// ArticleDraft is the pre-filled knowledge article generated from an incident.
type ArticleDraft struct {
	Number      string `json:"number"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	Resolution  string `json:"resolution"`
	Category    string `json:"category"`
	StorageHTML string `json:"storageHtml"`
	Configured  bool   `json:"configured"`
}

// BuildSearchQuery picks a concise search query from an incident's readable text.
func BuildSearchQuery(inc IncidentSnapshot) string {
	source := strings.TrimSpace(inc.ShortDescription)
	if source == "" {
		source = strings.TrimSpace(inc.Description)
	}
	if source == "" {
		source = strings.TrimSpace(inc.Category)
	}
	words := strings.Fields(source)
	joined := strings.Join(words, " ")
	return truncateRunes(joined, maxSearchLen)
}

// BuildDraft constructs a pre-filled Sophidora article draft from an incident.
func BuildDraft(inc IncidentSnapshot, incidentURL string, configured bool) ArticleDraft {
	title := strings.TrimSpace(inc.ShortDescription)
	if title == "" {
		if inc.Number != "" {
			title = "Incident " + inc.Number
		} else {
			title = "Incident knowledge article"
		}
	}
	title = truncateRunes(title, maxTitleLen)

	summary := strings.TrimSpace(inc.Description)
	if summary == "" {
		summary = strings.TrimSpace(inc.ShortDescription)
	}

	var resParts []string
	if code := strings.TrimSpace(inc.CloseCode); code != "" {
		resParts = append(resParts, code)
	}
	if notes := strings.TrimSpace(inc.CloseNotes); notes != "" {
		resParts = append(resParts, notes)
	}
	resolution := strings.Join(resParts, "\n\n")

	cat := strings.TrimSpace(inc.Category)
	if sub := strings.TrimSpace(inc.Subcategory); sub != "" {
		if cat != "" {
			cat += " / " + sub
		} else {
			cat = sub
		}
	}

	return ArticleDraft{
		Number:      inc.Number,
		Title:       title,
		Summary:     summary,
		Resolution:  resolution,
		Category:    cat,
		StorageHTML: RenderStorageHTML(summary, resolution, cat, inc.Number, incidentURL),
		Configured:  configured,
	}
}

// RenderStorageHTML formats an article as valid Confluence/Sophidora storage
// XHTML with every dynamic string properly XML-escaped.
func RenderStorageHTML(summary, resolution, category, number, incidentURL string) string {
	var b strings.Builder
	b.WriteString("<h2>Issue</h2>")
	writeParagraphs(&b, strings.TrimSpace(summary))

	b.WriteString("<h2>Resolution</h2>")
	writeParagraphs(&b, strings.TrimSpace(resolution))

	meta := []string{}
	if cat := strings.TrimSpace(category); cat != "" {
		meta = append(meta, "<li><strong>Category:</strong> "+html.EscapeString(cat)+"</li>")
	}
	if num := strings.TrimSpace(number); num != "" {
		if safe, err := ValidateLinkURL(incidentURL); err == nil {
			meta = append(meta, `<li><strong>Source incident:</strong> <a href="`+html.EscapeString(safe)+`">`+html.EscapeString(num)+`</a></li>`)
		} else {
			meta = append(meta, "<li><strong>Source incident:</strong> "+html.EscapeString(num)+"</li>")
		}
	}
	if len(meta) > 0 {
		b.WriteString("<h2>Details</h2><ul>")
		for _, item := range meta {
			b.WriteString(item)
		}
		b.WriteString("</ul>")
	}
	return b.String()
}

func writeParagraphs(b *strings.Builder, text string) {
	if text == "" {
		b.WriteString("<p></p>")
		return
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	blocks := strings.Split(normalized, "\n\n")
	written := 0
	for _, blk := range blocks {
		blk = strings.TrimSpace(blk)
		if blk == "" {
			continue
		}
		escaped := html.EscapeString(blk)
		escaped = strings.ReplaceAll(escaped, "\n", "<br />")
		b.WriteString("<p>")
		b.WriteString(escaped)
		b.WriteString("</p>")
		written++
	}
	if written == 0 {
		b.WriteString("<p></p>")
	}
}

// ValidateLinkURL checks that raw is a safe http:// or https:// URL suitable
// for storing and rendering in an anchor tag.
func ValidateLinkURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("Enter a URL.")
	}
	if utf8.RuneCountInString(s) > maxURLLen {
		return "", errors.New("Enter a shorter URL.")
	}
	if strings.ContainsAny(s, "\r\n\t\x00") {
		return "", errors.New("Enter a valid http:// or https:// URL.")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", errors.New("Enter a valid http:// or https:// URL.")
	}
	// Written out, letters outside ASCII take more room.
	if s = u.String(); len(s) > maxURLLen {
		return "", errors.New("Enter a shorter URL.")
	}
	return s, nil
}

// ValidateSameOriginURL ensures raw is a safe URL with the exact same scheme
// and host as baseURL.
func ValidateSameOriginURL(raw, baseURL string) (string, error) {
	safe, err := ValidateLinkURL(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(safe)
	if err != nil {
		return "", err
	}
	base, err := url.Parse(strings.TrimSuffix(strings.TrimSpace(baseURL), "/"))
	if err != nil || !strings.EqualFold(u.Scheme, base.Scheme) || !strings.EqualFold(u.Host, base.Host) {
		return "", errors.New("The link must point to the configured Sophidora server.")
	}
	return safe, nil
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
