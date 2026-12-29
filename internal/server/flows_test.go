package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const flowsPath = "/api/servidora/1/flows"
const flowRunsPath = "/api/servidora/1/flow-runs"

func TestFlowsAccessAndValidation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Access control: anonymous gets 401, non-admin gets 403.
	s.anonymous().want(401, "GET", flowsPath, "")
	s.anonymous().want(401, "POST", flowsPath, `{}`)
	mei.want(403, "GET", flowsPath, "")
	mei.want(403, "POST", flowsPath, `{"name":"Blocked","table":"task"}`)

	// Protected tables and sysapproval_approver refuse flows.
	ada.want(400, "POST", flowsPath, `{"name":"User flow","table":"sys_user","triggerEvent":"create"}`)
	ada.want(400, "POST", flowsPath, `{"name":"Approval flow","table":"sysapproval_approver","triggerEvent":"create"}`)

	// Non-task table refuses approval steps.
	ada.want(201, "POST", tablesPath, `{"name":"x_asset","label":"Asset","fields":[{"name":"title","label":"Title","type":"text","maxLength":100}]}`)
	ada.want(400, "POST", flowsPath, `{
		"name": "Bad approval",
		"table": "x_asset",
		"triggerEvent": "create",
		"steps": [{"name": "Approve", "kind": "approval", "approval": {"who": "manager"}}]
	}`)

	// Invalid condition, invalid field, invalid wait duration, and scripting attempts are refused.
	ada.want(400, "POST", flowsPath, `{"name":"Bad cond","table":"task","triggerCondition":"no_such_field=1"}`)
	ada.want(400, "POST", flowsPath, `{"name":"Bad field","table":"task","steps":[{"name":"Set","kind":"update_record","field":"nonexistent","value":"x"}]}`)
	ada.want(400, "POST", flowsPath, `{"name":"Bad duration","table":"task","steps":[{"name":"Wait","kind":"wait","waitKind":"duration","durationMinutes":0}]}`)
	ada.want(400, "POST", flowsPath, `{"name":"No script","table":"task","steps":[{"name":"Script","kind":"script"}]}`)

	// Excessive nesting depth (>5) is rejected at save time.
	deep := `{"name":"d6","kind":"condition","condition":"priority=1","thenSteps":[]}`
	for i := 5; i >= 1; i-- {
		deep = fmt.Sprintf(`{"name":"d%d","kind":"condition","condition":"priority=1","thenSteps":[%s]}`, i, deep)
	}
	ada.want(400, "POST", flowsPath, `{"name":"Too deep","table":"task","steps":[`+deep+`]}`)
	fits := `{"name":"inside","kind":"update_record","field":"description","value":"x"}`
	for i := 5; i >= 1; i-- {
		fits = fmt.Sprintf(`{"name":"d%d","kind":"condition","condition":"priority=1","thenSteps":[%s]}`, i, fits)
	}
	ada.want(201, "POST", flowsPath, `{"name":"Five levels","table":"incident","active":false,"steps":[`+fits+`]}`)
	equal(t, "found by its table", ada.want(200, "GET", flowsPath+"?search=INCID&limit=1", "").at("total"), 1.0)

	// Create valid flow, update with optimistic concurrency, check admin log, and delete.
	created := ada.want(201, "POST", flowsPath, `{
		"name": "Triage task",
		"description": "Escalates urgent work",
		"table": "task",
		"triggerEvent": "create",
		"triggerCondition": "priority=1",
		"steps": [{"name": "Assign creator", "kind": "update_record", "field": "assigned_to", "value": "me"}]
	}`)
	flowID := created.at("id").(string)
	equal(t, "initial revision", created.at("revision"), float64(1))
	equal(t, "listed", len(ada.want(200, "GET", flowsPath+"?table=task", "").at("flows").([]any)), 1)

	// Non-admin cannot read, update, or delete.
	mei.want(403, "GET", flowsPath+"/"+flowID, "")
	mei.want(403, "PUT", flowsPath+"/"+flowID, `{"name":"Hack","table":"task"}`)
	mei.want(403, "DELETE", flowsPath+"/"+flowID, "")

	// Stale revision gets 409 Conflict.
	ada.want(409, "PUT", flowsPath+"/"+flowID, `{"name":"Stale","table":"task","revision":99}`)
	updated := ada.want(200, "PUT", flowsPath+"/"+flowID, `{
		"name": "Triage task v2",
		"table": "task",
		"triggerEvent": "both",
		"revision": 1,
		"steps": [{"name": "Assign creator", "kind": "update_record", "field": "assigned_to", "value": "me"}]
	}`)
	equal(t, "incremented revision", updated.at("revision"), float64(2))

	ada.want(204, "DELETE", flowsPath+"/"+flowID, "")
	ada.want(404, "GET", flowsPath+"/"+flowID, "")

	var logCount int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM admin_log WHERE action IN ('flow_created', 'flow_changed', 'flow_deleted')").Scan(&logCount); err != nil {
		t.Fatal(err)
	}
	equal(t, "admin log entries", logCount, 4)
}

