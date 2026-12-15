//go:build tier1

// 0078 — A SOCIETY APPLIES TO JOIN ARGON BY ITSELF. Its contact person proves
// their email and phone, one code each, and the application opens on a
// session of its own; they fill in the society's details, people and
// documents and submit it, complete, for Argon's review. An application is
// data: nobody in it is a user, a member or an officer.
package tier1

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"testing"
)

func appDigest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func appRand(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		d, _ := rand.Int(rand.Reader, big.NewInt(10))
		b.WriteString(d.String())
	}
	return b.String()
}

type applicant struct {
	email, phone, ip string
}

func newApplicant() applicant {
	return applicant{email: "coop" + appRand(9) + "@example.com", phone: "+23480" + appRand(8), ip: "10." + appRand(2) + "." + appRand(2) + "." + appRand(2)}
}

func (a applicant) issue(purpose, emailCode, phoneCode string) (string, error) {
	var id string
	var pd any
	if phoneCode != "" {
		pd = appDigest(phoneCode)
	}
	err := db.QueryRow(bg(), `SELECT application_code_issue($1, $2, $3, $4, $5, $6)`,
		purpose, a.email, a.phone, appDigest(emailCode), pd, a.ip).Scan(&id)
	return id, err
}

func appStart(code, emailCode, phoneCode, session string) (outcome string, app *string, err error) {
	err = db.QueryRow(bg(), `SELECT outcome, application_id::text FROM application_start($1, $2, $3, 'Ada Obi', 'Unity Staff Cooperative', $4)`,
		code, appDigest(emailCode), appDigest(phoneCode), appDigest(session)).Scan(&outcome, &app)
	return
}

func appSignIn(code, c, session string) (outcome string, app *string, err error) {
	err = db.QueryRow(bg(), `SELECT outcome, application_id::text FROM application_sign_in($1, $2, $3)`,
		code, appDigest(c), appDigest(session)).Scan(&outcome, &app)
	return
}

func sessionApp(session string) *string {
	var app *string
	db.QueryRow(bg(), `SELECT application_of_session($1)::text`, appDigest(session)).Scan(&app)
	return app
}

// opened: a fresh application, its session's token returned.
func (a applicant) opened(t *testing.T) (app, session string) {
	t.Helper()
	code, err := a.issue("start", "111111", "222222")
	fixture(t, err, "the start codes")
	session = "s-" + appRand(12)
	out, id, err := appStart(code, "111111", "222222", session)
	fixture(t, err, "the start")
	if out != "ok" || id == nil {
		t.Fatalf("FIXTURE: the start answered %s", out)
	}
	return *id, session
}

func appUpdate(app, js string) error {
	return one(`SELECT application_update($1, $2::jsonb)`, app, js)
}

func appPeople(app, js string) error {
	return one(`SELECT application_set_people($1, $2::jsonb)`, app, js)
}

func appDoc(app, kind string, size int) error {
	return one(`SELECT application_put_document($1, $2, $3, 'application/pdf', $4)`, app, kind, kind+".pdf", make([]byte, size))
}

func appSubmit(app string) error { return one(`SELECT application_submit($1)`, app) }

func appState(t *testing.T, app string) string {
	t.Helper()
	var s string
	fixture(t, db.QueryRow(bg(), `SELECT state FROM society_applications WHERE id = $1`, app).Scan(&s), "the state")
	return s
}

// executives: chairman (the contact), secretary and treasurer, all signatories, and a member.
func (a applicant) executives() string {
	return fmt.Sprintf(`[
	 {"fullName":"Ada Obi","phone":%q,"memberNumber":"001","post":"chairman","signatory":true},
	 {"fullName":"Bola Ade","phone":"+23481%s","memberNumber":"002","post":"secretary","signatory":true},
	 {"fullName":"Chidi Eze","phone":"+23482%s","memberNumber":"003","post":"treasurer","signatory":true},
	 {"fullName":"Dayo Ola","phone":"+23483%s","email":"dayo@example.com","memberNumber":"004"}]`,
		a.phone, appRand(8), appRand(8), appRand(8))
}

