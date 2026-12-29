package server

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const (
	reportsPath    = "/api/servidora/1/reports"
	dashboardsPath = "/api/servidora/1/dashboards"
)

func TestReportsAccessAndValidation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	anon := s.anonymous()

	// Seeded shared reports and default Operations dashboard exist.
	reps := ada.want(200, "GET", reportsPath, "")
	repList := reps.at("reports").([]any)
	equal(t, "seeded report count", len(repList), 8)
	var seededReportID string
	for _, item := range repList {
		m := item.(map[string]any)
		if m["name"] == "Open work" {
			seededReportID = m["id"].(string)
			break
		}
	}
	if seededReportID == "" {
		t.Fatal("seeded 'Open work' report not found")
	}

	dashes := ada.want(200, "GET", dashboardsPath, "")
	equal(t, "seeded dashboard count", len(dashes.at("dashboards").([]any)), 1)
	seededDashID := dashes.at("dashboards", 0, "id").(string)
	equal(t, "seeded dashboard name", dashes.at("dashboards", 0, "name"), "Operations dashboard")
	equal(t, "seeded dashboard default", dashes.at("dashboards", 0, "isDefault"), true)

	// Anonymous user gets 401 everywhere.
	for _, r := range [][3]string{
		{"GET", reportsPath, ""},
		{"POST", reportsPath, `{"name":"X","table":"task","chartType":"number","aggregate":"count"}`},
		{"POST", reportsPath + "/run", `{"table":"task","aggregate":"count"}`},
		{"POST", reportsPath + "/export", `{"table":"task","aggregate":"count"}`},
		{"GET", reportsPath + "/" + seededReportID, ""},
		{"PUT", reportsPath + "/" + seededReportID, `{"name":"X","table":"task","chartType":"number","aggregate":"count"}`},
		{"DELETE", reportsPath + "/" + seededReportID, ""},
		{"GET", reportsPath + "/" + seededReportID + "/run", ""},
		{"GET", reportsPath + "/" + seededReportID + "/export", ""},
		{"GET", dashboardsPath, ""},
		{"POST", dashboardsPath, `{"name":"D","widgets":[]}`},
		{"GET", dashboardsPath + "/" + seededDashID, ""},
		{"PUT", dashboardsPath + "/" + seededDashID, `{"name":"D","widgets":[]}`},
		{"DELETE", dashboardsPath + "/" + seededDashID, ""},
		{"GET", dashboardsPath + "/" + seededDashID + "/run", ""},
	} {
		anon.want(401, r[0], r[1], r[2])
	}

	// Non-admin cannot modify shared reports or dashboards.
	mei.want(403, "POST", reportsPath, `{"name":"Shared","table":"task","chartType":"number","aggregate":"count","shared":true}`)
	mei.want(403, "PUT", reportsPath+"/"+seededReportID, `{"name":"Hijack","table":"task","chartType":"number","aggregate":"count","shared":true}`)
	mei.want(403, "DELETE", reportsPath+"/"+seededReportID, "")
	mei.want(403, "POST", dashboardsPath, `{"name":"Shared Dash","shared":true,"widgets":[]}`)
	mei.want(403, "PUT", dashboardsPath+"/"+seededDashID, `{"name":"Hijack","shared":true,"widgets":[]}`)
	mei.want(403, "DELETE", dashboardsPath+"/"+seededDashID, "")

	// Non-admin cannot run or save reports on tables they cannot read (cmdb_ci is agent-only).
	mei.want(403, "POST", reportsPath+"/run", `{"table":"cmdb_ci","aggregate":"count"}`)
	mei.want(403, "POST", reportsPath+"/export", `{"table":"cmdb_ci","aggregate":"count"}`)
	mei.want(403, "POST", reportsPath, `{"name":"CIs","table":"cmdb_ci","chartType":"number","aggregate":"count"}`)

	// Unreadable fields (work_notes on task is agent-only) are refused with 403.
	mei.want(403, "POST", reportsPath+"/run", `{"table":"task","aggregate":"count","query":"work_notesISNOTEMPTY"}`)
	mei.want(403, "POST", reportsPath+"/run", `{"table":"task","aggregate":"count","groupBy":"work_notes"}`)

	// Personal report isolation: Mei creates one; Sam gets 404 on get/update/delete/run/export.
	myRep := mei.want(201, "POST", reportsPath, `{
		"name": "My open tasks",
		"table": "task",
		"query": "active=true",
		"chartType": "bar",
		"aggregate": "count",
		"groupBy": "priority"
	}`)
	myRepID := myRep.at("id").(string)
	equal(t, "personal canEdit", myRep.at("canEdit"), true)
	sam.want(404, "GET", reportsPath+"/"+myRepID, "")
	sam.want(404, "PUT", reportsPath+"/"+myRepID, `{"name":"Steal","table":"task","chartType":"number","aggregate":"count"}`)
	sam.want(404, "DELETE", reportsPath+"/"+myRepID, "")
	sam.want(404, "GET", reportsPath+"/"+myRepID+"/run", "")
	sam.want(404, "GET", reportsPath+"/"+myRepID+"/export", "")

	// Personal dashboard isolation.
	myDashID := mei.want(201, "POST", dashboardsPath, fmt.Sprintf(`{
		"name": "Mei Desk",
		"widgets": [{"reportId": %q, "width": 1}]
	}`, myRepID)).at("id").(string)
	sam.want(404, "GET", dashboardsPath+"/"+myDashID, "")
	sam.want(404, "PUT", dashboardsPath+"/"+myDashID, `{"name":"Steal","widgets":[]}`)
	sam.want(404, "DELETE", dashboardsPath+"/"+myDashID, "")
	sam.want(404, "GET", dashboardsPath+"/"+myDashID+"/run", "")

	// Admin cannot put a personal report onto a shared dashboard.
	adaPersonalID := ada.want(201, "POST", reportsPath, `{"name":"Ada private","table":"task","chartType":"number","aggregate":"count","shared":false}`).at("id").(string)
	badDash := ada.want(400, "POST", dashboardsPath, fmt.Sprintf(`{"name":"Bad Shared","shared":true,"widgets":[{"reportId":%q,"width":1}]}`, adaPersonalID))
	equal(t, "shared dash rejects personal report", badDash.at("error", "fields", "widgets.0.reportId") != nil, true)

	// Shared report used by a shared dashboard cannot be turned personal (409).
	ada.want(409, "PUT", reportsPath+"/"+seededReportID, `{"name":"Open work","table":"task","query":"active=true","chartType":"number","aggregate":"count","shared":false}`)

	// Validation checks.
	for name, tc := range map[string]struct{ field, body string }{
		"empty name":        {"name", `{"name":"  ","table":"task","chartType":"number","aggregate":"count"}`},
		"bad table":         {"table", `{"name":"X","table":"no_such_table","chartType":"number","aggregate":"count"}`},
		"bad chart":         {"chartType", `{"name":"X","table":"task","chartType":"radar","aggregate":"count"}`},
		"bad aggregate":     {"aggregate", `{"name":"X","table":"task","chartType":"number","aggregate":"median"}`},
		"missing metric":    {"metricField", `{"name":"X","table":"task","chartType":"number","aggregate":"sum"}`},
		"non-number metric": {"metricField", `{"name":"X","table":"task","chartType":"number","aggregate":"sum","metricField":"short_description"}`},
		"missing target":    {"targetQuery", `{"name":"X","table":"task_sla","chartType":"number","aggregate":"percent"}`},
		"journal group":     {"groupBy", `{"name":"X","table":"task","chartType":"bar","aggregate":"count","groupBy":"comments"}`},
		"age on text":       {"bucket", `{"name":"X","table":"task","chartType":"bar","aggregate":"count","groupBy":"priority","bucket":"age"}`},
		"orderby in query":  {"query", `{"name":"X","table":"task","chartType":"number","aggregate":"count","query":"active=true^ORDERBYnumber"}`},
		"limit too high":    {"limit", `{"name":"X","table":"task","chartType":"bar","aggregate":"count","groupBy":"priority","limit":101}`},
		"no groups at all":  {"limit", `{"name":"X","table":"task","chartType":"bar","aggregate":"count","groupBy":"priority","limit":0}`},
	} {
		if ada.want(400, "POST", reportsPath, tc.body).at("error", "fields", tc.field) == nil {
			t.Errorf("%s: no message for %s", name, tc.field)
		}
	}

	// Clean up personal items.
	mei.want(204, "DELETE", dashboardsPath+"/"+myDashID, "")
	mei.want(204, "DELETE", reportsPath+"/"+myRepID, "")
}