func TestFlowsStepsConditionsTasksAndWaits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	// Create a group for task assignment.
	groupID := ada.want(201, "POST", nowPath+"sys_user_group", `{"name":"Network Ops","active":"true"}`).at("result", "sys_id").(string)

	// Build a flow on incident (inheriting task):
	// 1. Condition: if priority=1 -> create follow-up task with {{number}} & {{short_description}} and WAIT for close;
	//    else -> set priority=3.
	// 2. Wait until condition: state=2 (In progress)
	// 3. Update record: description="Flow completed"
	flow := ada.want(201, "POST", flowsPath, `{
		"name": "Incident escalation",
		"table": "incident",
		"triggerEvent": "create",
		"steps": [
			{
				"id": "branch_p1",
				"name": "Check critical",
				"kind": "condition",
				"check": "record",
				"condition": "priority=1",
				"thenSteps": [
					{
						"id": "make_task",
						"name": "Create response task",
						"kind": "create_task",
						"taskTable": "task",
						"shortDescription": "Respond to {{number}}: {{short_description}}",
						"assignmentGroup": "`+groupID+`",
						"priority": "1",
						"waitForClose": true
					}
				],
				"elseSteps": [
					{
						"id": "norm_desc",
						"name": "Mark routine",
						"kind": "update_record",
						"field": "description",
						"value": "Routine incident"
					}
				]
			},
			{
				"id": "wait_wip",
				"name": "Wait for in progress",
				"kind": "wait",
				"waitKind": "condition",
				"condition": "state=2"
			},
			{
				"id": "mark_done",
				"name": "Stamp completion",
				"kind": "update_record",
				"field": "description",
				"value": "Flow completed"
			}
		]
	}`)
	flowID := flow.at("id").(string)

	// Trigger critical incident -> pauses waiting for response task to close.
	inc := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Core switch down","priority":"1"}`)
	incID := inc.at("result", "sys_id").(string)
	incNum := inc.at("result", "number").(string)

	runs := ada.want(200, "GET", flowsPath+"/"+flowID+"/runs", "").at("runs").([]any)
	equal(t, "run count", len(runs), 1)
	runID := runs[0].(map[string]any)["id"].(string)
	run := ada.want(200, "GET", flowRunsPath+"/"+runID, "")
	equal(t, "waiting on task", run.at("status"), "waiting")
	equal(t, "waiting kind task", run.at("waitingKind"), "task")
	taskID := run.at("waitingTaskId").(string)

	// Verify created task has interpolated title, parent link, and assignment group.
	taskRec := ada.want(200, "GET", nowPath+"task/"+taskID, "")
	equal(t, "interpolated short_description", taskRec.at("result", "short_description"), "Respond to "+incNum+": Core switch down")
	equal(t, "parent link", taskRec.at("result", "parent", "value"), incID)
	equal(t, "assignment group", taskRec.at("result", "assignment_group", "value"), groupID)

	// Close the created task -> flow resumes and pauses at wait_wip (condition state=2).
	ada.want(200, "PATCH", nowPath+"task/"+taskID, `{"state":"3","active":"false"}`)
	run = ada.want(200, "GET", flowRunsPath+"/"+runID, "")
	equal(t, "now waiting on condition", run.at("status"), "waiting")
	equal(t, "waiting kind condition", run.at("waitingKind"), "condition")
	equal(t, "last task state", run.at("lastTaskState"), "3")

	// Update incident to state=2 -> condition wait resumes and final update_record runs!
	ada.want(200, "PATCH", nowPath+"incident/"+incID, `{"state":"2"}`)
	run = ada.want(200, "GET", flowRunsPath+"/"+runID, "")
	equal(t, "completed", run.at("status"), "completed")
	incAfter := ada.want(200, "GET", nowPath+"incident/"+incID, "")
	equal(t, "description updated by flow", incAfter.at("result", "description"), "Flow completed")

	// Verify full step audit log recorded every transition.
	steps := run.at("steps").([]any)
	if len(steps) < 5 {
		t.Fatalf("expected at least 5 audit log entries, got %d: %v", len(steps), steps)
	}

	// Trigger non-critical incident already in state=2 -> else branch runs + wait condition matches immediately!
	lowInc := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Printer jam","priority":"4","state":"2"}`)
	lowID := lowInc.at("result", "sys_id").(string)
	equal(t, "else branch + immediate wait completed", ada.want(200, "GET", nowPath+"incident/"+lowID, "").at("result", "description"), "Flow completed")
}

