package server

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

const nowPath = "/api/now/table/"

// desk is a site with two tables: people with a city, and tasks for them.
func desk(t *testing.T) (*site, *client) {
	t.Helper()
	s := newSite(t)
	ada := s.signIn("ada@example.com")
	ada.want(201, "POST", tablesPath, `{"name":"place","label":"Place","fields":[{"name":"name","label":"Name","type":"text"}]}`)
	ada.want(201, "POST", tablesPath, `{"name":"person","label":"Person","fields":[
		{"name":"name","label":"Name","type":"text"},{"name":"city","label":"City","type":"reference","table":"place"}]}`)
	ada.want(201, "POST", tablesPath, `{"name":"task","label":"Task","fields":[
		{"name":"number","label":"Number","type":"text","maxLength":20,"mandatory":true},
		{"name":"title","label":"Title","type":"text"},
		{"name":"cost","label":"Cost","type":"number","decimals":2},
		{"name":"due","label":"Due","type":"date"},
		{"name":"opened","label":"Opened","type":"date_time"},
		{"name":"active","label":"Active","type":"yes_no"},
		{"name":"state","label":"State","type":"choice","choices":[{"value":"1","label":"New"},{"value":"2","label":"Working"},{"value":"10","label":"Closed"},{"value":"3","label":"Waiting","active":false}]},
		{"name":"caller","label":"Caller","type":"reference","table":"person"},
		{"name":"notes","label":"Notes","type":"journal"}]}`)
	return s, ada
}

func (c *client) add(table, body string) string {
	c.site.t.Helper()
	return c.want(201, "POST", nowPath+table, body).at("result", "sys_id").(string)
}

// numbers are the numbers of the tasks that a query finds, in order.
func (c *client) numbers(params ...string) string {
	c.site.t.Helper()
	q := url.Values{}
	for i := 0; i < len(params); i += 2 {
		q.Set(params[i], params[i+1])
	}
	var all []string
	for _, r := range c.want(200, "GET", nowPath+"task?"+q.Encode(), "").at("result").([]any) {
		all = append(all, r.(map[string]any)["number"].(string))
	}
	return strings.Join(all, " ")
}

