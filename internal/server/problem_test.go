package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const problemsPath = "/api/servidora/1/problems"

func TestProblemsInheritancePriorityAndStates(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	meta := ada.want(200, "GET", tablesPath+"/problem", "")
	equal(t, "extends", meta.at("extends"), "task")
	equal(t, "prefix", meta.at("numberPrefix"), "PRB")

	// Verify all 9 cells of the 3x3 Impact x Urgency -> Priority lookup matrix.
	matrix := []struct {
		impact, urgency, want string
	}{
		{"1", "1", "1"},
		{"1", "2", "2"},
		{"1", "3", "3"},
		{"2", "1", "2"},
		{"2", "2", "3"},
		{"2", "3", "4"},
		{"3", "1", "3"},
		{"3", "2", "4"},
		{"3", "3", "4"},
	}
	var lastID string
	for i, tc := range matrix {
		created := ada.want(201, "POST", nowPath+"problem", fmt.Sprintf(
			`{"short_description":"Cell %d","impact":"%s","urgency":"%s"}`, i, tc.impact, tc.urgency))
		equal(t, fmt.Sprintf("impact=%s urgency=%s", tc.impact, tc.urgency), created.at("result", "priority"), tc.want)
		equal(t, "number prefix", strings.HasPrefix(created.at("result", "number").(string), "PRB"), true)
		equal(t, "default state", created.at("result", "state"), "101")
		equal(t, "default problem_state", created.at("result", "problem_state"), "101")
		equal(t, "default known_error", created.at("result", "known_error"), "false")
		lastID = created.at("result", "sys_id").(string)
	}

	// Recalculation on update and explicit override on create.
	escalated := ada.want(200, "PATCH", nowPath+"problem/"+lastID, `{"impact":"1","urgency":"1"}`)
	equal(t, "recalculated priority", escalated.at("result", "priority"), "1")
	overridden := ada.want(201, "POST", nowPath+"problem", `{"short_description":"Manual","impact":"3","urgency":"3","priority":"2"}`)
	equal(t, "explicit priority", overridden.at("result", "priority"), "2")

	// Appears in task list with sys_class_name=problem.
	tasks := ada.want(200, "GET", nowPath+"task?sysparm_query=sys_id="+lastID, "")
	equal(t, "task class", tasks.at("result", 0, "sys_class_name"), "problem")

	// State / problem_state / active synchronization and resolved/closed timestamps.
	id := ada.want(201, "POST", nowPath+"problem", `{"short_description":"Memory leak","problem_state":"102"}`).at("result", "sys_id").(string)
	for _, c := range []struct{ send, state, active, resolved, closed string }{
		{`{}`, "102", "true", "", ""},
		{`{"state":"106"}`, "106", "true", s.ada, ""},
		{`{"problem_state":"107"}`, "107", "false", s.ada, s.ada},
		{`{"active":"true"}`, "102", "true", "", ""},
		{`{"active":"false"}`, "107", "false", s.ada, s.ada},
		{`{"state":"103"}`, "103", "true", "", ""},
	} {
		got := ada.want(200, "PATCH", nowPath+"problem/"+id, c.send)
		person := func(name string) string {
			if ref, ok := got.at("result", name).(map[string]any); ok {
				return ref["value"].(string)
			}
			return ""
		}
		equal(t, c.send+": state", got.at("result", "state"), c.state)
		equal(t, c.send+": problem_state", got.at("result", "problem_state"), c.state)
		equal(t, c.send+": active", got.at("result", "active"), c.active)
		equal(t, c.send+": resolved_by", person("resolved_by"), c.resolved)
		equal(t, c.send+": closed_by", person("closed_by"), c.closed)
		equal(t, c.send+": resolved_at", got.at("result", "resolved_at") != "", c.resolved != "")
		equal(t, c.send+": closed_at", got.at("result", "closed_at") != "", c.closed != "")
	}

	// Known-error saved lists and related lists exist in form metadata.
	form := ada.want(200, "GET", appPath+"/problem", "")
	equal(t, "numbers", form.at("numbers"), true)
	lists := names(form.at("lists"), "name")
	if !strings.Contains(lists, "Known errors") || !strings.Contains(lists, "Open problems") {
		t.Fatalf("expected Known errors and Open problems lists, got %q", lists)
	}
	related := names(form.at("related"), "table")
	if !strings.Contains(related, "incident") || !strings.Contains(related, "change_request") {
		t.Fatalf("expected incident and change_request in related tables, got %q", related)
	}
}

