package server

import (
	"fmt"
	"strings"
	"testing"
)

func TestCMDBClassesGraphAndImport(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Create CIs across subclasses on the table inheritance engine.
	srv := ada.want(201, "POST", nowPath+"cmdb_ci_server", `{"name":"db-prod-01","serial_number":"SN-DB-01","ip_address":"10.10.0.5","os":"Debian 13","cpu_count":32,"ram_gb":128}`)
	srvID := srv.at("result", "sys_id").(string)
	equal(t, "CI prefix", strings.HasPrefix(srv.at("result", "number").(string), "CI"), true)

	app := ada.want(201, "POST", nowPath+"cmdb_ci_appl", `{"name":"billing-api","app_version":"2.4.0","environment":"production"}`)
	appID := app.at("result", "sys_id").(string)

	svc := ada.want(201, "POST", nowPath+"cmdb_ci_service", `{"name":"Customer Portal","service_tier":"tier1"}`)
	svcID := svc.at("result", "sys_id").(string)

	// Base cmdb_ci query returns all subclasses.
	allCIs := ada.want(200, "GET", nowPath+"cmdb_ci", "")
	equal(t, "all CI count", len(allCIs.at("result").([]any)), 3)

	// Build dependency chain: Customer Portal -> billing-api -> db-prod-01
	rel1 := ada.want(201, "POST", "/api/servidora/1/cmdb/relationships", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s","rel_type":"Depends on::Used by"}`, svcID, appID))
	rel1ID := rel1.at("sys_id").(string)
	ada.want(201, "POST", "/api/servidora/1/cmdb/relationships", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s","rel_type":"Runs on::Runs"}`, appID, srvID))

	// Self-loop and duplicate edge are rejected.
	ada.want(400, "POST", "/api/servidora/1/cmdb/relationships", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s"}`, srvID, srvID))
	ada.want(409, "POST", "/api/servidora/1/cmdb/relationships", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s","rel_type":"Depends on::Used by"}`, svcID, appID))

	// Cycle-safe graph traversal from db-prod-01 finds all 3 nodes and 2 edges.
	graph := mei.want(200, "GET", "/api/servidora/1/cmdb/graph/"+srvID+"?depth=3", "")
	equal(t, "graph nodes", len(graph.at("nodes").([]any)), 3)
	equal(t, "graph edges", len(graph.at("edges").([]any)), 2)

	// Access control: ordinary user (Mei) can read graph, but cannot add/delete relationships or import.
	mei.want(403, "POST", "/api/servidora/1/cmdb/relationships", fmt.Sprintf(`{"parent_id":"%s","child_id":"%s"}`, svcID, srvID))
	mei.want(403, "DELETE", "/api/servidora/1/cmdb/relationships/"+rel1ID, "")
	mei.want(403, "POST", "/api/servidora/1/cmdb/import", `{"format":"json","content":"[]"}`)
	s.anonymous().want(401, "GET", "/api/servidora/1/cmdb/graph/"+srvID, "")

	// Idempotent CSV import: reconciles db-prod-01 by serial_number and creates a new server.
	csvBody := "name,serial_number,asset_tag,environment,operational_status,ip_address\n" +
		"db-prod-01-renamed,SN-DB-01,AT-001,production,maintenance,10.10.0.5\n" +
		"web-edge-02,SN-WEB-02,AT-002,production,operational,10.10.0.20\n"
	imp1 := ada.want(200, "POST", "/api/servidora/1/cmdb/import", fmt.Sprintf(`{"format":"csv","class":"cmdb_ci_server","content":%q}`, csvBody))
	equal(t, "first import created", imp1.at("created"), 1.0)
	equal(t, "first import updated", imp1.at("updated"), 1.0)

	// Re-running the exact same import creates 0 duplicates and updates 2 existing CIs.
	imp2 := ada.want(200, "POST", "/api/servidora/1/cmdb/import", fmt.Sprintf(`{"format":"csv","class":"cmdb_ci_server","content":%q}`, csvBody))
	equal(t, "second import created", imp2.at("created"), 0.0)
	equal(t, "second import updated", imp2.at("updated"), 2.0)

	// Delete relationship works for admin.
	ada.want(204, "DELETE", "/api/servidora/1/cmdb/relationships/"+rel1ID, "")
}
