package server

import (
	"fmt"
	"strings"
	"testing"
)

const requestsPath = "/api/servidora/1/requests"

// shelf is a site with an item that asks two things and has two tasks.
func shelf(t *testing.T) (s *site, ada, mei *client, item, group string) {
	s = newSite(t)
	ada, mei = s.signIn("ada@example.com"), s.signIn("mei@example.com")
	group = ada.add("sys_user_group", `{"name":"Buyers"}`)
	item = ada.add("sc_cat_item", `{"name":"Laptop"}`)
	ada.want(200, "PUT", catalogPath+"/"+item+"/questions", `{"questions":[
		{"name":"why","label":"Why?","type":"text","mandatory":true,"maxLength":20},
		{"name":"size","label":"Size","type":"choice","choices":[{"value":"s","label":"Small","active":true},{"value":"l","label":"Large","active":false}]},
		{"name":"boss","label":"Who agreed?","type":"reference","table":"sys_user"},
		{"name":"new","label":"New?","type":"yes_no"}]}`)
	ada.want(200, "PUT", catalogPath+"/"+item+"/steps", `{"steps":[{"shortDescription":" Order it ","group":"`+group+`"},{"shortDescription":"Hand it over","description":"With the bag"}]}`)
	return s, ada, mei, item, group
}

// tale is what a request looks like: its state and those of its items and tasks.
func (c *client) tale(id string) string {
	c.site.t.Helper()
	a := c.want(200, "GET", requestsPath+"/"+id, "")
	parts := []string{a.at("state").(string)}
	for i := range a.at("items").([]any) {
		part := fmt.Sprint(a.at("items", i, "name"), " ", a.at("items", i, "state"), ":")
		for j := range a.at("items", i, "tasks").([]any) {
			part += fmt.Sprint(" ", a.at("items", i, "tasks", j, "shortDescription"), "=", a.at("items", i, "tasks", j, "state"))
		}
		parts = append(parts, part+fmt.Sprint(" ", a.at("items", i, "upcoming")))
	}
	return strings.Join(parts, "; ")
}

func TestRequests(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, group := shelf(t)
	key := ada.add("sc_cat_item", `{"name":"Key"}`)
	send := `{"items":[{"item":"` + laptop + `","answers":{"why":"Mine broke","size":"s","boss":"` + s.ada + `"}},{"item":"` + key + `"}]}`
	sent := mei.want(201, "POST", requestsPath, send)
	id := sent.at("id").(string)
	equal(t, "number", sent.at("number"), "REQ0000001")
	equal(t, "new", mei.tale(id), "Open; Laptop Open: Order it=Open [Hand it over]; Key Open: []")

	a := mei.want(200, "GET", requestsPath+"/"+id, "")
	equal(t, "label", a.at("items", 0, "answers", 1, "shown"), "Small")
	equal(t, "person", a.at("items", 0, "answers", 2, "shown"), "Ada Bello")
	equal(t, "always answered", a.at("items", 0, "answers", 3, "value"), "false")
	equal(t, "agent", a.at("agent"), false)
	equal(t, "list", mei.want(200, "GET", requestsPath, "").at("requests", 0, "shortDescription"), "Laptop, Key")
	equal(t, "of others", ada.want(200, "GET", requestsPath, "").at("total"), 0.0)

	// The catalog can change now. This request stays as it was.
	ada.want(200, "PUT", catalogPath+"/"+laptop+"/questions", `{"questions":[]}`)
	ada.want(200, "PUT", catalogPath+"/"+laptop+"/steps", `{"steps":[]}`)

	// Mei sees the request and its items as records, but not the tasks.
	item, tool := a.at("items", 0, "id").(string), a.at("items", 1, "id").(string)
	order := a.at("items", 0, "tasks", 0, "id").(string)
	mei.want(200, "GET", nowPath+"sc_req_item/"+item, "")
	mei.want(404, "GET", nowPath+"sc_task/"+order, "")
	mei.want(403, "PATCH", nowPath+"sc_req_item/"+item, `{"state":"3"}`)
	equal(t, "found by a task", ada.want(200, "GET", requestsPath+"/"+order, "").at("number"), "REQ0000001")
	equal(t, "group", ada.want(200, "GET", nowPath+"sc_task/"+order, "").at("result", "assignment_group", "value"), group)

	// One task after the other, also through the table above.
	boID := strings.ReplaceAll(s.addUser("bo@example.com", "Bo Lind", false), "-", "")
	bo := s.signIn("bo@example.com")
	bo.want(404, "GET", requestsPath+"/"+id, "")
	agent := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.add("sys_user_has_role", `{"user":"`+boID+`","role":"`+agent+`"}`)
	bo.want(200, "PATCH", nowPath+"sc_task/"+order, `{"state":"2"}`)
	equal(t, "begun", mei.tale(id), "In progress; Laptop In progress: Order it=In progress [Hand it over]; Key Open: []")
	bo.want(200, "PATCH", nowPath+"task/"+order, `{"state":"3"}`)
	equal(t, "next", mei.tale(id), "In progress; Laptop In progress: Order it=Done Hand it over=Open []; Key Open: []")
	closed := bo.want(200, "GET", nowPath+"task/"+order, "")
	equal(t, "active", closed.at("result", "active"), "false")
	equal(t, "closed by", closed.at("result", "closed_by", "value"), boID)
	a = bo.want(200, "GET", requestsPath+"/"+id, "")
	hand := a.at("items", 0, "tasks", 1, "id").(string)
	bo.want(200, "PATCH", nowPath+"task/"+hand, `{"active":"false"}`)
	equal(t, "item done", mei.tale(id), "In progress; Laptop Done: Order it=Done Hand it over=Done []; Key Open: []")
	bo.want(200, "PATCH", nowPath+"sc_req_item/"+tool, `{"state":"4"}`)
	equal(t, "all done", mei.tale(id), "Done; Laptop Done: Order it=Done Hand it over=Done []; Key Cancelled: []")

	// Something was forgotten.
	bo.want(200, "PATCH", nowPath+"sc_task/"+hand, `{"state":"1"}`)
	equal(t, "open again", mei.tale(id), "In progress; Laptop In progress: Order it=Done Hand it over=Open []; Key Cancelled: []")
	equal(t, "not closed", bo.want(200, "GET", nowPath+"task/"+hand, "").at("result", "closed_at"), "")
	bo.want(200, "PATCH", nowPath+"sc_task/"+hand, `{"state":"3","active":"false"}`)
	equal(t, "done again", mei.tale(id), "Done; Laptop Done: Order it=Done Hand it over=Done []; Key Cancelled: []")
}