func TestRecords(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	rome := ada.add("place", `{"name":"Rome"}`)
	mei := ada.add("person", `{"name":"Mei","city":"`+rome+`"}`)
	made := ada.want(201, "POST", nowPath+"task", `{"number":"T1","title":"Fix \"it\"","cost":12.5,"due":"2026-12-31","opened":"2026-12-28 09:00:00",
		"active":true,"state":"1","caller":"`+mei+`","notes":"First","sys_created_by":"someone","nonsense":"x"}`)
	id := made.at("result", "sys_id").(string)
	equal(t, "location", made.header.Get("Location"), s.url+nowPath+"task/"+id)
	link := s.url + nowPath + "person/" + mei
	for name, want := range map[string]any{
		"number": "T1", "title": `Fix "it"`, "cost": "12.50", "due": "2026-12-31", "opened": "2026-12-28 09:00:00", "active": "true",
		"state": "1", "notes": "", "sys_class_name": "task", "sys_created_by": "ada@example.com", "sys_mod_count": "0", "nonsense": nil,
	} {
		equal(t, name, made.at("result", name), want)
	}
	equal(t, "link", made.at("result", "caller", "link"), link)
	equal(t, "value", made.at("result", "caller", "value"), mei)

	one := func(query string) reply { t.Helper(); return ada.want(200, "GET", nowPath+"task/"+id+"?"+query, "") }
	shown := one("sysparm_display_value=true")
	equal(t, "shown state", shown.at("result", "state"), "New")
	equal(t, "shown caller", shown.at("result", "caller", "display_value"), "Mei")
	equal(t, "shown link", shown.at("result", "caller", "link"), link)
	equal(t, "shown notes", strings.HasSuffix(shown.at("result", "notes").(string), " - ada@example.com\nFirst"), true)
	both := one("sysparm_display_value=all&sysparm_exclude_reference_link=true")
	equal(t, "both", fmt.Sprint(both.at("result", "state")), "map[display_value:New value:1]")
	equal(t, "both without a link", fmt.Sprint(both.at("result", "caller")), "map[display_value:Mei value:"+mei+"]")
	equal(t, "plain", one("sysparm_exclude_reference_link=true").at("result", "caller"), mei)
	some := one("sysparm_fields=caller.city.name,nothing,number,caller.city,number.x&sysparm_display_value=true&sysparm_exclude_reference_link=true")
	equal(t, "some", fmt.Sprint(some.at("result")), "map[caller.city:Rome caller.city.name:Rome number:T1]")

	// Changes, with both methods and through POST.
	ada.want(200, "PATCH", nowPath+"task/"+id, `{"title":"","state":"2","caller":""}`)
	ada.want(200, "PUT", nowPath+"task/"+id, `{"cost":"7","notes":"Second"}`)
	over := s.signIn("ada@example.com")
	over.header.Set("X-HTTP-Method-Override", "PATCH")
	now := over.want(200, "POST", nowPath+"task/"+id, `{"active":""}`)
	equal(t, "changes", now.at("result", "sys_mod_count"), "3")
	equal(t, "title", now.at("result", "title"), "")
	equal(t, "caller", now.at("result", "caller"), "")
	equal(t, "number stays", now.at("result", "number"), "T1")
	equal(t, "active", now.at("result", "active"), "false")
	same := ada.want(200, "PATCH", nowPath+"task/"+id, `{"cost":7.001,"sys_mod_count":"9"}`)
	equal(t, "nothing changed", same.at("result", "sys_mod_count"), "3")
	notes := one("sysparm_display_value=true").at("result", "notes").(string)
	equal(t, "newest first", strings.Index(notes, "Second") < strings.Index(notes, "First"), true)

	// What people see instead of what is stored.
	ada.want(200, "PATCH", nowPath+"task/"+id+"?sysparm_input_display_value=true", `{"state":"Closed","caller":"Mei"}`)
	equal(t, "state", one("").at("result", "state"), "10")
	equal(t, "caller", one("").at("result", "caller", "value"), mei)

	quiet := s.signIn("ada@example.com")
	quiet.header.Set("X-No-Response-Body", "true")
	equal(t, "no body", quiet.want(204, "PATCH", nowPath+"task/"+id, `{"title":"Quiet"}`).body, nil)
	equal(t, "no body", quiet.want(201, "POST", nowPath+"task", `{"number":"T2"}`).body, nil)

	ada.want(204, "DELETE", nowPath+"task/"+id, "")
	ada.want(404, "DELETE", nowPath+"task/"+id, "")
	ada.want(404, "GET", nowPath+"task/"+id, "")
	ada.want(404, "PATCH", nowPath+"task/"+id, `{"title":"Late"}`)
	var left int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM journal_entries").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d entries are left, %v", left, err)
	}
}