func TestReportsOpenWorkAgeVolumeTargetsMetAndIsolation(t *testing.T) {
	t.Parallel()
	clock := newSetClock("2026-05-01T12:00:00Z")
	s := newSiteWith(t, Config{Now: clock.Now})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")
	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":%q,"role":%q}`, bobID, agentRole))

	// Create 24x7 SLA definitions on incident: 1h response and 4h resolution.
	ada.want(201, "POST", slaPath+"/definitions", `{
		"name": "P1 Response",
		"table": "incident",
		"targetType": "response",
		"durationSeconds": 3600,
		"warningPercent": 75,
		"startCondition": "priority=1",
		"stopCondition": "state!=1",
		"cancelCondition": "priority!=1",
		"active": true
	}`)
	ada.want(201, "POST", slaPath+"/definitions", `{
		"name": "P1 Resolution",
		"table": "incident",
		"targetType": "resolution",
		"durationSeconds": 14400,
		"warningPercent": 75,
		"startCondition": "priority=1",
		"stopCondition": "stateIN6,7",
		"cancelCondition": "priority!=1",
		"active": true
	}`)

	// Create incidents across distinct ages and days:
	// 1) Mei opens a P1 incident 40 days ago (2026-03-22 10:00Z) -> gt_30d.
	clock.Set("2026-03-22T10:00:00Z")
	inc1 := mei.want(201, "POST", nowPath+"incident", `{"short_description":"=SUM(A1:A2) Old outage","impact":"1","urgency":"1"}`).at("result", "sys_id").(string)
	// Respond within 30m -> Response achieved!
	clock.Set("2026-03-22T10:30:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+inc1, `{"state":"2"}`)
	// Resolve 6h later -> Resolution breached (4h target), then closed (active=false).
	clock.Set("2026-03-22T16:00:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+inc1, `{"state":"7","close_code":"solved_permanently","close_notes":"Fixed"}`)

	// 2) Mei opens an active P1 incident 10 days ago (2026-04-21 12:00Z) -> 7_30d.
	clock.Set("2026-04-21T12:00:00Z")
	mei.want(201, "POST", nowPath+"incident", `{"short_description":"VPN flapping","impact":"1","urgency":"1"}`)

	// 3) Sam opens an active P3 incident 2 days ago (2026-04-29 12:00Z) -> 1_3d.
	clock.Set("2026-04-29T12:00:00Z")
	sam.want(201, "POST", nowPath+"incident", `{"short_description":"Printer jam","impact":"3","urgency":"3"}`)

	// 4) Mei opens an active P2 incident 5 hours ago (2026-05-01 07:00Z) -> lt_24h.
	clock.Set("2026-05-01T07:00:00Z")
	mei.want(201, "POST", nowPath+"incident", `{"short_description":"Slow Wi-Fi","impact":"2","urgency":"2"}`)

	// Back to "now" = 2026-05-01 12:00Z.
	clock.Set("2026-05-01T12:00:00Z")
	// Refresh SLA rows so inc2's running targets reflect breach at now.
	// Note: inc1 had 1 achieved + 1 breached; inc2 (opened 10 days ago) has 2 targets (response & resolution) still in_progress in DB unless refreshed;
	// let's check both before/after or verify exact counts on inc1's closed targets and inc2's active targets!
	// Even better: let's update opened_at on inc1..4? Wait: opened_at uses default 'now' from DB clock (not Go clock)!
	// Let's set explicit opened_at timestamps on the incidents via PATCH so age buckets are 100% deterministic!
	ada.want(200, "PATCH", nowPath+"incident/"+inc1, `{"opened_at":"2026-03-22 10:00:00"}`)
	allInc := ada.want(200, "GET", nowPath+"incident?sysparm_query=ORDERBYnumber", "").at("result").([]any)
	equal(t, "4 incidents created", len(allInc), 4)
	inc2 := allInc[1].(map[string]any)["sys_id"].(string)
	inc3 := allInc[2].(map[string]any)["sys_id"].(string)
	inc4 := allInc[3].(map[string]any)["sys_id"].(string)
	ada.want(200, "PATCH", nowPath+"incident/"+inc2, `{"opened_at":"2026-04-21 12:00:00"}`)
	ada.want(200, "PATCH", nowPath+"incident/"+inc3, `{"opened_at":"2026-04-29 12:00:00"}`)
	ada.want(200, "PATCH", nowPath+"incident/"+inc4, `{"opened_at":"2026-05-01 07:00:00"}`)

	// 1. Open work by priority: Bob sees 3 open incidents (P1, P2, P3); Mei sees 2 (P1, P2); Sam sees 1 (P3).
	bobOpen := bob.want(200, "POST", reportsPath+"/run", `{"table":"incident","query":"active=true","aggregate":"count","groupBy":"priority"}`)
	equal(t, "bob open total", bobOpen.at("totalRecords"), 3.0)
	equal(t, "bob open groups", len(bobOpen.at("rows").([]any)), 3)

	meiOpen := mei.want(200, "POST", reportsPath+"/run", `{"table":"incident","query":"active=true","aggregate":"count","groupBy":"priority"}`)
	equal(t, "mei open total", meiOpen.at("totalRecords"), 2.0)

	samOpen := sam.want(200, "POST", reportsPath+"/run", `{"table":"incident","query":"active=true","aggregate":"count","groupBy":"priority"}`)
	equal(t, "sam open total", samOpen.at("totalRecords"), 1.0)
	equal(t, "sam open group label", samOpen.at("rows", 0, "label"), "Low")

	// 2. Age buckets (deterministic with injected clock = 2026-05-01T12:00:00Z):
	// Active incidents: inc4 (5h -> lt_24h), inc3 (2d -> 1_3d), inc2 (10d -> 7_30d).
	ageRes := bob.want(200, "POST", reportsPath+"/run", `{"table":"incident","query":"active=true","aggregate":"count","groupBy":"opened_at","bucket":"age"}`)
	equal(t, "age total", ageRes.at("totalRecords"), 3.0)
	equal(t, "age bucket 0", ageRes.at("rows", 0, "key"), "lt_24h")
	equal(t, "age bucket 1", ageRes.at("rows", 1, "key"), "1_3d")
	equal(t, "age bucket 2", ageRes.at("rows", 2, "key"), "7_30d")

	// Verify drillQuery returned by age bucket actually finds the exact 1 record via Table API!
	drill := ageRes.at("rows", 0, "drillQuery").(string)
	drilled := bob.want(200, "GET", nowPath+"incident?sysparm_query="+url.QueryEscape(drill), "")
	equal(t, "drill finds exact record", len(drilled.at("result").([]any)), 1)
	equal(t, "drill record is inc4", drilled.at("result", 0, "sys_id"), inc4)

	// 3. Volume over time (by month of opened_at across all 4 incidents: 2026-03: 1, 2026-04: 2, 2026-05: 1).
	volRes := bob.want(200, "POST", reportsPath+"/run", `{"table":"incident","aggregate":"count","groupBy":"opened_at","bucket":"month"}`)
	equal(t, "volume total", volRes.at("totalRecords"), 4.0)
	equal(t, "month 0", volRes.at("rows", 0, "key"), "2026-03")
	equal(t, "month 0 count", volRes.at("rows", 0, "count"), 1.0)
	equal(t, "month 1", volRes.at("rows", 1, "key"), "2026-04")
	equal(t, "month 1 count", volRes.at("rows", 1, "count"), 2.0)
	equal(t, "month 2", volRes.at("rows", 2, "key"), "2026-05")
	equal(t, "month 2 count", volRes.at("rows", 2, "count"), 1.0)

	// 4. Service level targets met (percent on task_sla):
	// For closed inc1: 1 achieved (response), 1 breached (resolution) -> 50% met on inactive targets!
	slaMet := bob.want(200, "POST", reportsPath+"/run", `{
		"table": "task_sla",
		"query": "active=false^stage!=cancelled",
		"aggregate": "percent",
		"targetQuery": "has_breached=false"
	}`)
	equal(t, "sla total", slaMet.at("totalRecords"), 2.0)
	equal(t, "sla matched", slaMet.at("totalMatched"), 1.0)
	equal(t, "sla percent", slaMet.at("summaryValue"), 50.0)

	// Grouped by target_type: response = 100%, resolution = 0%.
	slaByType := bob.want(200, "POST", reportsPath+"/run", `{
		"table": "task_sla",
		"query": "active=false^stage!=cancelled",
		"aggregate": "percent",
		"targetQuery": "has_breached=false",
		"groupBy": "target_type"
	}`)
	equal(t, "sla group 0 label", slaByType.at("rows", 0, "label"), "Response")
	equal(t, "sla group 0 value", slaByType.at("rows", 0, "value"), 100.0)
	equal(t, "sla group 1 label", slaByType.at("rows", 1, "label"), "Resolution")
	equal(t, "sla group 1 value", slaByType.at("rows", 1, "value"), 0.0)

	// Sam has no P1 incidents -> sees 0 task_sla records.
	samSLA := sam.want(200, "POST", reportsPath+"/run", `{"table":"task_sla","query":"stage!=cancelled","aggregate":"percent","targetQuery":"has_breached=false"}`)
	equal(t, "sam sees 0 task_sla", samSLA.at("totalRecords"), 0.0)

	// 5. Custom table numeric aggregations (sum, avg, min, max) + unreadable reference masking.
	ada.want(201, "POST", tablesPath, `{
		"name": "vault",
		"label": "Vault",
		"fields": [{"name": "name", "label": "Name", "type": "text", "mandatory": true}]
	}`)
	ada.want(201, "POST", tablesPath, `{
		"name": "expense",
		"label": "Expense",
		"fields": [
			{"name": "category", "label": "Category", "type": "text"},
			{"name": "amount", "label": "Amount", "type": "number", "decimals": 2},
			{"name": "vault", "label": "Vault", "type": "reference", "table": "vault"}
		]
	}`)
	// Mei can read expense, but CANNOT read vault!
	ada.rules("expense", `{"action":"read"}`)
	ada.rules("vault", ``)
	v1 := ada.add("vault", `{"name":"Top Secret Vault"}`)
	ada.add("expense", fmt.Sprintf(`{"category":"cloud","amount":"100","vault":%q}`, v1))
	ada.add("expense", fmt.Sprintf(`{"category":"cloud","amount":"200","vault":%q}`, v1))
	ada.add("expense", `{"category":"travel","amount":"30"}`)

	// Weighted avg: (100 + 200 + 30) / 3 = 110 (NOT avg of group avgs (150+30)/2 = 90!).
	avgRes := ada.want(200, "POST", reportsPath+"/run", `{"table":"expense","aggregate":"avg","metricField":"amount","groupBy":"category"}`)
	equal(t, "weighted avg summary", avgRes.at("summaryValue"), 110.0)
	equal(t, "cloud avg", avgRes.at("rows", 0, "value"), 150.0)

	// Truncation with limit=1 still reports exact totalGroups=2 and totalRecords=3!
	sumRes := ada.want(200, "POST", reportsPath+"/run", `{"table":"expense","aggregate":"sum","metricField":"amount","groupBy":"category","limit":1}`)
	equal(t, "truncated true", sumRes.at("truncated"), true)
	equal(t, "totalGroups 2", sumRes.at("totalGroups"), 2.0)
	equal(t, "totalRecords 3", sumRes.at("totalRecords"), 3.0)
	equal(t, "summary sum 330", sumRes.at("summaryValue"), 330.0)
	equal(t, "top group sum 300", sumRes.at("rows", 0, "value"), 300.0)

	// Unreadable reference masking: Ada sees "Top Secret Vault"; Mei sees empty key & label (zero ID/title leak!).
	adaVault := ada.want(200, "POST", reportsPath+"/run", `{"table":"expense","aggregate":"count","groupBy":"vault"}`)
	equal(t, "ada sees vault title", adaVault.at("rows", 0, "label"), "Top Secret Vault")
	equal(t, "ada sees vault key", adaVault.at("rows", 0, "key"), v1)

	meiVault := mei.want(200, "POST", reportsPath+"/run", `{"table":"expense","aggregate":"count","groupBy":"vault"}`)
	equal(t, "mei sees 1 merged empty group", len(meiVault.at("rows").([]any)), 1)
	equal(t, "mei vault key masked", meiVault.at("rows", 0, "key"), "")
	equal(t, "mei vault label masked", meiVault.at("rows", 0, "label"), "")
	equal(t, "mei vault count still 3", meiVault.at("rows", 0, "count"), 3.0)
	equal(t, "no link for hidden and empty ones together", meiVault.at("rows", 0, "drillQuery"), nil)
	equal(t, "ada's link for the empty one", adaVault.at("rows", 1, "drillQuery"), "vaultISEMPTY")

	// 6. CSV export + formula injection neutralization.
	csvReq, err := http.NewRequest("POST", s.url+reportsPath+"/export", strings.NewReader(`{"name":"Incident Titles","table":"incident","aggregate":"count","groupBy":"short_description"}`))
	if err != nil {
		t.Fatal(err)
	}
	csvReq.Header.Set("Content-Type", "application/json")
	csvReq.Header.Set("Origin", s.url)
	csvResp, err := ada.http.Do(csvReq)
	if err != nil {
		t.Fatal(err)
	}
	csvBody, err := io.ReadAll(csvResp.Body)
	csvResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "csv status", csvResp.StatusCode, http.StatusOK)
	equal(t, "csv content type", csvResp.Header.Get("Content-Type"), "text/csv; charset=utf-8")
	equal(t, "csv filename", csvResp.Header.Get("Content-Disposition"), `attachment; filename="incident-titles.csv"`)
	if !strings.Contains(string(csvBody), "'=SUM(A1:A2) Old outage,1,25") {
		t.Errorf("expected neutralized formula cell in CSV, got:\n%s", string(csvBody))
	}

	// 7. Mixed-access shared dashboard + admin_log verification.
	ciRepID := ada.want(201, "POST", reportsPath, `{"name":"All CIs","table":"cmdb_ci","chartType":"number","aggregate":"count","shared":true}`).at("id").(string)
	taskRepID := ada.want(201, "POST", reportsPath, `{"name":"All Open Tasks","table":"task","query":"active=true","chartType":"number","aggregate":"count","shared":true}`).at("id").(string)
	mixedDashID := ada.want(201, "POST", dashboardsPath, fmt.Sprintf(`{
		"name": "Mixed Ops",
		"shared": true,
		"widgets": [
			{"reportId": %q, "width": 1},
			{"reportId": %q, "width": 1}
		]
	}`, taskRepID, ciRepID)).at("id").(string)

	// Admin sees both widgets; Mei sees task widget with only her 2 open tasks, and forbidden=true on CI widget!
	adaDash := ada.want(200, "GET", dashboardsPath+"/"+mixedDashID+"/run", "")
	equal(t, "ada task widget count", adaDash.at("widgets", 0, "result", "totalRecords"), 3.0)
	equal(t, "ada ci widget allowed", adaDash.at("widgets", 1, "forbidden"), nil)

	meiDash := mei.want(200, "GET", dashboardsPath+"/"+mixedDashID+"/run", "")
	equal(t, "mei task widget count", meiDash.at("widgets", 0, "result", "totalRecords"), 2.0)
	equal(t, "mei ci widget forbidden", meiDash.at("widgets", 1, "forbidden"), true)
	equal(t, "mei ci widget no result", meiDash.at("widgets", 1, "result"), nil)
	equal(t, "mei ci widget no report", meiDash.at("widgets", 1, "report"), nil)
	if text := fmt.Sprint(meiDash.at("dashboard"), meiDash.at("widgets", 1)); strings.Contains(text, "All CIs") || strings.Contains(text, "cmdb_ci") {
		t.Errorf("Mei learns about a report that she can't read: %s", text)
	}

	// Admin log recorded report_changed and dashboard_changed.
	logEntries := ada.want(200, "GET", "/api/servidora/1/log", "").at("entries").([]any)
	seen := map[string]int{}
	for _, entry := range logEntries {
		e := entry.(map[string]any)
		if e["record"] == ciRepID && e["action"] == "report_changed" || e["record"] == mixedDashID && e["action"] == "dashboard_changed" {
			equal(t, "who changed it", e["by"], "ada@example.com")
			seen[e["action"].(string)]++
		}
	}
	equal(t, "admin_log has the report", seen["report_changed"], 1)
	equal(t, "admin_log has the dashboard", seen["dashboard_changed"], 1)
}

// Nobody learns from a report or dashboard what they can't read in the records.
func TestReportsHideWhatAPersonCantRead(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"badge","label":"Badge","fields":[{"name":"name","label":"Name","type":"text"},{"name":"reason","label":"Reason","type":"text"}]}`)
	ada.rules("badge", `{"action":"read"},{"action":"read","field":"reason","role":"agent"}`)
	report := func(name, more string) string {
		return ada.want(201, "POST", reportsPath, fmt.Sprintf(`{"name":%q,"table":"badge","chartType":"number","aggregate":"count","shared":true%s}`, name, more)).at("id").(string)
	}
	secret := report("About Bob", `,"query":"reasonLIKEfire Bob"`)
	open := report("Everyone's", "")
	report("Unused target", `,"targetQuery":"reasonLIKEfire Bob"`)
	for _, path := range []string{"", "?table=badge"} {
		if text := fmt.Sprint(mei.want(200, "GET", reportsPath+path, "").at("reports")); strings.Contains(text, "Bob") || !strings.Contains(text, "Everyone's") {
			t.Errorf("Mei's list: %s", text)
		}
	}
	for _, path := range []string{"", "/run", "/export"} {
		mei.want(403, "GET", reportsPath+"/"+secret+path, "")
	}
	dash := func(who *client, status int, body string, ids ...string) reply {
		var widgets []string
		for _, id := range ids {
			widgets = append(widgets, fmt.Sprintf(`{"reportId":%q}`, id))
		}
		return who.want(status, "POST", dashboardsPath, fmt.Sprintf(`{"name":"D","widgets":[%s]%s}`, strings.Join(widgets, ","), body))
	}
	equal(t, "a widget with a hidden report", dash(mei, 400, "", secret).at("error", "fields", "widgets.0.reportId"), "There is no such report.")
	shared := dash(ada, 201, `,"shared":true`, secret).at("id").(string)
	own := dash(mei, 201, "", open).at("id").(string)

	// Ada takes a report back that Mei uses.
	ada.want(200, "PUT", reportsPath+"/"+open, `{"name":"Ada's plan","table":"badge","chartType":"number","aggregate":"count","shared":false}`)
	for _, path := range []string{"", "/" + shared, "/" + shared + "/run", "/" + own, "/" + own + "/run"} {
		text := fmt.Sprint(mei.want(200, "GET", dashboardsPath+path, "").body)
		if strings.Contains(text, "Bob") || strings.Contains(text, "Ada's") || strings.Contains(text, "Everyone's") {
			t.Errorf("Mei's dashboards%s: %s", path, text)
		}
	}

	many := make([]string, 21)
	for i := range many {
		many[i] = "nothing"
	}
	equal(t, "too many widgets", len(dash(ada, 400, "", many...).at("error", "fields").(map[string]any)), 1)

	// Several at a time leave one default, and a person's own comes first.
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() { dash(mei, 201, `,"isDefault":true`) })
	}
	all.Wait()
	list := mei.want(200, "GET", dashboardsPath, "").at("dashboards").([]any)
	defaults := 0
	for _, d := range list {
		if d := d.(map[string]any); d["isDefault"] == true && d["shared"] == false {
			defaults++
		}
	}
	equal(t, "own defaults", defaults, 1)
	equal(t, "the first one is Mei's", list[0].(map[string]any)["shared"], false)
}

func TestReportNumbersAndLinks(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"part","label":"Part","fields":[{"name":"kind","label":"Kind","type":"text"},{"name":"size","label":"Size","type":"number","decimals":2}]}`)
	for _, v := range [][2]string{{"a", "0.1"}, {"a", "0.2"}, {"b", "-5"}, {"b", "2"}, {"x^y", "1"}, {"", "3"}} {
		ada.add("part", fmt.Sprintf(`{"kind":%q,"size":%q}`, v[0], v[1]))
	}
	run := func(aggregate, query string) map[string]map[string]any {
		groups := map[string]map[string]any{}
		for _, row := range ada.want(200, "POST", reportsPath+"/run", fmt.Sprintf(`{"table":"part","groupBy":"kind","aggregate":%q,"metricField":"size","query":%q}`, aggregate, query)).at("rows").([]any) {
			groups[row.(map[string]any)["key"].(string)] = row.(map[string]any)
		}
		return groups
	}
	sum, low, high := run("sum", ""), run("min", ""), run("max", "")
	equal(t, "an exact sum", sum["a"]["value"], 0.3)
	equal(t, "a negative sum", sum["b"]["value"], -3.0)
	equal(t, "the smallest", low["b"]["value"], -5.0)
	equal(t, "the largest", high["b"]["value"], 2.0)
	equal(t, "a link that can't be written", sum["x^y"]["drillQuery"], nil)

	// Exact also where a floating number isn't.
	ada.want(201, "POST", tablesPath, `{"name":"atom","label":"Atom","fields":[{"name":"kind","label":"Kind","type":"text"},{"name":"mass","label":"Mass","type":"number"}]}`)
	ada.add("atom", `{"kind":"a","mass":"9007199254740992"}`)
	ada.add("atom", `{"kind":"a","mass":"1"}`)
	for _, group := range []string{"", "kind"} {
		body, _ := ada.wantRaw(200, "POST", reportsPath+"/run", strings.NewReader(`{"table":"atom","aggregate":"sum","metricField":"mass","groupBy":"`+group+`"}`), "application/json")
		if !strings.Contains(string(body), `"summaryValue":9007199254740993,`) {
			t.Errorf("a large sum by %q: %s", group, body)
		}
	}

	// A filter that leaves no room for another condition.
	full := strings.TrimSuffix(strings.Repeat("size<9^", 500), "^")
	equal(t, "a link that would be too long", run("count", full)["a"]["drillQuery"], nil)

	// The records behind each group are as many as it counts, whatever the filter.
	for _, query := range []string{"", "size>0", "size>1^ORsize<0.15", "size<0^NQsize>1", "size<0^ORsize=0.1^NQkind=b"} {
		for key, row := range run("count", query) {
			if link, ok := row["drillQuery"].(string); ok {
				found := ada.want(200, "GET", nowPath+"part?sysparm_query="+url.QueryEscape(link), "").at("result").([]any)
				equal(t, query+" for "+key, float64(len(found)), row["count"])
			}
		}
	}
}
