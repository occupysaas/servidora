package server

import (
	"fmt"
	"strings"
	"testing"
)

const appPath = "/api/servidora/1/records"

// names are the values of one key in a list of objects.
func names(list any, key string) string {
	var all []string
	for _, item := range list.([]any) {
		all = append(all, fmt.Sprint(item.(map[string]any)[key]))
	}
	return strings.Join(all, " ")
}

func TestForms(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := s.signIn("mei@example.com")
	s.anonymous().want(401, "GET", appPath, "")
	equal(t, "Ada's tables", names(ada.want(200, "GET", appPath, "").at("tables"), "name"),
		"change_request change_task cmdb_ci cmdb_ci_appl cmdb_ci_computer cmdb_ci_server cmdb_ci_service cmdb_rel_ci cmdb_rel_type incident job person place problem sc_cat_item sc_category sc_req_item sc_request sc_task standard_change_template sys_group_has_role sys_user sys_user_grmember sys_user_group sys_user_has_role sys_user_role sysapproval_approver task task_sla")
	equal(t, "Mei's tables", names(mei.want(200, "GET", appPath, "").at("tables"), "name"), "change_request change_task incident sc_cat_item sc_category sc_req_item sc_request sys_user sys_user_grmember sys_user_group sysapproval_approver task task_sla")
	mei.want(403, "GET", appPath+"/job", "")
	mei.want(404, "GET", appPath+"/nothing", "")

	form := ada.want(200, "GET", appPath+"/person", "")
	equal(t, "title", form.at("title"), "name")
	equal(t, "numbers", form.at("numbers"), false)
	equal(t, "numbers of tasks", ada.want(200, "GET", appPath+"/task", "").at("numbers"), true)
	equal(t, "create", form.at("create"), true)
	equal(t, "fields", names(form.at("fields"), "name"), "name city")
	equal(t, "name of a city", form.at("fields", 1, "targetTitle"), "name")
	equal(t, "related", names(form.at("related"), "table")+" "+names(form.at("related"), "field"), "job caller")

	// Only what the person can read, and what they can change.
	ada.role("other")
	ada.rules("person", `{"action":"read"},{"action":"read","field":"city","role":"other"}`)
	ada.rules("job", `{"action":"read","condition":"state=1"},{"action":"write","condition":"title=Mine"},{"action":"read","field":"cost","role":"other"},
		{"action":"write","field":"due","role":"other"}`)
	form = mei.want(200, "GET", appPath+"/job", "")
	equal(t, "create", form.at("create"), false)
	equal(t, "fields", names(form.at("fields"), "name"), "number title due opened active state caller notes")
	equal(t, "write", names(form.at("fields"), "write"), "true true false true true true true true")
	equal(t, "choices", names(form.at("fields", 5, "choices"), "label"), "New Working Closed Waiting")
	person := mei.want(200, "GET", appPath+"/person", "")
	equal(t, "fields", names(person.at("fields"), "name"), "name")
	equal(t, "related", names(person.at("related"), "table"), "job")

	mine := ada.add("job", `{"number":"A","title":"Mine","state":"1"}`)
	other := ada.add("job", `{"number":"B","title":"Other","state":"1"}`)
	hidden := ada.add("job", `{"number":"C","title":"Mine","state":"2"}`)
	for id, want := range map[string]string{mine: "map[delete:false extends:[] table:job title:A write:true]", other: "map[delete:false extends:[] table:job title:B write:false]"} {
		equal(t, "actions", fmt.Sprint(mei.want(200, "GET", appPath+"/job/"+id, "").body), want)
	}
	mei.want(404, "GET", appPath+"/job/"+hidden, "")
	mei.want(404, "GET", appPath+"/job/x", "")
	equal(t, "Ada", fmt.Sprint(ada.want(200, "GET", appPath+"/job/"+hidden, "").body), "map[delete:true extends:[] table:job title:C write:true]")

	// Finding one by its name, without the ones that Mei can't read.
	find := func(c *client, table, text string) string {
		t.Helper()
		return names(c.want(200, "GET", appPath+"/"+table+"/search?text="+text, "").at("records"), "title")
	}
	ada.add("person", `{"name":"Émile Zola"}`)
	ada.add("person", `{"name":"Ann"}`)
	equal(t, "all", find(mei, "person", ""), "Ann Émile Zola")
	equal(t, "part of a name", find(mei, "person", "%C3%A9MILE"), "Émile Zola")
	equal(t, "Ada's jobs", find(ada, "job", ""), "A B C")
	equal(t, "Mei's jobs", find(mei, "job", ""), "A B")
	equal(t, "nothing", find(mei, "job", "c"), "")
	mei.want(403, "GET", appPath+"/place/search", "")

	// Forms show errors at their fields.
	equal(t, "error", ada.want(400, "POST", nowPath+"job", `{}`).at("error", "fields", "number"), "Enter a value.")

	// A table shows up if only one that extends it has something to read.
	ada.want(201, "POST", tablesPath, `{"name":"case","label":"Case","extends":"task"}`)
	ada.rules("task", ``)
	ada.rules("case", `{"action":"read"}`)
	id := ada.add("case", `{}`)
	equal(t, "Mei's tables", strings.Contains(names(mei.want(200, "GET", appPath, "").at("tables"), "name"), "task"), true)
	equal(t, "table of a record", mei.want(200, "GET", appPath+"/task/"+id, "").at("table"), "case")
	equal(t, "related", strings.Contains(names(mei.want(200, "GET", appPath+"/case", "").at("related"), "field"), "parent"), true)
}

