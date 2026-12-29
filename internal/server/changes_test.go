package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const (
	changesPath = "/api/servidora/1/changes"
	chg         = nowPath + "change_request/"
	maxShown    = 50 // clashes in one answer
)

// network has two agents of one group, and Mei, who isn't one.
func network(t *testing.T) (s *site, ada, bo, cy *client, group string) {
	t.Helper()
	s = newSite(t)
	ada = s.signIn("ada@example.com")
	bo, boID := s.person("Bo")
	cy, cyID := s.person("Cy")
	group = ada.add("sys_user_group", `{"name":"Network"}`)
	role := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	for _, id := range []string{boID, cyID} {
		ada.add("sys_user_grmember", `{"user":"`+id+`","group":"`+group+`"}`)
		ada.add("sys_user_has_role", `{"user":"`+id+`","role":"`+role+`"}`)
	}
	return s, ada, bo, cy, group
}

// state is that of a change as people see it.
func (c *client) state(id string) string {
	c.site.t.Helper()
	return c.want(200, "GET", changesPath+"/"+id, "").at("state").(string)
}

func planOf(group, start, end string) string {
	return fmt.Sprintf(`{"short_description":"New router","assignment_group":"%s","risk":"low","implementation_plan":"Swap it","backout_plan":"Swap back","start_date":"%s","end_date":"%s"}`, group, start, end)
}

func TestNormalChange(t *testing.T) {
	t.Parallel()
	_, ada, bo, cy, group := network(t)
	id := bo.add("change_request", `{"short_description":"New router"}`)
	bo.want(400, "PATCH", chg+id, `{"state":"-4"}`)
	bo.want(400, "PATCH", chg+id, `{"start_date":"2027-01-02 10:00:00","end_date":"2027-01-02 09:00:00"}`)
	bo.want(200, "PATCH", chg+id, planOf(group, "2027-01-02 10:00:00", "2027-01-02 12:00:00"))
	bo.want(409, "PATCH", chg+id, `{"state":"-2"}`)
	bo.want(400, "PATCH", chg+id, `{"state":"1"}`)
	bo.want(200, "PATCH", chg+id, `{"state":"-4"}`)
	equal(t, "assessed by the group, not by who made it", len(bo.waiting()), 0)
	bo.want(409, "PATCH", chg+id, `{"state":"-3"}`)
	bo.want(409, "PATCH", chg+id, `{"backout_plan":"Hope"}`)

	// A refusal sends it back.
	cy.want(204, "POST", cy.first(), no)
	equal(t, "back", bo.state(id), "New")
	bo.want(200, "PATCH", chg+id, `{"backout_plan":"Swap it back","state":"-4"}`)
	cy.want(204, "POST", cy.first(), yes)
	equal(t, "assessed", bo.state(id), "Authorize")
	at := ada.first()
	equal(t, "plan", strings.Contains(fmt.Sprint(ada.want(200, "GET", at, "").at("subject", "facts")), "Swap it back"), true)
	ada.want(204, "POST", at, yes)
	equal(t, "authorized", bo.state(id), "Scheduled")

	task := bo.add("change_task", `{"short_description":"Unplug","change_request":"`+id+`"}`)
	bo.want(200, "PATCH", chg+id, `{"state":"-1"}`)
	bo.want(409, "PATCH", chg+id, `{"state":"0"}`)
	bo.want(200, "PATCH", nowPath+"change_task/"+task, `{"state":"3"}`)
	equal(t, "task", bo.want(200, "GET", nowPath+"change_task/"+task, "").at("result", "active"), "false")
	bo.want(200, "PATCH", chg+id, `{"state":"0"}`)
	bo.want(409, "POST", nowPath+"change_task", `{"change_request":"`+id+`"}`)
	bo.want(400, "PATCH", chg+id, `{"state":"3"}`)
	bo.want(409, "PATCH", chg+id, `{"active":"false"}`)
	bo.want(200, "PATCH", chg+id, `{"state":"3","close_code":"successful","close_notes":"Works"}`)
	end := bo.want(200, "GET", chg+id, "")
	equal(t, "closed", end.at("result", "active"), "false")
	equal(t, "started", end.at("result", "work_start") != "", true)
	equal(t, "nothing more to choose", len(bo.want(200, "GET", changesPath+"/"+id, "").at("next").([]any)), 0)
	bo.want(409, "PATCH", chg+id, `{"state":"-5"}`)
	bo.want(400, "PATCH", chg+id, `{"close_notes":""}`)
	bo.want(200, "PATCH", chg+id, `{"close_notes":"Works well"}`)
}

