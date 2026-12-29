package server

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestTasks(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"outage","label":"Outage","extends":"task","numberPrefix":"OUT","fields":[
		{"name":"place","label":"Place","type":"text","mandatory":true},{"name":"cause","label":"Cause","type":"reference","table":"outage"}]}`)
	ada.want(201, "POST", tablesPath, `{"name":"fire","label":"Fire","extends":"outage","fields":[{"name":"engines","label":"Engines","type":"number"}]}`)

	group := ada.add("sys_user_group", `{"name":"Network"}`)
	task := ada.want(201, "POST", nowPath+"task", `{"short_description":"Order paper"}`)
	for name, want := range map[string]any{"number": "TASK0000001", "state": "1", "priority": "3", "active": "true", "sys_class_name": "task"} {
		equal(t, name, task.at("result", name), want)
	}
	equal(t, "opened by", task.at("result", "opened_by", "value"), s.ada)
	equal(t, "opened", task.at("result", "opened_at"), task.at("result", "sys_created_on"))
	equal(t, "not opened", ada.want(201, "POST", nowPath+"task", `{"number":"MINE","opened_at":"","active":false}`).at("result", "opened_at"), "")

	outage := ada.add("outage", `{"place":"Rome","assignment_group":"`+group+`","assigned_to":"`+s.mei+`"}`)
	fire := ada.want(201, "POST", nowPath+"fire", `{"place":"Oslo","engines":2,"cause":"`+outage+`","short_description":"Fire"}`)
	id := fire.at("result", "sys_id").(string)
	equal(t, "class", fire.at("result", "sys_class_name"), "fire")
	equal(t, "number of the nearest table", fire.at("result", "number"), "OUT0000002")
	ada.want(400, "POST", nowPath+"fire", `{"engines":2}`) // the place is mandatory

	// One list has them all, and each table has its own and those below it.
	numbers := func(table, query string) string {
		t.Helper()
		var all []string
		answer := ada.want(200, "GET", nowPath+table+"?"+query, "")
		for _, r := range answer.at("result").([]any) {
			all = append(all, r.(map[string]any)["number"].(string))
		}
		equal(t, "count", answer.header.Get("X-Total-Count"), fmt.Sprint(len(all)))
		return strings.Join(all, " ")
	}
	equal(t, "tasks", numbers("task", ""), "TASK0000001 MINE OUT0000001 OUT0000002")
	equal(t, "outages", numbers("outage", ""), "OUT0000001 OUT0000002")
	equal(t, "fires", numbers("fire", "place=Oslo&engines=2&state=1"), "OUT0000002")
	equal(t, "one class", numbers("task", "sys_class_name=outage"), "OUT0000001")
	equal(t, "through a reference", numbers("fire", "cause.place=Rome&cause.assigned_to.name=Mei+Tanaka"), "OUT0000002")
	equal(t, "assigned", numbers("task", "assignment_group=Network"), "OUT0000001")
	ada.want(404, "GET", nowPath+"outage/"+task.at("result", "sys_id").(string), "")
	ada.want(404, "DELETE", nowPath+"fire/"+outage, "")

	shown := ada.want(200, "GET", nowPath+"fire/"+id+"?sysparm_display_value=true&sysparm_exclude_reference_link=true", "")
	equal(t, "cause", shown.at("result", "cause"), "OUT0000001")
	equal(t, "class", shown.at("result", "sys_class_name"), "Fire")

	// A change through any of its tables is one change of the record.
	ada.want(200, "PATCH", nowPath+"fire/"+id, `{"engines":3,"place":"Bergen","state":"2"}`)
	ada.want(200, "PATCH", nowPath+"task/"+id, `{"state":"3","engines":9}`)
	ada.want(200, "PATCH", nowPath+"outage/"+id, `{"state":"3"}`)
	now := ada.want(200, "GET", nowPath+"fire/"+id, "")
	equal(t, "engines", now.at("result", "engines"), "3")
	equal(t, "place", now.at("result", "place"), "Bergen")
	equal(t, "changes", now.at("result", "sys_mod_count"), "2")

	// Deleting through the table above takes the whole record away.
	ada.want(200, "PATCH", nowPath+"task/"+task.at("result", "sys_id").(string), `{"parent":"`+outage+`"}`)
	ada.want(204, "DELETE", nowPath+"task/"+outage, "")
	now = ada.want(200, "GET", nowPath+"fire/"+id, "")
	equal(t, "cause", now.at("result", "cause"), "")
	equal(t, "changes", now.at("result", "sys_mod_count"), "3")
	equal(t, "parent", ada.want(200, "GET", nowPath+"task/"+task.at("result", "sys_id").(string), "").at("result", "parent"), "")
	equal(t, "what is left", numbers("outage", ""), "OUT0000002")
}

// People's records are their accounts.
func TestPeople(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	person := ada.want(200, "GET", nowPath+"sys_user/"+s.mei, "")
	equal(t, "email", person.at("result", "email"), "mei@example.com")
	equal(t, "active", person.at("result", "active"), "true")
	for name := range person.at("result").(map[string]any) {
		if strings.Contains(name, "password") || strings.Contains(name, "administrator") {
			t.Errorf("%s is visible", name)
		}
	}
	kai := ada.want(201, "POST", nowPath+"sys_user", `{"name":"Kai","email":"KAI@example.com","administrator":true,"password_hash":"x"}`)
	equal(t, "small letters", kai.at("result", "email"), "kai@example.com")
	s.anonymous().want(401, "POST", sessionPath, details("kai@example.com", password))
	for body, detail := range map[string]string{
		`{"name":"Eve","email":"mei@example.com"}`: "email: Another record has this value.",
		`{"name":"Eve","email":"eve"}`:             "email: Enter an email address.",
		`{"email":"eve@example.com"}`:              "name: Enter a value.",
	} {
		equal(t, body, ada.want(400, "POST", nowPath+"sys_user", body).at("error", "detail"), detail)
	}
	equal(t, "signed in", mei.who(), "mei@example.com")
	program := s.withToken("mei@example.com", mei.want(201, "POST", tokensPath, `{"name":"Program"}`).at("token").(string))
	program.want(200, "GET", sessionPath, "")
	found := ada.want(200, "GET", nowPath+"sys_user?sys_created_on="+strings.ReplaceAll(person.at("result", "sys_created_on").(string), " ", "+")+"&email=mei@example.com", "")
	equal(t, "found by its time", len(found.at("result").([]any)), 1)
	ada.want(200, "PATCH", nowPath+"sys_user/"+s.mei, `{"active":false}`)
	equal(t, "signed in after", mei.who(), "")
	ada.want(200, "PATCH", nowPath+"sys_user/"+s.mei, `{"active":true}`)
	equal(t, "active again, but not signed in", mei.who(), "")
	program.want(401, "GET", tokensPath, "")
	s.signIn("mei@example.com")

	// Someone in several fields of a task leaves it with one change.
	task := ada.add("task", `{"assigned_to":"`+s.mei+`","closed_by":"`+s.mei+`"}`)
	ada.want(204, "DELETE", nowPath+"sys_user/"+s.mei, "")
	left := ada.want(200, "GET", nowPath+"task/"+task, "")
	equal(t, "changes", left.at("result", "sys_mod_count"), "1")
	equal(t, "assigned to", left.at("result", "assigned_to"), "")
	equal(t, "closed by", left.at("result", "closed_by"), "")
	var administrators int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM users WHERE administrator").Scan(&administrators); err != nil || administrators != 1 {
		t.Errorf("there are %d administrators, %v", administrators, err)
	}
}

// Tasks that point to each other are deleted at the same moment.
func TestDeleteAtOnce(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	for range 5 {
		a := ada.add("task", `{}`)
		b := ada.add("task", `{"parent":"`+a+`"}`)
		ada.want(200, "PATCH", nowPath+"task/"+a, `{"parent":"`+b+`"}`)
		var wg sync.WaitGroup
		for _, id := range []string{a, b} {
			wg.Go(func() { ada.want(204, "DELETE", nowPath+"task/"+id, "") })
		}
		wg.Wait()
	}
}
