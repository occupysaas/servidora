package server

import (
	"fmt"
	"testing"
)

const catalogPath = "/api/servidora/1/catalog"

func TestCatalog(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.role("buyer")
	role := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=buyer", "").at("result", 0, "sys_id").(string)
	hardware := ada.add("sc_category", `{"name":"Hardware"}`)
	old := ada.add("sc_category", `{"name":"Old","active":"false"}`)
	laptop := ada.add("sc_cat_item", `{"name":"Laptop","short_description":"A computer to carry","category":"`+hardware+`"}`)
	server := ada.add("sc_cat_item", `{"name":"Server","category":"`+hardware+`","role":"`+role+`"}`)
	ada.add("sc_cat_item", `{"name":"Fax","category":"`+old+`"}`)
	draft := ada.add("sc_cat_item", `{"name":"Draft","active":"false"}`)
	ada.add("sc_cat_item", `{"name":"Key"}`)

	list := func(c *client, query string) string {
		t.Helper()
		a := c.want(200, "GET", catalogPath+query, "")
		return fmt.Sprint(names(a.at("items"), "name"), " / ", a.at("total"))
	}
	equal(t, "Ada", list(ada, ""), "Key Laptop Server / 3")
	equal(t, "Mei", list(mei, ""), "Key Laptop / 2")
	equal(t, "found", list(mei, "?text=COMPUTER"), "Laptop / 1")
	equal(t, "category", list(ada, "?category="+hardware), "Laptop Server / 2")
	equal(t, "nothing on this page", list(ada, "?offset=60"), " / 3")
	a := mei.want(200, "GET", catalogPath, "")
	equal(t, "categories", names(a.at("categories"), "name"), "Hardware")
	equal(t, "how many", a.at("categories", 0, "items"), 1.0)
	equal(t, "manage", a.at("manage"), false)
	mei.want(400, "GET", catalogPath+"?category=x&offset=-1", "")

	// Items that someone can't ask for don't exist for them.
	mei.want(404, "GET", catalogPath+"/"+server, "")
	mei.want(404, "GET", catalogPath+"/"+draft, "")
	mei.want(404, "GET", catalogPath+"/x", "")
	mei.want(404, "GET", nowPath+"sc_cat_item/"+server, "")
	ada.want(200, "GET", catalogPath+"/"+draft, "")
	ada.want(201, "POST", nowPath+"sys_user_has_role", `{"user":"`+s.mei+`","role":"`+role+`"}`)
	equal(t, "with the role", list(mei, ""), "Key Laptop Server / 3")

	const questions = `{"questions":[
		{"name":"why","label":" Why? ","type":"text","mandatory":true,"maxLength":1000,"table":"task"},
		{"name":"size","label":"Size","type":"choice","choices":[{"value":"s","label":"Small"},{"value":"l","label":"Large"}]},
		{"name":"boss","label":"Who agreed?","type":"reference","table":"sys_user"},
		{"name":"new","label":"Is it new?","type":"yes_no","mandatory":true}]}`
	mei.want(403, "PUT", catalogPath+"/"+laptop+"/questions", questions)
	ada.want(200, "PUT", catalogPath+"/"+laptop+"/questions", questions)
	ada.want(200, "PUT", catalogPath+"/"+laptop+"/questions", questions)
	item := mei.want(200, "GET", catalogPath+"/"+laptop, "")
	equal(t, "in order", names(item.at("questions"), "name"), "why size boss new")
	equal(t, "trimmed", item.at("questions", 0, "label"), "Why?")
	equal(t, "only what its kind has", item.at("questions", 0, "table"), nil)
	equal(t, "always has a value", item.at("questions", 3, "mandatory"), false)
	equal(t, "category", item.at("category"), "Hardware")
	entries := ada.want(200, "GET", logPath, "")
	equal(t, "log", entries.at("entries", 0, "action"), "questions_changed")
	equal(t, "about", entries.at("entries", 0, "detail", "name"), "Laptop")

	for what, bad := range map[string]string{
		"nothing":           `{}`,
		"name":              `{"questions":[{"name":"A","label":"A","type":"date"}]}`,
		"twice":             `{"questions":[{"name":"a","label":"A","type":"date"},{"name":"a","label":"B","type":"date"}]}`,
		"no label":          `{"questions":[{"name":"a","label":" ","type":"date"}]}`,
		"journal":           `{"questions":[{"name":"a","label":"A","type":"journal"}]}`,
		"no such table":     `{"questions":[{"name":"a","label":"A","type":"reference","table":"x"}]}`,
		"no choices":        `{"questions":[{"name":"a","label":"A","type":"choice"}]}`,
		"choice twice":      `{"questions":[{"name":"a","label":"A","type":"choice","choices":[{"value":"1","label":"A"},{"value":"1","label":"B"}]}]}`,
		"nothing to choose": `{"questions":[{"name":"a","label":"A","type":"choice","mandatory":true,"choices":[{"value":"1","label":"A","active":false}]}]}`,
		"too long a text":   `{"questions":[{"name":"a","label":"A","type":"text","maxLength":10001}]}`,
	} {
		if a := ada.want(400, "PUT", catalogPath+"/"+laptop+"/questions", bad); a.at("error") == nil {
			t.Error(what)
		}
	}
	ada.want(404, "PUT", catalogPath+"/00000000000000000000000000000000/questions", questions)

	// Someone else changed them meanwhile.
	ada.want(409, "PUT", catalogPath+"/"+laptop+"/questions", `{"revision":0,"questions":[]}`)
	ada.want(200, "PUT", catalogPath+"/"+draft+"/questions", `{"revision":0,"questions":[{"name":"a","label":"A","type":"date"}]}`)
	ada.want(200, "PUT", catalogPath+"/"+draft+"/questions", `{"revision":1,"questions":[]}`)

	// Without its role, an item would be for everyone.
	ada.want(409, "DELETE", nowPath+"sys_user_role/"+role, "")

	// Someone with the role for it manages the catalog, and nothing else.
	admin := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=catalog_admin", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", `{"user":"`+s.mei+`","role":"`+admin+`"}`)
	mei.want(200, "PUT", catalogPath+"/"+draft+"/questions", `{"questions":[]}`)
	mei.want(200, "PATCH", nowPath+"sc_cat_item/"+draft, `{"role":"`+role+`"}`)
	mei.want(403, "PATCH", nowPath+"sys_user_role/"+role, `{"name":"x"}`)
	equal(t, "manage", mei.want(200, "GET", catalogPath+"/"+draft, "").at("manage"), true)
	mei.want(403, "GET", logPath, "")
	mei.want(204, "DELETE", nowPath+"sc_cat_item/"+laptop, "")
	mei.want(404, "GET", catalogPath+"/"+laptop, "")
}