func TestSavedLists(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	lists := func(c *client) string {
		t.Helper()
		return names(c.want(200, "GET", appPath+"/task", "").at("lists"), "name")
	}
	const own = "Open tasks Open tasks assigned to me Open tasks of my groups"
	equal(t, "at the start", lists(mei), own)
	// Those can be used as they are.
	for _, l := range mei.want(200, "GET", appPath+"/task", "").at("lists").([]any) {
		ada.want(200, "PUT", appPath+"/task/lists/"+l.(map[string]any)["id"].(string), fmt.Sprintf(`{"name":%q,"query":%q,"shared":true}`, l.(map[string]any)["name"], l.(map[string]any)["query"]))
	}

	made := mei.want(201, "POST", appPath+"/task/lists", `{"name":" Mine ","query":"state=1^ORDERBYnumber","columns":["number","opened_by.name","sys_created_on"]}`)
	id := made.at("id").(string)
	equal(t, "name", made.at("name"), "Mine")
	equal(t, "Mei", lists(mei), own+" Mine")
	equal(t, "Ada doesn't see it", lists(ada), own)
	ada.want(404, "PUT", appPath+"/task/lists/"+id, `{"name":"Taken"}`)
	ada.want(404, "DELETE", appPath+"/task/lists/"+id, "")
	mei.want(404, "PUT", appPath+"/sys_user/lists/"+id, `{"name":"Another table"}`)
	mei.want(200, "PUT", appPath+"/task/lists/"+id, `{"name":"Still mine"}`)

	// Only administrators change what everyone sees.
	mei.want(403, "POST", appPath+"/task/lists", `{"name":"X","shared":true}`)
	mei.want(403, "PUT", appPath+"/task/lists/"+id, `{"name":"X","shared":true}`)
	shared := ada.want(201, "POST", appPath+"/task/lists", `{"name":"For all","shared":true}`).at("id").(string)
	equal(t, "Mei", lists(mei), "For all "+own+" Still mine")
	mei.want(403, "PUT", appPath+"/task/lists/"+shared, `{"name":"X"}`)
	mei.want(403, "DELETE", appPath+"/task/lists/"+shared, "")
	ada.want(200, "PUT", appPath+"/task/lists/"+shared, `{"name":"Only Ada","shared":false}`)
	equal(t, "Mei", lists(mei), own+" Still mine")
	ada.want(204, "DELETE", appPath+"/task/lists/"+shared, "")

	for body, field := range map[string]string{
		`{"name":" "}`: "name", `{"name":"` + strings.Repeat("x", 101) + `"}`: "name",
		`{"name":"X","query":"state=1^RLQUERYx"}`: "query", `{"name":"X","query":"work_notesISEMPTY"}`: "query", // Mei can't read them
		`{"name":"X","columns":["nothing"]}`: "columns", `{"name":"X","columns":["work_notes"]}`: "columns", `{"name":"X","columns":["state","state"]}`: "columns",
	} {
		equal(t, body, mei.want(400, "POST", appPath+"/task/lists", body).at("error", "fields", field) != nil, true)
	}
	s.exec("INSERT INTO saved_lists (table_id, user_id, name) SELECT t.id, $1::uuid, 'x' FROM tables t, generate_series(1, 99) WHERE t.name = 'task'", s.mei)
	mei.want(409, "POST", appPath+"/task/lists", `{"name":"One too many"}`)
	mei.want(204, "DELETE", appPath+"/task/lists/"+id, "")
	mei.want(201, "POST", appPath+"/task/lists", `{"name":"The last"}`)
}

func TestRulesOfSeveralAdministrators(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	const rules = tablesPath + "/task/rules"
	ada.role("finance")
	id := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=finance", "").at("result", 0, "sys_id").(string)
	ada.want(200, "PUT", rules, `{"rules":[{"action":"read","role":"finance"}]}`)
	equal(t, "ID", ada.want(200, "GET", rules, "").at("rules", 0, "roleId"), id)
	// Someone saw other rules.
	ada.want(409, "PUT", rules, `{"was":[],"rules":[{"action":"read"}]}`)
	ada.want(200, "PUT", rules, `{"was":[{"action":"read","role":"finance","roleId":"`+id+`"}],"rules":[]}`)
	// Undoing means the same role, even if another one has its name now.
	ada.want(200, "PATCH", nowPath+"sys_user_role/"+id, `{"name":"finance_old"}`)
	ada.role("finance")
	old := `{"rules":[{"action":"read","role":"finance","roleId":"` + id + `"}]}`
	ada.want(200, "PUT", rules, old)
	equal(t, "name", ada.want(200, "GET", rules, "").at("rules", 0, "role"), "finance_old")
	ada.want(200, "PUT", rules, `{"rules":[]}`)
	ada.want(204, "DELETE", nowPath+"sys_user_role/"+id, "")
	ada.want(400, "PUT", rules, old)
}

func TestHiddenFields(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(200, "PATCH", tablesPath+"/task/fields/number", `{"hidden":true}`)
	form := ada.want(200, "GET", appPath+"/task", "")
	equal(t, "no name", form.at("title"), nil)
	equal(t, "hidden", fmt.Sprint(form.at("hidden")), "[number]")
	id := ada.add("task", `{"short_description":"x"}`)
	equal(t, "programs still see it", ada.want(200, "GET", nowPath+"task/"+id, "").at("result", "number"), "TASK0000001")
	ada.want(200, "PATCH", tablesPath+"/task", `{"hidden":true}`)
	equal(t, "tables", strings.Contains(names(ada.want(200, "GET", appPath, "").at("tables"), "name")+" ", " task "), false)
}
