package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/portal"
)

const portalPath = "/api/servidora/1/portal"

func TestPortalAuthAndBranding(t *testing.T) {
	t.Parallel()
	s := newSiteWith(t, Config{
		Portal: portal.Branding{
			Name:         "Acme Support",
			Logo:         "/assets/acme.svg",
			Color:        "#1f9d57",
			KnowledgeURL: "https://kb.example.com",
		},
	})

	// Anonymous visitors can only read branding; every other portal endpoint requires sign-in.
	anon := s.anonymous()
	brand := anon.want(200, "GET", portalPath+"/branding", "")
	equal(t, "brand name", brand.at("name"), "Acme Support")
	equal(t, "brand logo", brand.at("logo"), "/assets/acme.svg")
	equal(t, "brand color", brand.at("color"), "#1f9d57")
	equal(t, "knowledge url", brand.at("knowledgeUrl"), "https://kb.example.com")

	anon.want(401, "GET", portalPath+"/home", "")
	anon.want(401, "GET", portalPath+"/tickets", "")
	anon.want(401, "POST", portalPath+"/incidents", `{"shortDescription":"VPN down"}`)
	anon.want(401, "GET", portalPath+"/incidents/00000000000000000000000000000000", "")

	// Session exposes staff=true for admins and agents, and staff=false for ordinary requesters.
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	equal(t, "admin staff", ada.want(200, "GET", sessionPath, "").at("user", "staff"), true)
	equal(t, "requester staff", mei.want(200, "GET", sessionPath, "").at("user", "staff"), false)

	// Granting the agent role turns staff=true.
	agentID := s.addUser("agent@example.com", "Alex Agent", false)
	var agentRoleID string
	if err := s.db.QueryRow(t.Context(), "SELECT replace(id::text, '-', '') FROM records.sys_user_role WHERE name = 'agent'").Scan(&agentRoleID); err != nil {
		t.Fatal(err)
	}
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":%q,"role":%q}`, agentID, agentRoleID))
	agent := s.signIn("agent@example.com")
	equal(t, "agent staff", agent.want(200, "GET", sessionPath, "").at("user", "staff"), true)
}