func TestQueries(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	rome, oslo := ada.add("place", `{"name":"Rome"}`), ada.add("place", `{"name":"Oslo"}`)
	mei, kai := ada.add("person", `{"name":"Mei","city":"`+rome+`"}`), ada.add("person", `{"name":"Kai","city":"`+oslo+`"}`)
	first := ada.add("task", `{"number":"A","title":"Printer jam","cost":5,"due":"2026-01-10","opened":"2026-01-10 08:00:00","active":true,"state":"1","caller":"`+mei+`"}`)
	ada.add("task", `{"number":"B","title":"100% broken_screen","cost":50,"due":"2026-02-10","opened":"2026-02-10 23:59:59","active":true,"state":"2","caller":"`+kai+`"}`)
	ada.add("task", `{"number":"C","title":"New printer","cost":500,"due":"2026-03-10","state":"10","caller":"`+mei+`"}`)
	ada.add("task", `{"number":"D"}`)
	for query, want := range map[string]string{
		"":                              "A B C D",
		"number=B":                      "B",
		"number=b":                      "",
		"number!=B":                     "A C D",
		"active=true^cost>5":            "B",
		"active!=true":                  "C D",
		"active=maybe":                  "",
		"number=A^ORnumber=C^cost<100":  "A",
		"number=A^NQnumber=D":           "A D",
		"titleLIKEprinter":              "C",
		"titleLIKEPrinter^NQtitleLIKE%": "A B",
		"title*_":                       "B",
		"titleNOT LIKEprinter":          "A B",
		"titleSTARTSWITHNew":            "C",
		"titleENDSWITHjam":              "A",
		"title%jam":                     "A",
		"titleISEMPTY":                  "D",
		"title=":                        "D",
		"title!=":                       "A B C",
		"titleEMPTYSTRING":              "D",
		"titleISNOTEMPTY":               "A B C",
		"titleANYTHING":                 "A B C D",
		"title!=New printer":            "A B",
		"stateIN1,10":                   "A C",
		"stateNOT IN1,10":               "B",
		"stateINnothing^NQcostIN5,x,50": "A B",
		"costINx":                       "",
		"state>1":                       "B C",
		"stateBETWEEN2@10":              "B C",
		"cost>=50^cost<=500":            "B C",
		"costBETWEEN5@50":               "A B",
		"cost=abc":                      "",
		"cost!=abc":                     "A B C",
		"due<2026-02-10":                "A",
		"opened>=2026-01-10 08:00:00^opened<2026-02-10 23:59:59":                          "A",
		"openedONx@2026-02-10 00:00:00@2026-02-10 23:59:59":                               "B",
		"openedNOTONx@2026-02-10 00:00:00@2026-02-10 23:59:59":                            "A",
		"sys_created_onONToday@javascript:gs.daysAgoStart(1)@javascript:gs.daysAgoEnd(0)": "A B C D",
		"sys_created_on<javascript:gs.daysAgoStart(1)":                                    "",
		"caller=" + mei:                         "A C",
		"caller!=" + mei:                        "B",
		"caller=Mei":                            "",
		"callerIN" + mei + "," + kai:            "A B C",
		"callerLIKEe":                           "A C",
		"callerISEMPTY":                         "D",
		"caller.name=Kai":                       "B",
		"caller.city.name=Rome^ORDERBYDESCdue":  "C A",
		"caller.city=" + oslo:                   "B",
		"caller.nameSAMEAScaller.name":          "A B C",
		"numberNSAMEAStitle":                    "A B C D",
		"costGT_FIELDsys_mod_count":             "A B C",
		"sys_id=" + first:                       "A",
		"sys_idIN" + first + ",x":               "A",
		"sys_class_name=task^cost=5":            "A",
		"sys_created_by=ada@example.com^cost=5": "A",
		"ORDERBYDESCnumber":                     "D C B A",
		"ORDERBYcaller^ORDERBYDESCnumber":       "B C A D",
		"ORDERBYDESCcost":                       "C B A D",
		"nothing=1^number=A^ORnothing=2":        "A", // a field that doesn't exist is left out
		"nothing=1":                             "A B C D",
		"number.x=1^caller.x=1":                 "A B C D",
		"number=' OR 1=1 --":                    "",
	} {
		equal(t, query, ada.numbers("sysparm_query", query), want)
	}
	equal(t, "own parameters", ada.numbers("active", "true", "caller", "Mei", "nothing", "x"), "A")
	equal(t, "label", ada.numbers("state", "Closed"), "C")
	equal(t, "query wins", ada.numbers("sysparm_query", "number=B", "number", "A"), "B")

	for _, query := range []string{"callerDYNAMICx", "callerIN_HIERARCHYx", "openedRELATIVEGT@hour@ago@1", "caller=javascript:gs.getUserID()",
		"notesLIKEx", "costSAMEAStitle", "openedSAMEASdue@day", "costBETWEEN1", "caller=1^RLQUERYtask.caller,>=1^ENDRLQUERY"} {
		answer := ada.want(400, "GET", nowPath+"task?sysparm_query="+url.QueryEscape(query), "")
		equal(t, query, answer.at("status"), "failure")
	}
	for _, params := range []string{"sysparm_limit=-1", "sysparm_limit=10001", "sysparm_offset=x", "sysparm_display_value=yes", "number=%zz", "a=1;number=B"} {
		ada.want(400, "GET", nowPath+"task?"+params, "")
	}

	// Pages.
	page := ada.want(200, "GET", nowPath+"task?sysparm_limit=1&sysparm_offset=1&sysparm_query=ORDERBYnumber&sysparm_fields=number", "")
	equal(t, "count", page.header.Get("X-Total-Count"), "4")
	equal(t, "page", fmt.Sprint(page.at("result")), "[map[number:B]]")
	links := map[string]string{}
	for _, l := range strings.Split(page.header.Get("Link"), ",") {
		address, rel, _ := strings.Cut(l, ";")
		links[rel] = strings.TrimPrefix(strings.Trim(address, "<>"), s.url)
	}
	for rel, want := range map[string]string{"first": "A", "prev": "A", "next": "C", "last": "D"} {
		equal(t, rel, ada.want(200, "GET", links[`rel="`+rel+`"`], "").at("result", 0, "number"), want)
	}
	none := ada.want(200, "GET", nowPath+"task?sysparm_limit=3&sysparm_no_count=true", "")
	equal(t, "no count", none.header.Get("X-Total-Count"), "")
	equal(t, "still a next page", strings.Contains(none.header.Get("Link"), `rel="next"`), true)
	equal(t, "no last page", strings.Contains(none.header.Get("Link"), `rel="last"`), false)
	equal(t, "no links", ada.want(200, "GET", nowPath+"task?sysparm_limit=1&sysparm_suppress_pagination_header=true", "").header.Get("Link"), "")
	equal(t, "empty", ada.want(200, "GET", nowPath+"task?sysparm_limit=0", "").header.Get("X-Total-Count"), "4")

	// Versions differ in how they answer an empty list.
	equal(t, "version 2", fmt.Sprint(ada.want(200, "GET", "/api/now/v2/table/task?number=Z", "").at("result")), "[]")
	ada.want(404, "GET", "/api/now/v1/table/task?number=Z", "")
	old := ada.want(200, "GET", "/api/now/v1/table/task?sysparm_limit=1", "")
	equal(t, "links keep the version", strings.Contains(old.header.Get("Link"), "/api/now/v1/table/task?"), true)
	ada.want(200, "GET", "/api/now/v1/table/task/"+first, "")
	ada.want(404, "GET", "/api/now/v3/table/task", "")
}