// What someone may not see is left out before the list ends.
func TestHiddenClashes(t *testing.T) {
	t.Parallel()
	s, _, bo, _, group := network(t)
	mei := s.signIn("mei@example.com")
	add := func(more string) string {
		return bo.add("change_request", strings.TrimSuffix(planOf(group, "2027-01-02 10:00:00", "2027-01-02 12:00:00"), "}")+more+"}")
	}
	hers := `,"opened_by":"` + s.mei + `"`
	id := add(hers)
	for range maxShown + 1 {
		add("")
	}
	seen := add(hers)
	found := mei.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "one", len(found.at("clashes").([]any)), 1)
	equal(t, "hers", found.at("clashes", 0, "id"), seen)
	equal(t, "no more", found.at("more"), false)
	all := bo.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "full", len(all.at("clashes").([]any)), maxShown)
	equal(t, "more", all.at("more"), true)
}

// What a rule hides on the record is hidden here too.
func TestHiddenFieldsOfChanges(t *testing.T) {
	t.Parallel()
	_, ada, bo, cy, group := network(t)
	plan := planOf(group, "2027-01-02 10:00:00", "2027-01-02 12:00:00")
	id, other := bo.add("change_request", plan), bo.add("change_request", plan)
	bo.add("change_task", `{"short_description":"Unplug","change_request":"`+id+`"}`)
	ada.role("planner")
	hide := func(table, field string) { // from all but administrators
		kept := []string{}
		for _, r := range ada.want(200, "GET", tablesPath+"/"+table+"/rules", "").at("rules").([]any) {
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			kept = append(kept, string(data))
		}
		ada.rules(table, strings.Join(append(kept, `{"action":"read","field":"`+field+`","role":"planner"}`), ","))
	}
	seen := cy.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "clash", seen.at("clashes", 0, "name"), "New router")
	equal(t, "same", seen.at("clashes", 0, "same"), true)
	equal(t, "task", seen.at("tasks", 0, "name"), "Unplug")
	for _, field := range []string{"number", "short_description", "state", "assignment_group"} {
		hide("task", field)
	}
	hidden := cy.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "state", hidden.at("state"), "")
	equal(t, "next", len(hidden.at("next").([]any)), 0)
	equal(t, "still found", hidden.at("clashes", 0, "id"), other)
	equal(t, "not the group", hidden.at("clashes", 0, "same"), false)
	for _, key := range []string{"number", "name", "state"} {
		equal(t, "clash "+key, hidden.at("clashes", 0, key), "")
		equal(t, "task "+key, hidden.at("tasks", 0, key), "")
	}
	// The order of tasks doesn't tell which are done or when they are planned.
	first := hidden.at("tasks", 0, "id").(string)
	late := bo.add("change_task", `{"short_description":"Plug in","planned_start_date":"2027-01-02 11:00:00","change_request":"`+id+`"}`)
	ada.want(200, "PATCH", nowPath+"change_task/"+first, `{"state":"3"}`)
	equal(t, "open one first", cy.want(200, "GET", changesPath+"/"+id, "").at("tasks", 0, "id"), late)
	hide("task", "active")
	hide("change_task", "planned_start_date")
	hidden = cy.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "by ID", hidden.at("tasks", 0, "id"), min(first, late))
	for i := range 2 {
		equal(t, "active", hidden.at("tasks", i, "active"), true)
	}
	hide("change_request", "start_date")
	hide("change_task", "change_request")
	hidden = cy.want(200, "GET", changesPath+"/"+id, "")
	equal(t, "no clashes", len(hidden.at("clashes").([]any)), 0)
	equal(t, "no tasks", len(hidden.at("tasks").([]any)), 0)
	equal(t, "administrator", ada.want(200, "GET", changesPath+"/"+id, "").at("clashes", 0, "name"), "New router")
}

// An approved change without its group can't start.
func TestChangeLosesGroup(t *testing.T) {
	t.Parallel()
	_, ada, bo, _, group := network(t)
	template := ada.add("standard_change_template", `{"name":"Restart","implementation_plan":"Press the button","backout_plan":"Press it again"}`)
	id := bo.add("change_request", strings.TrimSuffix(planOf(group, "2027-01-02 10:00:00", "2027-01-02 12:00:00"), "}")+`,"type":"standard","standard_change_template":"`+template+`"}`)
	bo.want(200, "PATCH", chg+id, `{"state":"-2","active":"false"}`)
	equal(t, "still active", bo.want(200, "GET", chg+id, "").at("result", "active"), "true")
	ada.want(204, "DELETE", nowPath+"sys_user_group/"+group, "")
	bo.want(400, "PATCH", chg+id, `{"state":"-1"}`)
	bo.want(200, "PATCH", chg+id, `{"state":"-5"}`)
}

