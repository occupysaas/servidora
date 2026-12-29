package server

import (
	"fmt"
	"testing"
)

func TestFileImportsPreviewCrossFileReferencesAndIdempotency(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Access checks: only administrators can preview or run imports.
	mei.want(403, "POST", "/api/servidora/1/imports/preview", `{"table":"task","format":"csv","content":"short_description\nHello"}`)
	mei.want(403, "POST", "/api/servidora/1/imports/run", `{"table":"task","format":"csv","content":"short_description\nHello"}`)
	s.anonymous().want(401, "POST", "/api/servidora/1/imports/preview", `{}`)

	// 1. Preview a groups CSV and verify auto-suggested mapping + match column.
	groupsCSV := "sys_id,name,description\nlegacy-grp-01,Platform Ops,Runs production clusters\nlegacy-grp-02,Service Desk,Tier 1 support\n"
	prev := ada.want(200, "POST", "/api/servidora/1/imports/preview", fmt.Sprintf(`{"table":"sys_user_group","format":"csv","content":%q}`, groupsCSV))
	equal(t, "total rows", prev.at("total_rows"), 2.0)
	equal(t, "suggested match", prev.at("suggested_match"), "sys_id")
	equal(t, "mapped name", prev.at("suggested_mapping", "name"), "name")

	// 2. Import groups (records legacy-grp-01 and legacy-grp-02 in import_keys).
	runGroups := ada.want(200, "POST", "/api/servidora/1/imports/run", fmt.Sprintf(`{
		"table":"sys_user_group","format":"csv","content":%q,
		"match_column":"sys_id",
		"mapping":{"name":"name","description":"description"}
	}`, groupsCSV))
	equal(t, "groups created", runGroups.at("created"), 2.0)
	equal(t, "groups updated", runGroups.at("updated"), 0.0)

	// 3. Import tasks JSON referencing legacy-grp-01 by its exported sys_id!
	tasksJSON := `[
		{"sys_id":"legacy-task-1","short_description":"Migrate database","assignment_group":"legacy-grp-01","priority":"High"},
		{"sys_id":"legacy-task-2","short_description":"Reset VPN cert","assignment_group":"Service Desk","priority":"2"}
	]`
	runTasks1 := ada.want(200, "POST", "/api/servidora/1/imports/run", fmt.Sprintf(`{
		"table":"task","format":"json","content":%q,
		"match_column":"sys_id",
		"mapping":{"short_description":"short_description","assignment_group":"assignment_group","priority":"priority"}
	}`, tasksJSON))
	equal(t, "tasks created", runTasks1.at("created"), 2.0)
	equal(t, "tasks updated", runTasks1.at("updated"), 0.0)

	// Verify cross-file reference resolved legacy-grp-01 -> Platform Ops.
	listed := ada.want(200, "GET", nowPath+"task?sysparm_query=short_description=Migrate+database&sysparm_display_value=true", "")
	equal(t, "resolved group display", listed.at("result", 0, "assignment_group", "display_value"), "Platform Ops")
	equal(t, "mapped priority choice", listed.at("result", 0, "priority"), "High")

	// 4. Re-running the same tasks import updates in place with ZERO duplicates.
	runTasks2 := ada.want(200, "POST", "/api/servidora/1/imports/run", fmt.Sprintf(`{
		"table":"task","format":"json","content":%q,
		"match_column":"sys_id",
		"mapping":{"short_description":"short_description","assignment_group":"assignment_group","priority":"priority"}
	}`, tasksJSON))
	equal(t, "re-run created 0", runTasks2.at("created"), 0.0)
	equal(t, "re-run updated 2", runTasks2.at("updated"), 2.0)
	equal(t, "total tasks still 2", len(ada.want(200, "GET", nowPath+"task", "").at("result").([]any)), 2)
}
