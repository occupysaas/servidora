package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/journal"
)

func (c *client) uploadRaw(status int, path, fileName string, content []byte, extra map[string]string) reply {
	t := c.site.t
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extra {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if fileName != "" || content != nil {
		fw, err := mw.CreateFormFile("file", fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", c.site.url+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range c.header {
		req.Header[name] = values
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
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
		t.Fatalf("POST %s (%q) = %d %s, want %d", path, fileName, res.StatusCode, data, status)
	}
	out := reply{t: t, header: res.Header}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out.body); err != nil {
			t.Fatalf("POST %s: %v in %s", path, err, data)
		}
	}
	return out
}

func (c *client) download(status int, path string) ([]byte, http.Header) {
	t := c.site.t
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", c.site.url+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, values := range c.header {
		req.Header[name] = values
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
		t.Fatalf("GET %s = %d %s, want %d", path, res.StatusCode, data, status)
	}
	return data, res.Header
}

// TestWorkNotesNeverReachRequester verifies strict isolation of internal work
// notes and internal files across every read and write surface.
func TestWorkNotesNeverReachRequester(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")
	s.addUser("sam@example.com", "Sam Lee", false)
	sam := s.signIn("sam@example.com")
	bobID := s.addUser("bob@example.com", "Bob Agent", false)
	bob := s.signIn("bob@example.com")

	agentRole := ada.want(200, "GET", nowPath+"sys_user_role?sysparm_query=name=agent", "").at("result", 0, "sys_id").(string)
	ada.want(201, "POST", nowPath+"sys_user_has_role", fmt.Sprintf(`{"user":"%s","role":"%s"}`, bobID, agentRole))

	// Mei opens an incident (ordinary requester without record-level write access).
	incID := mei.want(201, "POST", nowPath+"incident", `{"short_description":"VPN keeps dropping"}`).at("result", "sys_id").(string)

	// Bob (agent) posts both an internal work note and a requester-visible comment,
	// plus a second work note via the Table API.
	note1 := bob.want(201, "POST", appPath+"/incident/"+incID+"/journal", `{"field":"work_notes","body":"SECRET_DIAG: Core router BGP flap on eth3"}`)
	equal(t, "note1 internal", note1.at("internal"), true)
	equal(t, "note1 field", note1.at("field"), "work_notes")
	equal(t, "note1 byName", note1.at("byName"), "Bob Agent")

	bob.want(200, "PATCH", nowPath+"incident/"+incID, `{"work_notes":"SECRET_TABLE_API: escalate to NOC tier 2"}`)

	comment1 := bob.want(201, "POST", appPath+"/incident/"+incID+"/journal", `{"field":"comments","body":"We are looking into your VPN issue now."}`)
	equal(t, "comment1 internal", comment1.at("internal"), false)
	equal(t, "comment1 field", comment1.at("field"), "comments")

	// Bob attaches one customer-visible file and one staff-only internal file.
	pubContent := []byte("Public troubleshooting guide\n")
	intContent := []byte("SECRET_INTERNAL_CONFIG: 10.99.0.1/24\n")
	pubFile := bob.uploadRaw(201, appPath+"/incident/"+incID+"/files", "guide.txt", pubContent, map[string]string{"internal": "false"})
	intFile := bob.uploadRaw(201, appPath+"/incident/"+incID+"/files", "router-dump.txt", intContent, map[string]string{"internal": "true"})
	pubFileID := pubFile.at("id").(string)
	intFileID := intFile.at("id").(string)
	equal(t, "pubFile internal", pubFile.at("internal"), false)
	equal(t, "intFile internal", intFile.at("internal"), true)

	// Bob sees all 3 journal entries (2 work notes + 1 comment) and both files.
	bobJournal := bob.want(200, "GET", appPath+"/incident/"+incID+"/journal", "")
	equal(t, "bob entry count", len(bobJournal.at("entries").([]any)), 3)
	equal(t, "bob field count", len(bobJournal.at("fields").([]any)), 2)
	bobOnlyNotes := bob.want(200, "GET", appPath+"/incident/"+incID+"/journal?field=work_notes", "")
	equal(t, "bob work_notes filter", len(bobOnlyNotes.at("entries").([]any)), 2)
	bobFiles := bob.want(200, "GET", appPath+"/incident/"+incID+"/files", "")
	equal(t, "bob file count", len(bobFiles.at("files").([]any)), 2)
	equal(t, "bob canUploadInternal", bobFiles.at("canUploadInternal"), true)

	// --- REQUESTER ISOLATION CHECKS (Mei) ---
	// 1. Journal list on incident omits work_notes entries AND work_notes field metadata.
	for _, table := range []string{"incident", "task"} {
		meiJournal := mei.want(200, "GET", appPath+"/"+table+"/"+incID+"/journal", "")
		entries := meiJournal.at("entries").([]any)
		equal(t, table+" mei entries", len(entries), 1)
		equal(t, table+" mei only comment", entries[0].(map[string]any)["field"], "comments")
		raw := fmt.Sprint(meiJournal.body)
		if strings.Contains(raw, "SECRET_") || strings.Contains(raw, "work_notes") {
			t.Fatalf("%s journal leaked internal data to requester: %s", table, raw)
		}
		// Only comments field is listed; writable for requester.
		fields := meiJournal.at("fields").([]any)
		equal(t, table+" mei field count", len(fields), 1)
		equal(t, table+" mei field name", fields[0].(map[string]any)["name"], "comments")
		equal(t, table+" mei field write", fields[0].(map[string]any)["write"], true)

		// 2. Explicit ?field=work_notes filter is forbidden (403).
		mei.want(403, "GET", appPath+"/"+table+"/"+incID+"/journal?field=work_notes", "")

		// 3. Posting work_notes is forbidden (403).
		mei.want(403, "POST", appPath+"/"+table+"/"+incID+"/journal", `{"field":"work_notes","body":"trying to inject note"}`)
	}

	// 4. Table API and history also never expose work_notes to Mei.
	meiRow := mei.want(200, "GET", nowPath+"incident/"+incID+"?sysparm_display_value=all", "")
	if strings.Contains(fmt.Sprint(meiRow.body), "SECRET_") {
		t.Fatalf("table API leaked work_notes to requester: %v", meiRow.body)
	}
	meiHist := mei.want(200, "GET", appPath+"/incident/"+incID+"/history", "")
	if strings.Contains(fmt.Sprint(meiHist.body), "SECRET_") {
		t.Fatalf("history leaked work_notes to requester: %v", meiHist.body)
	}

	// 5. Mei CAN post a customer-visible comment even without record write access!
	meiComment := mei.want(201, "POST", appPath+"/incident/"+incID+"/journal", `{"field":"comments","body":"Still dropping every 10 minutes."}`)
	equal(t, "mei comment by", meiComment.at("by"), "mei@example.com")
	equal(t, "mei comment internal", meiComment.at("internal"), false)
	// Still cannot edit record fields via Table API.
	mei.want(403, "PATCH", nowPath+"incident/"+incID, `{"priority":"1"}`)

	// 6. Files isolation: Mei only sees guide.txt, NEVER router-dump.txt!
	meiFiles := mei.want(200, "GET", appPath+"/incident/"+incID+"/files", "")
	equal(t, "mei file count", len(meiFiles.at("files").([]any)), 1)
	equal(t, "mei sees public file", meiFiles.at("files", 0, "id"), pubFileID)
	equal(t, "mei cannot delete agent file", meiFiles.at("files", 0, "canDelete"), false)
	equal(t, "mei canUpload", meiFiles.at("canUpload"), true)
	equal(t, "mei cannot upload internal", meiFiles.at("canUploadInternal"), false)
	if strings.Contains(fmt.Sprint(meiFiles.body), "router-dump.txt") {
		t.Fatalf("internal file name leaked to requester: %v", meiFiles.body)
	}

	// Direct download/delete of internal file returns 404 (not 403) so existence isn't leaked.
	mei.download(404, appPath+"/incident/"+incID+"/files/"+intFileID)
	mei.want(404, "DELETE", appPath+"/incident/"+incID+"/files/"+intFileID, "")
	// Cannot upload an internal file.
	mei.uploadRaw(403, appPath+"/incident/"+incID+"/files", "sneaky.txt", []byte("hi"), map[string]string{"internal": "true"})
	// Cannot delete agent's public file.
	mei.want(403, "DELETE", appPath+"/incident/"+incID+"/files/"+pubFileID, "")

	// Mei CAN download public file, upload her own non-internal file, and delete her own file.
	gotPub, hdr := mei.download(200, appPath+"/incident/"+incID+"/files/"+pubFileID)
	equal(t, "public file bytes", string(gotPub), string(pubContent))
	equal(t, "nosniff", hdr.Get("X-Content-Type-Options"), "nosniff")
	equal(t, "sandbox csp", hdr.Get("Content-Security-Policy"), "default-src 'none'; sandbox")
	if !strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("Content-Disposition = %q, want attachment", hdr.Get("Content-Disposition"))
	}

	meiUpload := mei.uploadRaw(201, appPath+"/incident/"+incID+"/files", "my-log.txt", []byte("vpn log line 1\n"), nil)
	meiFileID := meiUpload.at("id").(string)
	equal(t, "mei canDelete own file", meiUpload.at("canDelete"), true)
	mei.want(204, "DELETE", appPath+"/incident/"+incID+"/files/"+meiFileID, "")

	// --- CROSS-USER ISOLATION CHECKS (Sam) ---
	// Sam cannot see Mei's incident at all -> 404 on every journal and file endpoint.
	sam.want(404, "GET", appPath+"/incident/"+incID+"/journal", "")
	sam.want(404, "POST", appPath+"/incident/"+incID+"/journal", `{"field":"comments","body":"intruder"}`)
	sam.want(404, "GET", appPath+"/incident/"+incID+"/files", "")
	sam.uploadRaw(404, appPath+"/incident/"+incID+"/files", "intruder.txt", []byte("nope"), nil)
	sam.download(404, appPath+"/incident/"+incID+"/files/"+pubFileID)
	sam.want(404, "DELETE", appPath+"/incident/"+incID+"/files/"+pubFileID, "")

	// --- CROSS-RECORD IDOR CHECK ---
	// Sam opens his own incident and tries to access Mei's file through his incident's URL.
	samIncID := sam.want(201, "POST", nowPath+"incident", `{"short_description":"Sam's own ticket"}`).at("result", "sys_id").(string)
	sam.download(404, appPath+"/incident/"+samIncID+"/files/"+pubFileID)
	sam.want(404, "DELETE", appPath+"/incident/"+samIncID+"/files/"+pubFileID, "")
}

