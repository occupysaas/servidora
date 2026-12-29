package gidora

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	requestTimeout = 10 * time.Second
	maxResponse    = 1 << 20 // 1 MiB cap on upstream Gidora responses
	maxADFRunes    = 30000   // safely below Gidora's 32767-rune document limit
)

// ErrIssueNotFound is returned when Gidora answers 404 for an issue.
var ErrIssueNotFound = errors.New("issue not found in Gidora")

// UpstreamError describes a non-2xx or transport failure talking to Gidora,
// without exposing credentials.
type UpstreamError struct {
	Status  int
	Message string
	Cause   error
}

func (e *UpstreamError) Error() string { return e.Message }
func (e *UpstreamError) Unwrap() error { return e.Cause }

// Client speaks Gidora's Jira Cloud REST API v3 subset (verified against
// occupysaas/gidora commit 5da5a7d42c2f0ffd2249a2d5d2c9553ac00f51dd).
type Client struct {
	baseURL string
	email   string
	token   string
	http    *http.Client
}

// NewClient validates baseURL and builds a Client guarded by allowed networks.
func NewClient(baseURL, email, token string, allowed Networks) (*Client, error) {
	clean, err := ValidateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	return &Client{
		baseURL: clean,
		email:   strings.TrimSpace(email),
		token:   token,
		http:    newHTTPClient(allowed, requestTimeout),
	}, nil
}

// Account is returned by GET /rest/api/3/myself.
type Account struct {
	AccountID    string `json:"accountId"`
	DisplayName  string `json:"displayName"`
	EmailAddress string `json:"emailAddress"`
}

// Project is a Gidora project returned by GET /rest/api/3/project/search.
type Project struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// IssueType is a non-subtask issue type returned by createmeta.
type IssueType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Subtask bool   `json:"subtask,omitempty"`
}

// CreateRequest holds the inputs to POST /rest/api/3/issue.
type CreateRequest struct {
	ProjectKey  string
	IssueType   string
	Summary     string
	Description json.RawMessage
}

// CreatedIssue is returned by POST /rest/api/3/issue.
type CreatedIssue struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Self string `json:"self"`
}

// RemoteIssue is the normalized subset of GET /rest/api/3/issue/{idOrKey}.
type RemoteIssue struct {
	ID             string
	Key            string
	ProjectKey     string
	IssueType      string
	Summary        string
	StatusName     string
	StatusCategory string
	PriorityName   string
	ResolutionName string
}

// Myself calls GET /rest/api/3/myself to verify credentials and connectivity.
func (c *Client) Myself(ctx context.Context) (Account, error) {
	var out Account
	if err := c.do(ctx, http.MethodGet, "/rest/api/3/myself", nil, &out); err != nil {
		return out, err
	}
	return out, nil
}

// Projects lists up to 1000 projects visible to the service account.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	all := []Project{}
	for range 10 {
		var page struct {
			IsLast bool      `json:"isLast"`
			Values []Project `json:"values"`
		}
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/rest/api/3/project/search?maxResults=100&startAt=%d", len(all)), nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			break
		}
	}
	return all, nil
}

// IssueTypes lists non-subtask issue types available for projectKey.
func (c *Client) IssueTypes(ctx context.Context, projectKey string) ([]IssueType, error) {
	var page struct {
		IssueTypes []IssueType `json:"issueTypes"`
	}
	path := "/rest/api/3/issue/createmeta/" + url.PathEscape(projectKey) + "/issuetypes?maxResults=100"
	if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
		return nil, err
	}
	out := make([]IssueType, 0, len(page.IssueTypes))
	for _, it := range page.IssueTypes {
		if !it.Subtask {
			out = append(out, it)
		}
	}
	return out, nil
}

// CreateIssue creates an issue via POST /rest/api/3/issue.
func (c *Client) CreateIssue(ctx context.Context, req CreateRequest) (CreatedIssue, error) {
	fields := map[string]any{
		"project":   map[string]string{"key": req.ProjectKey},
		"issuetype": map[string]string{"name": req.IssueType},
		"summary":   req.Summary,
	}
	if len(req.Description) > 0 {
		fields["description"] = req.Description
	}
	var out CreatedIssue
	if err := c.do(ctx, http.MethodPost, "/rest/api/3/issue", map[string]any{"fields": fields}, &out); err != nil {
		return out, err
	}
	if out.Key == "" {
		return out, &UpstreamError{Status: http.StatusBadGateway, Message: "Gidora returned an issue without a key."}
	}
	return out, nil
}

// GetIssue fetches the current fields of a Gidora issue by ID or key.
func (c *Client) GetIssue(ctx context.Context, keyOrID string) (RemoteIssue, error) {
	var raw rawIssue
	path := "/rest/api/3/issue/" + url.PathEscape(keyOrID) + "?fields=summary,status,issuetype,priority,resolution,project"
	err := c.do(ctx, http.MethodGet, path, nil, &raw)
	if err != nil {
		var ue *UpstreamError
		if errors.As(err, &ue) && ue.Status == http.StatusNotFound {
			return RemoteIssue{}, ErrIssueNotFound
		}
		return RemoteIssue{}, err
	}
	return raw.normalize(), nil
}

