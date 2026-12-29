package server

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func (c *client) rules(table, rules string) {
	c.site.t.Helper()
	c.want(200, "PUT", tablesPath+"/"+table+"/rules", `{"rules":[`+rules+`]}`)
}

// role makes a role and gives it to people.
func (c *client) role(name string, people ...string) string {
	c.site.t.Helper()
	id := c.add("sys_user_role", `{"name":"`+name+`"}`)
	for _, p := range people {
		c.add("sys_user_has_role", `{"user":"`+p+`","role":"`+id+`"}`)
	}
	return id
}

// Someone who isn't allowed gets nothing, whichever way they read.
func TestReadPaths(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := s.signIn("mei@example.com")
	place := ada.add("place", `{"name":"Secret place"}`)
	open, closed := ada.add("person", `{"name":"Open","city":"`+place+`"}`), ada.add("person", `{"name":"Closed","city":"`+place+`"}`)
	first := ada.add("job", `{"number":"A","title":"Hidden title","cost":5,"state":"1","caller":"`+open+`","notes":"Hidden note"}`)
	second := ada.add("job", `{"number":"B","cost":7,"state":"2","caller":"`+closed+`"}`)

	// Without any rule there is no access.
	mei.want(403, "GET", nowPath+"job", "")
	mei.want(403, "GET", "/api/now/v1/table/job", "")
	mei.want(404, "GET", nowPath+"job/"+first, "")
	mei.want(403, "POST", nowPath+"job", `{"number":"C"}`)
	for _, method := range []string{"PUT", "PATCH", "DELETE"} {
		mei.want(404, method, nowPath+"job/"+first, `{}`)
	}
	mei.want(403, "GET", tablesPath+"/job/rules", "")
	mei.want(403, "PUT", tablesPath+"/job/rules", `{"rules":[]}`)

	// Some records, and not all of their fields.
	ada.role("reader", s.mei)
	ada.role("other")
	ada.rules("job", `{"action":"read","role":"reader","condition":"state=1"},{"action":"read","role":"other"},
		{"action":"read","field":"title","role":"other"},{"action":"read","field":"notes","role":"other"}`)
	ada.rules("person", `{"action":"read","condition":"name=Open"}`)
	list := mei.want(200, "GET", nowPath+"job?sysparm_display_value=all", "")
	equal(t, "count", list.header.Get("X-Total-Count"), "1")
	equal(t, "records", len(list.at("result").([]any)), 1)
	for _, answer := range []reply{list, mei.want(200, "GET", nowPath+"job/"+first+"?sysparm_display_value=all", ""),
		mei.want(200, "GET", nowPath+"job?sysparm_fields=number,title,notes,caller.city.name,caller.city&sysparm_display_value=all", "")} {
		if text := fmt.Sprint(answer.body); strings.Contains(text, "Hidden") || strings.Contains(text, "Secret") || !strings.Contains(text, "number") {
			t.Errorf("the answer is %s", text)
		}
	}
	mei.want(404, "GET", nowPath+"job/"+second, "")
	equal(t, "caller", mei.want(200, "GET", nowPath+"job/"+first+"?sysparm_display_value=true", "").at("result", "caller", "display_value"), "Open")

	// Filters and sorting don't tell either.
	for query, want := range map[string]string{
		"number=B": "", "number=B^NQnumber=A": "A", "cost>6^ORnumber=B": "", "caller.name=Open": "A", "caller.city.name=Secret place": "",
		"caller.city.nameISNOTEMPTY": "", "callerLIKEOpen": "A", "ORDERBYcaller.city.name": "A", "nothing=1": "A",
	} {
		equal(t, query, mei.numbers("sysparm_query", query), want)
	}
	for _, query := range []string{"titleLIKEHidden", "number=A^ORtitle=x", "ORDERBYtitle", "ORDERBYDESCtitle", "numberSAMEAStitle", "titleISEMPTY"} {
		mei.want(403, "GET", nowPath+"job?sysparm_query="+url.QueryEscape(query), "")
	}
	mei.want(403, "GET", nowPath+"job?title=Hidden+title", "")

	// A record that points to one that the person can't read doesn't name it.
	ada.want(200, "PATCH", nowPath+"job/"+first, `{"caller":"`+closed+`"}`)
	hidden := mei.want(200, "GET", nowPath+"job/"+first+"?sysparm_display_value=all&sysparm_fields=caller,caller.name", "")
	equal(t, "name", hidden.at("result", "caller", "display_value"), "")
	equal(t, "field", hidden.at("result", "caller.name", "value"), "")
	equal(t, "not found by it", mei.numbers("caller", "Closed"), "")
	equal(t, "not found by a part", mei.numbers("sysparm_query", "callerLIKEClo"), "")

	// The name itself can be a field that is hidden.
	ada.rules("person", `{"action":"read"},{"action":"read","field":"name","role":"other"}`)
	equal(t, "the ID instead", mei.want(200, "GET", nowPath+"job/"+first+"?sysparm_display_value=true", "").at("result", "caller", "display_value"), closed)
}