// Rules count for the list and the page of requests as for the records.
func TestHiddenRequests(t *testing.T) {
	t.Parallel()
	_, ada, mei, laptop, _ := shelf(t)
	id := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"Mine broke"}}]}`).at("id").(string)
	ada.role("buyer")
	ada.rules("task", `{"action":"read"},{"action":"read","field":"short_description","role":"buyer"},{"action":"read","field":"opened_by","role":"buyer"}`)
	equal(t, "name in the list", mei.want(200, "GET", requestsPath, "").at("requests", 0, "shortDescription"), "")
	a := mei.want(200, "GET", requestsPath+"/"+id, "")
	equal(t, "name", a.at("shortDescription"), "")
	equal(t, "sender", a.at("openedBy"), "")
	equal(t, "for", a.at("requestedFor"), "Mei Tanaka")
	equal(t, "item", a.at("items", 0, "name"), "")
	equal(t, "task", a.at("items", 0, "tasks", 0, "shortDescription"), "")
	equal(t, "tasks to come", len(a.at("items", 0, "upcoming").([]any)), 0)

	ada.rules("sc_request", `{"action":"read","role":"buyer"}`)
	mei.want(404, "GET", requestsPath+"/"+id, "")
	equal(t, "not in the list", mei.want(200, "GET", requestsPath, "").at("total"), 0.0)
}

func TestCancelledRequests(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, group := shelf(t)
	send := `{"for":"` + s.mei + `","items":[{"item":"` + laptop + `","answers":{"why":"x"}}]}`
	first := ada.want(201, "POST", requestsPath, send).at("id").(string)
	equal(t, "for Mei", mei.want(200, "GET", requestsPath, "").at("total"), 1.0)
	ada.want(200, "PATCH", nowPath+"sc_request/"+first, `{"state":"4"}`)
	equal(t, "all of it", mei.tale(first), "Cancelled; Laptop Cancelled: Order it=Cancelled []")

	// Without the group, the task is for nobody yet.
	second := ada.want(201, "POST", requestsPath, send).at("id").(string)
	ada.want(204, "DELETE", nowPath+"sys_user_group/"+group, "")
	task := ada.want(200, "GET", requestsPath+"/"+second, "").at("items", 0, "tasks", 0, "id").(string)
	ada.want(200, "PATCH", nowPath+"sc_task/"+task, `{"state":"4"}`)
	equal(t, "a task that nobody needs", mei.tale(second), "In progress; Laptop In progress: Order it=Cancelled Hand it over=Open []")
	item := ada.want(200, "GET", requestsPath+"/"+second, "").at("items", 0, "id").(string)
	ada.want(200, "PATCH", nowPath+"sc_req_item/"+item, `{"state":"3"}`)
	equal(t, "the item is done without it", mei.tale(second), "Done; Laptop Done: Order it=Cancelled Hand it over=Cancelled []")
	ada.want(204, "DELETE", nowPath+"sc_request/"+second, "")
	mei.want(404, "GET", requestsPath+"/"+second, "")
}

func TestRequestsByHand(t *testing.T) {
	t.Parallel()
	_, ada, mei, laptop, _ := shelf(t)
	send := `{"items":[{"item":"` + laptop + `","answers":{"why":"x"}}]}`
	id := mei.want(201, "POST", requestsPath, send).at("id").(string)
	other := mei.want(201, "POST", requestsPath, send).at("id").(string)
	item := ada.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "id").(string)
	there := ada.want(200, "GET", requestsPath+"/"+other, "").at("items", 0, "id").(string)
	finish := func(state string) string {
		tasks := ada.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "tasks").([]any)
		task := tasks[len(tasks)-1].(map[string]any)["id"].(string)
		ada.want(200, "PATCH", nowPath+"sc_task/"+task, `{"state":"`+state+`"}`)
		return task
	}
	finish("4")
	last := finish("3")
	equal(t, "done", mei.tale(id), "Done; Laptop Done: Order it=Cancelled Hand it over=Done []")
	ada.want(200, "PATCH", nowPath+"sc_task/"+last, `{"state":"4"}`)
	equal(t, "it wasn't done after all", mei.tale(id), "Cancelled; Laptop Cancelled: Order it=Cancelled Hand it over=Cancelled []")

	// Tasks don't move, and only the catalog counts steps.
	ada.want(409, "PATCH", nowPath+"sc_task/"+last, `{"request_item":"`+there+`"}`)
	ada.want(409, "PATCH", nowPath+"sc_task/"+last, `{"step":"3000000000"}`)
	ada.want(409, "POST", nowPath+"sc_task", `{"request_item":"`+item+`","step":"1"}`)
	ada.want(409, "PATCH", nowPath+"sc_req_item/"+item, `{"request":"`+other+`"}`)

	// One more task opens everything again.
	more := ada.add("sc_task", `{"short_description":"Repair it","request_item":"`+item+`"}`)
	equal(t, "open again", mei.tale(id), "In progress; Laptop In progress: Order it=Cancelled Hand it over=Cancelled Repair it=Open []")
	ada.want(200, "PATCH", nowPath+"task/"+more, `{"state":"3"}`)
	equal(t, "repaired", mei.tale(id), "Done; Laptop Done: Order it=Cancelled Hand it over=Cancelled Repair it=Done []")
	closed := ada.add("sc_task", `{"short_description":"Noted","request_item":"`+item+`","state":"3"}`)
	equal(t, "closed from the start", ada.want(200, "GET", nowPath+"sc_task/"+closed, "").at("result", "active"), "false")
}

func TestWrongRequests(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, _ := shelf(t)
	hidden := ada.add("sc_cat_item", `{"name":"Hidden","active":"false"}`)
	for where, body := range map[string]string{
		"items":                `{"items":[]}`,
		"for":                  `{"for":"x","items":[{"item":"` + laptop + `","answers":{"why":"x"}}]}`,
		"items.0.item":         `{"items":[{"item":"` + hidden + `"}]}`,
		"items.0.answers.why":  `{"items":[{"item":"` + laptop + `"}]}`,
		"items.0.answers.size": `{"items":[{"item":"` + laptop + `","answers":{"why":"x","size":"l"}}]}`,
		"items.0.answers.boss": `{"items":[{"item":"` + laptop + `","answers":{"why":"x","boss":"` + laptop + `"}}]}`,
		"items.1.answers.why":  `{"items":[{"item":"` + laptop + `","answers":{"why":"x"}},{"item":"` + laptop + `","answers":{"why":"012345678901234567890"}}]}`,
	} {
		a := mei.want(400, "POST", requestsPath, body)
		if a.at("error", "fields", where) == nil {
			t.Errorf("%s: %v", where, a.at("error"))
		}
	}
	equal(t, "a question that is gone", mei.want(400, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"x","color":"red"}}]}`).at("error", "fields", "items.0.item"), "The questions of this item have changed. Open it again.")
	equal(t, "nothing was sent", mei.want(200, "GET", requestsPath, "").at("total"), 0.0)

	steps := catalogPath + "/" + laptop + "/steps"
	mei.want(403, "PUT", steps, `{"steps":[]}`)
	ada.want(400, "PUT", steps, `{}`)
	ada.want(400, "PUT", steps, `{"steps":[{"shortDescription":" "}]}`)
	ada.want(400, "PUT", steps, `{"steps":[{"shortDescription":"x","group":"`+s.mei+`"}]}`)
	ada.want(409, "PUT", steps, `{"revision":0,"steps":[]}`)
	equal(t, "only for managers", mei.want(200, "GET", catalogPath+"/"+laptop, "").at("steps"), nil)
	equal(t, "group", ada.want(200, "GET", catalogPath+"/"+laptop, "").at("steps", 0, "groupName"), "Buyers")
}
