package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/occupysaas/servidora/internal/gidora"
)

type fakeGidoraIssue struct {
	ID         string
	Key        string
	ProjectKey string
	IssueType  string
	Summary    string
	StatusName string
	StatusCat  string
	Priority   string
	Resolution string
	Deleted    bool
}

type fakeGidora struct {
	t       *testing.T
	srv     *httptest.Server
	email   string
	token   string
	mu      sync.Mutex
	calls   int
	nextID  int
	nextNum int
	lastADF string
	issues  map[string]*fakeGidoraIssue
	reading func() bool // before an issue is read; false fails
}

func newFakeGidora(t *testing.T, email, token string) *fakeGidora {
	t.Helper()
	fg := &fakeGidora{
		t:       t,
		email:   email,
		token:   token,
		nextID:  10000,
		nextNum: 0,
		issues:  map[string]*fakeGidoraIssue{},
	}
	mux := http.NewServeMux()
	authOK := func(w http.ResponseWriter, r *http.Request) bool {
		fg.mu.Lock()
		fg.calls++
		fg.mu.Unlock()
		u, p, ok := r.BasicAuth()
		if !ok || u != fg.email || p != fg.token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorMessages":["Invalid credentials"]}`))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /rest/api/3/myself", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accountId":    "acc-bot-1",
			"displayName":  "Servidora Bot",
			"emailAddress": fg.email,
		})
	})
	mux.HandleFunc("GET /rest/api/3/project/search", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		at, _ := strconv.Atoi(r.URL.Query().Get("startAt")) // one on each page
		_ = json.NewEncoder(w).Encode(map[string]any{
			"isLast": r.URL.Query().Get("startAt") == "1",
			"values": []map[string]any{
				{"id": "100", "key": "OPS", "name": "Operations"},
				{"id": "101", "key": "ENG", "name": "Engineering"},
			}[at : at+1],
		})
	})
	mux.HandleFunc("GET /rest/api/3/issue/createmeta/{project}/issuetypes", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issueTypes": []map[string]any{
				{"id": "1", "name": "Bug", "subtask": false},
				{"id": "2", "name": "Task", "subtask": false},
				{"id": "3", "name": "Sub-task", "subtask": true},
			},
		})
	})
	mux.HandleFunc("POST /rest/api/3/issue", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(w, r) {
			return
		}
		var body struct {
			Fields struct {
				Project     struct{ Key string }  `json:"project"`
				IssueType   struct{ Name string } `json:"issuetype"`
				Summary     string                `json:"summary"`
				Description json.RawMessage       `json:"description"`
			} `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fg.mu.Lock()
		fg.nextID++
		fg.nextNum++
		id := fmt.Sprintf("%d", fg.nextID)
		key := fmt.Sprintf("%s-%d", strings.ToUpper(body.Fields.Project.Key), fg.nextNum)
		fg.lastADF = string(body.Fields.Description)
		issue := &fakeGidoraIssue{
			ID:         id,
			Key:        key,
			ProjectKey: strings.ToUpper(body.Fields.Project.Key),
			IssueType:  body.Fields.IssueType.Name,
			Summary:    body.Fields.Summary,
			StatusName: "Triage",
			StatusCat:  "new",
			Priority:   "High",
		}
		fg.issues[id] = issue
		fg.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":   id,
			"key":  key,
			"self": fg.srv.URL + "/rest/api/3/issue/" + id,
		})
	})
	mux.HandleFunc("GET /rest/api/3/issue/{idOrKey}", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(w, r) {
			return
		}
		lookup := r.PathValue("idOrKey")
		fg.mu.Lock()
		reading := fg.reading
		fg.mu.Unlock()
		if reading != nil && !reading() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errorMessages":["Sent with ` + fg.token + `"]}`))
			return
		}
		fg.mu.Lock()
		var found *fakeGidoraIssue
		for _, item := range fg.issues {
			if item.ID == lookup || strings.EqualFold(item.Key, lookup) {
				found = item
				break
			}
		}
		fg.mu.Unlock()
		if found == nil || found.Deleted {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errorMessages":["Issue does not exist"]}`))
			return
		}
		fields := map[string]any{
			"summary":   found.Summary,
			"project":   map[string]any{"key": found.ProjectKey},
			"issuetype": map[string]any{"name": found.IssueType},
			"priority":  map[string]any{"name": found.Priority},
			"status": map[string]any{
				"name": found.StatusName,
				"statusCategory": map[string]any{
					"key":  found.StatusCat,
					"name": found.StatusName,
				},
			},
		}
		if found.Resolution != "" {
			fields["resolution"] = map[string]any{"name": found.Resolution}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     found.ID,
			"key":    found.Key,
			"fields": fields,
		})
	})
	fg.srv = httptest.NewServer(mux)
	t.Cleanup(fg.srv.Close)
	return fg
}

