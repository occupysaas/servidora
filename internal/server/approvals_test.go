package server

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/mail"
	"github.com/occupysaas/servidora/internal/mail/mailtest"
)

const (
	approvalsPath = "/api/servidora/1/approvals"
	linkPath      = "/api/servidora/1/approval-link"
)

// person adds someone and signs them in.
func (s *site) person(name string) (*client, string) {
	s.t.Helper()
	email := strings.ToLower(name) + "@example.com"
	id := strings.ReplaceAll(s.addUser(email, name, false), "-", "")
	return s.signIn(email), id
}

// waiting are the approvals that someone is asked for now.
func (c *client) waiting() []any {
	c.site.t.Helper()
	return c.want(200, "GET", approvalsPath, "").at("approvals").([]any)
}

func (c *client) first() string {
	c.site.t.Helper()
	all := c.waiting()
	if len(all) == 0 {
		c.site.t.Fatal("nothing to approve")
	}
	return approvalsPath + "/" + all[0].(map[string]any)["id"].(string)
}

const (
	yes = `{"approve":true}`
	no  = `{"approve":false,"reason":"Too dear"}`
)

func TestApprovals(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, _ := shelf(t)
	bo, boID := s.person("Bo")
	cy, cyID := s.person("Cy")
	send := `{"items":[{"item":"` + laptop + `","answers":{"why":"x"}}]}`
	ask := func(rule string) string {
		t.Helper()
		ada.want(200, "PUT", catalogPath+"/"+laptop+"/approval", `{"approval":`+rule+`}`)
		return mei.want(201, "POST", requestsPath, send).at("id").(string)
	}
	open := "Open; Laptop Open: [Order it Hand it over]"
	begun := "In progress; Laptop In progress: Order it=Open [Hand it over]"
	refused := "Cancelled; Laptop Cancelled: []"

	// One person. The tasks wait for the answer.
	id := ask(`{"who":"person","id":"` + boID + `"}`)
	equal(t, "waits", mei.tale(id), open)
	equal(t, "Cy isn't asked", len(cy.waiting()), 0)
	at := bo.first()
	a := bo.want(200, "GET", at, "")
	equal(t, "what", a.at("subject", "facts", 0, "value"), "x")
	equal(t, "for", a.at("subject", "requestedFor"), "Mei Tanaka")
	equal(t, "can", a.at("canAnswer"), true)
	cy.want(404, "GET", at, "")
	cy.want(404, "POST", at, yes)
	mei.want(404, "POST", at, yes)
	bo.want(400, "POST", at, `{"approve":false}`)
	bo.want(403, "PATCH", nowPath+"sysapproval_approver/"+at[len(approvalsPath)+1:], `{"state":"approved"}`)
	bo.want(204, "POST", at, yes)
	bo.want(409, "POST", at, no)
	equal(t, "approved", mei.tale(id), begun)
	equal(t, "answered", bo.want(200, "GET", approvalsPath+"?answered=true", "").at("total"), 1.0)

	// Refused, and opened again: then people are asked again.
	id = ask(`{"who":"person","id":"` + boID + `"}`)
	bo.want(204, "POST", bo.first(), no)
	equal(t, "refused", mei.tale(id), refused)
	a = mei.want(200, "GET", requestsPath+"/"+id, "")
	equal(t, "why", a.at("items", 0, "approvals", 0, "reason"), "Too dear")
	item := nowPath + "sc_req_item/" + a.at("items", 0, "id").(string)
	ada.want(200, "PATCH", item, `{"state":"2"}`)
	equal(t, "asked again", mei.tale(id), "In progress; Laptop In progress: [Order it Hand it over]")
	ada.want(200, "PATCH", item, `{"state":"4"}`)
	equal(t, "nothing to answer", len(bo.waiting()), 0)

	// A group: the first answer, or all of them. Mei asked, so she isn't.
	group := ada.add("sys_user_group", `{"name":"Heads"}`)
	for _, member := range []string{boID, cyID, s.mei} {
		ada.add("sys_user_grmember", `{"user":"`+member+`","group":"`+group+`"}`)
	}
	id = ask(`{"who":"group","id":"` + group + `"}`)
	equal(t, "Mei", len(mei.waiting()), 0)
	cy.want(204, "POST", cy.first(), yes)
	equal(t, "one is enough", mei.tale(id), begun)
	equal(t, "Bo needn't", len(bo.waiting()), 0)
	id = ask(`{"who":"group","id":"` + group + `","everyone":true}`)
	cy.want(204, "POST", cy.first(), yes)
	equal(t, "not all yet", mei.tale(id), open)
	bo.want(204, "POST", bo.first(), yes)
	equal(t, "all", mei.tale(id), begun)

	// An administrator changes the record.
	id = ask(`{"who":"person","id":"` + boID + `"}`)
	record := nowPath + "sysapproval_approver/" + bo.first()[len(approvalsPath)+1:]
	ada.want(400, "PATCH", record, `{"state":"rejected"}`)
	ada.want(400, "PATCH", record, `{"state":"cancelled"}`)
	ada.want(409, "PATCH", record, `{"approver":"`+cyID+`"}`)
	ada.want(409, "PATCH", record, `{"comments":"x"}`)
	ada.want(409, "DELETE", record, "")
	ada.want(409, "POST", nowPath+"sysapproval_approver", `{"approver":"`+cyID+`"}`)
	waits := nowPath + "sc_req_item/" + mei.want(200, "GET", requestsPath+"/"+id, "").at("items", 0, "id").(string)
	ada.want(409, "POST", nowPath+"sc_task", `{"request_item":"`+waits[len(nowPath+"sc_req_item/"):]+`"}`)
	equal(t, "nothing happened", mei.tale(id), open)
	ada.want(200, "PATCH", record, `{"state":"rejected","comments":"Not now"}`)
	equal(t, "refused as a record", mei.tale(id), refused)
	equal(t, "who", ada.want(200, "GET", record, "").at("result", "decided_by", "value"), s.ada)
	ada.want(409, "PATCH", record, `{"state":"approved"}`)
	mine := ada.want(201, "POST", requestsPath, send).at("id").(string)
	ada.want(403, "PATCH", nowPath+"sysapproval_approver/"+bo.first()[len(approvalsPath)+1:], `{"state":"approved"}`)
	ada.want(200, "PATCH", nowPath+"sc_request/"+mine, `{"state":"4"}`)

	// Closing the item ends it.
	id = ask(`{"who":"person","id":"` + boID + `"}`)
	ada.want(200, "PATCH", nowPath+"sc_request/"+id, `{"state":"4"}`)
	equal(t, "cancelled", len(bo.waiting()), 0)

	ada.want(400, "PUT", catalogPath+"/"+laptop+"/approval", `{"approval":{"who":"person","id":"x"}}`)
	ada.want(400, "PUT", catalogPath+"/"+laptop+"/approval", `{}`)
	mei.want(403, "PUT", catalogPath+"/"+laptop+"/approval", `{"approval":null}`)
	equal(t, "only for managers", mei.want(200, "GET", catalogPath+"/"+laptop, "").at("approval"), nil)
	ask(`null`)
	equal(t, "nobody", len(bo.waiting())+len(ada.waiting()), 0)
}