func TestProblemsLinkingResolutionAndWorkaround(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	// Create a problem with root cause and workaround, marked as known error.
	prb := ada.want(201, "POST", nowPath+"problem", `{
		"short_description":"VPN drops every 4 hours",
		"cause_notes":"IKE rekey timeout mismatch",
		"workaround":"Reconnect VPN client or run vpn-reset",
		"known_error":"true"
	}`)
	prbID := prb.at("result", "sys_id").(string)
	prbNum := prb.at("result", "number").(string)

	// Known error query returns this problem.
	ke := ada.want(200, "GET", nowPath+"problem?sysparm_query=known_error=true^active=true", "")
	equal(t, "known error count", len(ke.at("result").([]any)), 1)
	equal(t, "known error id", ke.at("result", 0, "sys_id"), prbID)

	// Link multiple incidents in different states:
	// 1. On hold awaiting_problem -> auto-resolved when problem is solved
	// 2. In progress -> stays in progress, gets work_notes
	// 3. Already closed -> untouched
	incAwaiting := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(
		`{"short_description":"Alice VPN drop","state":"3","hold_reason":"awaiting_problem","problem_id":"%s"}`, prbID)).at("result", "sys_id").(string)
	incActive := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(
		`{"short_description":"Bob VPN drop","state":"2","problem_id":"%s"}`, prbID)).at("result", "sys_id").(string)
	incClosed := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(
		`{"short_description":"Carol old drop","state":"7","problem_id":"%s"}`, prbID)).at("result", "sys_id").(string)

	// Link multiple changes (one via problem.rfc, one via change_request.problem_id).
	chgRFC := ada.want(201, "POST", nowPath+"change_request", `{"short_description":"Update VPN gateway config"}`).at("result", "sys_id").(string)
	chgExtra := ada.want(201, "POST", nowPath+"change_request", fmt.Sprintf(`{"short_description":"Roll out VPN client patch","problem_id":"%s"}`, prbID)).at("result", "sys_id").(string)
	ada.want(200, "PATCH", nowPath+"problem/"+prbID, fmt.Sprintf(`{"rfc":"%s"}`, chgRFC))

	// Workflow summary endpoint returns linked incidents, counts, and both changes.
	summary := ada.want(200, "GET", problemsPath+"/"+prbID, "")
	equal(t, "summary state", summary.at("stateValue"), "101")
	equal(t, "summary knownError", summary.at("knownError"), true)
	equal(t, "summary workaround", summary.at("workaround"), "Reconnect VPN client or run vpn-reset")
	equal(t, "summary openIncidents", summary.at("openIncidents"), float64(2))
	equal(t, "summary awaitingCount", summary.at("awaitingCount"), float64(1))
	equal(t, "summary incidents len", len(summary.at("incidents").([]any)), 3)
	equal(t, "summary changes len", len(summary.at("changes").([]any)), 2)
	chgIDs := names(summary.at("changes"), "id")
	if !strings.Contains(chgIDs, chgRFC) || !strings.Contains(chgIDs, chgExtra) {
		t.Fatalf("expected both changes %s and %s, got %q", chgRFC, chgExtra, chgIDs)
	}

	// Share workaround pushes caller-visible comments to the 2 open incidents only.
	shared := ada.want(200, "POST", problemsPath+"/"+prbID+"/workaround", `{"internal":false,"workaround":"Reconnect VPN client or run vpn-reset"}`)
	equal(t, "shared count", shared.at("updated"), float64(2))
	for _, id := range []string{incAwaiting, incActive} {
		got := ada.want(200, "GET", nowPath+"incident/"+id+"?sysparm_display_value=all", "")
		comments := got.at("result", "comments", "display_value").(string)
		if !strings.Contains(comments, prbNum) || !strings.Contains(comments, "vpn-reset") {
			t.Fatalf("incident %s missing workaround comment: %q", id, comments)
		}
	}
	closedComments := ada.want(200, "GET", nowPath+"incident/"+incClosed+"?sysparm_display_value=all", "").at("result", "comments", "display_value").(string)
	equal(t, "closed incident untouched by workaround", closedComments, "")

	// Share workaround fails cleanly when a problem has no workaround.
	emptyPrb := ada.want(201, "POST", nowPath+"problem", `{"short_description":"No workaround yet"}`).at("result", "sys_id").(string)
	ada.want(400, "POST", problemsPath+"/"+emptyPrb+"/workaround", `{"internal":false}`)

	// Solve the problem (state -> 106 Resolved) with fix_notes.
	ada.want(200, "PATCH", nowPath+"problem/"+prbID, `{"state":"106","resolution_code":"fix_applied","fix_notes":"Aligned IKE rekey interval to 8h"}`)

	// 1. Awaiting-problem incident is automatically resolved with close_code, close_notes, comments, and work_notes.
	gotAwaiting := ada.want(200, "GET", nowPath+"incident/"+incAwaiting+"?sysparm_display_value=all", "")
	equal(t, "awaiting state", gotAwaiting.at("result", "state", "value"), "6")
	equal(t, "awaiting incident_state", gotAwaiting.at("result", "incident_state", "value"), "6")
	equal(t, "awaiting hold_reason cleared", gotAwaiting.at("result", "hold_reason", "value"), "")
	equal(t, "awaiting close_code", gotAwaiting.at("result", "close_code", "value"), "solved_permanently")
	equal(t, "awaiting close_notes", gotAwaiting.at("result", "close_notes", "value"), "Aligned IKE rekey interval to 8h")
	equal(t, "awaiting resolved_by", gotAwaiting.at("result", "resolved_by", "value"), s.ada)
	if !strings.Contains(gotAwaiting.at("result", "comments", "display_value").(string), "Aligned IKE rekey interval to 8h") {
		t.Fatalf("awaiting incident missing resolution comment: %q", gotAwaiting.at("result", "comments", "display_value"))
	}
	if !strings.Contains(gotAwaiting.at("result", "work_notes", "display_value").(string), prbNum) {
		t.Fatalf("awaiting incident missing resolution work_note: %q", gotAwaiting.at("result", "work_notes", "display_value"))
	}

	// 2. Other open incident stays In progress (2), gets internal work_notes only.
	gotActive := ada.want(200, "GET", nowPath+"incident/"+incActive+"?sysparm_display_value=all", "")
	equal(t, "active incident stays in progress", gotActive.at("result", "state", "value"), "2")
	if !strings.Contains(gotActive.at("result", "work_notes", "display_value").(string), "Aligned IKE rekey interval to 8h") {
		t.Fatalf("active incident missing work_note: %q", gotActive.at("result", "work_notes", "display_value"))
	}

	// 3. Closed incident stays closed and untouched.
	gotClosed := ada.want(200, "GET", nowPath+"incident/"+incClosed+"?sysparm_display_value=all", "")
	equal(t, "closed incident stays closed", gotClosed.at("result", "state", "value"), "7")
	equal(t, "closed incident no work_notes", gotClosed.at("result", "work_notes", "display_value"), "")

	// Moving 106 -> 107 (Closed) does NOT duplicate propagation notes.
	var notesBefore int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM journal_entries WHERE record_id = $1::uuid`, incActive).Scan(&notesBefore); err != nil {
		t.Fatal(err)
	}
	ada.want(200, "PATCH", nowPath+"problem/"+prbID, `{"state":"107"}`)
	var notesAfter int
	if err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM journal_entries WHERE record_id = $1::uuid`, incActive).Scan(&notesAfter); err != nil {
		t.Fatal(err)
	}
	equal(t, "no duplicate journal entries on 106->107", notesAfter, notesBefore)

	// Reopening and resolving again propagates the new fix.
	ada.want(200, "PATCH", nowPath+"problem/"+prbID, `{"state":"102"}`)
	ada.want(200, "PATCH", nowPath+"problem/"+prbID, `{"state":"106","fix_notes":"Second patch"}`)
	gotActiveAgain := ada.want(200, "GET", nowPath+"incident/"+incActive+"?sysparm_display_value=all", "")
	if !strings.Contains(gotActiveAgain.at("result", "work_notes", "display_value").(string), "Second patch") {
		t.Fatalf("re-resolved problem did not notify active incident: %q", gotActiveAgain.at("result", "work_notes", "display_value"))
	}

	// A resolution without a fix doesn't resolve awaiting incidents. It only adds work_notes.
	for _, code := range []string{"duplicate", "canceled"} {
		dupPrb := ada.want(201, "POST", nowPath+"problem", `{"short_description":"Duplicate issue"}`).at("result", "sys_id").(string)
		incDup := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(
			`{"short_description":"Waiting on dup","state":"3","hold_reason":"awaiting_problem","problem_id":"%s"}`, dupPrb)).at("result", "sys_id").(string)
		ada.want(200, "PATCH", nowPath+"problem/"+dupPrb, `{"state":"107","resolution_code":"`+code+`"}`)
		gotDup := ada.want(200, "GET", nowPath+"incident/"+incDup+"?sysparm_display_value=all", "")
		equal(t, code+" problem leaves awaiting incident on hold", gotDup.at("result", "state", "value"), "3")
		if !strings.Contains(gotDup.at("result", "work_notes", "display_value").(string), code) {
			t.Fatalf("%s closure missing work_note: %q", code, gotDup.at("result", "work_notes", "display_value"))
		}
	}

	// Deleting a problem clears incident.problem_id and change_request.problem_id cleanly.
	ada.want(204, "DELETE", nowPath+"problem/"+prbID, "")
	equal(t, "incident problem_id cleared", ada.want(200, "GET", nowPath+"incident/"+incActive, "").at("result", "problem_id"), "")
	equal(t, "change problem_id cleared", ada.want(200, "GET", nowPath+"change_request/"+chgExtra, "").at("result", "problem_id"), "")
	for table, id := range map[string]string{"incident": incActive, "change_request": chgExtra} {
		last := ada.want(200, "GET", appPath+"/"+table+"/"+id+"/history", "")
		equal(t, table+" history", last.at("changes", 0, "fields", 0, "field"), "problem_id")
		equal(t, table+" old problem", last.at("changes", 0, "fields", 0, "old", "value"), prbID)
	}
}

func TestProblemsAccessRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")

	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, bobID, agentRole))

	// Bob (agent) can create, read, update problems and share workarounds, but cannot delete.
	prb := bob.want(201, "POST", nowPath+"problem", `{"short_description":"DNS recursion failure","workaround":"Use secondary resolver","known_error":"true"}`)
	prbID := prb.at("result", "sys_id").(string)
	bob.want(200, "GET", nowPath+"problem/"+prbID, "")
	bob.want(200, "GET", problemsPath+"/"+prbID, "")
	bob.want(200, "PATCH", nowPath+"problem/"+prbID, `{"cause_notes":"Upstream forwarder cache overflow"}`)
	bob.want(403, "DELETE", nowPath+"problem/"+prbID, "")

	// Mei (ordinary user) cannot list, read, create, edit, or reach workflow endpoints on problems.
	mei.want(403, "GET", nowPath+"problem", "")
	mei.want(403, "POST", nowPath+"problem", `{"short_description":"Unauthorized"}`)
	mei.want(404, "GET", nowPath+"problem/"+prbID, "")
	mei.want(404, "GET", problemsPath+"/"+prbID, "")
	mei.want(404, "POST", problemsPath+"/"+prbID+"/workaround", `{"internal":false}`)

	// Mei opens an incident; Bob links it to the problem and puts it On hold awaiting_problem.
	meiInc := mei.want(201, "POST", nowPath+"incident", `{"short_description":"Cannot resolve hosts"}`).at("result", "sys_id").(string)
	bob.want(200, "PATCH", nowPath+"incident/"+meiInc, fmt.Sprintf(`{"problem_id":"%s","state":"3","hold_reason":"awaiting_problem"}`, prbID))

	// Mei's incident does NOT leak the problem's name or fields (she cannot read problem).
	meiHidden := mei.want(200, "GET", nowPath+"incident/"+meiInc+"?sysparm_display_value=all&sysparm_fields=problem_id,problem_id.short_description", "")
	equal(t, "problem_id display_value hidden from caller", meiHidden.at("result", "problem_id", "display_value"), "")
	equal(t, "problem_id.short_description hidden from caller", meiHidden.at("result", "problem_id.short_description", "value"), "")

	// When Bob shares the workaround and resolves the problem, Mei still receives the caller-visible comments.
	bob.want(200, "POST", problemsPath+"/"+prbID+"/workaround", `{"internal":false,"workaround":"Use secondary resolver"}`)
	bob.want(200, "PATCH", nowPath+"problem/"+prbID, `{"state":"106","fix_notes":"Increased forwarder cache"}`)
	meiView := mei.want(200, "GET", nowPath+"incident/"+meiInc+"?sysparm_display_value=all", "")
	equal(t, "mei incident resolved", meiView.at("result", "state", "value"), "6")
	comments := meiView.at("result", "comments", "display_value").(string)
	if !strings.Contains(comments, "Use secondary resolver") || !strings.Contains(comments, "Increased forwarder cache") {
		t.Fatalf("expected workaround and resolution in caller comments, got %q", comments)
	}
	if _, leaked := meiView.at("result").(map[string]any)["work_notes"]; leaked {
		t.Fatalf("work_notes leaked to non-agent caller")
	}

	// Read-only problem role cannot share workaround (403).
	readOnlyID := s.addUser("viewer@example.com", "Viewer", false)
	viewer := s.signIn("viewer@example.com")
	ada.role("problem_viewer")
	viewerRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=problem_viewer", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, readOnlyID, viewerRole))
	ada.rules("problem", `{"action":"read","role":"agent"},{"action":"create","role":"agent"},{"action":"write","role":"agent"},{"action":"read","role":"problem_viewer"}`)
	viewerSummary := viewer.want(200, "GET", problemsPath+"/"+prbID, "")
	equal(t, "viewer write false", viewerSummary.at("write"), false)
	equal(t, "viewer next empty", len(viewerSummary.at("next").([]any)), 0)
	viewer.want(403, "POST", problemsPath+"/"+prbID+"/workaround", `{"internal":false}`)

	// Field-level read restriction on workaround hides it and blocks sharing it.
	ada.rules("problem", `{"action":"read","role":"agent"},{"action":"create","role":"agent"},{"action":"write","role":"agent"},{"action":"read","role":"problem_viewer"},{"action":"read","field":"workaround","role":"problem_viewer"}`)
	equal(t, "workaround hidden from bob by field rule", bob.want(200, "GET", problemsPath+"/"+prbID, "").at("workaround"), "")
	bob.want(403, "POST", problemsPath+"/"+prbID+"/workaround", `{"internal":false}`)

	// Admin can delete.
	ada.want(204, "DELETE", nowPath+"problem/"+prbID, "")
}