func loopbackNetworks(t *testing.T) gidora.Networks {
	t.Helper()
	n, err := gidora.ReadNetworks("127.0.0.0/8,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func signWebhook(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestGidoraSettingsAndAccess(t *testing.T) {
	t.Parallel()
	fg := newFakeGidora(t, "bot@example.com", "gidora-super-secret-token")
	s := newSiteWith(t, Config{URL: "https://servidora.example.com", GidoraNetworks: loopbackNetworks(t)})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	// Access control: anonymous gets 401, non-admin gets 403.
	for _, tc := range [][3]string{
		{"GET", "/api/servidora/1/gidora/settings", ""},
		{"PUT", "/api/servidora/1/gidora/settings", `{}`},
		{"DELETE", "/api/servidora/1/gidora/settings", ""},
		{"POST", "/api/servidora/1/gidora/test", `{}`},
		{"GET", "/api/servidora/1/gidora/projects", ""},
		{"GET", "/api/servidora/1/gidora/projects/OPS/issue-types", ""},
	} {
		s.anonymous().want(401, tc[0], tc[1], tc[2])
		mei.want(403, tc[0], tc[1], tc[2])
	}

	// Initially unconfigured.
	initView := ada.want(200, "GET", "/api/servidora/1/gidora/settings", "")
	equal(t, "configured", initView.at("configured"), false)
	equal(t, "webhookUrl", initView.at("webhookUrl"), "https://servidora.example.com/api/servidora/1/gidora/webhook")

	// Validation rejects bad URL, email, missing token, short webhook secret.
	bad := ada.want(400, "PUT", "/api/servidora/1/gidora/settings", `{"baseUrl":"ftp://bad","email":"not-an-email","webhookSecret":"short","defaultProject":"bad-key"}`)
	equal(t, "bad baseUrl", bad.at("error", "fields", "baseUrl") != nil, true)
	equal(t, "bad email", bad.at("error", "fields", "email") != nil, true)
	equal(t, "bad apiToken", bad.at("error", "fields", "apiToken") != nil, true)
	equal(t, "bad webhookSecret", bad.at("error", "fields", "webhookSecret") != nil, true)
	equal(t, "bad defaultProject", bad.at("error", "fields", "defaultProject") != nil, true)

	// Save valid settings; verify secrets are never returned.
	webhookSecret := "0123456789abcdef0123456789abcdef"
	saved := ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","apiToken":"gidora-super-secret-token","defaultProject":"ops","defaultIssueType":"Bug","webhookSecret":%q}`,
		fg.srv.URL, webhookSecret))
	equal(t, "configured", saved.at("configured"), true)
	equal(t, "hasToken", saved.at("hasToken"), true)
	equal(t, "hasWebhookSecret", saved.at("hasWebhookSecret"), true)
	equal(t, "defaultProject uppercased", saved.at("defaultProject"), "OPS")
	rawSaved, _ := json.Marshal(saved.body)
	if strings.Contains(string(rawSaved), "gidora-super-secret-token") || strings.Contains(string(rawSaved), webhookSecret) {
		t.Fatalf("secret leaked in settings response: %s", rawSaved)
	}

	// Admin log records the change without secrets.
	logEntries := ada.want(200, "GET", "/api/servidora/1/log", "")
	rawLog, _ := json.Marshal(logEntries.body)
	if !strings.Contains(string(rawLog), `"gidora_changed"`) {
		t.Fatalf("expected gidora_changed in admin log: %s", rawLog)
	}
	if strings.Contains(string(rawLog), "gidora-super-secret-token") || strings.Contains(string(rawLog), webhookSecret) {
		t.Fatalf("secret leaked in admin log: %s", rawLog)
	}

	// Updating without resending secrets preserves both.
	updated := ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","defaultProject":"ENG","defaultIssueType":"Task"}`, fg.srv.URL))
	equal(t, "preserved token", updated.at("hasToken"), true)
	equal(t, "preserved webhookSecret", updated.at("hasWebhookSecret"), true)
	equal(t, "updated project", updated.at("defaultProject"), "ENG")

	// Connection test succeeds using saved credentials.
	tested := ada.want(200, "POST", "/api/servidora/1/gidora/test", `{}`)
	equal(t, "test ok", tested.at("ok"), true)
	equal(t, "displayName", tested.at("displayName"), "Servidora Bot")

	// The token isn't sent to another server or for another account.
	other := newFakeGidora(t, "bot@example.com", "gidora-super-secret-token")
	for _, tc := range [][2]string{{"PUT", "settings"}, {"POST", "test"}} {
		for _, body := range []string{
			fmt.Sprintf(`{"baseUrl":%q,"email":"bot@example.com"}`, other.srv.URL),
			fmt.Sprintf(`{"baseUrl":%q,"email":"else@example.com"}`, fg.srv.URL),
		} {
			refused := ada.want(400, tc[0], "/api/servidora/1/gidora/"+tc[1], body)
			equal(t, "token needed", refused.at("error", "fields", "apiToken") != nil, true)
		}
	}
	equal(t, "calls to the other server", other.calls, 0)

	// Clearing webhook secret works.
	cleared := ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","clearWebhookSecret":true}`, fg.srv.URL))
	equal(t, "cleared webhookSecret", cleared.at("hasWebhookSecret"), false)

	// Disconnect removes settings.
	ada.want(204, "DELETE", "/api/servidora/1/gidora/settings", "")
	after := ada.want(200, "GET", "/api/servidora/1/gidora/settings", "")
	equal(t, "disconnected", after.at("configured"), false)
}

