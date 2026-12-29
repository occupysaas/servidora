package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/occupysaas/servidora/internal/sla"
	"github.com/occupysaas/servidora/internal/tables"
)

const slaPath = "/api/servidora/1/sla"

type setClock struct {
	mu sync.Mutex
	t  time.Time
}

func newSetClock(iso string) *setClock {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		panic(err)
	}
	return &setClock{t: t}
}

func (c *setClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *setClock) Set(iso string) {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		panic(err)
	}
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

func TestSLAAccessAndValidation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	anon := s.anonymous()

	// Seeded default schedule exists.
	list := ada.want(200, "GET", slaPath+"/schedules", "")
	equal(t, "seeded schedule count", len(list.at("schedules").([]any)), 1)
	seededID := list.at("schedules", 0, "id").(string)

	// Non-admin and anonymous are refused on admin SLA endpoints.
	for _, r := range [][3]string{
		{"GET", slaPath + "/schedules", ""},
		{"POST", slaPath + "/schedules", `{"name":"Test","timezone":"UTC","windows":[{"dayOfWeek":1,"startMinute":540,"endMinute":1020}]}`},
		{"GET", slaPath + "/schedules/" + seededID, ""},
		{"PUT", slaPath + "/schedules/" + seededID, `{"name":"Test","timezone":"UTC","windows":[{"dayOfWeek":1,"startMinute":540,"endMinute":1020}]}`},
		{"DELETE", slaPath + "/schedules/" + seededID, ""},
		{"GET", slaPath + "/definitions", ""},
		{"POST", slaPath + "/definitions", `{"name":"R","table":"incident","targetType":"response","durationSeconds":900}`},
	} {
		mei.want(403, r[0], r[1], r[2])
		anon.want(401, r[0], r[1], r[2])
	}

	// Schedule validation.
	badSched := ada.want(400, "POST", slaPath+"/schedules", `{"name":"Bad","timezone":"Not/A_Zone","windows":[]}`)
	equal(t, "bad timezone", badSched.at("error", "fields", "timezone") != nil, true)
	equal(t, "empty windows", badSched.at("error", "fields", "windows") != nil, true)
	left := ada.want(400, "POST", slaPath+"/schedules", `{"name":"Left out","windows":[{"endMinute":720}]}`)
	for _, name := range []string{"timezone", "windows.0.dayOfWeek", "windows.0.startMinute"} {
		equal(t, "left out "+name, left.at("error", "fields", name) != nil, true)
	}

	// The lists come in pages.
	for i := range 3 {
		ada.want(201, "POST", slaPath+"/schedules", fmt.Sprintf(`{"name":"Page %d","timezone":"UTC","windows":[{"dayOfWeek":1,"startMinute":0,"endMinute":1}]}`, i))
	}
	paged := ada.want(200, "GET", slaPath+"/schedules?search=page&offset=1&limit=1", "")
	equal(t, "total", paged.at("total"), 3.0)
	equal(t, "page", paged.at("schedules", 0, "name"), "Page 1")
	equal(t, "one", len(paged.at("schedules").([]any)), 1)
	equal(t, "windows", paged.at("schedules", 0, "windows"), 1.0)
	ada.want(400, "GET", slaPath+"/definitions?limit=101", "")

	// Hours that are hardly ever open would never let a long target end.
	sparse := paged.at("schedules", 0, "id").(string)
	long := `{"name":"Long","table":"incident","targetType":"resolution","durationSeconds":%d,"scheduleId":%q}`
	never := ada.want(400, "POST", slaPath+"/definitions", fmt.Sprintf(long, 31536000, sparse))
	equal(t, "never ends", never.at("error", "fields", "durationSeconds") != nil, true)
	longID := ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(long, 600, sparse)).at("id").(string)
	ada.want(204, "DELETE", slaPath+"/definitions/"+longID, "")

	// Definition validation: non-task table, invalid condition, and out-of-range position refused.
	badDef := ada.want(400, "POST", slaPath+"/definitions", `{"name":"Bad","table":"sys_user","targetType":"other","durationSeconds":0,"warningPercent":100,"position":-1,"startCondition":"nope=1"}`)
	equal(t, "non-task table", badDef.at("error", "fields", "table") != nil, true)
	equal(t, "bad targetType", badDef.at("error", "fields", "targetType") != nil, true)
	equal(t, "bad duration", badDef.at("error", "fields", "durationSeconds") != nil, true)
	equal(t, "bad warning", badDef.at("error", "fields", "warningPercent") != nil, true)
	equal(t, "bad position", badDef.at("error", "fields", "position") != nil, true)

	badCond := ada.want(400, "POST", slaPath+"/definitions", `{"name":"BadCond","table":"incident","targetType":"response","durationSeconds":900,"startCondition":"not_a_field=1"}`)
	equal(t, "bad startCondition", badCond.at("error", "fields", "startCondition") != nil, true)

	// Schedule referenced by a definition cannot be deleted.
	defID := ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(
		`{"name":"P1 Response","table":"incident","targetType":"response","durationSeconds":900,"scheduleId":%q,"startCondition":"priority=1","stopCondition":"state!=1"}`,
		seededID)).at("id").(string)
	ada.want(409, "DELETE", slaPath+"/schedules/"+seededID, "")
	ada.want(204, "DELETE", slaPath+"/definitions/"+defID, "")
	ada.want(204, "DELETE", slaPath+"/schedules/"+seededID, "")

	// Direct Table API create on task_sla and save rules on task_sla are refused.
	incID := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Test"}`).at("result", "sys_id").(string)
	ada.want(409, "POST", nowPath+"task_sla", fmt.Sprintf(`{"task":%q,"target_name":"Forged"}`, incID))
	ada.want(400, "PUT", tablesPath+"/task_sla/save-rules", `{"rules":[{"name":"Tamper","when":"both","action":"set","field":"stage","value":"achieved","active":true}]}`)
}