// The page of a problem shows no more than the records themselves.
func TestProblemsHideFields(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	agent := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")
	role := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", `{"user":"`+agent+`","role":"`+role+`"}`)
	ada.role("other")

	prb := ada.want(201, "POST", nowPath+"problem", `{"short_description":"Leak","workaround":"Use the other door"}`).at("result", "sys_id").(string)
	add := func(name, group string) string {
		t.Helper()
		return ada.want(201, "POST", nowPath+"incident", `{"short_description":"`+name+`","category":"`+group+`","problem_id":"`+prb+`","state":"2"}`).at("result", "sys_id").(string)
	}
	seen, hidden := add("Seen", "software"), add("Hidden", "network")
	notes := func(id, field string) string {
		t.Helper()
		return ada.want(200, "GET", nowPath+"incident/"+id+"?sysparm_display_value=all", "").at("result", field, "display_value").(string)
	}

	// Bob may change both, but read only one. The other doesn't stop sharing.
	ada.rules("incident", `{"action":"read","role":"agent","condition":"category=software"},{"action":"write","role":"agent"},{"action":"create","role":"agent"}`)
	for _, unclear := range []string{`{}`, `{"internal":null}`, `null`, `{"internal":"true"}`} {
		bob.want(400, "POST", problemsPath+"/"+prb+"/workaround", unclear)
	}
	// Nobody shares a text that they haven't read.
	bob.want(409, "POST", problemsPath+"/"+prb+"/workaround", `{"internal":true,"workaround":"Use the window"}`)
	bob.want(409, "POST", problemsPath+"/"+prb+"/workaround", `{"internal":true}`)
	equal(t, "shared", bob.want(200, "POST", problemsPath+"/"+prb+"/workaround", `{"internal":true,"workaround":"Use the other door"}`).at("updated"), 1.0)
	equal(t, "no comment", notes(seen, "comments"), "")
	if !strings.Contains(notes(seen, "work_notes"), "Use the other door") {
		t.Errorf("work notes = %q", notes(seen, "work_notes"))
	}
	equal(t, "nothing for the hidden one", notes(hidden, "work_notes"), "")
	v := bob.want(200, "GET", problemsPath+"/"+prb, "")
	equal(t, "incidents", names(v.at("incidents"), "name"), "Seen")
	equal(t, "open", v.at("openIncidents"), 1.0)
	equal(t, "may add", v.at("newIncident"), true)

	// The order doesn't tell a priority that Bob can't read.
	ada.want(200, "PATCH", nowPath+"incident/"+max(seen, hidden), `{"impact":"1","urgency":"1"}`)
	ada.rules("incident", `{"action":"read","role":"agent"},{"action":"write","role":"agent"}`)
	equal(t, "urgent first", bob.want(200, "GET", problemsPath+"/"+prb, "").at("incidents", 0, "id"), max(seen, hidden))
	var rules []string
	for _, r := range ada.want(200, "GET", tablesPath+"/task/rules", "").at("rules").([]any) {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, string(data))
	}
	ada.rules("task", strings.Join(append(rules, `{"action":"read","field":"priority","role":"other"}`), ","))
	equal(t, "by ID", bob.want(200, "GET", problemsPath+"/"+prb, "").at("incidents", 0, "id"), min(seen, hidden))

	ada.rules("incident", `{"action":"read","role":"agent"},{"action":"write","role":"agent"},{"action":"read","field":"problem_id","role":"other"}`)
	v = bob.want(200, "GET", problemsPath+"/"+prb, "")
	equal(t, "links are hidden", len(v.at("incidents").([]any)), 0)
	equal(t, "no count", v.at("openIncidents"), 0.0)
	equal(t, "may not add", v.at("newIncident"), false)
	equal(t, "Ada sees them", len(ada.want(200, "GET", problemsPath+"/"+prb, "").at("incidents").([]any)), 2)

	// Without a state, nothing would go on.
	bob.want(400, "PATCH", nowPath+"problem/"+prb, `{"state":""}`)
	bob.want(400, "PATCH", nowPath+"problem/"+prb, `{"problem_state":""}`)
}

