package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestConfigurationItems(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	add := func(table, body string) string {
		return ada.want(201, "POST", nowPath+table, body).at("result", "sys_id").(string)
	}
	service := add("cmdb_ci_service", `{"name":"Portal"}`)
	app := add("cmdb_ci_appl", `{"name":"billing","version":"2.4.0"}`)
	other := add("cmdb_ci_appl", `{"name":"other"}`)
	made := ada.want(201, "POST", nowPath+"cmdb_ci_server", `{"name":"db-1","serial_number":"SN-1","os":"Debian 13","cpu_count":32,"ram":131072}`)
	server := made.at("result", "sys_id").(string)
	equal(t, "prefix", strings.HasPrefix(made.at("result", "number").(string), "CI"), true)
	equal(t, "status", made.at("result", "operational_status"), "1")
	equal(t, "all classes", len(ada.want(200, "GET", nowPath+"cmdb_ci", "").at("result").([]any)), 4)

	// Portal -> billing -> db-1 <- other, and a circle from db-1 to Portal.
	kinds := ada.want(200, "GET", nowPath+"cmdb_rel_type?sysparm_query=name=Depends%20on::Used%20by", "")
	kind := kinds.at("result", 0, "sys_id").(string)
	relate := func(status int, parent, child string) reply {
		return ada.want(status, "POST", nowPath+"cmdb_rel_ci", fmt.Sprintf(`{"parent":%q,"child":%q,"type":%q}`, parent, child, kind))
	}
	relate(201, service, app)
	relate(201, app, server)
	relate(201, other, server)
	relate(400, server, server)
	relate(409, service, app)

	graph := "/api/servidora/1/cmdb/graph/"
	levels := func(r reply) string {
		var all []string
		for _, n := range r.at("nodes").([]any) {
			n := n.(map[string]any)
			all = append(all, fmt.Sprint(n["name"], n["level"]))
		}
		return strings.Join(all, " ")
	}
	seen := ada.want(200, "GET", graph+app, "")
	equal(t, "around billing", levels(seen), "billing0 db-11 Portal-1")
	equal(t, "edges", len(seen.at("edges").([]any)), 2)
	equal(t, "kind", seen.at("edges", 0, "type"), "Depends on::Used by")
	equal(t, "class", seen.at("nodes", 2, "label"), "Business service")
	equal(t, "near", levels(ada.want(200, "GET", graph+server+"?depth=1", "")), "billing-1 db-10 other-1")
	circle := relate(201, server, service).at("result", "sys_id").(string)
	equal(t, "a circle", levels(ada.want(200, "GET", graph+app, "")), "billing0 db-11 other-3 Portal-1")
	equal(t, "the short way round", levels(ada.want(200, "GET", graph+service, "")), "billing1 db-1-1 other-2 Portal0")
	ada.want(204, "DELETE", nowPath+"cmdb_rel_ci/"+circle, "")
	ada.want(400, "GET", graph+app+"?depth=9", "")
	ada.want(404, "GET", graph+"nothing", "")

	// Others see nothing, until a rule lets them see some items. The map then ends
	// where they may not look.
	s.anonymous().want(401, "GET", graph+app, "")
	mei.want(404, "GET", graph+app, "")
	mei.want(403, "POST", nowPath+"cmdb_rel_ci", fmt.Sprintf(`{"parent":%q,"child":%q,"type":%q}`, service, server, kind))
	ada.rules("cmdb_ci", `{"action":"read","condition":"name!=billing"}`)
	ada.rules("cmdb_rel_ci", `{"action":"read"}`)
	equal(t, "hidden item", levels(mei.want(200, "GET", graph+service, "")), "Portal0")
	equal(t, "seen items", levels(mei.want(200, "GET", graph+server, "")), "db-10 other-1")
	equal(t, "hidden kind", mei.want(200, "GET", graph+server, "").at("edges", 0, "type"), "")

	// A file finds the items that are there by their serial number.
	run := func() string {
		r := ada.want(200, "POST", importsPath+"/run", `{"table":"cmdb_ci_server","format":"csv","content":"name,serial_number\ndb-1 new,SN-1\nweb,SN-2\n","mapping":{"name":"name","serial_number":"serial_number"},"match":["serial_number"]}`)
		return fmt.Sprint(r.at("created"), r.at("updated"), r.at("failed"))
	}
	equal(t, "import", run(), "1 1 0")
	equal(t, "import again", run(), "0 2 0")
	equal(t, "renamed", ada.want(200, "GET", nowPath+"cmdb_ci/"+server, "").at("result", "name"), "db-1 new")

	// What is near comes first when there is too much.
	names, links := "name\n", "parent,type,child\n"
	for i := range 220 {
		names += fmt.Sprintf("leaf %d\n", i)
		links += fmt.Sprintf("hub,Depends on::Used by,leaf %d\n", i)
	}
	fill := func(table, content, mapping string) {
		r := ada.want(200, "POST", importsPath+"/run", fmt.Sprintf(`{"table":%q,"format":"csv","content":%q,"mapping":%s}`, table, content, mapping))
		equal(t, "filled "+table, fmt.Sprint(r.at("failed"), r.at("next") == r.at("rows")), "0 true")
	}
	fill("cmdb_ci", names+"hub\nroot\nabove\n", `{"name":"name"}`)
	fill("cmdb_rel_ci", links+"root,Depends on::Used by,hub\nabove,Depends on::Used by,root\n", `{"parent":"parent","type":"type","child":"child"}`)
	root := ada.want(200, "GET", nowPath+"cmdb_ci?sysparm_query=name=root", "").at("result", 0, "sys_id").(string)
	big := ada.want(200, "GET", graph+root, "")
	equal(t, "most items", len(big.at("nodes").([]any)), 200)
	equal(t, "more", big.at("more"), true)
	equal(t, "the one above", strings.Contains(levels(big), "above-1"), true)
	equal(t, "all connected", len(big.at("edges").([]any)), 199)

	// An item takes its relationships along.
	ada.want(204, "DELETE", nowPath+"cmdb_ci_appl/"+app, "")
	equal(t, "left", len(ada.want(200, "GET", nowPath+"cmdb_rel_ci?sysparm_query=parent.nameSTARTSWITHPortal^ORparent="+other, "").at("result").([]any)), 1)
}