func TestGidoraSSRFBlocked(t *testing.T) {
	t.Parallel()
	fg := newFakeGidora(t, "bot@example.com", "secret-token")
	// Default Config has no GidoraNetworks allowlisting loopback.
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	ada.want(400, "POST", "/api/servidora/1/gidora/test", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","apiToken":"secret-token"}`, fg.srv.URL))
	fg.mu.Lock()
	calls := fg.calls
	fg.mu.Unlock()
	if calls != 0 {
		t.Fatalf("SSRF guard failed: loopback server received %d calls", calls)
	}
}

func TestGidoraIssueLifecycleAndAccess(t *testing.T) {
	t.Parallel()
	fg := newFakeGidora(t, "bot@example.com", "secret-token")
	s := newSiteWith(t, Config{URL: "https://servidora.example.com", GidoraNetworks: loopbackNetworks(t)})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")

	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, bobID, agentRole))

	ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","apiToken":"secret-token","defaultProject":"OPS","defaultIssueType":"Bug"}`, fg.srv.URL))

	// Agent can list Gidora projects and issue types (subtask excluded).
	projects := bob.want(200, "GET", "/api/servidora/1/gidora/projects", "")
	equal(t, "project count", len(projects.at("projects").([]any)), 2)
	types := bob.want(200, "GET", "/api/servidora/1/gidora/projects/OPS/issue-types", "")
	equal(t, "non-subtask types", len(types.at("issueTypes").([]any)), 2)

	// Mei opens an incident.
	inc := mei.want(201, "POST", nowPath+"incident", `{"short_description":"Checkout returns 500","description":"Reproduced on Safari","impact":"1","urgency":"1"}`)
	incID := inc.at("result", "sys_id").(string)
	incNum := inc.at("result", "number").(string)

	// Sam cannot see Mei's incident -> 404 (not 403, no existence leak).
	sam.want(404, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	sam.want(404, "POST", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", `{"projectKey":"OPS"}`)

	// Mei can read her own incident (canCreate=false), but cannot create a Gidora issue (403).
	meiList := mei.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "mei canCreate", meiList.at("canCreate"), false)
	mei.want(403, "POST", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", `{"projectKey":"OPS"}`)

	// Unsupported tables are refused.
	ci := bob.want(201, "POST", nowPath+"cmdb_ci", `{"name":"db-01"}`).at("result", "sys_id").(string)
	bob.want(400, "GET", "/api/servidora/1/gidora/records/cmdb_ci/"+ci+"/issues", "")
	bob.want(400, "POST", "/api/servidora/1/gidora/records/cmdb_ci/"+ci+"/issues", `{"projectKey":"OPS"}`)

	// Bob (agent) creates a Gidora issue from Mei's incident.
	bobList := bob.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "bob canCreate", bobList.at("canCreate"), true)
	created := bob.want(201, "POST", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", `{}`)
	linkID := created.at("id").(string)
	equal(t, "issueKey", created.at("issueKey"), "OPS-1")
	equal(t, "issueType", created.at("issueType"), "Bug")
	equal(t, "statusName", created.at("statusName"), "Triage")
	equal(t, "statusCategory", created.at("statusCategory"), "new")
	equal(t, "createdBy", created.at("createdBy"), "Bob Agent")
	equal(t, "issueUrl", created.at("issueUrl"), fg.srv.URL+"/browse/OPS-1")
	equal(t, "default summary", created.at("summary"), incNum+": Checkout returns 500")

	// Verify ADF description sent to Gidora includes creator attribution and backlink.
	fg.mu.Lock()
	adf := fg.lastADF
	fg.mu.Unlock()
	for _, want := range []string{"Bob Agent", "bob@example.com", incNum, "Reproduced on Safari", "https://servidora.example.com/records/incident?open=incident/" + incID} {
		if !strings.Contains(adf, want) {
			t.Errorf("ADF description missing %q: %s", want, adf)
		}
	}

	// A record of another table isn't an incident, also for an administrator.
	plain := ada.want(201, "POST", nowPath+"task", `{"short_description":"Plain task"}`).at("result", "sys_id").(string)
	ada.want(404, "GET", "/api/servidora/1/gidora/records/incident/"+plain+"/issues", "")
	ada.want(404, "POST", "/api/servidora/1/gidora/records/incident/"+plain+"/issues", `{}`)

	// Update issue in Gidora (including moving to ENG-42), then sync as Mei (readable!).
	fg.mu.Lock()
	issue := fg.issues["10001"]
	issue.Key = "ENG-42"
	issue.ProjectKey = "ENG"
	issue.StatusName = "In Progress"
	issue.StatusCat = "indeterminate"
	issue.Resolution = "Fixed"
	fg.mu.Unlock()

	sam.want(404, "POST", "/api/servidora/1/gidora/issues/"+linkID+"/sync", "")
	synced := mei.want(200, "POST", "/api/servidora/1/gidora/issues/"+linkID+"/sync", "")
	equal(t, "moved key", synced.at("issueKey"), "ENG-42")
	equal(t, "moved url", synced.at("issueUrl"), fg.srv.URL+"/browse/ENG-42")
	equal(t, "synced status", synced.at("statusName"), "In Progress")
	equal(t, "synced category", synced.at("statusCategory"), "indeterminate")
	equal(t, "synced resolution", synced.at("resolutionName"), "Fixed")

	// Delete issue in Gidora -> sync marks deletedInGidora.
	fg.mu.Lock()
	issue.Deleted = true
	fg.mu.Unlock()
	deletedSync := bob.want(200, "POST", "/api/servidora/1/gidora/issues/"+linkID+"/sync", "")
	equal(t, "deletedInGidora", deletedSync.at("deletedInGidora"), true)
	equal(t, "deleted category", deletedSync.at("statusCategory"), "deleted")

	// Mei cannot unlink (403); Sam gets 404; Bob can unlink (204).
	sam.want(404, "DELETE", "/api/servidora/1/gidora/issues/"+linkID, "")
	mei.want(403, "DELETE", "/api/servidora/1/gidora/issues/"+linkID, "")
	bob.want(204, "DELETE", "/api/servidora/1/gidora/issues/"+linkID, "")
	afterUnlink := bob.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "unlinked", len(afterUnlink.at("issues").([]any)), 0)

	// What someone empties isn't sent, and neither is what Bob can't read. A status
	// that Gidora didn't say isn't made up, and errors don't repeat the token.
	path := "/api/servidora/1/gidora/records/incident/" + incID + "/issues"
	sent := func(body string) string {
		bob.want(201, "POST", path, body)
		fg.mu.Lock()
		defer fg.mu.Unlock()
		return fg.lastADF
	}
	if adf := sent(`{"summary":"Safe words","description":""}`); strings.Contains(adf, "Safari") || !strings.Contains(adf, "Checkout returns 500") {
		t.Errorf("sent with an empty description: %s", adf)
	}
	ada.want(201, "POST", nowPath+"sys_user_role", `{"name":"keeper"}`)
	rules := ada.want(200, "GET", tablesPath+"/task/rules", "").at("rules").([]any)
	rules = append(rules, map[string]any{"action": "read", "field": "description", "role": "keeper"})
	encoded, err := json.Marshal(map[string]any{"rules": rules})
	if err != nil {
		t.Fatal(err)
	}
	ada.want(200, "PUT", tablesPath+"/task/rules", string(encoded))
	if adf := sent(`{}`); strings.Contains(adf, "Safari") {
		t.Errorf("sent what Bob can't read: %s", adf)
	}
	fg.mu.Lock()
	fg.reading = func() bool { return false }
	fg.mu.Unlock()
	unknown := bob.want(201, "POST", path, `{}`)
	equal(t, "unknown status", unknown.at("statusName"), "")
	failed := bob.want(502, "POST", "/api/servidora/1/gidora/issues/"+unknown.at("id").(string)+"/sync", "")
	if message := failed.at("error", "message").(string); strings.Contains(message, "secret-token") {
		t.Errorf("the token is in an error: %s", message)
	}
	fg.mu.Lock()
	fg.reading = nil
	fg.mu.Unlock()

	// A table that extends incident works like it, and the page can tell.
	ada.want(201, "POST", tablesPath, `{"name":"security_incident","label":"Security incident","extends":"incident","numberPrefix":"SEC"}`)
	secID := ada.want(201, "POST", nowPath+"security_incident", `{"short_description":"Phishing"}`).at("result", "sys_id").(string)
	ada.want(201, "POST", "/api/servidora/1/gidora/records/security_incident/"+secID+"/issues", `{}`)
	ada.want(200, "GET", "/api/servidora/1/gidora/records/security_incident/"+secID+"/issues", "")
	equal(t, "extends", fmt.Sprint(ada.want(200, "GET", "/api/servidora/1/records/incident/"+secID, "").at("extends")), "[task incident]")

	// Problem table (when H2 adds it) works automatically.
	ada.want(201, "POST", tablesPath, `{"name":"problem","label":"Problem","extends":"task","numberPrefix":"PRB"}`)
	probID := ada.want(201, "POST", nowPath+"problem", `{"short_description":"Memory leak in worker"}`).at("result", "sys_id").(string)
	probBug := ada.want(201, "POST", "/api/servidora/1/gidora/records/problem/"+probID+"/issues", `{"projectKey":"ENG","issueType":"Bug","summary":"Fix worker leak"}`)
	equal(t, "problem issue table", probBug.at("table"), "problem")
	equal(t, "problem issue key", probBug.at("projectKey"), "ENG")

	// Deleting the parent record cascades and removes its Gidora links.
	ada.want(204, "DELETE", nowPath+"problem/"+probID, "")
	var remaining int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM gidora_issues WHERE record_id = $1::uuid", probID).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	equal(t, "cascaded links", remaining, 0)
}