// TestRequesterCommentsOnRequest verifies requesters can comment and attach files
// on their own sc_request while work notes remain hidden.
func TestRequesterCommentsOnRequest(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	mei := s.signIn("mei@example.com")

	itemID := ada.add("sc_cat_item", `{"name":"Monitor"}`)
	reqID := mei.want(201, "POST", "/api/servidora/1/requests", fmt.Sprintf(`{"items":[{"item":"%s","answers":{}}]}`, itemID)).at("id").(string)

	// Admin adds an internal work note and a public comment on the request.
	ada.want(201, "POST", appPath+"/sc_request/"+reqID+"/journal", `{"field":"work_notes","body":"INTERNAL_PROCUREMENT_CODE"}`)
	ada.want(201, "POST", appPath+"/sc_request/"+reqID+"/journal", `{"field":"comments","body":"Order placed, arriving Friday."}`)

	// Mei reads and replies on her request without seeing the work note.
	list := mei.want(200, "GET", appPath+"/sc_request/"+reqID+"/journal", "")
	equal(t, "mei sees 1 comment", len(list.at("entries").([]any)), 1)
	if strings.Contains(fmt.Sprint(list.body), "INTERNAL_PROCUREMENT_CODE") {
		t.Fatalf("work note leaked on sc_request")
	}
	mei.want(201, "POST", appPath+"/sc_request/"+reqID+"/journal", `{"field":"comments","body":"Thanks! Please leave at reception."}`)
	mei.want(403, "POST", appPath+"/sc_request/"+reqID+"/journal", `{"field":"work_notes","body":"nope"}`)
	mei.uploadRaw(201, appPath+"/sc_request/"+reqID+"/files", "desk-map.txt", []byte("Floor 3, Desk 12"), nil)

	// Non-admin cannot attach files to read-only non-task tables like sc_cat_item or sys_user.
	mei.uploadRaw(403, appPath+"/sc_cat_item/"+itemID+"/files", "note.txt", []byte("nope"), nil)
	mei.uploadRaw(403, appPath+"/sys_user/"+s.mei+"/files", "avatar.txt", []byte("nope"), nil)
}

