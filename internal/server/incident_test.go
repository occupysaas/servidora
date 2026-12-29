package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestIncidentsPriorityMatrixAndInheritance(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	// Verify incident table metadata and inheritance from task.
	meta := ada.want(200, "GET", tablesPath+"/incident", "")
	equal(t, "extends", meta.at("extends"), "task")
	equal(t, "prefix", meta.at("numberPrefix"), "INC")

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
		created := ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(
			`{"short_description":"Cell %d","impact":"%s","urgency":"%s"}`, i, tc.impact, tc.urgency))
		equal(t, fmt.Sprintf("impact=%s urgency=%s", tc.impact, tc.urgency), created.at("result", "priority"), tc.want)
		equal(t, "number prefix", strings.HasPrefix(created.at("result", "number").(string), "INC"), true)
		equal(t, "default state", created.at("result", "incident_state"), "1")
		equal(t, "default caller", created.at("result", "caller_id", "value"), s.ada)
		lastID = created.at("result", "sys_id").(string)
	}

	// Updating impact/urgency without explicit priority recalculates priority.
	escalated := ada.want(200, "PATCH", nowPath+"incident/"+lastID, `{"impact":"1","urgency":"1"}`)
	equal(t, "recalculated priority", escalated.at("result", "priority"), "1")

	// Explicit priority override is respected on create and update.
	overridden := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Manual","impact":"3","urgency":"3","priority":"2"}`)
	equal(t, "explicit priority", overridden.at("result", "priority"), "2")

	// Incident appears in base task list with sys_class_name=incident.
	tasks := ada.want(200, "GET", nowPath+"task?sysparm_query=sys_id="+lastID, "")
	equal(t, "task class", tasks.at("result", 0, "sys_class_name"), "incident")

	// Saved lists exist on incident for the T6 forms & lists UI.
	form := ada.want(200, "GET", appPath+"/incident", "")
	equal(t, "numbers", form.at("numbers"), true)
	lists := form.at("lists").([]any)
	if len(lists) < 3 {
		t.Fatalf("expected seeded saved lists on incident, got %d", len(lists))
	}
}

func TestIncidentsAccessRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")

	// Grant bob the built-in agent role.
	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, bobID, agentRole))

	// Mei (ordinary user) can open an incident and read their own, but not write work_notes.
	meiInc := mei.want(201, "POST", nowPath+"incident", `{"short_description":"Laptop won't boot","impact":"2","urgency":"1"}`)
	meiIncID := meiInc.at("result", "sys_id").(string)
	equal(t, "mei priority", meiInc.at("result", "priority"), "2")
	equal(t, "mei caller", meiInc.at("result", "caller_id", "value"), s.mei)
	mei.want(403, "POST", nowPath+"incident", `{"short_description":"Sneaky","work_notes":"internal"}`)

	// Sam (another ordinary user) cannot see Mei's incident.
	samList := sam.want(200, "GET", nowPath+"incident", "")
	equal(t, "sam sees none", len(samList.at("result").([]any)), 0)
	sam.want(404, "GET", nowPath+"incident/"+meiIncID, "")

	// Bob (agent) can read and update Mei's incident, including internal work_notes, but cannot delete.
	bob.want(200, "GET", nowPath+"incident/"+meiIncID, "")
	bob.want(200, "PATCH", nowPath+"incident/"+meiIncID, `{"incident_state":"2","work_notes":"Checking SSD SMART status"}`)
	bob.want(403, "DELETE", nowPath+"incident/"+meiIncID, "")

	// Mei still sees that incident, but work_notes is hidden.
	meiView := mei.want(200, "GET", nowPath+"incident/"+meiIncID, "")
	if _, leaked := meiView.at("result").(map[string]any)["work_notes"]; leaked {
		t.Fatalf("work_notes leaked to non-agent caller")
	}

	// Admin can delete.
	ada.want(204, "DELETE", nowPath+"incident/"+meiIncID, "")
}

