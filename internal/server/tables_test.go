package server

import (
	"fmt"
	"testing"
)

const tablesPath = "/api/servidora/1/tables"

func TestTablesAPI(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	made := ada.want(201, "POST", tablesPath, `{"name":"laptop","label":"Laptop","fields":[{"name":"serial","label":"Serial number","type":"text"}]}`)
	equal(t, "length", made.at("fields", 0, "maxLength"), 255.0)
	for i := range 3 {
		ada.want(201, "POST", tablesPath, fmt.Sprintf(`{"name":"room_%d","label":"Room"}`, i))
	}
	ada.want(201, "POST", tablesPath+"/laptop/fields", `{"name":"room","label":"Room","type":"reference","table":"room_1"}`)
	ada.want(200, "PATCH", tablesPath+"/laptop/fields/serial", `{"mandatory":true}`)
	ada.want(200, "PATCH", tablesPath+"/laptop", `{"label":"Computer"}`)
	one := ada.want(200, "GET", tablesPath+"/laptop", "")
	equal(t, "label", one.at("label"), "Computer")
	equal(t, "mandatory", one.at("fields", 0, "mandatory"), true)
	equal(t, "target", one.at("fields", 1, "table"), "room_1")

	page := ada.want(200, "GET", tablesPath+"?search=ROOM&offset=1&limit=1", "")
	equal(t, "total", page.at("total"), 3.0)
	equal(t, "length", len(page.at("tables").([]any)), 1)
	equal(t, "name", page.at("tables", 0, "name"), "room_1")
	equal(t, "limit", ada.want(400, "GET", tablesPath+"?limit=101", "").at("error", "fields", "limit") != nil, true)
	equal(t, "field", ada.want(400, "POST", tablesPath+"/laptop/fields", `{"name":"Bad","label":"Bad","type":"text"}`).at("error", "fields", "name") != nil, true)
	ada.want(404, "GET", tablesPath+"/nothing", "")

	// Only administrators, and nobody who is signed out.
	for _, r := range [][3]string{
		{"GET", tablesPath, ""}, {"GET", tablesPath + "/laptop", ""}, {"POST", tablesPath, `{"name":"x","label":"X"}`},
		{"PATCH", tablesPath + "/laptop", `{"label":"X"}`}, {"POST", tablesPath + "/laptop/fields", `{"name":"x","label":"X","type":"text"}`},
		{"PATCH", tablesPath + "/laptop/fields/serial", `{"label":"X"}`},
	} {
		mei.want(403, r[0], r[1], r[2])
		s.anonymous().want(401, r[0], r[1], r[2])
	}
}