const appDetails = `{"registrationNumber":"LAG/COOP/1234","stateDirectorate":"Lagos","plan":"wallet"}`

// complete: everything a submission needs.
func (a applicant) complete(t *testing.T, app string) {
	t.Helper()
	fixture(t, appUpdate(app, appDetails), "the details")
	fixture(t, appPeople(app, a.executives()), "the people")
	for _, k := range []string{"registration_certificate", "cac", "bye_laws"} {
		fixture(t, appDoc(app, k, 1000), k)
	}
}

func TestApply01_TheContactProvesBothAndTheApplicationOpens(t *testing.T) {
	var users0, members0 int
	fixture(t, db.QueryRow(bg(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM members)`).Scan(&users0, &members0), "the counts")
	a := newApplicant()
	app, session := a.opened(t)
	if appState(t, app) != "draft" {
		t.Fatalf("a new application is a draft")
	}
	if got := sessionApp(session); got == nil || *got != app {
		t.Fatalf("the session holds the new application: got %v", got)
	}
	var email, phone string
	fixture(t, db.QueryRow(bg(), `SELECT contact_email, contact_phone FROM society_applications WHERE id = $1`, app).Scan(&email, &phone), "the contact")
	if email != a.email || phone != a.phone {
		t.Fatalf("the application's login is the email and phone proven: %s %s", email, phone)
	}
	var users1, members1 int
	fixture(t, db.QueryRow(bg(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM members)`).Scan(&users1, &members1), "the counts")
	if users1 != users0 || members1 != members0 {
		t.Fatalf("an application is data: no user or member is made (users %d→%d, members %d→%d)", users0, users1, members0, members1)
	}
}

func TestApply02_AWrongCodeCountsAndFiveSpendIt(t *testing.T) {
	a := newApplicant()
	code, err := a.issue("start", "111111", "222222")
	fixture(t, err, "the codes")
	out, _, err := appStart(code, "111111", "999999", "s-"+appRand(8))
	accepted(t, err, "a wrong phone code is answered, not refused")
	if out != "wrong" {
		t.Fatalf("the email proven and the phone not: want wrong, got %s", out)
	}
	out, _, _ = appStart(code, "999999", "222222", "s-"+appRand(8))
	if out != "wrong" {
		t.Fatalf("the phone proven and the email not: want wrong, got %s", out)
	}
	var tries int
	fixture(t, db.QueryRow(bg(), `SELECT wrong_tries FROM application_codes WHERE id = $1`, code).Scan(&tries), "the tries")
	if tries != 2 {
		t.Fatalf("each wrong try is counted and kept: %d", tries)
	}
	for i := 0; i < 3; i++ {
		appStart(code, "000000", "000000", "s-"+appRand(8))
	}
	out, _, _ = appStart(code, "111111", "222222", "s-"+appRand(8))
	if out != "spent" {
		t.Fatalf("five wrong tries spend the code: the right one then answers %s", out)
	}

	b := newApplicant()
	code, _ = b.issue("start", "111111", "222222")
	fixture(t, one(`UPDATE application_codes SET expires_at = auth_now() - interval '1 second' WHERE id = $1`, code), "fifteen minutes on")
	if out, _, _ = appStart(code, "111111", "222222", "s-"+appRand(8)); out != "spent" {
		t.Fatalf("an expired code answers spent: %s", out)
	}

	c := newApplicant()
	c.opened(t)
	fixture(t, one(`UPDATE society_applications SET state = 'withdrawn' WHERE contact_email = $1`, c.email), "make room for a second start")
	var used string
	fixture(t, db.QueryRow(bg(), `SELECT id FROM application_codes WHERE email = $1 AND used_at IS NOT NULL`, c.email).Scan(&used), "the used code")
	if out, _, _ = appStart(used, "111111", "222222", "s-"+appRand(8)); out != "spent" {
		t.Fatalf("a used code answers spent: %s", out)
	}
}

