package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/servidora/internal/sophidora"
)

func TestSophidoraIntegration(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var createdTitle, createdSpace, createdHTML, searched string

	wiki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sophidora_test_token" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"bad token"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/spaces":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": "10", "key": "KB", "name": "Knowledge Base"},
					{"id": "20", "key": "ENG", "name": "Engineering"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/sophidora/1/search":
			all := []map[string]any{
				{
					"type":       "page",
					"id":         "102",
					"pageId":     "102",
					"title":      "Split-tunnel DNS fixes",
					"spaceId":    "20",
					"spaceName":  "Engineering",
					"excerpt":    []map[string]any{{"text": "Flush resolver cache", "match": false}},
					"modifiedAt": "2026-12-28T00:00:00Z",
				},
				{
					"type":       "page",
					"id":         "101",
					"pageId":     "101",
					"title":      "VPN reconnect runbook",
					"spaceId":    "10",
					"spaceName":  "Knowledge Base",
					"excerpt":    []map[string]any{{"text": "Reset the ", "match": false}, {"text": "VPN", "match": true}},
					"modifiedAt": "2026-12-29T00:00:00Z",
				},
			}
			found := []map[string]any{}
			for _, page := range all {
				if in := r.URL.Query().Get("spaceId"); in == "" || in == page["spaceId"] {
					found = append(found, page)
				}
			}
			mu.Lock()
			searched = r.URL.Query().Get("query")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"results": found})
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/pages/101":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "101",
				"title":   "VPN reconnect runbook",
				"spaceId": "10",
				"_links":  map[string]any{"webui": "/pages/101"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/wiki/api/v2/pages":
			var req struct {
				SpaceID string `json:"spaceId"`
				Title   string `json:"title"`
				Body    struct {
					Value string `json:"value"`
				} `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode create page: %v", err)
			}
			mu.Lock()
			createdSpace = req.SpaceID
			createdTitle = req.Title
			createdHTML = req.Body.Value
			mu.Unlock()
			id := "205"
			switch req.Title {
			case "Short":
				id = "206"
			case "Nothing":
				_, _ = w.Write([]byte("{}"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      id,
				"title":   req.Title,
				"spaceId": req.SpaceID,
				"_links":  map[string]any{"webui": "/pages/" + id},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(wiki.Close)

	s := newSiteWith(t, Config{
		Sophidora: sophidora.Config{
			URL:          wiki.URL,
			Token:        "sophidora_test_token",
			DefaultSpace: "KB",
		},
	})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")

	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, bobID, agentRole))

	// Mei opens an incident.
	inc := mei.want(201, "POST", nowPath+"incident", `{"short_description":"VPN drops on macOS","description":"Drops every 15 minutes","category":"network"}`)
	incID := inc.at("result", "sys_id").(string)
	incNum := inc.at("result", "number").(string)

	// Unauthenticated user gets 401.
	s.anonymous().want(401, "GET", "/api/servidora/1/incidents/"+incID+"/articles", "")
	s.anonymous().want(401, "GET", "/api/servidora/1/sophidora/spaces", "")

	// Sam cannot see Mei's incident -> 404 (never leaks existence).
	sam.want(404, "GET", "/api/servidora/1/incidents/"+incID+"/articles", "")
	sam.want(404, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions", "")
	sam.want(404, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"101"}`)

	// Non-incident task ID -> 404.
	taskID := ada.want(201, "POST", nowPath+"task", `{"short_description":"Plain task"}`).at("result", "sys_id").(string)
	ada.want(404, "GET", "/api/servidora/1/incidents/"+taskID+"/articles", "")
	ada.want(404, "GET", "/api/servidora/1/incidents/not-an-id/articles", "")

	// Mei (caller) can read the articles of her own incident, but can't search the wiki, link, draft, create or list spaces.
	meiList := mei.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles", "")
	equal(t, "configured", meiList.at("configured"), true)
	equal(t, "mei canWrite", meiList.at("canWrite"), false)
	equal(t, "unresolved", meiList.at("resolved"), false)
	mei.want(403, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions?q=salaries", "")
	mei.want(403, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"101"}`)
	mei.want(403, "GET", "/api/servidora/1/incidents/"+incID+"/articles/draft", "")
	mei.want(403, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"spaceId":"10"}`)
	mei.want(403, "GET", "/api/servidora/1/sophidora/spaces", "")

	// Bob (agent) lists Sophidora spaces and gets default space ID resolved from key "KB".
	spaces := bob.want(200, "GET", "/api/servidora/1/sophidora/spaces", "")
	equal(t, "default space id", spaces.at("defaultSpaceId"), "10")
	equal(t, "space count", len(spaces.at("spaces").([]any)), 2)

	// Bob fetches suggestions before linking.
	sugg := bob.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions", "")
	equal(t, "suggestion query", sugg.at("query"), "VPN drops on macOS")
	equal(t, "suggestion count", len(sugg.at("suggestions").([]any)), 2)
	equal(t, "the default space first", sugg.at("suggestions", 0, "pageId"), "101")
	bob.want(400, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions?q="+strings.Repeat("x", 201), "")
	bob.want(400, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"title":"Long","url":"https://example.com/`+strings.Repeat("文", 400)+`"}`)

	// Bob links page 101 by pageId alone -> hydrated from Sophidora.
	linked := bob.want(201, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"101"}`)
	linkID := linked.at("id").(string)
	equal(t, "linked title", linked.at("title"), "VPN reconnect runbook")
	equal(t, "linked url", linked.at("url"), wiki.URL+"/pages/101")
	equal(t, "createdFromIncident", linked.at("createdFromIncident"), false)

	// Linking the same page twice returns 409 Conflict.
	bob.want(409, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"101"}`)

	// Spoofing an external URL under a Sophidora pageId is refused with 400.
	bob.want(400, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"102","title":"Spoof","url":"https://evil.example.net/x"}`)

	// Suggestions now exclude already-linked page 101.
	suggAfter := bob.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions", "")
	equal(t, "remaining suggestions", len(suggAfter.at("suggestions").([]any)), 1)
	equal(t, "remaining pageId", suggAfter.at("suggestions", 0, "pageId"), "102")

	// Unresolved incident cannot draft or create an article -> 409 Conflict.
	bob.want(409, "GET", "/api/servidora/1/incidents/"+incID+"/articles/draft", "")
	bob.want(409, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"spaceId":"10"}`)

	// Bob adds internal work_notes and resolves the incident.
	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"6","close_code":"solved_permanently","close_notes":"Disabled IPv6 tunnel fallback","work_notes":"SUPER_SECRET_INTERNAL_NOTE"}`)

	// Draft preview returns resolved fields and NEVER includes work_notes.
	draft := bob.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/draft", "")
	equal(t, "draft title", draft.at("title"), "VPN drops on macOS")
	equal(t, "draft number", draft.at("number"), incNum)
	draftHTML := draft.at("storageHtml").(string)
	if strings.Contains(draftHTML, "SUPER_SECRET_INTERNAL_NOTE") {
		t.Fatalf("draft leaked work_notes: %s", draftHTML)
	}
	if !strings.Contains(draftHTML, "Disabled IPv6 tunnel fallback") {
		t.Fatalf("draft missing close_notes: %s", draftHTML)
	}

	// Bob creates a Sophidora article from the resolved incident (using default space KB -> 10).
	made := bob.want(201, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{}`)
	equal(t, "created pageId", made.at("pageId"), "205")
	equal(t, "createdFromIncident", made.at("createdFromIncident"), true)
	equal(t, "created spaceName", made.at("spaceName"), "Knowledge Base")

	mu.Lock()
	equal(t, "sent spaceId", createdSpace, "10")
	equal(t, "sent title", createdTitle, "VPN drops on macOS")
	if !strings.Contains(createdHTML, incNum) || strings.Contains(createdHTML, "SUPER_SECRET_INTERNAL_NOTE") {
		t.Errorf("unexpected created HTML: %s", createdHTML)
	}
	mu.Unlock()

	// What someone empties stays out of the article.
	bob.want(400, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"title":" "}`)
	bob.want(201, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"title":"Short","summary":"","resolution":""}`)
	mu.Lock()
	if strings.Contains(createdHTML, "IPv6") || strings.Contains(createdHTML, "15 minutes") {
		t.Errorf("emptied texts were published: %s", createdHTML)
	}
	mu.Unlock()

	// Sophidora made the article, but linking fails: the answer says where it is.
	lost := bob.want(500, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"title":"Twice"}`)
	if message := lost.at("error", "message").(string); !strings.Contains(message, wiki.URL+"/pages/205") {
		t.Errorf("the answer doesn't say where the article is: %s", message)
	}
	// An answer without a page isn't linked.
	bob.want(502, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"title":"Nothing"}`)

	// Fields that Bob can't read are neither searched for nor published.
	ada.want(201, "POST", nowPath+"sys_user_role", `{"name":"keeper"}`)
	for table, fields := range map[string][]string{"task": {"short_description", "description"}, "incident": {"close_notes"}} {
		rules := ada.want(200, "GET", tablesPath+"/"+table+"/rules", "").at("rules").([]any)
		for _, field := range fields {
			rules = append(rules, map[string]any{"action": "read", "field": field, "role": "keeper"})
		}
		encoded, err := json.Marshal(map[string]any{"rules": rules})
		if err != nil {
			t.Fatal(err)
		}
		ada.want(200, "PUT", tablesPath+"/"+table+"/rules", string(encoded))
	}
	hidden := bob.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/draft", "")
	bob.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions", "")
	mu.Lock()
	for _, text := range []string{hidden.at("title").(string), hidden.at("storageHtml").(string), searched} {
		if strings.Contains(text, "VPN") || strings.Contains(text, "15 minutes") || strings.Contains(text, "IPv6") {
			t.Errorf("a field that Bob can't read is in %q", text)
		}
	}
	mu.Unlock()

	// Mei cannot unlink, Bob can unlink.
	mei.want(403, "DELETE", "/api/servidora/1/incidents/"+incID+"/articles/"+linkID, "")
	bob.want(204, "DELETE", "/api/servidora/1/incidents/"+incID+"/articles/"+linkID, "")
	bob.want(404, "DELETE", "/api/servidora/1/incidents/"+incID+"/articles/"+linkID, "")

	// Deleting the incident cascades its linked articles.
	ada.want(204, "DELETE", nowPath+"incident/"+incID, "")
	var remaining int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM incident_articles WHERE incident_id = $1::uuid`, incID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	equal(t, "cascaded links", remaining, 0)
}

