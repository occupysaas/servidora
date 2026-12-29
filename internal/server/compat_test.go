package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func (c *client) wantRaw(status int, method, path string, body io.Reader, contentType string) ([]byte, http.Header) {
	t := c.site.t
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.site.url+path, body)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range c.header {
		req.Header[name] = values
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != status {
		t.Fatalf("%s %s = %d %s, want %d", method, path, res.StatusCode, data, status)
	}
	return data, res.Header
}

func (c *client) multipartCompatUpload(status int, path string, fields map[string]string, partName, fileName string, content []byte) reply {
	t := c.site.t
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if partName != "" {
		pw, err := mw.CreateFormFile(partName, fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	data, hdr := c.wantRaw(status, http.MethodPost, path, &buf, mw.FormDataContentType())
	out := reply{t: t, header: hdr}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out.body); err != nil {
			t.Fatalf("POST %s: %v in %s", path, err, data)
		}
	}
	return out
}

func TestCompatAttachments(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	samID := s.addUser("sam@example.com", "Sam Other", false)
	_ = samID

	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	sam := s.signIn("sam@example.com")

	// Empty list returns 200 and X-Total-Count: 0 even on /v1/.
	empty := ada.want(200, "GET", "/api/now/v1/attachment", "")
	equal(t, "empty count header", empty.header.Get("X-Total-Count"), "0")
	equal(t, "empty result len", len(empty.at("result").([]any)), 0)

	// Create an incident opened by Mei.
	incID := ada.want(201, "POST", "/api/now/table/incident",
		fmt.Sprintf(`{"short_description":"Printer jam","caller_id":%q,"opened_by":%q}`, s.mei, s.mei)).
		at("result", "sys_id").(string)

	// 1. Admin uploads an internal (staff-only) file via S5 native endpoint.
	var s5Buf bytes.Buffer
	s5MW := multipart.NewWriter(&s5Buf)
	_ = s5MW.WriteField("internal", "true")
	pw, _ := s5MW.CreateFormFile("file", "staff-secret.txt")
	_, _ = pw.Write([]byte("internal staff diagnostics"))
	_ = s5MW.Close()
	s5Raw, _ := ada.wantRaw(201, "POST", "/api/servidora/1/records/incident/"+incID+"/files", &s5Buf, s5MW.FormDataContentType())
	var s5Att struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(s5Raw, &s5Att); err != nil {
		t.Fatal(err)
	}

	// 2. Admin uploads a public file via ServiceNow binary endpoint (/v1/attachment/file).
	binPath := fmt.Sprintf("/api/now/v1/attachment/file?table_name=incident&table_sys_id=%s&file_name=debug.log", incID)
	binRaw, binHdr := ada.wantRaw(201, "POST", binPath, strings.NewReader("line1\nline2\n"), "text/plain")
	var binResp struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(binRaw, &binResp); err != nil {
		t.Fatal(err)
	}
	pubID := binResp.Result["sys_id"].(string)
	equal(t, "binary file_name", binResp.Result["file_name"], "debug.log")
	equal(t, "binary table_name", binResp.Result["table_name"], "incident")
	equal(t, "binary table_sys_id", binResp.Result["table_sys_id"], incID)
	equal(t, "binary size_bytes", binResp.Result["size_bytes"], "12")
	if !strings.HasSuffix(binHdr.Get("Location"), "/api/now/attachment/"+pubID) {
		t.Fatalf("unexpected Location header: %q", binHdr.Get("Location"))
	}

	// 3. Requester Mei uploads a non-internal file to her own incident via multipart /upload.
	up := mei.multipartCompatUpload(201, "/api/now/attachment/upload", map[string]string{
		"table_name":   "incident",
		"table_sys_id": incID,
	}, "uploadFile", "screenshot.txt", []byte("mei screenshot notes"))
	meiAttID := up.at("result", "sys_id").(string)
	equal(t, "mei upload name", up.at("result", "file_name"), "screenshot.txt")

	// 4. Admin sees all 3 attachments; Mei sees only the 2 non-internal ones; Sam sees 0.
	q := url.QueryEscape("table_name=incident^table_sys_id=" + incID)
	adaList := ada.want(200, "GET", "/api/now/attachment?sysparm_query="+q, "")
	equal(t, "ada total", adaList.header.Get("X-Total-Count"), "3")
	equal(t, "ada len", len(adaList.at("result").([]any)), 3)

	meiList := mei.want(200, "GET", "/api/now/attachment?sysparm_query="+q, "")
	equal(t, "mei total", meiList.header.Get("X-Total-Count"), "2")
	for _, raw := range meiList.at("result").([]any) {
		m := raw.(map[string]any)
		if m["sys_id"] == s5Att.ID {
			t.Fatalf("internal staff attachment leaked to requester Mei in list: %v", m)
		}
	}

	samList := sam.want(200, "GET", "/api/now/attachment?sysparm_query="+q, "")
	equal(t, "sam total", samList.header.Get("X-Total-Count"), "0")

	// 5. Internal file isolation on direct GET / download / DELETE.
	ada.want(200, "GET", "/api/now/attachment/"+s5Att.ID, "")
	mei.want(404, "GET", "/api/now/attachment/"+s5Att.ID, "")
	mei.wantRaw(404, "GET", "/api/now/attachment/"+s5Att.ID+"/file", nil, "")
	mei.want(404, "DELETE", "/api/now/attachment/"+s5Att.ID, "")

	// Sam cannot access Mei's public attachment or upload to Mei's incident.
	sam.want(404, "GET", "/api/now/attachment/"+pubID, "")
	sam.wantRaw(404, "GET", "/api/now/attachment/"+pubID+"/file", nil, "")
	sam.wantRaw(404, "POST", binPath, strings.NewReader("nope"), "text/plain")

	// 6. Download verifies exact bytes and sandboxed security headers.
	dlBytes, dlHdr := mei.wantRaw(200, "GET", "/api/now/v2/attachment/"+pubID+"/file", nil, "")
	equal(t, "downloaded content", string(dlBytes), "line1\nline2\n")
	equal(t, "nosniff", dlHdr.Get("X-Content-Type-Options"), "nosniff")
	equal(t, "sandbox CSP", dlHdr.Get("Content-Security-Policy"), "default-src 'none'; sandbox")
	if !strings.Contains(dlHdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment disposition, got %q", dlHdr.Get("Content-Disposition"))
	}

	// 7. Security validation: blocked extensions, ELF magic bytes, spoofed PNG, traversal, encryption_context.
	ada.wantRaw(415, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=evil.html", incID), strings.NewReader("<h1>x</h1>"), "text/html")
	ada.wantRaw(415, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=bin.dat", incID), bytes.NewReader([]byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0}), "application/octet-stream")
	ada.wantRaw(415, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=fake.png", incID), strings.NewReader("not really a png"), "image/png")
	ada.wantRaw(400, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=../escape.txt", incID), strings.NewReader("hi"), "text/plain")
	ada.wantRaw(400, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=ok.txt&encryption_context=ctx1", incID), strings.NewReader("hi"), "text/plain")
	var form bytes.Buffer
	parts := multipart.NewWriter(&form)
	_ = parts.WriteField("encryption_context", "")
	file, _ := parts.CreateFormFile("uploadFile", "ok.txt")
	_, _ = file.Write([]byte("hi"))
	_ = parts.Close()
	ada.wantRaw(400, "POST", fmt.Sprintf("/api/now/attachment/upload?table_name=incident&table_sys_id=%s&encryption_context=ctx1", incID), &form, parts.FormDataContentType())
	ada.wantRaw(400, "POST", fmt.Sprintf("/api/now/attachment/file?table_name=incident&table_sys_id=%s&file_name=empty.txt", incID), strings.NewReader(""), "text/plain")

	// 8. Delete rules: Mei cannot delete Ada's upload (403), CAN delete her own upload (204).
	mei.want(403, "DELETE", "/api/now/attachment/"+pubID, "")
	mei.want(204, "DELETE", "/api/now/attachment/"+meiAttID, "")
	ada.want(404, "GET", "/api/now/attachment/"+meiAttID, "")
	ada.want(204, "DELETE", "/api/now/attachment/"+pubID, "")
}

func TestCompatAggregate(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	// Create x_budget with numeric, choice, date, yes_no, reference, and restricted field.
	ada.want(201, "POST", "/api/servidora/1/tables", `{
		"name": "x_budget",
		"label": "Budget",
		"fields": [
			{"name": "title", "label": "Title", "type": "text", "maxLength": 100, "mandatory": true},
			{"name": "cost", "label": "Cost", "type": "number", "decimals": 2},
			{"name": "tier", "label": "Tier", "type": "choice", "choices": [
				{"value": "gold", "label": "Gold Tier", "active": true},
				{"value": "silver", "label": "Silver Tier", "active": true}
			]},
			{"name": "owner", "label": "Owner", "type": "reference", "table": "sys_user"},
			{"name": "due_date", "label": "Due", "type": "date"},
			{"name": "approved", "label": "Approved", "type": "yes_no"},
			{"name": "secret_note", "label": "Secret", "type": "text", "maxLength": 100}
		]
	}`)

	ada.want(200, "PUT", "/api/servidora/1/tables/x_budget/rules", `{"rules":[
		{"action":"read","condition":"approved=true"},
		{"action":"read","field":"secret_note","role":"agent"}
	]}`)

	// Seed 4 rows (3 approved, 1 unapproved).
	seed := []string{
		fmt.Sprintf(`{"title":"A","cost":100,"tier":"gold","owner":%q,"due_date":"2026-01-10","approved":true,"secret_note":"s1"}`, s.ada),
		fmt.Sprintf(`{"title":"B","cost":200,"tier":"gold","owner":%q,"due_date":"2026-02-20","approved":true,"secret_note":"s2"}`, s.ada),
		fmt.Sprintf(`{"title":"C","cost":50,"tier":"silver","owner":%q,"due_date":"2026-03-15","approved":true,"secret_note":"s3"}`, s.mei),
		fmt.Sprintf(`{"title":"D","cost":999,"tier":"silver","owner":%q,"due_date":"2026-04-01","approved":false,"secret_note":"s4"}`, s.mei),
	}
	for _, body := range seed {
		ada.want(201, "POST", "/api/now/table/x_budget", body)
	}

	// 1. Ungrouped stats for admin (sees all 4 rows).
	allStats := ada.want(200, "GET", "/api/now/v1/stats/x_budget?sysparm_count=true&sysparm_sum_fields=cost&sysparm_avg_fields=cost&sysparm_min_fields=cost,due_date,approved&sysparm_max_fields=cost,due_date,approved", "")
	equal(t, "admin count", allStats.at("result", "stats", "count"), "4")
	equal(t, "admin sum", allStats.at("result", "stats", "sum", "cost"), "1349")
	equal(t, "admin avg", allStats.at("result", "stats", "avg", "cost"), "337.25")
	equal(t, "admin min cost", allStats.at("result", "stats", "min", "cost"), "50")
	equal(t, "admin max cost", allStats.at("result", "stats", "max", "cost"), "999")
	equal(t, "admin min due", allStats.at("result", "stats", "min", "due_date"), "2026-01-10")
	equal(t, "admin max due", allStats.at("result", "stats", "max", "due_date"), "2026-04-01")
	equal(t, "admin min approved", allStats.at("result", "stats", "min", "approved"), "false")
	equal(t, "admin max approved", allStats.at("result", "stats", "max", "approved"), "true")

	// 2. Row-level ACL: Mei only aggregates the 3 approved rows (total cost 350).
	meiStats := mei.want(200, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_sum_fields=cost&sysparm_max_fields=cost", "")
	equal(t, "mei count", meiStats.at("result", "stats", "count"), "3")
	equal(t, "mei sum", meiStats.at("result", "stats", "sum", "cost"), "350")
	equal(t, "mei max", meiStats.at("result", "stats", "max", "cost"), "200")

	// 3. Field-level ACL: Mei cannot probe secret_note via min/max/group_by/query/having.
	mei.want(403, "GET", "/api/now/stats/x_budget?sysparm_min_fields=secret_note", "")
	mei.want(403, "GET", "/api/now/stats/x_budget?sysparm_max_fields=secret_note", "")
	mei.want(403, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_group_by=secret_note", "")
	mei.want(403, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_query=secret_note=s1", "")
	mei.want(403, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_group_by=tier&sysparm_having="+url.QueryEscape("min^secret_note^=^s1"), "")

	// 4. Grouped stats with display_value=false, true, all + HAVING.
	grpTrue := ada.want(200, "GET", "/api/now/v2/stats/x_budget?sysparm_count=true&sysparm_sum_fields=cost&sysparm_group_by=tier&sysparm_display_value=true&sysparm_query=approved=true", "")
	groups := grpTrue.at("result").([]any)
	equal(t, "group count", len(groups), 2)
	equal(t, "group 0 label", grpTrue.at("result", 0, "groupby_fields", 0, "value"), "Gold Tier")
	equal(t, "group 0 count", grpTrue.at("result", 0, "stats", "count"), "2")
	equal(t, "group 0 sum", grpTrue.at("result", 0, "stats", "sum", "cost"), "300")
	equal(t, "group 1 label", grpTrue.at("result", 1, "groupby_fields", 0, "value"), "Silver Tier")
	equal(t, "group 1 count", grpTrue.at("result", 1, "stats", "count"), "1")

	grpAll := ada.want(200, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_query=approved=true&sysparm_group_by=tier&sysparm_display_value=all&sysparm_having="+url.QueryEscape("count^tier^>^1"), "")
	equal(t, "having group count", len(grpAll.at("result").([]any)), 1)
	equal(t, "having value", grpAll.at("result", 0, "groupby_fields", 0, "value"), "gold")
	equal(t, "having display", grpAll.at("result", 0, "groupby_fields", 0, "display_value"), "Gold Tier")

	grpAvgHaving := ada.want(200, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_avg_fields=cost&sysparm_group_by=tier&sysparm_having="+url.QueryEscape("avg^cost^>=^500"), "")
	equal(t, "avg having count", len(grpAvgHaving.at("result").([]any)), 1)
	equal(t, "avg having tier", grpAvgHaving.at("result", 0, "groupby_fields", 0, "value"), "silver")

	// Reference field display grouping.
	grpOwner := ada.want(200, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_group_by=owner&sysparm_display_value=true&sysparm_query=approved=true", "")
	equal(t, "owner group 0", grpOwner.at("result", 0, "groupby_fields", 0, "value"), "Ada Bello")
	equal(t, "owner group 0 count", grpOwner.at("result", 0, "stats", "count"), "2")

	// 5. Validation errors.
	ada.want(400, "GET", "/api/now/stats/x_budget", "")
	ada.want(400, "GET", "/api/now/stats/x_budget?sysparm_avg_fields=title", "")
	ada.want(400, "GET", "/api/now/stats/x_budget?sysparm_count=true&sysparm_having="+url.QueryEscape("count^tier^>^1"), "")
	ada.want(400, "GET", "/api/now/stats/incident?sysparm_min_fields=work_notes", "")
	ada.want(404, "GET", "/api/now/stats/no_such_table?sysparm_count=true", "")
}

func TestCompatImportSet(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	ada.want(201, "POST", "/api/servidora/1/tables", `{
		"name": "x_asset",
		"label": "Asset",
		"fields": [
			{"name": "tag", "label": "Tag", "type": "text", "maxLength": 60, "mandatory": true},
			{"name": "location", "label": "Location", "type": "text", "maxLength": 100},
			{"name": "status", "label": "Status", "type": "choice", "choices": [
				{"value": "active", "label": "In Use", "active": true},
				{"value": "retired", "label": "Retired", "active": true}
			]}
		]
	}`)

	// 1. Single insert using display value for choice ("In Use" -> "active").
	ins := ada.want(201, "POST", "/api/now/v1/import/x_asset", `{"tag":"AST-001","location":"Rack A","status":"In Use"}`)
	iset := ins.at("import_set").(string)
	if !strings.HasPrefix(iset, "ISET") {
		t.Fatalf("unexpected import_set: %q", iset)
	}
	equal(t, "staging_table", ins.at("staging_table"), "x_asset")
	equal(t, "row status", ins.at("result", 0, "status"), "inserted")
	equal(t, "display_name", ins.at("result", 0, "display_name"), "tag")
	equal(t, "display_value", ins.at("result", 0, "display_value"), "AST-001")
	targetID := ins.at("result", 0, "sys_id").(string)
	rowID := ins.at("result", 0, "import_set_row_sys_id").(string)

	// Verify stored choice value via Table API.
	rec := ada.want(200, "GET", "/api/now/table/x_asset/"+targetID, "")
	equal(t, "stored status", rec.at("result", "status"), "active")

	// 2. GET import row by both import_set_row_sys_id and target sys_id.
	byRow := ada.want(200, "GET", "/api/now/import/x_asset/"+rowID, "")
	equal(t, "get by row id", byRow.at("result", "target_sys_id"), targetID)
	equal(t, "get by row status", byRow.at("result", "status"), "inserted")
	byTarget := ada.want(200, "GET", "/api/now/import/x_asset/"+targetID, "")
	equal(t, "get by target id", byTarget.at("result", "import_set"), iset)

	// 3. Coalesce upsert: unchanged -> ignored; changed -> updated.
	ign := ada.want(201, "POST", "/api/now/import/x_asset?sysparm_coalesce=tag", `{"tag":"AST-001","location":"Rack A"}`)
	equal(t, "coalesce unchanged", ign.at("result", 0, "status"), "ignored")
	equal(t, "coalesce same sys_id", ign.at("result", 0, "sys_id"), targetID)

	upd := ada.want(201, "POST", "/api/now/import/x_asset?sysparm_coalesce=tag", `{"tag":"AST-001","location":"Rack B"}`)
	equal(t, "coalesce changed", upd.at("result", 0, "status"), "updated")
	equal(t, "updated location", ada.want(200, "GET", "/api/now/table/x_asset/"+targetID, "").at("result", "location"), "Rack B")

	// 4. insertMultiple with {"records": [...]}, including a failing row alongside valid rows and custom sys_id.
	customID := "11111111222233334444555566667777"
	batch := ada.want(200, "POST", "/api/now/v2/import/x_asset/insertMultiple?sysparm_coalesce=tag", fmt.Sprintf(`{
		"records": [
			{"sys_id": %q, "tag": "AST-002", "location": "Rack C"},
			{"location": "Missing mandatory tag"},
			{"tag": "AST-001", "location": "Rack D"},
			null
		]
	}`, customID))
	rows := batch.at("result").([]any)
	equal(t, "batch len", len(rows), 4)
	equal(t, "what isn't a record doesn't stop the others", batch.at("result", 3, "status"), "error")
	equal(t, "batch updated", ada.want(200, "GET", "/api/now/table/x_asset/"+targetID, "").at("result", "location"), "Rack D")
	equal(t, "batch[0] status", batch.at("result", 0, "status"), "inserted")
	equal(t, "batch[0] preserved sys_id", batch.at("result", 0, "sys_id"), customID)
	equal(t, "batch[1] status", batch.at("result", 1, "status"), "error")
	if batch.at("result", 1, "error_message").(string) == "" {
		t.Fatal("expected non-empty error_message on batch[1]")
	}
	equal(t, "batch[2] status", batch.at("result", 2, "status"), "updated")

	// Bare JSON array also accepted by insertMultiple.
	arrBatch := ada.want(200, "POST", "/api/now/import/x_asset/insertMultiple", `[{"tag":"AST-003","location":"Rack E"}]`)
	equal(t, "array batch status", arrBatch.at("result", 0, "status"), "inserted")

	// 5. ACL enforcement: Mei cannot import into x_asset or protected sys_user_role, nor read Ada's import row.
	mei.want(403, "POST", "/api/now/import/x_asset", `{"tag":"AST-DENY"}`)
	mei.want(403, "POST", "/api/now/import/x_asset/insertMultiple", `[{"tag":"AST-DENY"}]`)
	mei.want(403, "POST", "/api/now/import/sys_user_role", `{"name":"rogue_role"}`)
	mei.want(404, "GET", "/api/now/import/x_asset/"+targetID, "")
	mei.want(404, "GET", "/api/now/import/x_asset/"+rowID, "")
}

func TestCompatServiceCatalog(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	// Seed active & inactive categories, public item, and role-restricted item.
	hwCat := ada.want(201, "POST", "/api/now/table/sc_category", `{"name":"Hardware","description":"Laptops and monitors","active":true}`).
		at("result", "sys_id").(string)
	oldCat := ada.want(201, "POST", "/api/now/table/sc_category", `{"name":"Retired","description":"Old","active":false}`).
		at("result", "sys_id").(string)

	agentRoleID := ada.want(200, "GET", "/api/now/table/sys_user_role?sysparm_query=name=agent", "").
		at("result", 0, "sys_id").(string)

	laptopID := ada.want(201, "POST", "/api/now/table/sc_cat_item",
		fmt.Sprintf(`{"name":"Standard Laptop","short_description":"14-inch dev laptop","description":"Full specs","category":%q,"active":true}`, hwCat)).
		at("result", "sys_id").(string)
	staffItemID := ada.want(201, "POST", "/api/now/table/sc_cat_item",
		fmt.Sprintf(`{"name":"Server Rack Key","short_description":"Datacenter access","category":%q,"role":%q,"active":true}`, hwCat, agentRoleID)).
		at("result", "sys_id").(string)
	ada.want(201, "POST", "/api/now/table/sc_cat_item",
		fmt.Sprintf(`{"name":"Old Fax","category":%q,"active":true}`, oldCat))

	// Configure questions (with one inactive choice) and fulfillment step on laptop.
	ada.want(200, "PUT", "/api/servidora/1/catalog/"+laptopID+"/questions", `{"questions":[
		{"name":"size","label":"Screen size","type":"choice","mandatory":true,"choices":[
			{"value":"14","label":"14 inch","active":true},
			{"value":"16","label":"16 inch","active":true},
			{"value":"13","label":"13 inch (discontinued)","active":false}
		]},
		{"name":"notes","label":"Notes","type":"text","maxLength":200,"mandatory":false}
	]}`)
	ada.want(200, "PUT", "/api/servidora/1/catalog/"+laptopID+"/steps", `{"steps":[
		{"shortDescription":"Image laptop"},
		{"shortDescription":"Ship to employee"}
	]}`)

	// A category that has nothing for her is as good as not there.
	secretCat := ada.want(201, "POST", "/api/now/table/sc_category", `{"name":"Datacenter","active":true}`).at("result", "sys_id").(string)
	ada.want(201, "POST", "/api/now/table/sc_cat_item", fmt.Sprintf(`{"name":"Cage key","category":%q,"role":%q,"active":true}`, secretCat, agentRoleID))
	mei.want(404, "GET", "/api/sn_sc/servicecatalog/categories/"+secretCat, "")
	ada.want(200, "GET", "/api/sn_sc/servicecatalog/categories/"+secretCat, "")

	// 1. Catalogs & categories.
	cats := mei.want(200, "GET", "/api/sn_sc/v1/servicecatalog/catalogs", "")
	equal(t, "catalog count", len(cats.at("result").([]any)), 1)
	catID := cats.at("result", 0, "sys_id").(string)
	equal(t, "default catalog id", catID, "00000000000000000000000000000001")
	equal(t, "has_items", cats.at("result", 0, "has_items"), true)

	mei.want(200, "GET", "/api/sn_sc/servicecatalog/catalogs/"+catID, "")
	mei.want(404, "GET", "/api/sn_sc/servicecatalog/catalogs/ffffffffffffffffffffffffffffffff", "")

	catList := mei.want(200, "GET", "/api/sn_sc/servicecatalog/catalogs/"+catID+"/categories", "")
	equal(t, "active category count", len(catList.at("result").([]any)), 1)
	equal(t, "category title", catList.at("result", 0, "title"), "Hardware")
	equal(t, "mei sees 1 item in Hardware", catList.at("result", 0, "items_count"), float64(1))
	mei.want(200, "GET", "/api/sn_sc/servicecatalog/categories/"+hwCat, "")
	mei.want(404, "GET", "/api/sn_sc/servicecatalog/categories/"+oldCat, "")

	// 2. Items list & item detail with role isolation.
	meiItems := mei.want(200, "GET", "/api/sn_sc/servicecatalog/items?sysparm_category="+hwCat, "")
	equal(t, "mei visible items", meiItems.header.Get("X-Total-Count"), "1")
	equal(t, "mei item name", meiItems.at("result", 0, "name"), "Standard Laptop")

	adaItems := ada.want(200, "GET", "/api/sn_sc/servicecatalog/items?sysparm_category="+hwCat, "")
	equal(t, "ada visible items", adaItems.header.Get("X-Total-Count"), "2")

	detail := mei.want(200, "GET", "/api/sn_sc/servicecatalog/items/"+laptopID, "")
	vars := detail.at("result", "variables").([]any)
	equal(t, "variable count", len(vars), 2)
	equal(t, "first var name", detail.at("result", "variables", 0, "name"), "size")
	// Inactive choice must be omitted.
	equal(t, "active choices only", len(detail.at("result", "variables", 0, "choices").([]any)), 2)

	// Mei cannot inspect or order the role-restricted item.
	mei.want(404, "GET", "/api/sn_sc/servicecatalog/items/"+staffItemID, "")
	mei.want(404, "POST", "/api/sn_sc/servicecatalog/items/"+staffItemID+"/order_now", `{}`)

	// 3. order_now validation + request/RITM/SCTASK creation.
	mei.want(400, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/order_now", `{"variables":{}}`)
	ordered := mei.want(200, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/order_now", `{
		"sysparm_quantity": "2",
		"variables": {"size": "16", "notes": "US keyboard"}
	}`)
	reqID := ordered.at("result", "request_id").(string)
	reqNum := ordered.at("result", "request_number").(string)
	if !strings.HasPrefix(reqNum, "REQ") {
		t.Fatalf("unexpected request_number: %q", reqNum)
	}
	equal(t, "order table", ordered.at("result", "table"), "sc_request")

	// Verify 2 RITMs and 2 step-1 SCTASKs were created by Q2 engine.
	ritms := ada.want(200, "GET", "/api/now/table/sc_req_item?sysparm_query=request="+reqID, "")
	equal(t, "ritm count", len(ritms.at("result").([]any)), 2)
	firstRITM := ritms.at("result", 0, "sys_id").(string)
	tasks := ada.want(200, "GET", "/api/now/table/sc_task?sysparm_query=request_item="+firstRITM, "")
	equal(t, "step 1 task count", len(tasks.at("result").([]any)), 1)
	equal(t, "step 1 task title", tasks.at("result", 0, "short_description"), "Image laptop")

	// 4. Cart flow: add_to_cart -> getCart -> cross-user isolation -> submit_order -> empty.
	mei.want(200, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/add_to_cart", `{"sysparm_quantity":1,"variables":{"size":"14"}}`)
	meiCart := mei.want(200, "GET", "/api/sn_sc/servicecatalog/cart", "")
	equal(t, "mei cart items", len(meiCart.at("result", "items").([]any)), 1)
	adaCart := ada.want(200, "GET", "/api/sn_sc/servicecatalog/cart", "")
	equal(t, "ada cart isolated", len(adaCart.at("result", "items").([]any)), 0)
	// Ada cannot empty Mei's cart.
	ada.want(404, "DELETE", "/api/sn_sc/servicecatalog/cart/"+s.mei+"/empty", "")

	// The whole cart is for the person that was named last, with the answers of each item.
	bo := s.addUser("bo@example.com", "Bo", false)
	mei.want(400, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/add_to_cart", `{"sysparm_requested_for":"11111111111111111111111111111111","variables":{"size":"16"}}`)
	mei.want(200, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/add_to_cart", fmt.Sprintf(`{"sysparm_requested_for":%q,"variables":{"size":"16"}}`, bo))

	// The name of an item that she can't see any more isn't shown.
	ada.want(200, "PATCH", "/api/now/table/sc_cat_item/"+laptopID, `{"active":false}`)
	equal(t, "retired item", mei.want(200, "GET", "/api/sn_sc/servicecatalog/cart", "").at("result", "items", 0, "item_name"), "")
	ada.want(200, "PATCH", "/api/now/table/sc_cat_item/"+laptopID, `{"active":true}`)

	cartOrder := mei.want(200, "POST", "/api/sn_sc/servicecatalog/cart/submit_order", `{}`)
	placed := ada.want(200, "GET", "/api/now/table/sc_request/"+cartOrder.at("result", "sys_id").(string), "")
	equal(t, "for whom", placed.at("result", "requested_for", "value"), bo)
	if !strings.HasPrefix(cartOrder.at("result", "request_number").(string), "REQ") {
		t.Fatalf("unexpected cart order response: %v", cartOrder.body)
	}
	// Cart is now empty; submitting empty cart returns 400.
	equal(t, "mei cart cleared", len(mei.want(200, "GET", "/api/sn_sc/servicecatalog/cart", "").at("result", "items").([]any)), 0)
	mei.want(400, "POST", "/api/sn_sc/servicecatalog/cart/submit_order", `{}`)

	// Add again and empty explicitly.
	mei.want(200, "POST", "/api/sn_sc/servicecatalog/items/"+laptopID+"/add_to_cart", `{"variables":{"size":"14"}}`)
	mei.want(200, "DELETE", "/api/sn_sc/servicecatalog/cart/default/empty", "")
	equal(t, "mei cart emptied", len(mei.want(200, "GET", "/api/sn_sc/servicecatalog/cart", "").at("result", "items").([]any)), 0)
}

// Two people with the same name stay two groups, and an import says no more to
// someone else than the record itself.
func TestCompatNamesAndHiddenFields(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	one, two := s.addUser("alex1@example.com", "Alex Smith", false), s.addUser("alex2@example.com", "Alex Smith", false)
	for _, who := range []string{one, one, two} {
		ada.want(201, "POST", nowPath+"incident", fmt.Sprintf(`{"short_description":"For Alex","caller_id":%q}`, who))
	}
	groups := ada.want(200, "GET", "/api/now/stats/incident?sysparm_count=true&sysparm_group_by=caller_id&sysparm_display_value=true&sysparm_query=short_description=For%20Alex", "")
	equal(t, "groups", len(groups.at("result").([]any)), 2)
	equal(t, "shown", groups.at("result", 0, "groupby_fields", 0, "value"), "Alex Smith")

	ada.want(201, "POST", tablesPath, `{"name":"x_badge","label":"Badge","fields":[{"name":"name","label":"Name","type":"text","maxLength":50}]}`)
	ada.rules("x_badge", `{"action":"read"},{"action":"read","field":"name","role":"agent"}`)
	made := ada.want(201, "POST", "/api/now/import/x_badge", `{"name":"Top secret"}`).at("result", 0, "sys_id").(string)
	seen, _ := json.Marshal(mei.want(200, "GET", "/api/now/import/x_badge/"+made, "").body)
	if strings.Contains(string(seen), "Top secret") {
		t.Errorf("the import shows a hidden field: %s", seen)
	}
	mei.want(403, "POST", "/api/now/import/x_badge", `{"name":"No"}`)

	// A row leaves nothing behind if it is refused after it was written.
	refused := ada.want(201, "POST", "/api/now/import/change_request?sysparm_input_display_value=false", `{"short_description":"Halfway","state":"-2"}`)
	equal(t, "refused", refused.at("result", 0, "status"), "error")
	equal(t, "left behind", len(ada.want(200, "GET", nowPath+"change_request?sysparm_query=short_description=Halfway", "").at("result").([]any)), 0)
}