func TestApply03_CodesAreRationed(t *testing.T) {
	a := newApplicant()
	for i := 0; i < 5; i++ { // a new phone and address each time: only the email repeats
		a.ip = "10.9." + appRand(2) + "." + appRand(2)
		a.phone = "+23480" + appRand(8)
		_, err := a.issue("sign_in", "1", "")
		fixture(t, err, fmt.Sprintf("code %d to the email", i+1))
	}
	a.ip = "10.8." + appRand(2) + "." + appRand(2)
	a.phone = "+23480" + appRand(8)
	_, err := a.issue("sign_in", "1", "")
	refused(t, err, "a sixth code to one email in an hour", refusedAs("application_code_rationed"))

	b := newApplicant()
	for i := 0; i < 5; i++ {
		b.email = "p" + appRand(9) + "@example.com"
		_, err := b.issue("sign_in", "1", "")
		fixture(t, err, fmt.Sprintf("code %d to the phone", i+1))
	}
	b.email = "p" + appRand(9) + "@example.com"
	_, err = b.issue("sign_in", "1", "")
	refused(t, err, "a sixth code to one phone in an hour", refusedAs("application_code_rationed"))

	ip := "10.7." + appRand(2) + "." + appRand(2)
	for i := 0; i < 20; i++ {
		c := newApplicant()
		c.ip = ip
		_, err := c.issue("sign_in", "1", "")
		fixture(t, err, fmt.Sprintf("code %d from the address", i+1))
	}
	c := newApplicant()
	c.ip = ip
	_, err = c.issue("sign_in", "1", "")
	refused(t, err, "a twenty-first code from one address in an hour", refusedAs("application_code_rationed"))
}

func TestApply04_OneOpenApplicationPerEmailAndPerPhone(t *testing.T) {
	a := newApplicant()
	a.opened(t)
	_, err := a.issue("start", "111111", "222222")
	refused(t, err, "a second start with the same email and phone", refusedAs("application_already_open"))
	b := newApplicant()
	b.phone = a.phone
	_, err = b.issue("start", "111111", "222222")
	refused(t, err, "a second start with the same phone", refusedAs("application_already_open"))
	c := newApplicant()
	c.email = a.email
	_, err = c.issue("start", "111111", "222222")
	refused(t, err, "a second start with the same email", refusedAs("application_already_open"))
	d := newApplicant()
	_, err = d.issue("start", "111111", "")
	refused(t, err, "a start proves the phone too", refusedAs("application_start_two_codes"))
}

func TestApply05_SignInReachesOnlyItsOwnApplication(t *testing.T) {
	a := newApplicant()
	app, first := a.opened(t)
	code, err := a.issue("sign_in", "333333", "")
	fixture(t, err, "a sign-in code")
	s := "s-" + appRand(12)
	out, id, err := appSignIn(code, "333333", s)
	accepted(t, err, "the sign-in")
	if out != "ok" || id == nil || *id != app {
		t.Fatalf("the sign-in reaches the contact's own application: %s %v", out, id)
	}
	if got := sessionApp(s); got == nil || *got != app {
		t.Fatalf("the new session holds the application")
	}

	stranger := newApplicant()
	code, err = stranger.issue("sign_in", "444444", "")
	accepted(t, err, "a sign-in code for nobody is answered as any other")
	out, _, err = appSignIn(code, "444444", "s-"+appRand(12))
	accepted(t, err, "and checked without a refusal")
	if out != "wrong" {
		t.Fatalf("a code for no application never signs in: %s", out)
	}

	half := applicant{email: a.email, phone: "+23489" + appRand(8), ip: a.ip}
	code, _ = half.issue("sign_in", "555555", "")
	if out, _, _ = appSignIn(code, "555555", "s-"+appRand(12)); out != "wrong" {
		t.Fatalf("the email with another phone reaches nothing: %s", out)
	}

	fixture(t, one(`SELECT application_end_session($1)`, appDigest(first)), "signing out")
	if sessionApp(first) != nil {
		t.Fatalf("an ended session holds nothing")
	}
	fixture(t, one(`UPDATE application_sessions SET expires_at = auth_now() - interval '1 second' WHERE token_digest = $1`, appDigest(s)), "twelve hours on")
	if sessionApp(s) != nil {
		t.Fatalf("an expired session holds nothing")
	}
}

