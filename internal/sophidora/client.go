package sophidora

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	httpTimeout   = 10 * time.Second
	maxResponse   = 2 << 20 // 2 MiB
	maxPageIDLen  = 120
	maxSearchLen  = 200
	defaultLimit  = 10
	maxLimit      = 25
	fallbackLimit = 50
)

// API is the surface Servidora needs from Sophidora. Tests replace it with an
// in-memory or httptest implementation.
type API interface {
	SearchPages(ctx context.Context, query, spaceID string, limit int) ([]Suggestion, error)
	GetPage(ctx context.Context, pageID string) (Page, error)
	ListSpaces(ctx context.Context) ([]Space, error)
	CreatePage(ctx context.Context, req CreatePageRequest) (Page, error)
}

// Space is a Sophidora wiki space.
type Space struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Page is a Sophidora page returned by get or create operations.
type Page struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	SpaceID   string `json:"spaceId"`
	SpaceName string `json:"spaceName,omitempty"`
	URL       string `json:"url"`
}

// Suggestion is a Sophidora page candidate suggested for an incident.
type Suggestion struct {
	PageID     string `json:"pageId"`
	Title      string `json:"title"`
	SpaceID    string `json:"spaceId"`
	SpaceName  string `json:"spaceName"`
	Excerpt    string `json:"excerpt"`
	URL        string `json:"url"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
}

// CreatePageRequest creates a published Sophidora page with storage XHTML.
type CreatePageRequest struct {
	SpaceID     string
	Title       string
	StorageHTML string
}

// UpstreamError records a non-2xx answer from Sophidora without secrets.
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("sophidora answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("sophidora answered %d", e.Status)
}

// HTTPClient talks to a Sophidora server over HTTP with SSRF guards, strict
// timeouts, disabled redirects, and bounded response reads.
type HTTPClient struct {
	baseURL       string
	token         string
	email         string
	allowLoopback bool
	http          *http.Client
}

// NewClient constructs a validated HTTPClient for cfg. It returns nil, nil when
// cfg is not configured.
func NewClient(cfg Config) (*HTTPClient, error) {
	norm, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	if !norm.Configured() {
		return nil, nil
	}
	u, err := url.Parse(norm.URL)
	if err != nil {
		return nil, err
	}
	allowLoopback := isLoopbackHost(u.Hostname())
	transport := &http.Transport{
		Proxy:                 nil, // never follow ambient proxy env into unexpected hosts
		DialContext:           safeDialContext(allowLoopback),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: httpTimeout,
	}
	return &HTTPClient{
		baseURL:       norm.URL,
		token:         norm.Token,
		email:         norm.Email,
		allowLoopback: allowLoopback,
		http: &http.Client{
			Transport: transport,
			Timeout:   httpTimeout,
			// Never follow redirects: prevents leaking credentials or pivoting
			// requests toward loopback or metadata endpoints.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// safeDialContext resolves host and dials a validated IP address directly so
// DNS rebinding cannot redirect requests to disallowed addresses.
func safeDialContext(allowLoopback bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("invalid target address: %w", err)
		}
		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if err := checkDialAddr(ip, allowLoopback); err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var firstErr error
		for _, r := range resolved {
			ip, ok := netip.AddrFromSlice(r.IP)
			if !ok {
				continue
			}
			if err := checkDialAddr(ip, allowLoopback); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if dialErr == nil {
				return conn, nil
			}
			firstErr = dialErr
		}
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("sophidora host resolved to no allowed address")
	}
}

func checkDialAddr(ip netip.Addr, allowLoopback bool) error {
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return fmt.Errorf("refused connection to disallowed address %s", ip)
	}
	if ip.IsLoopback() && !allowLoopback {
		return fmt.Errorf("refused connection to loopback address %s", ip)
	}
	return nil
}

// SearchPages searches Sophidora for pages matching query. It prefers
// Sophidora's native /api/sophidora/1/search endpoint and gracefully falls back
// to listing current pages via /wiki/api/v2/pages when search returns 404.
func (c *HTTPClient) SearchPages(ctx context.Context, query, spaceID string, limit int) ([]Suggestion, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	q := strings.TrimSpace(query)
	if len([]rune(q)) > maxSearchLen {
		q = string([]rune(q)[:maxSearchLen])
	}
	if q == "" {
		return c.listPagesAsSuggestions(ctx, "", spaceID, limit)
	}
	params := url.Values{}
	params.Set("query", q)
	params.Set("limit", strconv.Itoa(limit))
	if spaceID != "" {
		params.Set("spaceId", spaceID)
	}
	var res sophidoraSearchResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/sophidora/1/search?"+params.Encode(), nil, &res)
	if err != nil {
		var upstream *UpstreamError
		if errors.As(err, &upstream) && upstream.Status == http.StatusNotFound {
			return c.listPagesAsSuggestions(ctx, q, spaceID, limit)
		}
		return nil, err
	}
	out := make([]Suggestion, 0, len(res.Results))
	for _, item := range res.Results {
		if item.Type != "" && item.Type != "page" {
			continue
		}
		pageID := item.PageID
		if pageID == "" {
			pageID = item.ID
		}
		if pageID == "" {
			continue
		}
		var excerpt strings.Builder
		for _, part := range item.Excerpt {
			excerpt.WriteString(part.Text)
		}
		out = append(out, Suggestion{
			PageID:     pageID,
			Title:      item.Title,
			SpaceID:    item.SpaceID,
			SpaceName:  item.SpaceName,
			Excerpt:    strings.TrimSpace(excerpt.String()),
			URL:        resolvePageURL(c.baseURL, pageID, ""),
			ModifiedAt: item.ModifiedAt,
		})
	}
	return out, nil
}

func (c *HTTPClient) listPagesAsSuggestions(ctx context.Context, query, spaceID string, limit int) ([]Suggestion, error) {
	params := url.Values{}
	params.Set("status", "current")
	params.Set("sort", "-modified-date")
	fetch := limit
	if query != "" && fetch < fallbackLimit {
		fetch = fallbackLimit
	}
	params.Set("limit", strconv.Itoa(fetch))
	if spaceID != "" {
		params.Set("space-id", spaceID)
	}
	var res sophidoraPageList
	if err := c.doJSON(ctx, http.MethodGet, "/wiki/api/v2/pages?"+params.Encode(), nil, &res); err != nil {
		return nil, err
	}
	tokens := searchTokens(query)
	type scored struct {
		score int
		index int
		item  Suggestion
	}
	candidates := make([]scored, 0, len(res.Results))
	for i, p := range res.Results {
		score := scoreTitle(p.Title, tokens)
		if len(tokens) > 0 && score == 0 {
			continue
		}
		candidates = append(candidates, scored{
			score: score,
			index: i,
			item: Suggestion{
				PageID:     p.ID,
				Title:      p.Title,
				SpaceID:    p.SpaceID,
				URL:        resolvePageURL(c.baseURL, p.ID, p.Links.Webui),
				ModifiedAt: p.Version.CreatedAt,
			},
		})
	}
	slices.SortStableFunc(candidates, func(a, b scored) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return a.index - b.index
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	out := make([]Suggestion, 0, len(candidates))
	for _, cnd := range candidates {
		out = append(out, cnd.item)
	}
	return out, nil
}

// GetPage fetches a single Sophidora page by ID via /wiki/api/v2/pages/{id}.
func (c *HTTPClient) GetPage(ctx context.Context, pageID string) (Page, error) {
	id, err := cleanPageID(pageID)
	if err != nil {
		return Page{}, err
	}
	var p sophidoraPage
	if err := c.doJSON(ctx, http.MethodGet, "/wiki/api/v2/pages/"+url.PathEscape(id), nil, &p); err != nil {
		return Page{}, err
	}
	return c.page(p)
}

// ListSpaces lists active Sophidora spaces via /wiki/api/v2/spaces.
func (c *HTTPClient) ListSpaces(ctx context.Context) ([]Space, error) {
	var res sophidoraSpaceList
	if err := c.doJSON(ctx, http.MethodGet, "/wiki/api/v2/spaces?status=current&limit=100", nil, &res); err != nil {
		return nil, err
	}
	out := make([]Space, 0, len(res.Results))
	for _, sp := range res.Results {
		out = append(out, Space{ID: sp.ID, Key: sp.Key, Name: sp.Name})
	}
	return out, nil
}

// CreatePage creates a published page in Sophidora via POST /wiki/api/v2/pages.
func (c *HTTPClient) CreatePage(ctx context.Context, req CreatePageRequest) (Page, error) {
	payload := sophidoraCreatePage{
		SpaceID: strings.TrimSpace(req.SpaceID),
		Status:  "current",
		Title:   strings.TrimSpace(req.Title),
		Body: sophidoraBodyWrite{
			Representation: "storage",
			Value:          req.StorageHTML,
		},
	}
	var p sophidoraPage
	if err := c.doJSON(ctx, http.MethodPost, "/wiki/api/v2/pages", payload, &p); err != nil {
		return Page{}, err
	}
	return c.page(p)
}

// page refuses an answer that doesn't say which page it is.
func (c *HTTPClient) page(p sophidoraPage) (Page, error) {
	if _, err := cleanPageID(p.ID); err != nil || strings.TrimSpace(p.Title) == "" {
		return Page{}, errors.New("sophidora answered without a page")
	}
	return Page{
		ID:      p.ID,
		Title:   p.Title,
		SpaceID: p.SpaceID,
		URL:     resolvePageURL(c.baseURL, p.ID, p.Links.Webui),
	}, nil
}

func (c *HTTPClient) doJSON(ctx context.Context, method, pathAndQuery string, body, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.email != "" {
		req.SetBasicAuth(c.email, c.token)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// The address has the text that was searched for, and errors are logged.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("request sophidora: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("read sophidora response: %w", err)
	}
	if len(data) > maxResponse {
		return errors.New("sophidora response exceeded size limit")
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return &UpstreamError{Status: resp.StatusCode, Message: "unexpected redirect from Sophidora"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &UpstreamError{Status: resp.StatusCode, Message: extractErrorMessage(data)}
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode sophidora response: %w", err)
		}
	}
	return nil
}

func extractErrorMessage(data []byte) string {
	var shaped struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &shaped); err == nil {
		if msg := strings.TrimSpace(shaped.Error.Message); msg != "" {
			return msg
		}
		if msg := strings.TrimSpace(shaped.Message); msg != "" {
			return msg
		}
	}
	return ""
}

func cleanPageID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" || len(id) > maxPageIDLen || strings.ContainsAny(id, "/\\?#\r\n") || id == "." || id == ".." {
		return "", errors.New("invalid Sophidora page ID")
	}
	return id, nil
}

// resolvePageURL turns Sophidora's relative _links.webui into a browser URL
// anchored strictly to baseURL (never trusting an arbitrary external host).
func resolvePageURL(baseURL, pageID, webui string) string {
	base := strings.TrimSuffix(baseURL, "/")
	w := strings.TrimSpace(webui)
	if strings.HasPrefix(w, "/") && !strings.HasPrefix(w, "//") {
		return base + w
	}
	return base + "/pages/" + url.PathEscape(pageID)
}

func searchTokens(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80)
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, tok := range fields {
		if len([]rune(tok)) < 2 || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	return out
}

func scoreTitle(title string, tokens []string) int {
	if len(tokens) == 0 {
		return 1
	}
	lower := strings.ToLower(title)
	score := 0
	for _, tok := range tokens {
		if strings.Contains(lower, tok) {
			score++
		}
	}
	return score
}

// Wire structs matching occupysaas/sophidora's api/openapi.json.

type sophidoraSearchResponse struct {
	Results []struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Title     string `json:"title"`
		SpaceID   string `json:"spaceId"`
		SpaceName string `json:"spaceName"`
		PageID    string `json:"pageId"`
		Excerpt   []struct {
			Text  string `json:"text"`
			Match bool   `json:"match"`
		} `json:"excerpt"`
		ModifiedAt string `json:"modifiedAt"`
	} `json:"results"`
}

type sophidoraPageList struct {
	Results []sophidoraPage `json:"results"`
}

type sophidoraPage struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	SpaceID string `json:"spaceId"`
	Version struct {
		CreatedAt string `json:"createdAt"`
	} `json:"version"`
	Links struct {
		Webui string `json:"webui"`
		Base  string `json:"base"`
	} `json:"_links"`
}

type sophidoraSpaceList struct {
	Results []struct {
		ID   string `json:"id"`
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"results"`
}

type sophidoraCreatePage struct {
	SpaceID string             `json:"spaceId"`
	Status  string             `json:"status"`
	Title   string             `json:"title"`
	Body    sophidoraBodyWrite `json:"body"`
}

type sophidoraBodyWrite struct {
	Representation string `json:"representation"`
	Value          string `json:"value"`
}