// TestJournalPaginationAndCascade verifies >50 entries paginate cleanly with
// before cursors and deleting a record cleans up both journal entries and files.
func TestJournalPaginationAndCascade(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	id := ada.add("task", `{"short_description":"Long thread"}`)

	for i := 1; i <= 55; i++ {
		field := "comments"
		if i%2 == 0 {
			field = "work_notes"
		}
		ada.want(201, "POST", appPath+"/task/"+id+"/journal", fmt.Sprintf(`{"field":"%s","body":"Entry %02d"}`, field, i))
	}

	page1 := ada.want(200, "GET", appPath+"/task/"+id+"/journal", "")
	entries1 := page1.at("entries").([]any)
	equal(t, "page1 count", len(entries1), 50)
	equal(t, "page1 more", page1.at("more"), true)
	equal(t, "newest first", entries1[0].(map[string]any)["body"], "Entry 55")

	lastID := int64(entries1[49].(map[string]any)["id"].(float64))
	page2 := ada.want(200, "GET", fmt.Sprintf("%s/task/%s/journal?before=%d", appPath, id, lastID), "")
	entries2 := page2.at("entries").([]any)
	equal(t, "page2 count", len(entries2), 5)
	equal(t, "page2 more", page2.at("more"), false)
	equal(t, "oldest last", entries2[4].(map[string]any)["body"], "Entry 01")

	// Bad before parameter -> 400.
	ada.want(400, "GET", appPath+"/task/"+id+"/journal?before=abc", "")
	// Empty body -> 400.
	ada.want(400, "POST", appPath+"/task/"+id+"/journal", `{"field":"comments","body":"   "}`)
	// Unknown field -> 400.
	ada.want(400, "POST", appPath+"/task/"+id+"/journal", `{"field":"short_description","body":"not a journal"}`)

	// Attach a file and verify SHA-256 + cascade deletion with record.
	payload := []byte("diagnostic log payload\n")
	sum := sha256.Sum256(payload)
	uploaded := ada.uploadRaw(201, appPath+"/task/"+id+"/files", "diag.log", payload, nil)
	equal(t, "sha256", uploaded.at("sha256"), hex.EncodeToString(sum[:]))
	equal(t, "contentType", uploaded.at("contentType"), "text/plain")

	// An imported record of another table can have the same ID. Its files stay apart.
	var foreign string
	if err := s.db.QueryRow(t.Context(), `INSERT INTO record_attachments (record_id, table_id, file_name, content_type, size_bytes, sha256, created_by)
		SELECT $1::uuid, id, 'other.txt', 'text/plain', 1, '', 'x' FROM tables WHERE name = 'sys_user_group' RETURNING replace(id::text, '-', '')`, id).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	s.exec("INSERT INTO record_attachment_data SELECT id, 'x' FROM record_attachments WHERE file_name = 'other.txt'")
	equal(t, "files of the task", len(ada.want(200, "GET", appPath+"/task/"+id+"/files", "").at("files").([]any)), 1)
	ada.want(404, "GET", appPath+"/task/"+id+"/files/"+foreign, "")
	ada.want(404, "DELETE", appPath+"/task/"+id+"/files/"+foreign, "")

	ada.want(204, "DELETE", nowPath+"task/"+id, "")
	s.exec("DELETE FROM record_attachments WHERE id = '" + foreign + "' AND table_id = (SELECT id FROM tables WHERE name = 'sys_user_group')")

	var jCount, aCount, dCount int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM journal_entries WHERE record_id = $1::uuid", id).Scan(&jCount); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM record_attachments WHERE record_id = $1::uuid", id).Scan(&aCount); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM record_attachment_data").Scan(&dCount); err != nil {
		t.Fatal(err)
	}
	equal(t, "journal entries deleted", jCount, 0)
	equal(t, "attachments deleted", aCount, 0)
	equal(t, "attachment bytes deleted", dCount, 0)
}