func TestFlowsApprovalBranchingAndCancel(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Flow on task: ask Mei for approval (continue on reject), then branch on last_approval!
	flow := ada.want(201, "POST", flowsPath, `{
		"name": "Approval flow",
		"table": "task",
		"triggerEvent": "create",
		"triggerCondition": "short_descriptionSTARTSWITHApprove:",
		"steps": [
			{
				"id": "ask_mei",
				"name": "Manager approval",
				"kind": "approval",
				"approval": {"who": "person", "id": "`+s.mei+`"},
				"onReject": "continue"
			},
			{
				"id": "check_ans",
				"name": "Check approval",
				"kind": "condition",
				"check": "last_approval",
				"approvalOutcome": "approved",
				"thenSteps": [
					{"id": "set_ok", "name": "Mark approved", "kind": "update_record", "field": "description", "value": "Approved by flow"}
				],
				"elseSteps": [
					{"id": "set_no", "name": "Mark refused", "kind": "update_record", "field": "description", "value": "Refused by flow"}
				]
			}
		]
	}`)
	flowID := flow.at("id").(string)

	// 1) Approve path.
	t1 := ada.want(201, "POST", nowPath+"task", `{"short_description":"Approve: Laptop purchase"}`).at("result", "sys_id").(string)
	list := mei.want(200, "GET", "/api/servidora/1/approvals", "").at("approvals").([]any)
	equal(t, "mei has 1 approval", len(list), 1)
	appID := list[0].(map[string]any)["id"].(string)
	// Verify Describe includes the Flow fact.
	appView := mei.want(200, "GET", "/api/servidora/1/approvals/"+appID, "")
	facts := appView.at("subject", "facts").([]any)
	if len(facts) == 0 || facts[len(facts)-1].(map[string]any)["value"] != "Approval flow" {
		t.Fatalf("expected Flow fact on approval subject, got %v", facts)
	}
	mei.want(204, "POST", "/api/servidora/1/approvals/"+appID, `{"approve":true}`)
	equal(t, "approved description", ada.want(200, "GET", nowPath+"task/"+t1, "").at("result", "description"), "Approved by flow")

	// 2) Reject path with onReject=continue -> else branch runs!
	t2 := ada.want(201, "POST", nowPath+"task", `{"short_description":"Approve: Gold keyboard"}`).at("result", "sys_id").(string)
	list = mei.want(200, "GET", "/api/servidora/1/approvals", "").at("approvals").([]any)
	appID2 := list[0].(map[string]any)["id"].(string)
	mei.want(204, "POST", "/api/servidora/1/approvals/"+appID2, `{"approve":false,"reason":"Too expensive"}`)
	equal(t, "refused description", ada.want(200, "GET", nowPath+"task/"+t2, "").at("result", "description"), "Refused by flow")

	// 3) Cancel a waiting flow run -> cancels its open approval round cleanly!
	_ = ada.want(201, "POST", nowPath+"task", `{"short_description":"Approve: Cancel me"}`).at("result", "sys_id").(string)
	runs := ada.want(200, "GET", flowsPath+"/"+flowID+"/runs?status=waiting", "").at("runs").([]any)
	equal(t, "1 waiting run", len(runs), 1)
	waitingRunID := runs[0].(map[string]any)["id"].(string)
	cancelled := ada.want(200, "POST", flowRunsPath+"/"+waitingRunID+"/cancel", "")
	equal(t, "cancelled status", cancelled.at("status"), "cancelled")
	// Mei should have zero open approvals left!
	equal(t, "open approvals after cancel", len(mei.want(200, "GET", "/api/servidora/1/approvals", "").at("approvals").([]any)), 0)
	// Cannot cancel an already-cancelled run.
	ada.want(409, "POST", flowRunsPath+"/"+waitingRunID+"/cancel", "")
}