// An incident that someone links to another problem while this one is resolved
// isn't resolved with it. The reason why one was resolved before doesn't stay.
func TestProblemResolvesOnlyItsIncidents(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	problem := func(name string) string {
		t.Helper()
		return ada.want(201, "POST", nowPath+"problem", `{"short_description":"`+name+`"}`).at("result", "sys_id").(string)
	}
	a, b := problem("A"), problem("B")
	waits := func() string {
		t.Helper()
		return ada.want(201, "POST", nowPath+"incident", `{"short_description":"Waits","state":"3","hold_reason":"awaiting_problem","close_code":"not_reproducible","problem_id":"`+a+`"}`).at("result", "sys_id").(string)
	}
	moved, stays := waits(), waits()

	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	for _, sql := range []string{"UPDATE records.task SET version = version + 1 WHERE id = $1::uuid", "UPDATE records.incident SET problem_id = '" + b + "' WHERE id = $1::uuid"} {
		if _, err := tx.Exec(t.Context(), sql, moved); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(t.Context(), "PATCH", s.url+nowPath+"problem/"+a, strings.NewReader(`{"state":"106","fix_notes":"Fixed"}`))
		if err == nil {
			var res *http.Response
			if res, err = ada.http.Do(req); err == nil {
				_ = res.Body.Close()
			}
		}
		done <- err
	}()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := s.db.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	equal(t, "problem", ada.want(200, "GET", nowPath+"problem/"+a, "").at("result", "state"), "106")
	equal(t, "moved", ada.want(200, "GET", nowPath+"incident/"+moved, "").at("result", "state"), "3")
	got := ada.want(200, "GET", nowPath+"incident/"+stays, "")
	equal(t, "stays", got.at("result", "state"), "6")
	equal(t, "why", got.at("result", "close_code"), "solved_permanently")
}