func TestWrongRecords(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	id := ada.add("task", `{"number":"A","state":"1"}`)
	nobody := strings.Repeat("0", 32)
	for body, detail := range map[string]string{
		`{}`:                                 "number: Enter a value.",
		`{"number":null}`:                    "number: Enter a value.",
		`{"number":"123456789012345678901"}`: "number: Enter at most 20 characters.",
		`{"number":["A"]}`:                   "number: Send text",
		`{"number":"B","cost":"cheap","due":"tomorrow"}`:                "cost: Enter a number. due: Enter a date",
		`{"number":"B","cost":99999999999999999}`:                       "cost: Enter a number with at most 16 digits",
		`{"number":"B","state":"7"}`:                                    "state: This isn't one of the choices.",
		`{"number":"B","state":"3"}`:                                    "state: This choice is no longer offered.",
		`{"number":"B","caller":"Mei"}`:                                 "caller: Enter the sys_id",
		`{"number":"B","caller":"` + nobody + `"}`:                      "caller: There is no such record.",
		`{"number":"B","active":"perhaps"}`:                             "active: Enter true or false.",
		`{"number":"B","notes":"` + strings.Repeat("x", 100_001) + `"}`: "notes: Enter at most 100000 characters.",
	} {
		answer := ada.want(400, "POST", nowPath+"task", body)
		equal(t, "status", answer.at("status"), "failure")
		if got := answer.at("error", "detail").(string); !strings.HasPrefix(got, detail) {
			t.Errorf("%.60s: %q, want %q", body, got, detail)
		}
	}
	for _, body := range []string{``, `[]`, `"x"`, `{'number':'B'}`, `{"number":"\u0000"}`, `{"number":"B","cost":9999999999999999.999}`} {
		ada.want(400, "POST", nowPath+"task", body)
	}
	ada.want(400, "PATCH", nowPath+"task/"+id, `{"number":""}`)
	ada.want(400, "PATCH", nowPath+"task/"+id, `{"state":"3"}`)
	equal(t, "nothing was saved", ada.numbers(), "A")
	// A record keeps a choice that is no longer offered.
	s.exec("UPDATE field_choices SET active = false WHERE value = '1'")
	s.exec("UPDATE tables_revision SET revision = revision + 1")
	ada.want(200, "PATCH", nowPath+"task/"+id, `{"state":"1","title":"Kept"}`)

	ada.want(404, "GET", nowPath+"nothing", "")
	ada.want(404, "GET", nowPath+"task/x", "")
	ada.want(404, "GET", "/api/now/nothing", "")
	ada.want(405, "DELETE", nowPath+"task", "")
	ada.want(405, "POST", nowPath+"task/"+id, "{}")

	xml := s.signIn("ada@example.com")
	xml.header.Set("Accept", "application/xml")
	xml.want(406, "GET", nowPath+"task", "")
	xml.header.Set("Accept", "text/plain, */*")
	xml.want(200, "GET", nowPath+"task", "")
	xml.header.Set("Content-Type", "application/xml")
	xml.want(415, "POST", nowPath+"task", "<x/>")

	// Only administrators, until there are roles.
	person := s.signIn("mei@example.com")
	for _, r := range [][2]string{{"GET", "task"}, {"POST", "task"}, {"GET", "task/" + id}, {"PUT", "task/" + id}, {"PATCH", "task/" + id}, {"DELETE", "task/" + id}} {
		person.want(403, r[0], nowPath+r[1], "")
		challenge := s.anonymous().want(401, r[0], nowPath+r[1], "").header.Get("WWW-Authenticate")
		equal(t, "challenge", strings.HasPrefix(challenge, "Basic "), true)
	}
	browser := s.anonymous()
	browser.header.Set("Sec-Fetch-Site", "same-origin")
	equal(t, "no window in a browser", browser.want(401, "GET", nowPath+"task", "").header.Get("WWW-Authenticate"), "")
	// Reading can't become a change, so another site can't make a browser do it.
	sneaky := s.signIn("ada@example.com")
	sneaky.header.Set("X-HTTP-Method-Override", "DELETE")
	sneaky.want(200, "GET", nowPath+"task/"+id, "")
	token := ada.want(201, "POST", tokensPath, `{"name":"Program"}`).at("token").(string)
	s.withToken("ada@example.com", token).want(200, "GET", nowPath+"task/"+id, "")
}