func TestSLALifecycleBusinessHoursDSTHolidaysPauseWarningBreach(t *testing.T) {
	t.Parallel()
	// Start on Friday 2026-03-06 14:00 EST (19:00Z), right before NY spring-forward weekend
	// (2026-03-08) and a Monday holiday (2026-03-09).
	clock := newSetClock("2026-03-06T19:00:00Z")
	s := newSiteWith(t, Config{Now: clock.Now})
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")
	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":%q,"role":%q}`, bobID, agentRole))

	// Create America/New_York Mon-Fri 09:00-17:00 schedule with Monday 2026-03-09 holiday.
	nySched := ada.want(201, "POST", slaPath+"/schedules", `{
		"name": "NY Business Hours",
		"timezone": "America/New_York",
		"windows": [
			{"dayOfWeek": 1, "startMinute": 540, "endMinute": 1020},
			{"dayOfWeek": 2, "startMinute": 540, "endMinute": 1020},
			{"dayOfWeek": 3, "startMinute": 540, "endMinute": 1020},
			{"dayOfWeek": 4, "startMinute": 540, "endMinute": 1020},
			{"dayOfWeek": 5, "startMinute": 540, "endMinute": 1020}
		],
		"holidays": [
			{"date": "2026-03-09", "name": "Founders Day", "annual": false}
		]
	}`).at("id").(string)

	// Response target: 1h, warn at 75% (45m), start when priority=1, stop when state!=1, cancel when priority!=1.
	ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(`{
		"name": "P1 Response",
		"table": "incident",
		"targetType": "response",
		"durationSeconds": 3600,
		"warningPercent": 75,
		"scheduleId": %q,
		"startCondition": "priority=1",
		"stopCondition": "state!=1",
		"cancelCondition": "priority!=1",
		"active": true,
		"position": 1
	}`, nySched))

	// Resolution target: 4h, warn at 75% (3h), pause on hold (state=3), stop when resolved/closed (stateIN6,7), cancel when priority!=1 or state=8.
	ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(`{
		"name": "P1 Resolution",
		"table": "incident",
		"targetType": "resolution",
		"durationSeconds": 14400,
		"warningPercent": 75,
		"scheduleId": %q,
		"startCondition": "priority=1",
		"pauseCondition": "state=3",
		"stopCondition": "stateIN6,7",
		"cancelCondition": "priority!=1^ORstate=8",
		"active": true,
		"position": 2
	}`, nySched))

	// Mei opens a P1 incident at Fri 14:00 EST (19:00Z).
	incID := mei.want(201, "POST", nowPath+"incident", `{"short_description":"Core router down","impact":"1","urgency":"1"}`).at("result", "sys_id").(string)

	// Access isolation: Mei and Bob (agent) see the task SLAs; Sam gets 404 on /sla/tasks and 0 rows on task_sla.
	sam.want(404, "GET", slaPath+"/tasks/"+incID, "")
	equal(t, "sam sees 0 task_sla", len(sam.want(200, "GET", nowPath+"task_sla", "").at("result").([]any)), 0)
	equal(t, "bob sees 2 task_sla", len(bob.want(200, "GET", slaPath+"/tasks/"+incID, "").at("targets").([]any)), 2)

	byName := func(c *client) map[string]map[string]any {
		t.Helper()
		res := c.want(200, "GET", slaPath+"/tasks/"+incID, "")
		out := map[string]map[string]any{}
		for _, item := range res.at("targets").([]any) {
			m := item.(map[string]any)
			out[m["name"].(string)] = m
		}
		return out
	}

	got := byName(mei)
	equal(t, "response plannedEnd", got["P1 Response"]["plannedEndTime"], "2026-03-06T20:00:00Z")
	equal(t, "response warningTime", got["P1 Response"]["warningTime"], "2026-03-06T19:45:00Z")
	// Resolution: 3h Fri (14-17 EST) + skip Sat/Sun (DST spring-forward!) + skip Mon holiday + 1h Tue (09-10 EDT = 13Z-14Z).
	equal(t, "resolution plannedEnd across DST+holiday", got["P1 Resolution"]["plannedEndTime"], "2026-03-10T14:00:00Z")

	// Advance clock to Fri 14:45 EST (19:45Z): response hits warning (75%), not breached.
	clock.Set("2026-03-06T19:45:00Z")
	refresher := &sla.Service{DB: s.db, Tables: &tables.Service{DB: s.db}, Now: clock.Now}
	n, err := refresher.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "refreshed 1 warning row", n, 1)
	saved := func(name, field string) any {
		t.Helper()
		return bob.want(200, "GET", nowPath+"task_sla?sysparm_query=task="+incID+"^target_name="+strings.ReplaceAll(name, " ", "%20"), "").at("result", 0, field)
	}
	equal(t, "saved warning", saved("P1 Response", "warning_reached"), "true")
	equal(t, "saved breach", saved("P1 Response", "has_breached"), "false")
	got = byName(bob)
	equal(t, "response warningReached", got["P1 Response"]["warningReached"], true)
	equal(t, "response hasBreached", got["P1 Response"]["hasBreached"], false)
	equal(t, "response stage", got["P1 Response"]["stage"], "in_progress")

	// Bob responds at Fri 14:50 EST (19:50Z) by setting state=2 (In progress) -> Response Achieved!
	clock.Set("2026-03-06T19:50:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"2"}`)
	got = byName(bob)
	equal(t, "response achieved", got["P1 Response"]["stage"], "achieved")
	equal(t, "response inactive", got["P1 Response"]["active"], false)
	equal(t, "response not breached", got["P1 Response"]["hasBreached"], false)

	// Bob pauses incident (state=3 On hold) at Fri 15:00 EST (20:00Z): 1h elapsed, 3h remaining.
	clock.Set("2026-03-06T20:00:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"3","hold_reason":"awaiting_caller"}`)
	got = byName(bob)
	equal(t, "resolution paused", got["P1 Resolution"]["stage"], "paused")
	equal(t, "resolution paused elapsed", got["P1 Resolution"]["businessDurationSeconds"], 3600.0)
	equal(t, "resolution plannedEnd cleared while paused", got["P1 Resolution"]["plannedEndTime"], nil)

	// Resume at Tue 2026-03-10 10:00 EDT (14:00Z) after weekend + DST spring-forward + Monday holiday.
	// 3h remaining -> plannedEnd shifts to Tue 13:00 EDT (17:00Z)!
	clock.Set("2026-03-10T14:00:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"2"}`)
	got = byName(bob)
	equal(t, "resolution resumed", got["P1 Resolution"]["stage"], "in_progress")
	equal(t, "resolution resumed plannedEnd", got["P1 Resolution"]["plannedEndTime"], "2026-03-10T17:00:00Z")
	equal(t, "resolution business pause", got["P1 Resolution"]["businessPauseSeconds"], 10800.0)

	// Advance clock past breach to Tue 13:05 EDT (17:05Z) and run Refresh.
	clock.Set("2026-03-10T17:05:00Z")
	n, err = refresher.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "refreshed 1 breached row", n, 1)
	equal(t, "saved breach", saved("P1 Resolution", "has_breached"), "true")
	equal(t, "saved stage", saved("P1 Resolution", "stage"), "breached")
	equal(t, "saved time of the breach", saved("P1 Resolution", "breached_at"), "2026-03-10 17:00:00")
	got = byName(bob)
	equal(t, "resolution breached", got["P1 Resolution"]["stage"], "breached")
	equal(t, "resolution hasBreached", got["P1 Resolution"]["hasBreached"], true)
	equal(t, "resolution breachedAt", got["P1 Resolution"]["breachedAt"], "2026-03-10T17:00:00Z")
	equal(t, "resolution still active until resolved", got["P1 Resolution"]["active"], true)

	// Resolve incident at Tue 13:10 EDT (17:10Z) -> active=false, stage stays breached.
	clock.Set("2026-03-10T17:10:00Z")
	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"6","close_code":"solved_permanently","close_notes":"Replaced SFP"}`)
	got = byName(bob)
	equal(t, "resolution final stage", got["P1 Resolution"]["stage"], "breached")
	equal(t, "resolution final active", got["P1 Resolution"]["active"], false)
	equal(t, "resolution endTime", got["P1 Resolution"]["endTime"], "2026-03-10T17:10:00Z")

	// Table API reflects task_sla records cleanly for P1 reporting and cannot be deleted directly.
	slaRows := bob.want(200, "GET", nowPath+"task_sla?sysparm_query=task="+incID+"^ORDERBYtarget_name", "")
	equal(t, "task_sla rows", len(slaRows.at("result").([]any)), 2)
	slaID := slaRows.at("result", 0, "sys_id").(string)
	ada.want(409, "DELETE", nowPath+"task_sla/"+slaID, "")
	ada.want(409, "PATCH", nowPath+"task_sla/"+slaID, `{"stage":"achieved"}`)

	// Deleting the incident cascades cleanly to its task_sla rows.
	ada.want(204, "DELETE", nowPath+"incident/"+incID, "")
	afterDel := ada.want(200, "GET", nowPath+"task_sla?sysparm_query=task="+incID, "")
	equal(t, "task_sla deleted with task", len(afterDel.at("result").([]any)), 0)
}

func TestSLASnapshotImmutabilityAndCancelOnPriorityChange(t *testing.T) {
	t.Parallel()
	clock := newSetClock("2026-04-06T09:00:00Z") // Monday 09:00 UTC
	s := newSiteWith(t, Config{Now: clock.Now})
	ada := s.signIn("ada@example.com")

	// 24x7 definition (no schedule): 2 hours resolution for P1.
	defID := ada.want(201, "POST", slaPath+"/definitions", `{
		"name": "P1 24x7 Resolution",
		"table": "incident",
		"targetType": "resolution",
		"durationSeconds": 7200,
		"warningPercent": 50,
		"startCondition": "priority=1",
		"stopCondition": "stateIN6,7",
		"cancelCondition": "priority!=1",
		"active": true
	}`).at("id").(string)

	inc1 := ada.want(201, "POST", nowPath+"incident", `{"short_description":"First P1","impact":"1","urgency":"1"}`).at("result", "sys_id").(string)
	t1 := ada.want(200, "GET", slaPath+"/tasks/"+inc1, "")
	equal(t, "inc1 initial plannedEnd", t1.at("targets", 0, "plannedEndTime"), "2026-04-06T11:00:00Z")

	// Admin shortens the definition to 30 minutes while inc1 is running.
	ada.want(200, "PUT", slaPath+"/definitions/"+defID, `{
		"name": "P1 24x7 Resolution",
		"table": "incident",
		"targetType": "resolution",
		"durationSeconds": 1800,
		"warningPercent": 50,
		"startCondition": "priority=1",
		"stopCondition": "stateIN6,7",
		"cancelCondition": "priority!=1",
		"active": true
	}`)

	// Advance 45 minutes: inc1 MUST NOT breach (still on 2h snapshot), whereas a new inc2 uses 30m!
	clock.Set("2026-04-06T09:45:00Z")
	inc2 := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Second P1","impact":"1","urgency":"1"}`).at("result", "sys_id").(string)

	t1 = ada.want(200, "GET", slaPath+"/tasks/"+inc1, "")
	equal(t, "inc1 keeps 2h snapshot", t1.at("targets", 0, "targetDurationSeconds"), 7200.0)
	equal(t, "inc1 not breached at 45m", t1.at("targets", 0, "hasBreached"), false)
	equal(t, "inc1 plannedEnd unchanged", t1.at("targets", 0, "plannedEndTime"), "2026-04-06T11:00:00Z")

	t2 := ada.want(200, "GET", slaPath+"/tasks/"+inc2, "")
	equal(t, "inc2 uses updated 30m definition", t2.at("targets", 0, "targetDurationSeconds"), 1800.0)
	equal(t, "inc2 plannedEnd", t2.at("targets", 0, "plannedEndTime"), "2026-04-06T10:15:00Z")

	// Downgrading inc1 to P3 cancels its running P1 target.
	ada.want(200, "PATCH", nowPath+"incident/"+inc1, `{"impact":"3","urgency":"3"}`)
	t1 = ada.want(200, "GET", slaPath+"/tasks/"+inc1, "")
	equal(t, "inc1 cancelled", t1.at("targets", 0, "stage"), "cancelled")
	equal(t, "inc1 inactive", t1.at("targets", 0, "active"), false)
}