func TestFlowsDurationWaitAndCycleGuard(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")

	// 1) Duration wait resumed deterministically via ResumeDue (no wall-clock sleep!).
	durFlow := ada.want(201, "POST", flowsPath, `{
		"name": "Delayed follow-up",
		"table": "task",
		"triggerEvent": "create",
		"triggerCondition": "short_description=Delay test",
		"steps": [
			{"id": "w1", "name": "Wait 10 minutes", "kind": "wait", "waitKind": "duration", "durationMinutes": 10},
			{"id": "u1", "name": "Update after wait", "kind": "update_record", "field": "description", "value": "Resumed after wait"}
		]
	}`)
	durFlowID := durFlow.at("id").(string)
	taskID := ada.want(201, "POST", nowPath+"task", `{"short_description":"Delay test"}`).at("result", "sys_id").(string)
	runs := ada.want(200, "GET", flowsPath+"/"+durFlowID+"/runs", "").at("runs").([]any)
	equal(t, "duration waiting", runs[0].(map[string]any)["status"], "waiting")
	equal(t, "waiting kind duration", runs[0].(map[string]any)["waitingKind"], "duration")
	runID := runs[0].(map[string]any)["id"].(string)

	// Move resume_at into the past and run ResumeDue synchronously.
	if _, err := s.db.Exec(t.Context(), "UPDATE flow_runs SET resume_at = now() - interval '1 minute' WHERE id = $1::uuid", runID); err != nil {
		t.Fatal(err)
	}
	n, err := connect(Config{DB: s.db}).workflows.ResumeDue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "resumed 1 run", n, 1)
	equal(t, "duration run completed", ada.want(200, "GET", flowRunsPath+"/"+runID, "").at("status"), "completed")
	equal(t, "description updated after duration", ada.want(200, "GET", nowPath+"task/"+taskID, "").at("result", "description"), "Resumed after wait")

	// 2) Cycle / recursion depth guard: a flow on task that creates another task matching itself!
	cycleFlow := ada.want(201, "POST", flowsPath, `{
		"name": "Recursive task spawner",
		"table": "task",
		"triggerEvent": "create",
		"triggerCondition": "short_descriptionSTARTSWITHLoop:",
		"steps": [
			{"id": "spawn", "name": "Spawn child", "kind": "create_task", "taskTable": "task", "shortDescription": "Loop: child"}
		]
	}`)
	cycleFlowID := cycleFlow.at("id").(string)
	ada.want(201, "POST", nowPath+"task", `{"short_description":"Loop: root"}`)

	failedRuns := ada.want(200, "GET", flowsPath+"/"+cycleFlowID+"/runs?status=failed", "").at("runs").([]any)
	if len(failedRuns) == 0 {
		t.Fatal("expected cycle guard to record a failed run at max depth")
	}
	errMsg := failedRuns[0].(map[string]any)["errorMessage"].(string)
	if !strings.Contains(errMsg, "maximum nesting depth") {
		t.Fatalf("unexpected cycle guard errorMessage: %q", errMsg)
	}
	completedRuns := ada.want(200, "GET", flowsPath+"/"+cycleFlowID+"/runs?status=completed", "").at("runs").([]any)
	equal(t, "bounded completed runs before depth guard", len(completedRuns), 5)
}