// Deleting a record changes those that point to it, and programs can see that.
func TestDeleteReferenced(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	mei := ada.add("person", `{"name":"Mei"}`)
	id := ada.add("task", `{"number":"A","caller":"`+mei+`"}`)
	other := ada.add("task", `{"number":"B"}`)
	s.addUser("kai@example.com", "Kai", true)
	s.signIn("kai@example.com").want(204, "DELETE", nowPath+"person/"+mei, "")
	now := ada.want(200, "GET", nowPath+"task/"+id, "")
	equal(t, "caller", now.at("result", "caller"), "")
	equal(t, "changes", now.at("result", "sys_mod_count"), "1")
	equal(t, "changed by", now.at("result", "sys_updated_by"), "kai@example.com")
	equal(t, "the other task", ada.want(200, "GET", nowPath+"task/"+other, "").at("result", "sys_mod_count"), "0")
}

// A journal can be endless, but an answer isn't.
func TestLongJournal(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	id := ada.add("task", `{"number":"A","notes":"First"}`)
	s.exec("INSERT INTO journal_entries (record_id, field_id, body, created_at, created_by) SELECT record_id, field_id, 'Entry ' || n, created_at, created_by FROM journal_entries, generate_series(1, 150) n")
	notes := func() string {
		return ada.want(200, "GET", nowPath+"task/"+id+"?sysparm_display_value=true", "").at("result", "notes").(string)
	}
	equal(t, "entries", strings.Count(notes(), "Entry "), 100)
	s.exec("UPDATE journal_entries SET body = repeat('é', 5000)")
	if got := []rune(notes()); len(got) != 200_002 || got[len(got)-1] != '…' {
		t.Errorf("the journal has %d characters", len(got))
	}
}

// Programs change one record at the same moment. No change gets lost.
func TestRecordChangesAtOnce(t *testing.T) {
	t.Parallel()
	_, ada := desk(t)
	id := ada.add("task", `{"number":"A"}`)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			ada.want(200, "PATCH", nowPath+"task/"+id, fmt.Sprintf(`{"cost":%d,"notes":"Entry %d."}`, i+1, i))
		})
	}
	wg.Wait()
	now := ada.want(200, "GET", nowPath+"task/"+id+"?sysparm_display_value=true", "")
	equal(t, "changes", now.at("result", "sys_mod_count"), "10")
	equal(t, "entries", strings.Count(now.at("result", "notes").(string), "Entry "), 10)
}

// A list with thousands of long records arrives whole.
func TestLongList(t *testing.T) {
	t.Parallel()
	s, ada := desk(t)
	ada.add("task", `{"number":"A"}`)
	var table string
	if err := s.db.QueryRow(t.Context(), "SELECT 'records.t' || t.id || ' (class, created_by, updated_by, f' || f.id || ') SELECT ' || t.id FROM tables t JOIN fields f ON f.table_id = t.id WHERE t.name = 'task' AND f.name = 'title'").Scan(&table); err != nil {
		t.Fatal(err)
	}
	s.exec("INSERT INTO " + table + ", 'x', 'x', repeat('é', 200) FROM generate_series(1, 9999)")
	got := ada.want(200, "GET", nowPath+"task?sysparm_fields=sys_id,title", "").at("result").([]any)
	ids := make([]string, len(got))
	for i, r := range got {
		ids[i] = r.(map[string]any)["sys_id"].(string)
	}
	slices.Sort(ids)
	equal(t, "records", len(slices.Compact(ids)), 10_000)
}