// TestFileUploadValidation verifies path-traversal rejection, blocked MIME/extension
// enforcement, spoofed extension detection, empty files, and the 10 MiB limit.
func TestFileUploadValidation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	id := ada.add("incident", `{"short_description":"Upload security checks"}`)
	url := appPath + "/incident/" + id + "/files"

	// Missing file part.
	ada.uploadRaw(400, url, "", nil, map[string]string{"internal": "false"})
	// Empty file.
	ada.uploadRaw(400, url, "empty.txt", []byte{}, nil)
	// Path traversal filenames.
	for _, badName := range []string{"../etc/passwd", "..\\secret.txt", "sub/file.txt", "a..b.txt"} {
		ada.uploadRaw(400, url, badName, []byte("hello"), nil)
	}
	// Blocked extensions and spoofed payloads.
	ada.uploadRaw(415, url, "xss.html", []byte("<html><script>alert(1)</script></html>"), nil)
	ada.uploadRaw(415, url, "xss.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), nil)
	ada.uploadRaw(415, url, "fake.png", []byte("<html>not a png</html>"), nil)
	ada.uploadRaw(415, url, "fake.pdf", []byte("plain text not pdf"), nil)
	ada.uploadRaw(415, url, "elf.bin", append([]byte{0x7f, 'E', 'L', 'F'}, bytes.Repeat([]byte{0}, 32)...), nil)
	// Oversized file (> 10 MiB).
	tooBig := bytes.Repeat([]byte{'a'}, journal.MaxFileBytes+1)
	ada.uploadRaw(413, url, "huge.txt", tooBig, nil)

	// Valid PNG succeeds and downloads byte-for-byte.
	pngBytes := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde,
	}
	okFile := ada.uploadRaw(201, url, "capture.png", pngBytes, nil)
	equal(t, "png mime", okFile.at("contentType"), "image/png")
	got, hdr := ada.download(200, url+"/"+okFile.at("id").(string))
	if !bytes.Equal(got, pngBytes) {
		t.Fatalf("downloaded PNG bytes differ from uploaded bytes")
	}
	equal(t, "download content-type", hdr.Get("Content-Type"), "image/png")
}