func TestFlowsInheritanceAndRejectStop(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")

	// Flow attached to base task should trigger on incident records and stop on rejection.
	flow := ada.want(201, "POST", flowsPath, `{
		"name": "Base task approval",
		"table": "task",
		"triggerEvent": "create",
		"triggerCondition": "short_descriptionSTARTSWITHInherited:",
		"steps": [
			{"id": "a1", "name": "Ask Mei", "kind": "approval", "approval": {"who": "person", "id": "`+s.mei+`"}, "onReject": "stop"},
			{"id": "u1", "name": "After approval", "kind": "update_record", "field": "description", "value": "Should not run on reject"}
		]
	}`)
	flowID := flow.at("id").(string)

	incID := ada.want(201, "POST", nowPath+"incident", `{"short_description":"Inherited: Outage"}`).at("result", "sys_id").(string)
	runs := ada.want(200, "GET", flowsPath+"/"+flowID+"/runs", "").at("runs").([]any)
	equal(t, "triggered on incident via task", len(runs), 1)
	runID := runs[0].(map[string]any)["id"].(string)
	equal(t, "run table is incident", runs[0].(map[string]any)["table"], "incident")

	apps := mei.want(200, "GET", "/api/servidora/1/approvals", "").at("approvals").([]any)
	equal(t, "approval created", len(apps), 1)
	mei.want(204, "POST", "/api/servidora/1/approvals/"+apps[0].(map[string]any)["id"].(string), `{"approve":false,"reason":"Not ready"}`)

	run := ada.want(200, "GET", flowRunsPath+"/"+runID, "")
	equal(t, "stopped as completed", run.at("status"), "completed")
	equal(t, "last approval rejected", run.at("lastApproval"), "rejected")
	equal(t, "update_record skipped on reject stop", ada.want(200, "GET", nowPath+"incident/"+incID, "").at("result", "description"), "")
}

// flow makes one and returns its ID.
func (c *client) flow(name, table, event, condition, steps string) string {
	c.site.t.Helper()
	return c.want(201, "POST", flowsPath, fmt.Sprintf(`{"name":%q,"table":%q,"triggerEvent":%q,"triggerCondition":%q,"steps":[%s]}`, name, table, event, condition, steps)).at("id").(string)
}

func (c *client) runs(flow, status string) []any {
	c.site.t.Helper()
	return c.want(200, "GET", flowsPath+"/"+flow+"/runs?status="+status, "").at("runs").([]any)
}