type rawIssue struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Project *struct {
			Key string `json:"key"`
		} `json:"project"`
		IssueType *struct {
			Name string `json:"name"`
		} `json:"issuetype"`
		Priority *struct {
			Name string `json:"name"`
		} `json:"priority"`
		Resolution *struct {
			Name string `json:"name"`
		} `json:"resolution"`
		Status *struct {
			Name           string `json:"name"`
			StatusCategory *struct {
				Key  string `json:"key"`
				Name string `json:"name"`
			} `json:"statusCategory"`
		} `json:"status"`
	} `json:"fields"`
}

func (r rawIssue) normalize() RemoteIssue {
	out := RemoteIssue{
		ID:      strings.TrimSpace(r.ID),
		Key:     strings.ToUpper(strings.TrimSpace(r.Key)),
		Summary: strings.TrimSpace(r.Fields.Summary),
	}
	if r.Fields.Project != nil {
		out.ProjectKey = strings.ToUpper(strings.TrimSpace(r.Fields.Project.Key))
	}
	if out.ProjectKey == "" {
		if proj, _, ok := strings.Cut(out.Key, "-"); ok {
			out.ProjectKey = proj
		}
	}
	if r.Fields.IssueType != nil {
		out.IssueType = strings.TrimSpace(r.Fields.IssueType.Name)
	}
	if r.Fields.Priority != nil {
		out.PriorityName = strings.TrimSpace(r.Fields.Priority.Name)
	}
	if r.Fields.Resolution != nil {
		out.ResolutionName = strings.TrimSpace(r.Fields.Resolution.Name)
	}
	if r.Fields.Status != nil {
		out.StatusName = strings.TrimSpace(r.Fields.Status.Name)
		if r.Fields.Status.StatusCategory != nil {
			out.StatusCategory = strings.ToLower(strings.TrimSpace(r.Fields.Status.StatusCategory.Key))
		}
	}
	return out
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.email, c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Servidora")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrAddressBlocked) {
			return &UpstreamError{Status: http.StatusBadRequest, Message: "Gidora's address is not in an allowed network.", Cause: err}
		}
		return &UpstreamError{Status: http.StatusBadGateway, Message: "Could not reach Gidora.", Cause: err}
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return &UpstreamError{Status: http.StatusBadGateway, Message: "Could not read Gidora's answer.", Cause: err}
	}
	if len(data) > maxResponse {
		return &UpstreamError{Status: http.StatusBadGateway, Message: "Gidora's answer was too large."}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// The answer can repeat what was sent, and people get to see it.
		clean := strings.NewReplacer(c.token, "***", base64.StdEncoding.EncodeToString([]byte(c.email+":"+c.token)), "***")
		return parseUpstreamError(resp.StatusCode, []byte(clean.Replace(string(data))))
	}
	if dst != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, dst); err != nil {
			return &UpstreamError{Status: http.StatusBadGateway, Message: "Gidora returned an answer that could not be understood.", Cause: err}
		}
	}
	return nil
}

func parseUpstreamError(status int, data []byte) error {
	var body struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
		Error         struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.Unmarshal(data, &body) == nil {
		switch {
		case len(body.ErrorMessages) > 0:
			msg = strings.Join(body.ErrorMessages, " ")
		case len(body.Errors) > 0:
			parts := make([]string, 0, len(body.Errors))
			for k, v := range body.Errors {
				parts = append(parts, fmt.Sprintf("%s: %s", k, v))
			}
			msg = strings.Join(parts, "; ")
		case body.Error.Message != "":
			msg = body.Error.Message
		}
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		switch status {
		case http.StatusUnauthorized:
			msg = "Gidora refused the email address or API token."
		case http.StatusForbidden:
			msg = "The Gidora account does not have permission for this action."
		case http.StatusNotFound:
			msg = "The requested project or issue was not found in Gidora."
		default:
			msg = fmt.Sprintf("Gidora answered with status %d.", status)
		}
	} else if utf8.RuneCountInString(msg) > 300 {
		msg = string([]rune(msg)[:300])
	}
	return &UpstreamError{Status: status, Message: msg}
}

// PlainDocument builds a valid Atlassian Document Format v1 document accepted
// by Gidora's CheckDocument. Each non-empty line becomes a paragraph, and if
// linkHref is a safe http/https URL, a final linked line is appended.
func PlainDocument(text, linkLabel, linkHref string) json.RawMessage {
	content := make([]map[string]any, 0, 4)
	used := 0
	for _, rawLine := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		runes := []rune(line)
		if used+len(runes) > maxADFRunes {
			remain := maxADFRunes - used
			if remain <= 0 {
				break
			}
			line = string(runes[:remain])
			used += remain
		} else {
			used += len(runes)
		}
		content = append(content, map[string]any{
			"type": "paragraph",
			"content": []map[string]any{
				{"type": "text", "text": line},
			},
		})
	}
	if linkHref != "" {
		if u, err := url.Parse(linkHref); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
			label := strings.TrimSpace(linkLabel)
			if label == "" {
				label = linkHref
			}
			content = append(content, map[string]any{
				"type": "paragraph",
				"content": []map[string]any{
					{
						"type": "text",
						"text": label,
						"marks": []map[string]any{
							{"type": "link", "attrs": map[string]string{"href": linkHref}},
						},
					},
				},
			})
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"type":    "doc",
		"version": 1,
		"content": content,
	})
	return raw
}