// Someone answers even if the manager is unknown, gone or away.
func TestWhoApproves(t *testing.T) {
	t.Parallel()
	s, ada, mei, laptop, group := shelf(t)
	bo, boID := s.person("Bo")
	cy, cyID := s.person("Cy")
	ada.add("sys_user_grmember", `{"user":"`+cyID+`","group":"`+group+`"}`)
	rule := func(r string) { ada.want(200, "PUT", catalogPath+"/"+laptop+"/approval", `{"approval":`+r+`}`) }
	ask := func(c *client, person string) {
		t.Helper()
		c.want(201, "POST", requestsPath, `{"for":"`+person+`","items":[{"item":"`+laptop+`","answers":{"why":"x"}}]}`)
	}
	count := func(what string, a, b, c int) {
		t.Helper()
		equal(t, what+": Ada", len(ada.waiting()), a)
		equal(t, what+": Bo", len(bo.waiting()), b)
		equal(t, what+": Cy", len(cy.waiting()), c)
	}
	rule(`{"who":"manager"}`)
	ask(mei, s.mei)
	count("no manager", 1, 0, 0)
	rule(`{"who":"manager","id":"` + group + `"}`)
	ask(mei, s.mei)
	count("the group instead", 1, 0, 1)
	ada.want(200, "PATCH", nowPath+"sys_user/"+s.mei, `{"manager":"`+boID+`"}`)
	ask(mei, s.mei)
	count("manager", 1, 1, 1)
	ask(bo, s.mei)
	count("a manager who asks", 1, 1, 2)
	ada.want(200, "PATCH", nowPath+"sys_user/"+s.mei, `{"manager":"`+s.ada+`"}`)
	rule(`{"who":"manager"}`)
	ask(ada, s.mei)
	count("the only administrator asks", 2, 1, 2)
	ada.want(204, "POST", ada.first(), yes)
	s.exec("UPDATE users SET administrator = true WHERE id = '" + s.mei + "'")
	ada.want(409, "POST", requestsPath, `{"for":"`+s.mei+`","items":[{"item":"`+laptop+`","answers":{"why":"x"}}]}`)
	s.exec("UPDATE users SET administrator = false WHERE id = '" + s.mei + "'")

	// Bo is away. Cy answers, but nobody answers their own request.
	const absence = "/api/servidora/1/absence"
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
	bo.want(400, "PUT", absence, `{"deputy":"`+boID+`","until":"`+tomorrow+`"}`)
	bo.want(400, "PUT", absence, `{"deputy":"`+cyID+`","until":"soon"}`)
	bo.want(200, "PUT", absence, `{"deputy":"`+cyID+`","until":"2020-01-01"}`)
	count("a deputy whose time is over", 1, 1, 2)
	equal(t, "name", bo.want(200, "PUT", absence, `{"deputy":"`+cyID+`","until":"`+tomorrow+`"}`).at("deputyName"), "Cy")
	count("deputy", 1, 1, 3)
	for range 3 {
		cy.want(204, "POST", cy.first(), yes)
	}
	count("answered", 1, 0, 0)
	rule(`{"who":"person","id":"` + boID + `"}`)
	ask(cy, cyID)
	cy.want(403, "POST", cy.first(), yes)
	bo.want(204, "POST", bo.first(), yes)
}