// The approval that a flow asks for isn't the one that the item needs, and
// ending one leaves the other alone.
func TestFlowApprovalsStandAlone(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, _ := shelf(t)
	boID := strings.ReplaceAll(s.addUser("bo@example.com", "Bo Lind", false), "-", "")
	bo := s.signIn("bo@example.com")
	ada.want(200, "PUT", catalogPath+"/"+laptop+"/approval", `{"approval":{"who":"person","id":"`+strings.ReplaceAll(s.ada, "-", "")+`"}}`)
	ask := `{"id":"ask","name":"Ask Bo","kind":"approval","approval":{"who":"person","id":"` + boID + `"},"onReject":"continue"}`
	first := ada.flow("First", "sc_req_item", "create", "", ask)
	second := ada.flow("Second", "sc_req_item", "create", "", ask)

	id := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"Mine broke","size":"s"}}]}`).at("id").(string)
	equal(t, "first waits", len(ada.runs(first, "waiting")), 1)
	equal(t, "second waits", len(ada.runs(second, "waiting")), 1)
	open := func(c *client) []any {
		t.Helper()
		return c.want(200, "GET", "/api/servidora/1/approvals", "").at("approvals").([]any)
	}
	equal(t, "asked of Bo", len(open(bo)), 2)

	// Cancelling one flow's run leaves the other and the request alone.
	ada.want(200, "POST", flowRunsPath+"/"+ada.runs(first, "waiting")[0].(map[string]any)["id"].(string)+"/cancel", "")
	equal(t, "asked of Bo", len(open(bo)), 1)
	bo.want(204, "POST", "/api/servidora/1/approvals/"+open(bo)[0].(map[string]any)["id"].(string), `{"approve":true}`)
	equal(t, "second is done", len(ada.runs(second, "completed")), 1)
	view := ada.want(200, "GET", requestsPath+"/"+id, "")
	equal(t, "no task before Ada approves", len(view.at("items", 0, "tasks").([]any)), 0)

	// Saving the item doesn't take Bo's answer for Ada's.
	item := view.at("items", 0, "id").(string)
	ada.want(200, "PATCH", nowPath+"sc_req_item/"+item, `{"state":"2"}`)
	equal(t, "still no task", len(ada.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "tasks").([]any)), 0)
	ada.want(204, "POST", "/api/servidora/1/approvals/"+open(ada)[0].(map[string]any)["id"].(string), `{"approve":true}`)
	equal(t, "task", len(ada.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "tasks").([]any)), 1)
}

// Flows start for tasks that Servidora makes, and what they do counts like what
// people do.
func TestFlowsAndRequests(t *testing.T) {
	t.Parallel()
	_, ada, mei, laptop, _ := shelf(t)
	ada.flow("Do it", "sc_task", "create", "", `{"name":"Close","kind":"update_record","field":"state","value":"3"}`)
	id := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+laptop+`","answers":{"why":"Mine broke","size":"s"}}]}`).at("id").(string)
	equal(t, "all done", mei.tale(id), "Done; Laptop Done: Order it=Done Hand it over=Done []")
}