// Tasks that Servidora makes and closes itself have targets too.
func TestSLAOfOwnTasks(t *testing.T) {
	t.Parallel()
	_, ada, mei, laptop, _ := shelf(t)
	for _, table := range []string{"sc_request", "sc_req_item", "sc_task"} {
		ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(`{"name":%q,"table":%q,"targetType":"resolution","durationSeconds":3600,"stopCondition":"state=3","cancelCondition":"state=4"}`, "Of "+table, table))
	}
	stage := func(task string) string {
		t.Helper()
		targets := ada.want(200, "GET", slaPath+"/tasks/"+task, "")
		equal(t, "targets", len(targets.at("targets").([]any)), 1)
		return targets.at("targets", 0, "stage").(string)
	}
	id := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"Mine broke","size":"s"}}]}`).at("id").(string)
	request := ada.want(200, "GET", requestsPath+"/"+id, "")
	item, first := request.at("items", 0, "id").(string), request.at("items", 0, "tasks", 0, "id").(string)
	for _, task := range []string{id, item, first} {
		equal(t, "started", stage(task), "in_progress")
	}
	ada.want(200, "PATCH", nowPath+"sc_task/"+first, `{"state":"3"}`)
	equal(t, "first", stage(first), "achieved")
	second := ada.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "tasks", 1, "id").(string)
	equal(t, "second", stage(second), "in_progress")
	ada.want(200, "PATCH", nowPath+"sc_req_item/"+item, `{"state":"4"}`)
	equal(t, "second", stage(second), "cancelled")
	equal(t, "item", stage(item), "cancelled")
	if stage(id) == "in_progress" {
		t.Error("the request closed, but its target goes on")
	}

	// Several targets, to look at their order.
	for i := range 4 {
		ada.want(201, "POST", slaPath+"/definitions", fmt.Sprintf(`{"name":"Extra %d","table":"sc_request","targetType":"response","durationSeconds":%d,"stopCondition":"state=3"}`, i, 3000-600*i))
	}
	more := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"Mine broke","size":"s"}}]}`).at("id").(string)
	equal(t, "soonest first", mei.want(200, "GET", slaPath+"/tasks/"+more, "").at("targets", 0, "name"), "Extra 3")

	// Fields that Mei can't read are left out, and what follows from them.
	ada.want(201, "POST", nowPath+"sys_user_role", `{"name":"keeper"}`)
	rules := ada.want(200, "GET", tablesPath+"/task_sla/rules", "").at("rules").([]any)
	for _, field := range []string{"target_name", "planned_end_time"} {
		rules = append(rules, map[string]any{"action": "read", "field": field, "role": "keeper"})
	}
	encoded, err := json.Marshal(map[string]any{"rules": rules})
	if err != nil {
		t.Fatal(err)
	}
	ada.want(200, "PUT", tablesPath+"/task_sla/rules", string(encoded))
	for name := range mei.want(200, "GET", slaPath+"/tasks/"+id, "").at("targets", 0).(map[string]any) {
		switch name {
		case "sys_id", "task", "definitionId", "targetType", "timezone":
		default:
			t.Errorf("Mei sees %s", name)
		}
	}
	var order []string
	for _, target := range mei.want(200, "GET", slaPath+"/tasks/"+more, "").at("targets").([]any) {
		order = append(order, target.(map[string]any)["sys_id"].(string))
	}
	if len(order) != 5 || !slices.IsSorted(order) {
		t.Errorf("the order tells which target ends first: %v", order)
	}
}