// TestCustomTableJournalRules verifies that custom journal fields dynamically
// reflect field-level access rules (internal vs public).
func TestCustomTableJournalRules(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := s.signIn("mei@example.com")
	ada.role("staff")
	ada.rules("job", `{"action":"read"},{"action":"write"},{"action":"read","field":"notes","role":"staff"},{"action":"write","field":"notes","role":"staff"}`)
	id := ada.add("job", `{"number":"J1","notes":"Staff only custom note"}`)

	adaList := ada.want(200, "GET", appPath+"/job/"+id+"/journal", "")
	equal(t, "admin sees custom internal note", len(adaList.at("entries").([]any)), 1)
	equal(t, "custom restricted field is internal", adaList.at("entries", 0, "internal"), true)

	meiList := mei.want(200, "GET", appPath+"/job/"+id+"/journal", "")
	equal(t, "mei sees 0 notes", len(meiList.at("entries").([]any)), 0)
	equal(t, "mei sees 0 fields", len(meiList.at("fields").([]any)), 0)
	mei.want(403, "GET", appPath+"/job/"+id+"/journal?field=notes", "")
	mei.want(403, "POST", appPath+"/job/"+id+"/journal", `{"field":"notes","body":"blocked"}`)

	// Mei may change the record, but she isn't staff.
	file := ada.uploadRaw(201, appPath+"/job/"+id+"/files", "secret.txt", []byte("secret"), map[string]string{"internal": "true"}).at("id").(string)
	files := mei.want(200, "GET", appPath+"/job/"+id+"/files", "")
	equal(t, "mei sees no files", len(files.at("files").([]any)), 0)
	equal(t, "mei may attach", files.at("canUpload"), true)
	equal(t, "mei may not attach for staff", files.at("canUploadInternal"), false)
	mei.download(404, appPath+"/job/"+id+"/files/"+file)
	mei.want(404, "DELETE", appPath+"/job/"+id+"/files/"+file, "")
	mei.uploadRaw(403, appPath+"/job/"+id+"/files", "x.txt", []byte("x"), map[string]string{"internal": "true"})

	// Once everyone may read the notes, nothing says that they are for staff, and
	// only administrators see the file.
	ada.rules("job", `{"action":"read"},{"action":"write"}`)
	equal(t, "open to all", mei.want(200, "GET", appPath+"/job/"+id+"/journal", "").at("entries", 0, "internal"), false)
	mei.download(404, appPath+"/job/"+id+"/files/"+file)
	ada.download(200, appPath+"/job/"+id+"/files/"+file)
}

// The name of a field doesn't say who reads it. Its rules do.
func TestWorkNotesForEveryone(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"visit","label":"Visit","fields":[{"name":"title","label":"Title","type":"text"},{"name":"work_notes","label":"Notes","type":"journal"}]}`)
	ada.rules("visit", `{"action":"read"},{"action":"write"}`)
	id := ada.add("visit", `{"title":"Monday","work_notes":"Everyone reads this"}`)
	entry := mei.want(200, "GET", appPath+"/visit/"+id+"/journal", "")
	equal(t, "Mei reads it", entry.at("entries", 0, "body"), "Everyone reads this")
	equal(t, "internal", entry.at("entries", 0, "internal"), false)
	equal(t, "field", entry.at("fields", 0, "internal"), false)
}

// A comment is a change of the record, also for flows.
func TestCommentsStartFlows(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	flow := ada.flow("Look at it", "incident", "update", "short_description=Slow", `{"id":"u","name":"Urgent","kind":"update_record","field":"urgency","value":"1"}`)
	id := mei.want(201, "POST", nowPath+"incident", `{"short_description":"Slow"}`).at("result", "sys_id").(string)
	comment := mei.want(201, "POST", appPath+"/incident/"+id+"/journal", `{"field":"comments","body":"Still slow"}`)
	equal(t, "body", comment.at("body"), "Still slow")
	equal(t, "ID", mei.want(200, "GET", appPath+"/incident/"+id+"/journal", "").at("entries", 0, "id"), comment.at("id"))
	equal(t, "ran", len(ada.runs(flow, "completed")), 1)
}