func TestOtherChanges(t *testing.T) {
	t.Parallel()
	s, ada, bo, cy, group := network(t)
	mei := s.signIn("mei@example.com")
	add := func(more, start, end string) string {
		t.Helper()
		return bo.add("change_request", strings.TrimSuffix(planOf(group, start, end), "}")+more+"}")
	}
	// An emergency only needs to be authorized, here by a person.
	settings := "/api/servidora/1/change-settings"
	bo.want(403, "GET", settings, "")
	equal(t, "administrators", ada.want(200, "GET", settings, "").at("authorize"), nil)
	ada.want(400, "PUT", settings, `{}`)
	ada.want(200, "PUT", settings, `{"authorize":null}`)
	bo.want(403, "PUT", settings, `{"authorize":{"who":"person","id":"`+s.mei+`"}}`)
	ada.want(200, "PUT", settings, `{"authorize":{"who":"person","id":"`+s.mei+`"}}`)
	equal(t, "name", ada.want(200, "GET", settings, "").at("authorize", "name"), "Mei Tanaka")
	fire := add(`,"type":"emergency"`, "2027-01-02 10:00:00", "2027-01-02 12:00:00")
	bo.want(200, "PATCH", chg+fire, `{"state":"-3"}`)
	mei.want(404, "GET", changesPath+"/"+fire, "")
	mei.want(204, "POST", mei.first(), yes)
	equal(t, "emergency", bo.state(fire), "Scheduled")

	// A standard change needs a template, and has its plan.
	bo.want(403, "POST", nowPath+"standard_change_template", `{"name":"x","implementation_plan":"x","backout_plan":"x"}`)
	template := ada.add("standard_change_template", `{"name":"Restart","implementation_plan":"Press the button","backout_plan":"Press it again"}`)
	bo.want(400, "POST", nowPath+"change_request", `{"type":"standard"}`)
	bo.want(400, "POST", nowPath+"change_request", `{"standard_change_template":"`+template+`"}`)
	usual := add(`,"type":"standard","standard_change_template":"`+template+`"`, "2027-01-02 11:00:00", "2027-01-02 13:00:00")
	equal(t, "plan", bo.want(200, "GET", chg+usual, "").at("result", "implementation_plan"), "Press the button")
	bo.want(409, "PATCH", chg+usual, `{"implementation_plan":"Something else"}`)
	bo.want(200, "PATCH", chg+usual, `{"state":"-2"}`)
	equal(t, "nobody has to approve", len(cy.waiting())+len(mei.waiting()), 0)

	// Clashes: at the same time, but not right after.
	add("", "2027-01-02 12:00:00", "2027-01-02 13:00:00")
	alone := add("", "2027-02-02 12:00:00", "2027-02-02 13:00:00")
	found := bo.want(200, "GET", changesPath+"/"+fire, "").at("clashes").([]any)
	equal(t, "clashes", len(found), 1)
	equal(t, "same group", found[0].(map[string]any)["same"], true)
	equal(t, "none", len(bo.want(200, "GET", changesPath+"/"+alone, "").at("clashes").([]any)), 0)

	// Cancelling ends the tasks and approvals.
	bo.add("change_task", `{"change_request":"`+alone+`"}`)
	bo.want(200, "PATCH", chg+alone, `{"state":"-4"}`)
	equal(t, "asked", len(cy.waiting()), 1)
	bo.want(200, "PATCH", chg+alone, `{"state":"4"}`)
	equal(t, "nobody is asked any more", len(cy.waiting()), 0)
	equal(t, "task", bo.want(200, "GET", changesPath+"/"+alone, "").at("tasks", 0, "active"), false)
}

// Changes have other states than the tasks they are among.
func TestOwnChoices(t *testing.T) {
	t.Parallel()
	_, ada, bo, _, _ := network(t)
	id := bo.add("change_request", `{"short_description":"New router"}`)
	other := bo.add("task", `{"short_description":"Sweep"}`)
	all := bo.want(200, "GET", nowPath+"task?sysparm_display_value=true&sysparm_query=ORDERBYDESCstate&sysparm_fields=short_description,state", "")
	equal(t, "labels", fmt.Sprint(all.at("result")), "[map[short_description:Sweep state:Open] map[short_description:New router state:New]]")
	equal(t, "found among tasks", len(bo.want(200, "GET", nowPath+"task?sysparm_query=state=-5", "").at("result").([]any)), 1)
	bo.want(400, "PATCH", nowPath+"task/"+other, `{"state":"-4"}`)
	bo.want(400, "POST", nowPath+"task", `{"state":"-5"}`)
	bo.want(400, "PATCH", nowPath+"task/"+id, `{"state":"2"}`)
	bo.want(200, "PATCH", nowPath+"task/"+id, `{"state":"4"}`)
	form := ada.want(200, "GET", "/api/servidora/1/records/change_request", "")
	for _, f := range form.at("fields").([]any) {
		if field := f.(map[string]any); field["name"] == "state" {
			equal(t, "choices", len(field["choices"].([]any)), 8)
			equal(t, "default", field["default"], "-5")
		}
	}
}