func TestWriting(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := s.signIn("mei@example.com")
	ada.role("writer", s.mei)
	closed := ada.add("person", `{"name":"Closed"}`)
	ada.rules("job", `{"action":"read","condition":"state!=10"},{"action":"create","role":"writer","condition":"state=1^cost<100"},
		{"action":"write","role":"writer","condition":"state=1"},{"action":"delete","condition":"title=Rubbish"},
		{"action":"write","field":"cost"},{"action":"write","field":"due","role":"agent"},{"action":"read","field":"opened","role":"agent"},
		{"action":"write","field":"opened","role":"agent"},{"action":"write","field":"notes","role":"agent"}`)

	id := mei.add("job", `{"number":"A","state":"1","cost":5}`)
	equal(t, "created by", ada.want(200, "GET", nowPath+"job/"+id, "").at("result", "sys_created_by"), "mei@example.com")
	mei.want(403, "POST", nowPath+"job", `{"number":"B","state":"2"}`)
	mei.want(403, "POST", nowPath+"job", `{"number":"B","state":"1","cost":100}`)
	for _, field := range []string{`"due":"2026-01-01"`, `"opened":"2026-01-01"`, `"notes":"x"`} {
		answer := mei.want(403, "POST", nowPath+"job", `{"number":"B","state":"1","cost":1,`+field+`}`)
		equal(t, field, strings.Contains(answer.at("error", "detail").(string), "You can't change this field."), true)
		mei.want(403, "PATCH", nowPath+"job/"+id, `{`+field+`}`)
	}
	equal(t, "nothing else was saved", ada.numbers(), "A")
	equal(t, "number of changes", ada.want(200, "GET", nowPath+"job/"+id, "").at("result", "sys_mod_count"), "0")

	// Sending a record back as it was read is fine, except for a hidden field:
	// whether it is different would tell its value.
	mei.want(200, "PUT", nowPath+"job/"+id, `{"number":"A","due":"","cost":"5.00","notes":""}`)
	mei.want(403, "PUT", nowPath+"job/"+id, `{"opened":""}`)
	mei.want(400, "PATCH", nowPath+"job/"+id+"?sysparm_input_display_value=true", `{"caller":"Closed"}`)
	mei.want(400, "PATCH", nowPath+"job/"+id+"?sysparm_input_display_value=true", `{"caller":"Nobody"}`)
	_ = closed

	mei.want(403, "DELETE", nowPath+"job/"+id, "")
	mei.want(200, "PATCH", nowPath+"job/"+id, `{"title":"Rubbish"}`)
	// They may write it into a state in which they can't read it any more.
	gone := mei.want(200, "PATCH", nowPath+"job/"+id, `{"state":"10"}`)
	equal(t, "only the ID", fmt.Sprint(gone.at("result")), "map[sys_id:"+id+"]")
	mei.want(404, "PATCH", nowPath+"job/"+id, `{"state":"1"}`)
	mei.want(404, "DELETE", nowPath+"job/"+id, "")
	ada.want(200, "PATCH", nowPath+"job/"+id, `{"state":"2"}`)
	mei.want(403, "PATCH", nowPath+"job/"+id, `{"state":"1"}`)
	mei.want(204, "DELETE", nowPath+"job/"+id, "")
}

func TestTaskRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	kaiID := s.addUser("kai@example.com", "Kai", false)
	kai := s.signIn("kai@example.com")
	count := func(c *client, table, query string) string {
		t.Helper()
		return c.want(200, "GET", nowPath+table+"?sysparm_query="+url.QueryEscape(query), "").header.Get("X-Total-Count")
	}

	// Kai is an agent through a group. Mei only sees her own tasks.
	group := ada.add("sys_user_group", `{"name":"Network"}`)
	agent := ada.want(200, "GET", nowPath+"sys_user_role?name=agent", "").at("result", 0, "sys_id").(string)
	ada.add("sys_group_has_role", `{"group":"`+group+`","role":"`+agent+`"}`)
	mine := ada.add("task", `{"opened_by":"`+s.mei+`","work_notes":"Secret"}`)
	other := ada.add("task", `{"assignment_group":"`+group+`"}`)
	kai.want(404, "GET", nowPath+"task/"+other, "")
	member := ada.add("sys_user_grmember", `{"user":"`+kaiID+`","group":"`+group+`"}`)
	equal(t, "Kai", count(kai, "task", ""), "2")
	equal(t, "Kai's groups", count(kai, "task", "assignment_groupINjavascript:gs.getUser().getMyGroups()"), "1")
	equal(t, "Mei's groups", count(mei, "task", "assignment_groupINjavascript:gs.getUser().getMyGroups()"), "0")
	equal(t, "Mei", count(mei, "task", ""), "1")
	equal(t, "Mei as herself", count(mei, "task", "opened_by=javascript:gs.getUserID()"), "1")
	notes := func(c *client) any {
		t.Helper()
		return c.want(200, "GET", nowPath+"task/"+mine+"?sysparm_display_value=true", "").at("result", "work_notes")
	}
	equal(t, "Kai reads work notes", strings.Contains(notes(kai).(string), "Secret"), true)
	equal(t, "Mei doesn't", notes(mei), nil)
	mei.want(403, "PATCH", nowPath+"task/"+mine, `{"state":"2"}`)
	kai.want(200, "PATCH", nowPath+"task/"+mine, `{"state":"2"}`)

	// A table that extends another has its rules, until it has its own. They
	// also count in the list of the table above.
	ada.want(201, "POST", tablesPath, `{"name":"case","label":"Case","extends":"task","fields":[{"name":"secret","label":"Secret","type":"yes_no"}]}`)
	ada.want(201, "POST", tablesPath, `{"name":"subcase","label":"Subcase","extends":"case"}`)
	a, b := ada.add("case", `{"secret":true}`), ada.add("subcase", `{}`)
	equal(t, "cases", count(kai, "case", ""), "2")
	equal(t, "tasks", count(kai, "task", ""), "4")
	ada.rules("case", `{"action":"read","role":"agent","condition":"secret=false"}`)
	equal(t, "cases", count(kai, "case", ""), "1")
	equal(t, "tasks", count(kai, "task", ""), "3")
	kai.want(404, "GET", nowPath+"task/"+a, "")
	kai.want(200, "GET", nowPath+"task/"+b, "")
	kai.want(200, "PATCH", nowPath+"case/"+b, `{"secret":true}`) // writing still follows the rules for tasks
	kai.want(404, "GET", nowPath+"task/"+b, "")
	ada.rules("subcase", `{"action":"read"}`)
	equal(t, "Mei reads subcases", count(mei, "task", ""), "2")
	equal(t, "but not cases", count(mei, "case", ""), "1")

	// Without the group there is no role. A group that isn't active gives none.
	ada.want(200, "PATCH", nowPath+"sys_user_group/"+group, `{"active":false}`)
	kai.want(404, "GET", nowPath+"task/"+mine, "")
	ada.want(200, "PATCH", nowPath+"sys_user_group/"+group, `{"active":true}`)
	kai.want(200, "GET", nowPath+"task/"+mine, "")
	ada.want(204, "DELETE", nowPath+"sys_user_group/"+group, "")
	kai.want(404, "GET", nowPath+"task/"+mine, "")
	ada.want(404, "GET", nowPath+"sys_user_grmember/"+member, "") // gone with the group
}

