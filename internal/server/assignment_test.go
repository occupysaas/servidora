package server

import (
	"fmt"
	"testing"
)

func TestAssignmentRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	add := func(table, body string) reply { return ada.want(201, "POST", nowPath+table, body) }
	id := func(r reply) string { return r.at("result", "sys_id").(string) }
	network, desk := id(add("sys_user_group", `{"name":"Network"}`)), id(add("sys_user_group", `{"name":"Desk"}`))
	person := ada.want(200, "GET", nowPath+"sys_user?sysparm_query=email=mei@example.com", "").at("result", 0, "sys_id").(string)
	rules := func(table string) string { return tablesPath + "/" + table + "/assignment-rules" }
	who := func(r reply) string {
		seen := ada.want(200, "GET", nowPath+"task/"+id(r)+"?sysparm_display_value=true&sysparm_exclude_reference_link=true", "")
		return fmt.Sprint(seen.at("result", "assignment_group"), "/", seen.at("result", "assigned_to") != "")
	}

	mei.want(403, "GET", rules("incident"), "")
	mei.want(403, "PUT", rules("incident"), `{"rules":[]}`)
	s.anonymous().want(401, "GET", rules("incident"), "")
	ada.want(404, "GET", rules("nothing"), "")
	ada.want(400, "PUT", rules("cmdb_ci"), `{"rules":[]}`)

	list := fmt.Sprintf(`[{"name":"Network","condition":"category=network","group":%q,"active":true},
		{"name":"Off","group":%q,"person":%q,"active":false},
		{"name":"Urgent","condition":"priority=1","group":%q,"person":%q,"active":true}]`, network, network, person, desk, person)
	set := ada.want(200, "PUT", rules("incident"), `{"rules":`+list+`,"was":[]}`)
	equal(t, "name of the group", set.at("names", network), "Network")
	ada.want(409, "PUT", rules("incident"), `{"rules":[],"was":[]}`)
	ada.want(200, "PUT", rules("task"), fmt.Sprintf(`{"rules":[{"name":"Rest","group":%q,"active":true}]}`, desk))
	for part, rule := range map[string]string{
		"name":      fmt.Sprintf(`{"name":" ","group":%q}`, desk),
		"group":     `{"name":"Nobody"}`,
		"person":    fmt.Sprintf(`{"name":"A group isn't a person","person":%q}`, desk),
		"condition": fmt.Sprintf(`{"name":"No field","condition":"nothing=1","group":%q}`, desk),
	} {
		if ada.want(400, "PUT", rules("task"), `{"rules":[`+rule+`]}`).at("error", "fields", "rules.0."+part) == nil {
			t.Errorf("%s: no message", rule)
		}
	}

	// The table's own rules come first, and the first that fits counts. The
	// priority comes from the impact and the urgency before that.
	equal(t, "by category", who(add("incident", `{"short_description":"a","category":"network","impact":"1","urgency":"1"}`)), "Network/false")
	equal(t, "by priority", who(add("incident", `{"short_description":"b","impact":"1","urgency":"1"}`)), "Desk/true")
	rest := add("incident", `{"short_description":"c"}`)
	equal(t, "from above", who(rest), "Desk/false")
	equal(t, "chosen", who(add("incident", fmt.Sprintf(`{"short_description":"d","category":"network","assignment_group":%q}`, desk))), "Desk/false")
	equal(t, "closed", who(add("incident", `{"short_description":"e","category":"network","state":"7","active":"false"}`)), "/false")

	// Whoever empties the group means it. The next change counts again.
	change := func(r reply, body string) { ada.want(200, "PATCH", nowPath+"incident/"+id(r), body) }
	change(rest, `{"category":"network"}`)
	equal(t, "stays", who(rest), "Desk/false")
	change(rest, `{"assignment_group":""}`)
	equal(t, "emptied", who(rest), "/false")
	change(rest, `{"short_description":"other"}`)
	equal(t, "changed later", who(rest), "Network/false")

	// A group that isn't active or there any more is skipped. Its rule can stay.
	ada.want(200, "PATCH", nowPath+"sys_user_group/"+network, `{"active":"false"}`)
	equal(t, "inactive", who(add("incident", `{"short_description":"f","category":"network"}`)), "Desk/false")
	ada.want(204, "DELETE", nowPath+"sys_user_group/"+network, "")
	equal(t, "deleted", who(add("incident", `{"short_description":"g","category":"network"}`)), "Desk/false")
	left := ada.want(200, "GET", rules("incident"), "")
	equal(t, "names of deleted ones", left.at("names", network), nil)
	ada.want(200, "PUT", rules("incident"), `{"rules":`+list+`}`)
	off := fmt.Sprintf(`{"rules":[{"name":"Network","group":%q,"active":false}]}`, network)
	ada.want(200, "PUT", rules("incident"), off)
	ada.want(200, "PUT", rules("incident"), `{"rules":[]}`)
	ada.want(400, "PUT", rules("incident"), off)

	// Save rules see the group that came out.
	ada.want(200, "PUT", tablesPath+"/incident/save-rules", fmt.Sprintf(`{"rules":[{"name":"For the desk","when":"both","condition":"assignment_group=%s","action":"set","field":"description","value":"Desk has it","active":true}]}`, desk))
	equal(t, "rule after rule", add("incident", `{"short_description":"h"}`).at("result", "description"), "Desk has it")

	// The group of a change is part of its plan. A rule doesn't stop it from going
	// back to New.
	plan := id(add("change_request", `{"short_description":"Switch","type":"normal"}`))
	if _, err := s.db.Exec(t.Context(), "UPDATE records.change_request SET stage = '-2' WHERE id = $1::uuid", plan); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(t.Context(), "UPDATE records.task SET state = '-2', assignment_group = NULL WHERE id = $1::uuid", plan); err != nil {
		t.Fatal(err)
	}
	ada.want(200, "PATCH", nowPath+"change_request/"+plan, `{"state":"-5"}`)
	ada.want(200, "PATCH", nowPath+"change_request/"+plan, `{"short_description":"New switch"}`)
	equal(t, "new again", ada.want(200, "GET", nowPath+"change_request/"+plan+"?sysparm_exclude_reference_link=true", "").at("result", "assignment_group"), desk)
}