func TestGidoraWebhooks(t *testing.T) {
	t.Parallel()
	fg := newFakeGidora(t, "bot@example.com", "secret-token")
	s := newSiteWith(t, Config{URL: "https://servidora.example.com", GidoraNetworks: loopbackNetworks(t)})
	ada := s.signIn("ada@example.com")

	// Fail-closed when unconfigured or without webhook secret.
	sendHook := func(wantStatus int, body, sig, deliveryID string) reply {
		c := s.anonymous()
		if sig != "" {
			c.header.Set("X-Hub-Signature", sig)
		}
		if deliveryID != "" {
			c.header.Set("X-Atlassian-Webhook-Identifier", deliveryID)
		}
		return c.want(wantStatus, "POST", "/api/servidora/1/gidora/webhook", body)
	}
	sendHook(401, `{"webhookEvent":"gidora:test"}`, "", "")

	// Configure without webhook secret -> still fail-closed.
	ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","apiToken":"secret-token","defaultProject":"OPS"}`, fg.srv.URL))
	sendHook(401, `{"webhookEvent":"gidora:test"}`, "", "")

	// Configure webhook secret.
	secret := "super-secret-webhook-signing-key-123"
	ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","defaultProject":"OPS","webhookSecret":%q}`, fg.srv.URL, secret))

	incID := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Webhook test incident"}`).at("result", "sys_id").(string)
	created := ada.want(201, "POST", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", `{"projectKey":"OPS"}`)
	issueID := created.at("issueId").(string)
	issueKey := created.at("issueKey").(string)

	// Missing or invalid signature rejected with 401.
	testBody := `{"webhookEvent":"gidora:test","timestamp":1000}`
	sendHook(401, testBody, "", "deliv-bad-1")
	sendHook(401, testBody, "sha256=0000000000000000000000000000000000000000000000000000000000000000", "deliv-bad-2")

	// Valid gidora:test succeeds.
	okTest := sendHook(200, testBody, signWebhook(secret, testBody), "deliv-test")
	equal(t, "test status", okTest.at("status"), "ok")

	// Valid jira:issue_updated updates cached status.
	updateBody := fmt.Sprintf(`{"timestamp":2000,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"summary":"Updated title","status":{"name":"In Progress","statusCategory":{"key":"indeterminate"}},"priority":{"name":"Highest"}}}}`, issueID, issueKey)
	upd := sendHook(200, updateBody, signWebhook(secret, updateBody), "deliv-1")
	equal(t, "updated status", upd.at("status"), "ok")
	equal(t, "updated count", upd.at("updated"), 1.0)

	listed := ada.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "cached statusName", listed.at("issues", 0, "statusName"), "In Progress")
	equal(t, "cached statusCategory", listed.at("issues", 0, "statusCategory"), "indeterminate")
	equal(t, "cached summary", listed.at("issues", 0, "summary"), "Updated title")

	// Duplicate X-Atlassian-Webhook-Identifier is deduplicated and ignored.
	dupBody := fmt.Sprintf(`{"timestamp":9999,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"status":{"name":"Done","statusCategory":{"key":"done"}}}}}`, issueID, issueKey)
	dup := sendHook(200, dupBody, signWebhook(secret, dupBody), "deliv-1")
	equal(t, "duplicate status", dup.at("status"), "duplicate")
	listedAfterDup := ada.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "unchanged after dup", listedAfterDup.at("issues", 0, "statusName"), "In Progress")

	// Stale out-of-order timestamp (1500 < 2000) does not overwrite newer state.
	staleBody := fmt.Sprintf(`{"timestamp":1500,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"status":{"name":"To Do","statusCategory":{"key":"new"}}}}}`, issueID, issueKey)
	stale := sendHook(200, staleBody, signWebhook(secret, staleBody), "deliv-2")
	equal(t, "stale updated count", stale.at("updated"), 0.0)
	listedAfterStale := ada.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "unchanged after stale", listedAfterStale.at("issues", 0, "statusName"), "In Progress")

	// Newer status transition to Done with resolution applies.
	doneBody := fmt.Sprintf(`{"timestamp":3000,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"status":{"name":"Done","statusCategory":{"key":"done"}},"resolution":{"name":"Fixed"}}}}`, issueID, issueKey)
	sendHook(200, doneBody, signWebhook(secret, doneBody), "deliv-3")
	listedDone := ada.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "done status", listedDone.at("issues", 0, "statusName"), "Done")
	equal(t, "done category", listedDone.at("issues", 0, "statusCategory"), "done")
	equal(t, "done resolution", listedDone.at("issues", 0, "resolutionName"), "Fixed")

	// Another issue that has the old key by now doesn't change the link.
	otherBody := fmt.Sprintf(`{"timestamp":3500,"webhookEvent":"jira:issue_updated","issue":{"id":"77777","key":%q,"fields":{"summary":"Another"}}}`, issueKey)
	equal(t, "another issue", sendHook(200, otherBody, signWebhook(secret, otherBody), "deliv-other").at("updated"), 0.0)

	// A webhook that comes while the status is read counts, not the older answer.
	fg.mu.Lock()
	fg.reading = func() bool {
		body := fmt.Sprintf(`{"timestamp":3600,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"status":{"name":"Reopened","statusCategory":{"key":"new"}}}}}`, issueID, issueKey)
		sendHook(200, body, signWebhook(secret, body), "deliv-during")
		return true
	}
	fg.mu.Unlock()
	linkID := created.at("id").(string)
	raced := ada.want(200, "POST", "/api/servidora/1/gidora/issues/"+linkID+"/sync", "")
	equal(t, "the newer status", raced.at("statusName"), "Reopened")
	fg.mu.Lock()
	fg.reading = nil
	fg.mu.Unlock()

	// jira:issue_deleted marks deletedInGidora.
	delBody := fmt.Sprintf(`{"timestamp":4000,"webhookEvent":"jira:issue_deleted","issue":{"id":%q,"key":%q}}`, issueID, issueKey)
	sendHook(200, delBody, signWebhook(secret, delBody), "deliv-4")
	listedDel := ada.want(200, "GET", "/api/servidora/1/gidora/records/incident/"+incID+"/issues", "")
	equal(t, "webhook deletedInGidora", listedDel.at("issues", 0, "deletedInGidora"), true)
	equal(t, "webhook deleted category", listedDel.at("issues", 0, "statusCategory"), "deleted")

	// Another Gidora has an issue with the same number. It isn't this one.
	second := newFakeGidora(t, "bot@example.com", "secret-token")
	ada.want(200, "PUT", "/api/servidora/1/gidora/settings", fmt.Sprintf(
		`{"baseUrl":%q,"email":"bot@example.com","apiToken":"secret-token","defaultProject":"OPS"}`, second.srv.URL))
	ada.want(409, "POST", "/api/servidora/1/gidora/issues/"+linkID+"/sync", "")
	equal(t, "calls to the second server", second.calls, 0)
	foreign := fmt.Sprintf(`{"timestamp":5000,"webhookEvent":"jira:issue_updated","issue":{"id":%q,"key":%q,"fields":{"summary":"Payroll"}}}`, issueID, issueKey)
	equal(t, "from the second server", sendHook(200, foreign, signWebhook(secret, foreign), "deliv-5").at("updated"), 0.0)
}