// Nobody gets more rights with the rights that they have.
func TestNoEscalation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	role := ada.role("helper", s.mei)
	group := ada.add("sys_user_group", `{"name":"Network"}`)
	for _, table := range []string{"sys_user", "sys_user_group", "sys_user_role", "sys_user_has_role", "sys_group_has_role", "sys_user_grmember"} {
		answer := ada.want(400, "PUT", tablesPath+"/"+table+"/rules", `{"rules":[{"action":"read"},{"action":"write"}]}`)
		equal(t, table, answer.at("error", "fields", "rules.1.action") != nil, true)
		ada.rules(table, `{"action":"read"}`)
		// Even if such a rule got into the database some other way.
		for _, action := range []string{"create", "write", "delete"} {
			s.exec("INSERT INTO access_rules (table_id, action) SELECT id, $2 FROM tables WHERE name = $1", table, action)
		}
	}
	s.exec("UPDATE tables_revision SET revision = revision + 1")
	mei.want(403, "POST", nowPath+"sys_user_has_role", `{"user":"`+s.mei+`","role":"`+role+`"}`)
	mei.want(403, "POST", nowPath+"sys_user_grmember", `{"user":"`+s.mei+`","group":"`+group+`"}`)
	mei.want(403, "PATCH", nowPath+"sys_user/"+s.ada, `{"email":"mei2@example.com"}`)
	mei.want(403, "PATCH", nowPath+"sys_user/"+s.mei, `{"name":"Mei"}`)
	mei.want(403, "DELETE", nowPath+"sys_user/"+s.ada, "")
	mei.want(403, "PATCH", nowPath+"sys_user_group/"+group, `{"active":true}`)

	// A role can't go while it protects something.
	ada.rules("task", `{"action":"read"},{"action":"read","field":"description","role":"helper"}`)
	ada.want(409, "DELETE", nowPath+"sys_user_role/"+role, "")
	ada.rules("task", `{"action":"read"}`)
	ada.want(204, "DELETE", nowPath+"sys_user_role/"+role, "")
	ada.want(400, "POST", nowPath+"sys_user_role", `{"name":"agent"}`)
	agent := ada.want(200, "GET", nowPath+"sys_user_role?name=agent", "").at("result", 0, "sys_id").(string)
	twice := `{"user":"` + s.mei + `","role":"` + agent + `"}`
	ada.want(201, "POST", nowPath+"sys_user_has_role", twice)
	ada.want(409, "POST", nowPath+"sys_user_has_role", twice)
}

func TestWrongRules(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"case","label":"Case","extends":"task"}`)
	before := fmt.Sprint(ada.want(200, "GET", tablesPath+"/task/rules", "").body)
	for rule, part := range map[string]string{
		`{"action":"look"}`:                                                    "action",
		`{"action":"read","role":"nobody"}`:                                    "role",
		`{"action":"read","field":"nothing"}`:                                  "field",
		`{"action":"delete","field":"state"}`:                                  "action",
		`{"action":"read","field":"state","condition":"state=1"}`:              "condition",
		`{"action":"read","condition":"nothing=1"}`:                            "condition", // a query would leave it out
		`{"action":"read","condition":"state=1^nothing=1"}`:                    "condition",
		`{"action":"read","condition":"state=1^ORopened_by.nothing=1"}`:        "condition",
		`{"action":"read","condition":"state=1^NQ"}`:                           "condition",
		`{"action":"read","condition":"State=1"}`:                              "condition",
		`{"action":"read","condition":"^"}`:                                    "condition",
		`{"action":"read","condition":"ORDERBYstate"}`:                         "condition",
		`{"action":"read","condition":"stateDYNAMICx"}`:                        "condition",
		`{"action":"read","condition":"opened_by=javascript:gs.hasRole('x')"}`: "condition",
	} {
		answer := ada.want(400, "PUT", tablesPath+"/task/rules", `{"rules":[{"action":"read"},`+rule+`]}`)
		equal(t, rule, answer.at("error", "fields", "rules.1."+part) != nil, true)
	}
	ada.want(400, "PUT", tablesPath+"/task/rules", `{}`)
	ada.want(400, "PUT", tablesPath+"/case/rules", `{"rules":[{"action":"read","field":"state"}]}`) // belongs to task
	ada.want(404, "PUT", tablesPath+"/nothing/rules", `{"rules":[]}`)
	equal(t, "the rules are the same", fmt.Sprint(ada.want(200, "GET", tablesPath+"/task/rules", "").body), before)
}