var linkIn = regexp.MustCompile(`https://desk\.example\.com/approve#(\w+)`)

func TestApprovalEmails(t *testing.T) {
	t.Parallel()
	s := newSiteWith(t, Config{Email: true})
	ada, mei := s.signIn("ada@example.com"), s.signIn("mei@example.com")
	key := ada.add("sc_cat_item", `{"name":"Key"}`)
	bo, boID := s.person("Bo")
	_, cyID := s.person("Cy")
	bo.want(200, "PUT", "/api/servidora/1/absence", `{"deputy":"`+cyID+`","until":"2999-01-01"}`)
	ada.want(200, "PUT", catalogPath+"/"+key+"/approval", `{"approval":{"who":"person","id":"`+boID+`"}}`)
	id := mei.want(201, "POST", requestsPath, `{"items":[{"item":"`+key+`"}]}`).at("id").(string)

	server := mailtest.New(t)
	sender, err := mail.New(mail.Config{Addr: server.Addr, From: "desk@example.com", TLS: "off"}, "https://desk.example.com")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { approvals.Deliver(ctx, s.db, sender, "https://desk.example.com"); close(done) }()
	defer func() { stop(); <-done }()
	links := map[string]string{}
	for end := time.Now().Add(20 * time.Second); len(links) < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d emails, want 2", len(links))
		}
		for _, m := range server.Messages() {
			_, text, _ := mailtest.Read(t, m.Data)
			if !strings.Contains(text, "Mei Tanaka asks for your approval") || !strings.Contains(text, "Key") {
				t.Errorf("got %q", text)
			}
			links[strings.Trim(m.To, "<>")] = linkIn.FindStringSubmatch(text)[1]
		}
	}

	// Looking changes nothing, however often a program does it.
	nobody := s.anonymous()
	token := links["bo@example.com"]
	for range 2 {
		equal(t, "about", nobody.want(200, "POST", linkPath, `{"token":"`+token+`"}`).at("subject", "name"), "Key")
	}
	nobody.want(410, "POST", linkPath, `{"token":"x"}`)
	nobody.want(410, "POST", linkPath+"/answer", `{"token":"x","approve":true}`)
	nobody.want(400, "POST", linkPath+"/answer", `{"token":"`+token+`","approve":false}`)

	// A link that has ended, and an account that isn't active any more.
	if _, err := s.db.Exec(t.Context(), "UPDATE approval_links SET expires_at = now() - interval '1 second' WHERE user_id = $1::uuid", cyID); err != nil {
		t.Fatal(err)
	}
	nobody.want(410, "POST", linkPath+"/answer", `{"token":"`+links["cy@example.com"]+`","approve":true}`)
	ada.want(200, "PATCH", nowPath+"sys_user/"+boID, `{"active":"false"}`)
	nobody.want(410, "POST", linkPath+"/answer", `{"token":"`+token+`","approve":true}`)
	ada.want(200, "PATCH", nowPath+"sys_user/"+boID, `{"active":"true"}`)

	// It works once.
	nobody.want(204, "POST", linkPath+"/answer", `{"token":"`+token+`","approve":false,"reason":"No"}`)
	nobody.want(410, "POST", linkPath+"/answer", `{"token":"`+token+`","approve":true}`)
	nobody.want(410, "POST", linkPath, `{"token":"`+token+`"}`)
	equal(t, "refused", mei.tale(id), "Cancelled; Key Cancelled: []")
	record := ada.want(200, "GET", nowPath+"sysapproval_approver?sysparm_query=state=rejected", "")
	equal(t, "by email", record.at("result", 0, "by_email"), "true")
	equal(t, "who", record.at("result", 0, "decided_by", "value"), boID)
	var left int
	if err := s.db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM approval_links) + (SELECT count(*) FROM approval_emails)").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d links and emails are left, %v", left, err)
	}
}
