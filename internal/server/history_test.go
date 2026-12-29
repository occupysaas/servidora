package server

import (
	"fmt"
	"strings"
	"testing"
)

const logPath = "/api/servidora/1/log"

// changes writes a history as "version field old>new", the newest first.
func (c *client) changes(table, id string) string {
	c.site.t.Helper()
	var all []string
	for _, change := range c.want(200, "GET", appPath+"/"+table+"/"+id+"/history", "").at("changes").([]any) {
		line := fmt.Sprint(change.(map[string]any)["version"])
		for _, f := range change.(map[string]any)["fields"].([]any) {
			field := f.(map[string]any)
			line += fmt.Sprintf(" %v %v>%v", field["field"], field["old"].(map[string]any)["display"], field["new"].(map[string]any)["display"])
		}
		all = append(all, line)
	}
	return strings.Join(all, "; ")
}

func TestHistory(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := s.signIn("mei@example.com")
	open, closed := ada.add("person", `{"name":"Open"}`), ada.add("person", `{"name":"Closed"}`)
	id := ada.add("job", `{"number":"A","title":"One","state":"1","caller":"`+open+`"}`)
	equal(t, "a new record", ada.changes("job", id), "")
	change := func(body string) { t.Helper(); ada.want(200, "PATCH", nowPath+"job/"+id, body) }
	change(`{"title":"Two","state":"2","cost":5,"active":true}`)
	change(`{"title":"Two"}`) // not a change
	change(`{"notes":"Only a note"}`)
	change(`{"title":"","caller":"` + closed + `","due":"2026-12-31","opened":"2026-12-28T10:00:00+01:00"}`)
	const last = "3 title Two> due >2026-12-31 opened >2026-12-28 09:00:00 caller Open>Closed"
	const first = "1 title One>Two cost >5.00 active false>true state New>Working"
	equal(t, "Ada", ada.changes("job", id), last+"; "+first)
	entry := ada.want(200, "GET", appPath+"/job/"+id+"/history?before=3", "")
	equal(t, "older ones", len(entry.at("changes").([]any)), 1)
	equal(t, "who", entry.at("changes", 0, "by"), "ada@example.com")
	equal(t, "more", entry.at("more"), false)
	ada.want(400, "GET", appPath+"/job/"+id+"/history?before=x", "")

	// Mei doesn't see fields and names that she can't read.
	mei.want(404, "GET", appPath+"/job/"+id+"/history", "")
	ada.role("other")
	ada.rules("job", `{"action":"read","condition":"state=2"},{"action":"read","field":"title","role":"other"},{"action":"read","field":"cost","role":"other"}`)
	ada.rules("person", `{"action":"read","condition":"name=Open"}`)
	equal(t, "Mei", mei.changes("job", id), "3 due >2026-12-31 opened >2026-12-28 09:00:00 caller Open>; 1 active false>true state New>Working")
	change(`{"title":"Secret"}`)
	equal(t, "nothing that Mei could see", strings.HasPrefix(mei.changes("job", id), "3 due"), true)

	// Deleting a record changes the ones that point to it, and takes its history along.
	ada.want(204, "DELETE", nowPath+"person/"+closed, "")
	equal(t, "emptied", strings.HasPrefix(ada.changes("job", id), "5 caller >; 4 title >Secret"), true)
	equal(t, "by its ID", ada.want(200, "GET", appPath+"/job/"+id+"/history", "").at("changes", 0, "fields", 0, "old", "value"), closed)
	ada.want(204, "DELETE", nowPath+"job/"+id, "")
	var left int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM record_history").Scan(&left); err != nil {
		t.Fatal(err)
	}
	equal(t, "left", left, 0)

	// In a table that extends another, all of it is one change. There are pages.
	ada.want(201, "POST", tablesPath, `{"name":"case","label":"Case","extends":"task","fields":[{"name":"cause","label":"Cause","type":"text"}]}`)
	id = ada.add("case", `{"short_description":"0"}`)
	for i := 1; i <= 51; i++ {
		ada.want(200, "PATCH", nowPath+"task/"+id, fmt.Sprintf(`{"short_description":"%d"}`, i))
	}
	ada.want(200, "PATCH", nowPath+"case/"+id, `{"short_description":"x","cause":"y"}`)
	page := ada.want(200, "GET", appPath+"/task/"+id+"/history", "")
	equal(t, "more", page.at("more"), true)
	equal(t, "changes", len(page.at("changes").([]any)), 50)
	equal(t, "both fields", names(page.at("changes", 0, "fields"), "field"), "short_description cause")
	long := strings.Repeat("ä", 1500)
	ada.want(200, "PATCH", nowPath+"case/"+id, `{"description":"`+long+`"}`)
	equal(t, "long text", ada.want(200, "GET", appPath+"/case/"+id+"/history", "").at("changes", 0, "fields", 0, "new", "display"), long[:2000]+"…")
}

func TestLog(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	mei.want(403, "GET", logPath, "")
	log := func() string {
		t.Helper()
		var all []string
		for _, e := range ada.want(200, "GET", logPath, "").at("entries").([]any) {
			all = append(all, fmt.Sprint(e.(map[string]any)["action"], " ", e.(map[string]any)["table"]))
		}
		return strings.Join(all, ", ")
	}
	equal(t, "at the start", log(), "")
	ada.want(201, "POST", tablesPath, `{"name":"thing","label":"Thing","fields":[{"name":"name","label":"Name","type":"text"}]}`)
	ada.want(400, "POST", tablesPath, `{"name":"thing","label":"Thing"}`)
	for range 2 { // the second time nothing changes
		ada.want(200, "PATCH", tablesPath+"/thing", `{"label":"Item"}`)
		ada.want(200, "PATCH", tablesPath+"/thing/fields/name", `{"label":"Title"}`)
		ada.rules("thing", `{"action":"read"}`)
	}
	ada.want(201, "POST", tablesPath+"/thing/fields", `{"name":"size","label":"Size","type":"number"}`)
	id := ada.add("thing", `{"name":"Lamp"}`)
	ada.want(200, "PATCH", nowPath+"thing/"+id, `{"name":"Old lamp"}`)
	ada.want(204, "DELETE", nowPath+"thing/"+id, "")
	ada.role("helper", s.mei)
	ada.want(200, "PATCH", nowPath+"sys_user/"+s.mei, `{"active":false}`)
	equal(t, "log", log(), "record_changed sys_user, record_created sys_user_has_role, record_created sys_user_role, record_deleted thing, field_added thing, "+
		"rules_changed thing, field_changed thing, table_changed thing, table_created thing")

	entries := ada.want(200, "GET", logPath, "")
	equal(t, "who", entries.at("entries", 0, "by"), "ada@example.com")
	equal(t, "person", entries.at("entries", 0, "record"), s.mei)
	equal(t, "values", fmt.Sprint(entries.at("entries", 0, "detail")), "map[names:map[] values:map[active:false]]")
	equal(t, "deleted", entries.at("entries", 3, "detail", "name"), "Old lamp")
	equal(t, "rules", fmt.Sprint(entries.at("entries", 5, "detail")), "map[new:[map[action:read]] old:[]]")
	equal(t, "label", fmt.Sprint(entries.at("entries", 7, "detail")), "map[new:map[label:Item] old:map[label:Thing]]")
	equal(t, "names", fmt.Sprint(entries.at("entries", 1, "detail", "names")), "map[role:helper user:Mei Tanaka]")
	second := int(entries.at("entries", 1, "id").(float64))
	equal(t, "older ones", len(ada.want(200, "GET", fmt.Sprintf("%s?before=%d", logPath, second), "").at("entries").([]any)), 7)
}