func TestFlowsEndAndLimits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	task := func(name string) string {
		t.Helper()
		return ada.want(201, "POST", nowPath+"task", `{"short_description":"`+name+`"}`).at("result", "sys_id").(string)
	}

	// The change that lets a run finish doesn't start another.
	once := ada.flow("Once", "task", "update", "short_description=Once", `{"id":"w","name":"Urgent","kind":"wait","waitKind":"condition","condition":"priority=1"},{"id":"t","name":"Tell","kind":"create_task","shortDescription":"Told"}`)
	id := task("Once")
	ada.want(200, "PATCH", nowPath+"task/"+id, `{"description":"Hello"}`)
	equal(t, "waits", len(ada.runs(once, "waiting")), 1)
	ada.want(200, "PATCH", nowPath+"task/"+id, `{"priority":"1"}`)
	equal(t, "runs", len(ada.runs(once, "")), 1)
	equal(t, "tasks", len(ada.want(200, "GET", nowPath+"task?sysparm_query=short_description=Told", "").at("result").([]any)), 1)

	// Without the task that it waits for, a run goes on. Without its record, it ends.
	child := ada.flow("Child", "task", "create", "short_description=Parent", `{"id":"c","name":"Make","kind":"create_task","shortDescription":"Child","waitForClose":true},{"id":"d","name":"Say","kind":"update_record","field":"description","value":"Went on"}`)
	parent := task("Parent")
	waiting := ada.runs(child, "waiting")
	equal(t, "waits for the task", len(waiting), 1)
	ada.want(204, "DELETE", nowPath+"task/"+waiting[0].(map[string]any)["waitingTaskId"].(string), "")
	one := s.db.Config()
	one.MaxConns = 1 // it needs no second connection
	db, err := pgxpool.NewWithConfig(t.Context(), one)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, err := connect(Config{DB: db}).workflows.ResumeDue(t.Context()); err != nil || n != 1 {
		t.Fatalf("resumed %d: %v", n, err)
	}
	equal(t, "went on", ada.want(200, "GET", nowPath+"task/"+parent, "").at("result", "description"), "Went on")
	gone := task("Parent")
	ada.want(204, "DELETE", nowPath+"task/"+gone, "")
	equal(t, "ended", len(ada.runs(child, "cancelled")), 1)

	// Ten steps that each make ten tasks, and so on, stop.
	steps := make([]string, 10)
	for i := range steps {
		steps[i] = fmt.Sprintf(`{"id":"s%d","name":"More","kind":"create_task","shortDescription":"Many"}`, i)
	}
	many := ada.flow("Many", "task", "create", "short_description=Many", strings.Join(steps, ","))
	task("Many")
	var made int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM records.task WHERE short_description = 'Many'").Scan(&made); err != nil {
		t.Fatal(err)
	}
	if made < 100 || made > 1001 {
		t.Errorf("one task led to %d", made)
	}
	var told bool
	if err := s.db.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM flow_runs WHERE flow_id = $1::uuid AND status = 'failed' AND error_message LIKE '%more than 1000 steps%')", many).Scan(&told); err != nil || !told {
		t.Errorf("no run says why it stopped: %v", err)
	}
}

// What a flow waits for can also happen because another record is deleted, or
// while the worker looks at the record.
func TestFlowsSeeEveryChange(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	group := ada.want(201, "POST", nowPath+"sys_user_group", `{"name":"Night shift"}`).at("result", "sys_id").(string)
	left := ada.flow("Left alone", "task", "create", "short_description=Alone", `{"id":"w","name":"Alone","kind":"wait","waitKind":"condition","condition":"assignment_groupISEMPTY"}`)
	ada.want(201, "POST", nowPath+"task", `{"short_description":"Alone","assignment_group":"`+group+`"}`)
	equal(t, "waits", len(ada.runs(left, "waiting")), 1)
	ada.want(204, "DELETE", nowPath+"sys_user_group/"+group, "")
	equal(t, "goes on", len(ada.runs(left, "completed")), 1)

	timed := ada.flow("Timed", "task", "create", "short_description=Timed", `{"id":"d","name":"Later","kind":"wait","waitKind":"duration","durationMinutes":5},{"id":"w","name":"Urgent","kind":"wait","waitKind":"condition","condition":"priority=1"}`)
	id := ada.want(201, "POST", nowPath+"task", `{"short_description":"Timed"}`).at("result", "sys_id").(string)
	if _, err := s.db.Exec(t.Context(), "UPDATE flow_runs SET resume_at = now() - interval '1 minute' WHERE flow_id = $1::uuid", timed); err != nil {
		t.Fatal(err)
	}
	// Someone makes the task urgent and hasn't finished when the worker starts.
	tx, err := s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), "UPDATE records.task SET priority = '1' WHERE id = $1::uuid", id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := connect(Config{DB: s.db}).workflows.ResumeDue(t.Context())
		done <- err
	}()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := s.db.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	equal(t, "saw it", len(ada.runs(timed, "completed")), 1)
}
