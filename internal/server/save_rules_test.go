package server

import "testing"

func TestSaveRulesLifecycleAndAccess(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Create a table extending task to verify both own and inherited save rules.
	ada.want(201, "POST", tablesPath, `{
		"name": "x_ticket",
		"label": "Ticket",
		"extends": "task",
		"numberPrefix": "TKT",
		"fields": [
			{"name": "resolution", "label": "Resolution", "type": "text", "maxLength": 500},
			{"name": "severity", "label": "Severity", "type": "choice", "choices": [
				{"value": "high", "label": "High", "active": true},
				{"value": "low", "label": "Low", "active": true}
			]}
		]
	}`)

	// Only administrators can read or replace save rules.
	mei.want(403, "GET", tablesPath+"/x_ticket/save-rules", "")
	mei.want(403, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[]}`)
	s.anonymous().want(401, "GET", tablesPath+"/x_ticket/save-rules", "")
	s.anonymous().want(401, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[]}`)

	// Protected identity tables refuse save rules.
	ada.want(400, "PUT", tablesPath+"/sys_user/save-rules", `{"rules":[{"name":"bad","when":"create","action":"require","field":"name","active":true}]}`)

	// Configure save rules on base task (inherited by x_ticket):
	// 1) Default assigned_to to me on create when priority=1
	ada.want(200, "PUT", tablesPath+"/task/save-rules", `{"rules":[
		{"name":"Assign critical to creator","when":"create","condition":"priority=1","action":"default","field":"assigned_to","value":"me","active":true}
	]}`)

	// Configure save rules on x_ticket:
	// 1) Set priority=1 whenever severity=high (create or update)
	// 2) Require resolution when state=3 (Done)
	ada.want(200, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[
		{"name":"Escalate high severity","when":"both","condition":"severity=high","action":"set","field":"priority","value":"1","active":true},
		{"name":"Require resolution when done","when":"both","condition":"state=3","action":"require","field":"resolution","active":true}
	]}`)

	// Invalid rule update fails with 400 and preserves previous rules.
	ada.want(400, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[{"name":"Bad field","when":"both","action":"require","field":"nonexistent","active":true}]}`)
	ada.want(400, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[{"name":"Bad cond","when":"both","condition":"unknown_col=1","action":"require","field":"resolution","active":true}]}`)
	ada.want(400, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[{"name":"Bad choice","when":"both","action":"set","field":"severity","value":"bogus","active":true}]}`)
	equal(t, "preserved rules", len(ada.want(200, "GET", tablesPath+"/x_ticket/save-rules", "").at("rules").([]any)), 2)

	// Create a high-severity ticket -> x_ticket rule sets priority=1!
	hi := ada.want(201, "POST", nowPath+"x_ticket", `{"short_description":"Core outage","severity":"high"}`)
	hiID := hi.at("result", "sys_id").(string)
	equal(t, "set priority=1", hi.at("result", "priority"), "1")

	// Create a critical task directly -> inherited default rule sets assigned_to=ada unless explicit.
	crit := ada.want(201, "POST", nowPath+"x_ticket", `{"short_description":"Critical P1","priority":"1"}`)
	equal(t, "default assigned_to=me", crit.at("result", "assigned_to", "value"), s.ada)
	explicit := ada.want(201, "POST", nowPath+"x_ticket", `{"short_description":"Assigned to Mei","priority":"1","assigned_to":"`+s.mei+`"}`)
	equal(t, "respects explicit assigned_to", explicit.at("result", "assigned_to", "value"), s.mei)

	// Transition to state=3 (Done) without resolution is rejected by require rule.
	errResp := ada.want(400, "PATCH", nowPath+"x_ticket/"+hiID, `{"state":"3"}`)
	if errResp.at("error", "fields", "resolution") == nil {
		t.Fatalf("expected resolution field error, got %v", errResp.body)
	}

	// Providing resolution satisfies require rule and succeeds.
	done := ada.want(200, "PATCH", nowPath+"x_ticket/"+hiID, `{"state":"3","resolution":"Rolled back config"}`)
	equal(t, "state=3", done.at("result", "state"), "3")
	equal(t, "resolution saved", done.at("result", "resolution"), "Rolled back config")

	// What a rule changes is in the history like any other change.
	low := ada.want(201, "POST", nowPath+"x_ticket", `{"short_description":"Slow page","severity":"low","priority":"3"}`).at("result", "sys_id").(string)
	ada.want(200, "PATCH", nowPath+"x_ticket/"+low, `{"severity":"high"}`)
	var old, now string
	if err := s.db.QueryRow(t.Context(), `SELECT h.old_value, h.new_value FROM record_history h JOIN fields f ON f.id = h.field_id
		WHERE h.record_id = $1::uuid AND f.name = 'priority'`, low).Scan(&old, &now); err != nil {
		t.Fatal(err)
	}
	equal(t, "history", old+" to "+now, "3 to 1")

	// Only what comes out is in the history, not what was there in between.
	ada.want(201, "POST", tablesPath, `{"name":"x_person","label":"Person","fields":[{"name":"name","label":"Name","type":"text","maxLength":50}]}`)
	ada.want(200, "PUT", tablesPath+"/x_person/save-rules", `{"rules":[{"name":"Same","when":"update","action":"set","field":"name","value":"Fixed","active":true}]}`)
	person := ada.want(201, "POST", nowPath+"x_person", `{"name":"Fixed"}`).at("result", "sys_id").(string)
	ada.want(200, "PATCH", nowPath+"x_person/"+person, `{"name":"Other"}`)
	var lines int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM record_history WHERE record_id = $1::uuid", person).Scan(&lines); err != nil {
		t.Fatal(err)
	}
	equal(t, "nothing changed in the end", lines, 0)

	// A rule can fill in a field that needs a value. Values are stored as in records.
	ada.want(201, "POST", tablesPath, `{"name":"x_plan","label":"Plan","fields":[
		{"name":"name","label":"Name","type":"text","maxLength":50,"mandatory":true},{"name":"day","label":"Day","type":"date","mandatory":true},{"name":"ok","label":"OK","type":"yes_no"}]}`)
	ada.want(400, "PUT", tablesPath+"/x_plan/save-rules", `{"rules":[{"name":"Never empty","when":"both","action":"default","field":"ok","value":"true","active":true}]}`)
	ada.want(200, "PUT", tablesPath+"/x_plan/save-rules", `{"rules":[{"name":"Day","when":"both","condition":"name=party","action":"default","field":"day","value":"2026-12-31T23:30:00-05:00","active":true}]}`)
	equal(t, "day", ada.want(201, "POST", nowPath+"x_plan", `{"name":"party"}`).at("result", "day"), "2027-01-01")
	ada.want(400, "POST", nowPath+"x_plan", `{"name":"work"}`)
	work := ada.want(201, "POST", nowPath+"x_plan", `{"name":"work","day":"2026-01-02"}`).at("result", "sys_id").(string)
	ada.want(400, "PATCH", nowPath+"x_plan/"+work, `{"day":""}`)
	equal(t, "emptied", ada.want(200, "PATCH", nowPath+"x_plan/"+work, `{"name":"party","day":""}`).at("result", "day"), "2027-01-01")

	// The rules count for records saved through a table above too.
	other := ada.want(201, "POST", nowPath+"x_ticket", `{"short_description":"Other","severity":"low"}`).at("result", "sys_id").(string)
	ada.want(400, "PATCH", nowPath+"task/"+other, `{"state":"3"}`)

	// Nobody overwrites the rules of someone else unknowingly, and the log has them.
	ada.want(409, "PUT", tablesPath+"/x_ticket/save-rules", `{"rules":[],"was":[]}`)
	var logged int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM admin_log WHERE action = 'save_rules_changed'").Scan(&logged); err != nil {
		t.Fatal(err)
	}
	equal(t, "log entries", logged, 4)

	// Approvals decide who can do what, too.
	ada.want(400, "PUT", tablesPath+"/sysapproval_approver/save-rules", `{"rules":[{"name":"Approve","when":"create","action":"set","field":"state","value":"approved","active":true}]}`)
}

// The rules that go with a table's records see what a save rule sets.
func TestSaveRulesAndRequests(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(200, "PUT", tablesPath+"/sc_task/save-rules", `{"rules":[{"name":"Close","when":"update","condition":"short_description=close me","action":"set","field":"state","value":"3","active":true}]}`)
	id := ada.want(201, "POST", nowPath+"sc_task", `{"short_description":"open"}`).at("result", "sys_id").(string)
	done := ada.want(200, "PATCH", nowPath+"sc_task/"+id, `{"short_description":"close me"}`)
	equal(t, "state", done.at("result", "state"), "3")
	equal(t, "active follows", done.at("result", "active"), "false")
}