func TestSophidoraUnconfiguredFallback(t *testing.T) {
	t.Parallel()
	s := newSite(t) // Sophidora not configured
	ada := s.signIn("ada@example.com")

	incID := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Wi-Fi certificate expired"}`).at("result", "sys_id").(string)

	// List & suggestions degrade gracefully without 500s.
	list := ada.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles", "")
	equal(t, "configured", list.at("configured"), false)
	equal(t, "articles empty", len(list.at("articles").([]any)), 0)

	sugg := ada.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/suggestions", "")
	equal(t, "suggestions configured", sugg.at("configured"), false)
	equal(t, "suggestions empty", len(sugg.at("suggestions").([]any)), 0)

	// Live Sophidora operations return 503.
	ada.want(503, "GET", "/api/servidora/1/sophidora/spaces", "")
	ada.want(503, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"pageId":"42"}`)

	// Manual URL linking & unlinking still work when Sophidora isn't installed.
	ada.want(400, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"title":"Bad","url":"javascript:alert(1)"}`)
	manual := ada.want(201, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"title":"Internal Wi-Fi runbook","url":"https://docs.example.com/wifi"}`)
	manualID := manual.at("id").(string)
	equal(t, "manual url", manual.at("url"), "https://docs.example.com/wifi")
	ada.want(409, "POST", "/api/servidora/1/incidents/"+incID+"/articles", `{"title":"Duplicate","url":"https://docs.example.com/wifi"}`)

	// Offline draft preview works once resolved; creating directly in Sophidora returns 503.
	ada.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"6","close_notes":"Renewed RADIUS cert"}`)
	draft := ada.want(200, "GET", "/api/servidora/1/incidents/"+incID+"/articles/draft", "")
	equal(t, "draft configured", draft.at("configured"), false)
	if !strings.Contains(draft.at("resolution").(string), "Renewed RADIUS cert") {
		t.Fatalf("draft missing resolution: %v", draft.at("resolution"))
	}
	ada.want(503, "POST", "/api/servidora/1/incidents/"+incID+"/articles/create", `{"spaceId":"1"}`)

	// Unlinking works offline.
	ada.want(204, "DELETE", "/api/servidora/1/incidents/"+incID+"/articles/"+manualID, "")
}