func TestApply06_DetailsAreCheckedAsTheyAreSet(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	accepted(t, appUpdate(app, `{"plan":"own_bank","bankName":"Zenith Bank","accountNumber":"0123456789","accountName":"Unity Staff Coop"}`), "own bank, with its account")
	refused(t, appUpdate(app, `{"plan":"barter"}`), "an unknown plan", refusedAs("application_plan_known"))
	refused(t, appUpdate(app, `{"accountNumber":"12345"}`), "a five-digit account number", refusedAs("application_account_number"))
	refused(t, appUpdate(app, `{"withdrawalQuorum":1}`), "a withdrawal quorum of one", refusedAs("withdrawal_quorum_at_least_two"))
	refused(t, appUpdate(app, `{"writeOffQuorum":1}`), "a write-off quorum of one", refusedAs("write_off_quorum_at_least_two"))
	refused(t, appUpdate(app, `{"signaturesRequired":10}`), "ten signatures", refusedAs("signatures_required_at_least_two"))
	refused(t, appUpdate(app, `{"societyName":"  "}`), "a blank name", refusedAs("application_names"))
	var plan, acct string
	fixture(t, db.QueryRow(bg(), `SELECT plan, account_number FROM society_applications WHERE id = $1`, app).Scan(&plan, &acct), "the details")
	if plan != "own_bank" || acct != "0123456789" {
		t.Fatalf("what was accepted stays: %s %s", plan, acct)
	}
}

func TestApply07_PeopleAreCheckedEveryLineOrNone(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	accepted(t, appPeople(app, a.executives()), "the executives and a member")
	cases := []struct{ js, code, what string }{
		{`[{"fullName":"X","phone":"08012345678","memberNumber":"1"}]`, "member_phone_e164", "a phone not in +234 form"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1"},{"fullName":"Y","phone":"+2348012345679","memberNumber":"1"}]`, "application_member_number_once", "a member number twice"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1"},{"fullName":"Y","phone":"+2348012345678","memberNumber":"2"}]`, "application_phone_once", "a phone twice"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1","post":"chairman"},{"fullName":"Y","phone":"+2348012345679","memberNumber":"2","post":"chairman"}]`, "application_post_once", "two chairmen"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1","signatory":true}]`, "application_signatory_holds_post", "a signatory with no post"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1","post":"internal_auditor","signatory":true}]`, "application_signatory_holds_post", "the internal auditor signing"},
		{`[{"fullName":"X","phone":"+2348012345678","memberNumber":"1","email":"not-an-email"}]`, "member_email_shape", "a broken email"},
		{`[{"fullName":" ","phone":"+2348012345678","memberNumber":"1"}]`, "application_person_named", "a blank name"},
	}
	for _, c := range cases {
		refused(t, appPeople(app, c.js), c.what, refusedAs(c.code))
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM application_people WHERE application_id = $1`, app).Scan(&n), "the list")
	if n != 4 {
		t.Fatalf("a refused list leaves the last one whole: %d lines", n)
	}
}

