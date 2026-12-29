package server

import (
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

	// Mei (ordinary user) can open an incident and read her own, but not write work_notes.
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

	// Mei still sees her incident, but work_notes is hidden from her.
	meiView := mei.want(200, "GET", nowPath+"incident/"+meiIncID, "")
	if _, leaked := meiView.at("result").(map[string]any)["work_notes"]; leaked {
		t.Fatalf("work_notes leaked to non-agent caller")
	}

	// Admin can delete.
	ada.want(204, "DELETE", nowPath+"incident/"+meiIncID, "")
}