// Programs send the state, incident_state or active. The others follow.
func TestIncidentStates(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	id := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Printer","incident_state":"2"}`).at("result", "sys_id").(string)
	for _, c := range []struct{ send, state, active, resolved, closed string }{
		{`{}`, "2", "true", "", ""},
		{`{"state":"6"}`, "6", "true", s.ada, ""},
		{`{"incident_state":"7"}`, "7", "false", s.ada, s.ada},
		{`{"active":"true"}`, "2", "true", "", ""},
		{`{"active":"false"}`, "7", "false", s.ada, s.ada},
		{`{"state":"3"}`, "3", "true", "", ""},
		{`{"state":"8","active":"false"}`, "8", "false", "", s.ada},
	} {
		got := ada.want(200, "PATCH", nowPath+"incident/"+id, c.send)
		person := func(name string) string {
			if ref, ok := got.at("result", name).(map[string]any); ok {
				return ref["value"].(string)
			}
			return ""
		}
		equal(t, c.send+": state", got.at("result", "state"), c.state)
		equal(t, c.send+": incident_state", got.at("result", "incident_state"), c.state)
		equal(t, c.send+": active", got.at("result", "active"), c.active)
		equal(t, c.send+": resolved_by", person("resolved_by"), c.resolved)
		equal(t, c.send+": closed_by", person("closed_by"), c.closed)
		equal(t, c.send+": resolved_at", got.at("result", "resolved_at") != "", c.resolved != "")
		equal(t, c.send+": closed_at", got.at("result", "closed_at") != "", c.closed != "")
	}
	for _, c := range []struct{ send, state, active string }{
		{`"active":false`, "7", "false"},
		{`"state":"7","active":true`, "7", "false"},
		{`"state":"7","incident_state":"2","active":true`, "7", "false"},
		{`"incident_state":"6"`, "6", "true"},
		{`"state":"1","active":"true","incident_state":"1"`, "1", "true"},
	} {
		got := ada.want(201, "POST", nowPath+"incident", `{"short_description":"New",`+c.send+`}`)
		equal(t, "new, "+c.send, fmt.Sprint(got.at("result", "state"), got.at("result", "incident_state"), got.at("result", "active")), c.state+c.state+c.active)
		equal(t, "new, closed, "+c.send, got.at("result", "closed_at") != "", c.active == "false")
	}
	// Someone's own rule closes it properly too, even if the person chose a state.
	rules := ada.want(200, "GET", tablesPath+"/incident/save-rules", "").at("rules").([]any)
	more, err := json.Marshal(append(rules, map[string]any{"name": "Spam", "when": "both", "condition": "short_description=spam", "action": "set", "field": "state", "value": "7", "active": true}))
	if err != nil {
		t.Fatal(err)
	}
	ada.want(200, "PUT", tablesPath+"/incident/save-rules", `{"rules":`+string(more)+`}`)
	spam := ada.want(200, "PATCH", nowPath+"incident/"+id, `{"short_description":"spam","state":"2"}`)
	equal(t, "closed by a rule", fmt.Sprint(spam.at("result", "state"), spam.at("result", "incident_state"), spam.at("result", "active")), "77false")
	id = ada.want(201, "POST", nowPath+"incident", `{"short_description":"Printer"}`).at("result", "sys_id").(string)
	// Tasks of other kinds keep their own states.
	task := ada.want(201, "POST", nowPath+"task", `{"short_description":"Plain","state":"3"}`)
	equal(t, "task", task.at("result", "active"), "true")

	// The priority that follows is in the history.
	ada.want(200, "PATCH", nowPath+"incident/"+id, `{"impact":"1","urgency":"1"}`)
	var now string
	if err := s.db.QueryRow(t.Context(), `SELECT h.new_value FROM record_history h JOIN fields f ON f.id = h.field_id
		WHERE h.record_id = $1::uuid AND f.name = 'priority'`, id).Scan(&now); err != nil {
		t.Fatal(err)
	}
	equal(t, "history", now, "1")
}