func TestApply08_SubmitNamesWhatIsMissing(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	refused(t, appSubmit(app), "nothing filled in", refusedAs("application_details_complete"))
	fixture(t, appUpdate(app, `{"registrationNumber":"LAG/COOP/1234","stateDirectorate":"Lagos","plan":"own_bank"}`), "details, own bank")
	refused(t, appSubmit(app), "own bank without its account", refusedAs("application_own_bank_account"))
	fixture(t, appUpdate(app, `{"bankName":"Zenith Bank","accountNumber":"0123456789","accountName":"Unity Staff Coop"}`), "the account")
	fixture(t, appPeople(app, fmt.Sprintf(`[{"fullName":"Ada Obi","phone":%q,"memberNumber":"001","post":"chairman","signatory":true}]`, a.phone)), "a chairman alone")
	refused(t, appSubmit(app), "no secretary or treasurer", refusedAs("application_executives"))
	fixture(t, appPeople(app, a.executives()), "the executives")
	fixture(t, appDoc(app, "registration_certificate", 1000), "one document")
	refused(t, appSubmit(app), "two documents missing", refusedAs("application_documents_complete"))
	fixture(t, appDoc(app, "cac", 1000), "the CAC documents")
	fixture(t, appDoc(app, "bye_laws", 1000), "the bye-laws")
	accepted(t, appSubmit(app), "a complete application")
	if appState(t, app) != "submitted" {
		t.Fatalf("submitted")
	}
}

func TestApply09_ASubmittedApplicationIsNotChanged(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	a.complete(t, app)
	fixture(t, appSubmit(app), "submitted")
	refused(t, appUpdate(app, `{"plan":"own_bank"}`), "the details", refusedAs("application_not_editable"))
	refused(t, appPeople(app, a.executives()), "the people", refusedAs("application_not_editable"))
	refused(t, appDoc(app, "cac", 10), "a document", refusedAs("application_not_editable"))
	refused(t, appSubmit(app), "a second submission", refusedAs("application_not_editable"))
	fixture(t, one(`UPDATE society_applications SET state = 'sent_back' WHERE id = $1`, app), "Argon sends it back")
	accepted(t, appUpdate(app, `{"stateDirectorate":"Ogun"}`), "a sent-back application is changed again")
}

func TestApply10_ADocumentReplacesItsKindAndIsBounded(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	fixture(t, appDoc(app, "cac", 1000), "the CAC documents")
	accepted(t, one(`SELECT application_put_document($1, 'cac', 'cac-2.png', 'image/png', $2)`, app, make([]byte, 2000)), "again, as a photo")
	var n, size int
	var name string
	fixture(t, db.QueryRow(bg(), `SELECT count(*), max(octet_length(data)), max(file_name) FROM application_documents WHERE application_id = $1`, app).Scan(&n, &size, &name), "the documents")
	if n != 1 || size != 2000 || name != "cac-2.png" {
		t.Fatalf("the second replaces the first: %d rows, %d bytes, %s", n, size, name)
	}
	refused(t, appDoc(app, "bye_laws", 716801), "a document over 700 KB", refusedAs("application_document_size"))
	refused(t, one(`SELECT application_put_document($1, 'cac', 'x.exe', 'application/x-msdownload', '\x00'::bytea)`, app), "a program", refusedAs("application_document_type"))
}

// Each on an application otherwise complete, so the rule alone stands between it and submission.
func TestApply11_TheContactIsAnExecutiveAndTheSignatoriesReachTheQuorum(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	a.complete(t, app)
	other := newApplicant()
	fixture(t, appPeople(app, other.executives()), "executives, the contact not among them")
	refused(t, appSubmit(app), "the contact is not an executive", refusedAs("application_contact_is_executive"))
	fixture(t, appPeople(app, a.executives()), "the contact among three signatories")
	fixture(t, appUpdate(app, `{"withdrawalQuorum":3}`), "a quorum of three")
	refused(t, appSubmit(app), "three signatories at a quorum of three", refusedAs("application_signatories_reach_quorum"))
	fixture(t, appUpdate(app, `{"withdrawalQuorum":2}`), "a quorum of two")
	accepted(t, appSubmit(app), "three signatories at a quorum of two")
}

func TestApply_Control_ACompleteApplicationIsSubmitted(t *testing.T) {
	a := newApplicant()
	app, _ := a.opened(t)
	a.complete(t, app)
	accepted(t, appSubmit(app), "a complete application is submitted")
}