func TestPortalIncidentLifecycleAndIsolation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Other", false)
	sam := s.signIn("sam@example.com")

	// Home reports capabilities and incident form choices.
	home := mei.want(200, "GET", portalPath+"/home", "")
	equal(t, "openTickets initially 0", home.at("openTickets"), float64(0))
	equal(t, "waitingApprovals initially 0", home.at("waitingApprovals"), float64(0))
	equal(t, "canReportProblem", home.at("canReportProblem"), true)
	cats := home.at("incidentForm", "categories").([]any)
	if len(cats) == 0 {
		t.Fatal("expected incident categories in portal home")
	}

	// Validation errors are returned cleanly.
	bad := mei.want(400, "POST", portalPath+"/incidents", `{"shortDescription":"   ","category":"nope","urgency":"99"}`)
	equal(t, "shortDescription error", bad.at("error", "fields", "shortDescription") != nil, true)
	equal(t, "category error", bad.at("error", "fields", "category") != nil, true)
	equal(t, "urgency error", bad.at("error", "fields", "urgency") != nil, true)

	// Mei reports a problem via the portal.
	created := mei.want(201, "POST", portalPath+"/incidents", `{
		"shortDescription": "VPN drops every ten minutes",
		"description": "Disconnects on Wi-Fi with error 412.",
		"category": "network",
		"urgency": "1"
	}`)
	incID := created.at("id").(string)
	incNum := created.at("number").(string)
	if !strings.HasPrefix(incNum, "INC") {
		t.Fatalf("unexpected incident number %q", incNum)
	}

	// Staff posts a private work_note and a public comment, and attaches an internal file.
	incJournal := fmt.Sprintf("/api/servidora/1/records/incident/%s/journal", incID)
	ada.want(201, "POST", incJournal, `{"field":"work_notes","body":"TOP_SECRET_STAFF_WORK_NOTE"}`)
	ada.want(201, "POST", incJournal, `{"field":"comments","body":"We are checking the VPN gateway."}`)
	incFiles := fmt.Sprintf("/api/servidora/1/records/incident/%s/files", incID)
	ada.uploadRaw(201, incFiles, "router-secret.txt", []byte("SECRET\n"), map[string]string{"internal": "true"})
	for _, path := range []string{incJournal, incFiles} {
		raw, _ := json.Marshal(mei.want(200, "GET", path, "").body)
		if strings.Contains(string(raw), "TOP_SECRET") || strings.Contains(string(raw), "router-secret") {
			t.Fatalf("%s has what only staff may see: %s", path, raw)
		}
	}

	// Mei views her incident through the portal API: sees her fields & derived priority (impact=3, urgency=1 -> priority 3 = Medium),
	// and NEVER sees work_notes anywhere in the response.
	detail := mei.want(200, "GET", portalPath+"/incidents/"+incID, "")
	rawDetail, _ := json.Marshal(detail.body)
	if strings.Contains(string(rawDetail), "TOP_SECRET_STAFF_WORK_NOTE") || strings.Contains(string(rawDetail), "work_notes") {
		t.Fatalf("portal incident detail leaked internal note: %s", rawDetail)
	}
	equal(t, "number", detail.at("number"), incNum)
	equal(t, "shortDescription", detail.at("shortDescription"), "VPN drops every ten minutes")
	equal(t, "category", detail.at("category"), "Network")
	equal(t, "urgency", detail.at("urgency"), "High")
	equal(t, "priority", detail.at("priority"), "Medium")
	equal(t, "state", detail.at("state"), "New")
	equal(t, "active", detail.at("active"), true)

	// Cross-user isolation: Sam gets 404 on Mei's incident, and cannot list it in his portal tickets.
	sam.want(404, "GET", portalPath+"/incidents/"+incID, "")
	sam.want(404, "GET", portalPath+"/incidents/not-a-valid-id", "")
	samTickets := sam.want(200, "GET", portalPath+"/tickets", "")
	equal(t, "sam total tickets", samTickets.at("total"), float64(0))

	// Sam opens his own incident; Mei must not see Sam's incident either.
	samCreated := sam.want(201, "POST", portalPath+"/incidents", `{"shortDescription":"Printer jammed"}`)
	samIncID := samCreated.at("id").(string)
	mei.want(404, "GET", portalPath+"/incidents/"+samIncID, "")

	// Mei submits a catalog request, so her unified portal tickets list has both an incident and a request.
	catItemID := ada.want(201, "POST", nowPath+"sc_cat_item", `{"name":"USB-C Dock","active":true}`).at("result", "sys_id").(string)
	reqID := mei.want(201, "POST", "/api/servidora/1/requests", fmt.Sprintf(`{"items":[{"item":%q,"answers":{}}]}`, catItemID)).at("id").(string)

	// Mei's portal home counts both open tickets (1 incident + 1 request).
	homeNow := mei.want(200, "GET", portalPath+"/home", "")
	equal(t, "mei openTickets", homeNow.at("openTickets"), float64(2))

	// Unified list, kind filtering, status filtering, and text search.
	allTickets := mei.want(200, "GET", portalPath+"/tickets", "")
	equal(t, "all total", allTickets.at("total"), float64(2))
	equal(t, "open count", allTickets.at("openCount"), float64(2))
	equal(t, "closed count", allTickets.at("closedCount"), float64(0))

	onlyInc := mei.want(200, "GET", portalPath+"/tickets?kind=incident", "")
	equal(t, "only incident total", onlyInc.at("total"), float64(1))
	equal(t, "only incident id", onlyInc.at("tickets", 0, "id"), incID)

	onlyReq := mei.want(200, "GET", portalPath+"/tickets?kind=request", "")
	equal(t, "only request total", onlyReq.at("total"), float64(1))
	equal(t, "only request id", onlyReq.at("tickets", 0, "id"), reqID)

	searched := mei.want(200, "GET", portalPath+"/tickets?text=vpn", "")
	equal(t, "search total", searched.at("total"), float64(1))
	equal(t, "search id", searched.at("tickets", 0, "id"), incID)

	// Close Mei's incident as staff -> now status=closed returns it and status=open excludes it.
	ada.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"7","close_code":"solved_permanently","close_notes":"Replaced VPN certificate."}`)
	closedTickets := mei.want(200, "GET", portalPath+"/tickets?status=closed", "")
	equal(t, "closed total", closedTickets.at("total"), float64(1))
	equal(t, "closed id", closedTickets.at("tickets", 0, "id"), incID)
	openTickets := mei.want(200, "GET", portalPath+"/tickets?status=open", "")
	equal(t, "open total after close", openTickets.at("total"), float64(1))
	equal(t, "open id after close", openTickets.at("tickets", 0, "id"), reqID)

	closedDetail := mei.want(200, "GET", portalPath+"/incidents/"+incID, "")
	equal(t, "closed active", closedDetail.at("active"), false)
	equal(t, "close code", closedDetail.at("closeCode"), "Solved (permanently)")
	equal(t, "close notes", closedDetail.at("closeNotes"), "Replaced VPN certificate.")

	// Invalid query parameters return 400.
	mei.want(400, "GET", portalPath+"/tickets?kind=task", "")
	mei.want(400, "GET", portalPath+"/tickets?status=pending", "")
	mei.want(400, "GET", portalPath+"/tickets?offset=-1", "")

	// Even when admin visits /portal/tickets, it returns only Ada's own tickets (0), never Mei's or Sam's.
	adaTickets := ada.want(200, "GET", portalPath+"/tickets", "")
	equal(t, "admin own portal tickets", adaTickets.at("total"), float64(0))
}

func TestPortalWaitingApprovalsAndT4CreateEnforcement(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("bo@example.com", "Bo Requester", false)
	bo := s.signIn("bo@example.com")

	// Create a catalog item requiring Mei's approval.
	itemID := ada.want(201, "POST", nowPath+"sc_cat_item", `{"name":"Studio Monitor","active":true}`).at("result", "sys_id").(string)
	ada.want(200, "PUT", fmt.Sprintf("/api/servidora/1/catalog/%s/approval", itemID), fmt.Sprintf(`{"approval":{"who":"person","id":%q}}`, s.mei))

	// Bo requests the item -> Mei's portal home shows 1 waiting approval.
	bo.want(201, "POST", "/api/servidora/1/requests", fmt.Sprintf(`{"items":[{"item":%q,"answers":{}}]}`, itemID))
	equal(t, "mei waiting approvals", mei.want(200, "GET", portalPath+"/home", "").at("waitingApprovals"), float64(1))
	equal(t, "bo waiting approvals", bo.want(200, "GET", portalPath+"/home", "").at("waitingApprovals"), float64(0))

	// Remove the public incident create access rule -> Mei gets canReportProblem=false and 403 on POST /portal/incidents.
	s.exec(`DELETE FROM access_rules WHERE table_id = (SELECT id FROM tables WHERE name = 'incident') AND action = 'create' AND role_id IS NULL`)
	s.exec(`UPDATE tables_revision SET revision = revision + 1`)
	equal(t, "canReportProblem after revoke", mei.want(200, "GET", portalPath+"/home", "").at("canReportProblem"), false)
	mei.want(403, "POST", portalPath+"/incidents", `{"shortDescription":"Should be refused"}`)
}

// The portal never shows more than the rules of the tables allow, also not of
// what someone reported.
func TestPortalFollowsRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	sam := s.addUser("sam@example.com", "Sam Other", false)

	mine := mei.want(201, "POST", portalPath+"/incidents", `{"shortDescription":"My keyboard","description":"Coffee","urgency":"1"}`).at("id").(string)
	forSam := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(`{"short_description":"Sam's laptop","caller_id":%q,"opened_by":%q}`, sam, s.mei)).at("result", "sys_id").(string)
	list := mei.want(200, "GET", portalPath+"/tickets", "")
	equal(t, "reported for others too", list.at("total"), 2.0)
	if got := mei.want(200, "GET", portalPath+"/tickets?offset=1", "").at("tickets").([]any); len(got) != 1 {
		t.Errorf("after the first there are %d tickets, want 1", len(got))
	}

	// Only callers may read them now, and nobody but agents the summary.
	ada.rules("incident", `{"action":"create"},{"action":"read","condition":"caller_id=javascript:gs.getUserID()"},{"action":"read","field":"category","role":"agent"}`)
	list = mei.want(200, "GET", portalPath+"/tickets", "")
	equal(t, "only as the caller", list.at("total"), 1.0)
	equal(t, "her own", list.at("tickets", 0, "id"), mine)
	equal(t, "hidden in the list", list.at("tickets", 0, "category"), "")
	equal(t, "count", mei.want(200, "GET", portalPath+"/home", "").at("openTickets"), 1.0)
	mei.want(404, "GET", portalPath+"/incidents/"+forSam, "")
	equal(t, "hidden in the details", mei.want(200, "GET", portalPath+"/incidents/"+mine, "").at("category"), "")
}

// A problem from the portal goes through the same save and assignment rules as
// any other incident.
func TestPortalSavesLikeAnyone(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.want(200, "PUT", tablesPath+"/incident/save-rules", `{"rules":[{"name":"Say more","when":"create","action":"require","field":"description","active":true}]}`)
	refused := mei.want(400, "POST", portalPath+"/incidents", `{"shortDescription":"Help"}`)
	if refused.at("error", "fields", "description") == nil {
		t.Errorf("the refusal doesn't name the field: %v", refused.body)
	}
	mei.want(201, "POST", portalPath+"/incidents", `{"shortDescription":"Help","description":"The screen is black"}`)
}
