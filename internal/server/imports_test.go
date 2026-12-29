package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
)

const importsPath = "/api/servidora/1/imports"

func TestImports(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	mei.want(403, "POST", importsPath+"/preview", `{"table":"task","format":"csv","content":"short_description\nHello"}`)
	mei.want(403, "POST", importsPath+"/run", `{"table":"task","format":"csv","content":"short_description\nHello"}`)
	s.anonymous().want(401, "POST", importsPath+"/preview", `{}`)

	send := func(table, format, content string, mapping map[string]string, match []string, check bool) reply {
		t.Helper()
		body, err := json.Marshal(map[string]any{"table": table, "format": format, "content": content, "mapping": mapping, "match": match, "check": check})
		if err != nil {
			t.Fatal(err)
		}
		return ada.want(200, "POST", importsPath+"/run", string(body))
	}
	counts := func(r reply) string {
		return fmt.Sprint(r.at("created"), " ", r.at("updated"), " ", r.at("failed"), " ", r.at("problems"))
	}

	// What a file has.
	id := "0123456789abcdef0123456789abcdef"
	groups := "\ufeffsys_id;Name;Extra\n" + id + ";Platform;x\nold-2;Desk;y\n"
	body, _ := json.Marshal(map[string]any{"table": "sys_user_group", "format": "csv", "content": groups})
	seen := ada.want(200, "POST", importsPath+"/preview", string(body))
	equal(t, "rows", seen.at("rows"), 2.0)
	equal(t, "columns", names(seen.at("columns"), "name"), "sys_id Name Extra")
	equal(t, "suggestion", seen.at("columns", 1, "field"), "name")
	equal(t, "says which", fmt.Sprint(seen.at("columns", 0, "match"), seen.at("columns", 1, "match")), "true false")
	equal(t, "sample", seen.at("columns", 0, "sample", 1), "old-2")

	// A check saves nothing. A record keeps its ID, and a second time it is the same.
	mapping, match := map[string]string{"Name": "name"}, []string{"sys_id"}
	equal(t, "check", counts(send("sys_user_group", "csv", groups, mapping, match, true)), "2 0 0 []")
	ada.want(404, "GET", nowPath+"sys_user_group/"+id, "")
	equal(t, "first", counts(send("sys_user_group", "csv", groups, mapping, match, false)), "2 0 0 []")
	equal(t, "kept ID", ada.want(200, "GET", nowPath+"sys_user_group/"+id, "").at("result", "name"), "Platform")
	equal(t, "second", counts(send("sys_user_group", "csv", groups, mapping, match, false)), "0 2 0 []")

	// References: by ID, by what the other file called it, by name, by email address.
	// Choices by label. One bad row doesn't stop the others.
	tasks := `{"result":[
		{"sys_id":"t1","short_description":"By ID","assignment_group":{"link":"x","value":"` + strings.ToUpper(id) + `"},"priority":"High"},
		{"sys_id":"t2","short_description":"By key","assignment_group":"old-2","assigned_to":"MEI@example.com","priority":1},
		{"sys_id":"t3","short_description":"By name","assignment_group":"Desk"},
		{"sys_id":"t4","short_description":"Wrong","assignment_group":"Nobody"},
		{"sys_id":"t5","short_description":"Wrong too","priority":"Huge"}]}`
	mapping = map[string]string{"short_description": "short_description", "assignment_group": "assignment_group", "assigned_to": "assigned_to", "priority": "priority"}
	first := send("task", "json", tasks, mapping, match, false)
	equal(t, "tasks", counts(first), "3 0 2 [map[row:4 text:Assignment group: There is no such record.] map[row:5 text:Priority: This isn't one of the choices.]]")
	find := func(title string) reply {
		return ada.want(200, "GET", nowPath+"task?sysparm_display_value=true&sysparm_query=short_description="+strings.ReplaceAll(title, " ", "%20"), "")
	}
	equal(t, "by ID", find("By ID").at("result", 0, "assignment_group", "display_value"), "Platform")
	equal(t, "label", find("By ID").at("result", 0, "priority"), "High")
	equal(t, "by key", find("By key").at("result", 0, "assignment_group", "display_value"), "Desk")
	equal(t, "by email", find("By key").at("result", 0, "assigned_to", "display_value"), "Mei Tanaka")
	equal(t, "by name", find("By name").at("result", 0, "assignment_group", "display_value"), "Desk")

	// A later file finds them again, changes them with a history, and empties nothing.
	again := send("task", "csv", "sys_id,short_description,assignment_group\nt1,Changed,\n", map[string]string{"short_description": "short_description", "assignment_group": "assignment_group"}, match, false)
	equal(t, "again", counts(again), "0 1 0 []")
	changed := find("Changed")
	equal(t, "not emptied", changed.at("result", 0, "assignment_group", "display_value"), "Platform")
	var lines int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM record_history WHERE record_id = $1::uuid", changed.at("result", 0, "sys_id")).Scan(&lines); err != nil {
		t.Fatal(err)
	}
	equal(t, "history", lines, 1)

	// By a field. Incidents go through their own rules.
	incidents := "Number,Title,Status\nINC0009001,Old printer,Closed\n"
	mapping, match = map[string]string{"Number": "number", "Title": "short_description", "Status": "state"}, []string{"Number"}
	equal(t, "incident", counts(send("incident", "csv", incidents, mapping, match, false)), "1 0 0 []")
	equal(t, "incident again", counts(send("incident", "csv", incidents, mapping, match, false)), "0 1 0 []")
	equal(t, "closed", ada.want(200, "GET", nowPath+"incident?sysparm_query=number=INC0009001", "").at("result", 0, "active"), "false")

	// A person and a group together say which membership it is. Also with other
	// memberships there, by email address and by name.
	mapping, match = map[string]string{"user": "user", "group": "group"}, []string{"user", "group"}
	members := "user,group\nmei@example.com,Platform\nmei@example.com,Desk\nada@example.com,Desk\n"
	equal(t, "members", counts(send("sys_user_grmember", "csv", members, mapping, match, false)), "3 0 0 []")
	equal(t, "members again", counts(send("sys_user_grmember", "csv", members, mapping, match, false)), "0 3 0 []")

	var deskID string
	if err := s.db.QueryRow(t.Context(), `SELECT replace(m.id::text, '-', '') FROM records.sys_user_grmember m JOIN records.sys_user_group g ON g.id = m.group_id JOIN users u ON u.id = m.user_id
		WHERE g.name = 'Desk' AND u.email = 'mei@example.com'`).Scan(&deskID); err != nil {
		t.Fatal(err)
	}
	equal(t, "another membership", counts(send("sys_user_grmember", "csv", "sys_id,user,group\n"+deskID+",mei@example.com,Platform\n", mapping, []string{"sys_id", "user", "group"}, false)),
		"0 0 1 [map[row:1 text:The columns that say which record it is belong to different records.]]")

	// The first column counts, and what two columns say must fit together.
	mapping = map[string]string{"title": "short_description", "note": "work_notes"}
	equal(t, "note", counts(send("task", "csv", "sys_id,title,note\nt1,Changed,Hello\n", mapping, []string{"sys_id"}, false)), "0 1 0 []")
	equal(t, "note again", counts(send("task", "csv", "sys_id,title,note\nt1,Changed, Hello \n", mapping, []string{"sys_id"}, false)), "0 1 0 []")
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM journal_entries").Scan(&lines); err != nil {
		t.Fatal(err)
	}
	equal(t, "one entry", lines, 1)
	delete(mapping, "note")
	equal(t, "two records", counts(send("task", "csv", "sys_id,title,other\nt1,Changed,t2\n", mapping, []string{"sys_id", "other"}, false)),
		"0 0 1 [map[row:1 text:The columns that say which record it is belong to different records.]]")
	email := map[string]string{"email": "email"}
	var meiID string
	if err := s.db.QueryRow(t.Context(), "SELECT replace(id::text, '-', '') FROM users WHERE email = 'mei@example.com'").Scan(&meiID); err != nil {
		t.Fatal(err)
	}
	equal(t, "another person's ID", counts(send("sys_user", "csv", "email,sys_id\nada@example.com,"+meiID+"\n", email, []string{"email", "sys_id"}, false)),
		"0 0 1 [map[row:1 text:The columns that say which record it is belong to different records.]]")
	equal(t, "another table", counts(send("incident", "csv", "sys_id,title\nt1,Changed\n", mapping, []string{"sys_id"}, false)),
		"0 0 1 [map[row:1 text:This record is there already, but in another table.]]")
	equal(t, "long key", send("task", "csv", "sys_id,title\n"+strings.Repeat("x", 501)+",Long\n", mapping, []string{"sys_id"}, false).at("failed"), 1.0)

	// Two at once make the record once.
	mapping = map[string]string{"title": "short_description"}
	var both sync.WaitGroup
	for range 4 {
		both.Go(func() {
			send("task", "csv", "sys_id,title\nsame-1,At once\nsame-2,At once\nsame-3,At once\n", mapping, []string{"sys_id"}, false)
		})
	}
	both.Wait()
	equal(t, "at once", len(find("At once").at("result").([]any)), 3)

	// What can't be imported.
	for _, c := range []struct{ body, field string }{
		{`{"table":"sys_user_has_role","format":"csv","content":"user,role\na,b"}`, "table"},
		{`{"table":"nothing","format":"csv","content":"a\nb"}`, "table"},
		{`{"table":"task","format":"csv","content":"a,a\nb,c"}`, "content"},
		{`{"table":"task","format":"csv","content":"a\nb,c"}`, "content"},
		{`{"table":"task","format":"csv","content":"a\n"}`, "content"},
		{`{"table":"task","format":"json","content":"{}"}`, "content"},
		{`{"table":"task","format":"json","content":"[null]"}`, "content"},
		{`{"table":"sys_user_grmember","format":"csv","content":"user,group\na,b","mapping":{"user":"user","group":"group"},"match":["user"]}`, "match"},
		{`{"table":"task","format":"json","content":"[{\"a\":{\"b\":1}}]"}`, "content"},
		{`{"table":"task","format":"xml","content":"x"}`, "content"},
		{`{"table":"task","format":"csv","content":"a\nb"}`, "mapping"},
		{`{"table":"task","format":"csv","content":"a\nb","mapping":{"a":"nothing"}}`, "mapping"},
		{`{"table":"task","format":"csv","content":"a,c\nb,d","mapping":{"a":"number","c":"number"}}`, "mapping"},
		{`{"table":"task","format":"csv","content":"a\nb","mapping":{"a":"number"},"match":["c"]}`, "match"},
		{`{"table":"task","format":"csv","content":"a\nb","mapping":{"a":"number"},"from":2}`, "from"},
	} {
		if ada.want(400, "POST", importsPath+"/run", c.body).at("error", "fields", c.field) == nil {
			t.Errorf("%s: nothing about %s", c.body, c.field)
		}
	}
	var logged int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM admin_log WHERE action = 'imported'").Scan(&logged); err != nil {
		t.Fatal(err)
	}
	equal(t, "log entries", logged, 14)
}
