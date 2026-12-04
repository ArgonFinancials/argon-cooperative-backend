//go:build tier1

// API TESTS — STAFF ONBOARD A SOCIETY FROM ITS SHEET (0053, the user,
// 2026-12-04). Against the real server, and (suite staff_api, --svc) against
// the reference in apifake_onboarding_test.go broken one named way per run.
//
//   - each person is sent their own Argon ID and a one-time code: by email
//     when the sheet gave one, else by SMS; the code is the one the database
//     holds the digest of; staff never see a code;
//   - the chairman and secretary are told who was sent details, masked, and
//     never a code;
//   - one refused row adds nobody, and is said with its line;
//   - a sheet needing a sender the server lacks adds nobody;
//   - only staff who may read the society read what came of it;
//   - a resend goes to the address on record, the code never answered.
package tier1

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/argon/backend/internal/email"
)

type sheetPerson = map[string]any

func onboardBody(t *testing.T, proof string, people ...sheetPerson) map[string]any {
	return map[string]any{"people": people, "resolutionRef": "Founding resolution 1", "resolutionDate": "2026-11-01",
		"reason": "the society's sheet, loaded at its request", "pinProofId": proof}
}

type onboardingOut struct {
	OnboardingId string
	People       []struct{ Line int; MemberId, ArgonId, FullName, Delivery, SentTo, Status string }
	OfficersTold []struct{ Name, SentTo, Status string }
}

// settled: the onboarding read back once every send has an answer and the
// chairman and secretary have both been told (the server sends after it
// answers). Every caller's society has both.
func (w *sapi) settled(t *testing.T, society, id string) onboardingOut {
	t.Helper()
	var o onboardingOut
	for end := time.Now().Add(15 * time.Second); ; {
		r := w.call(t, http.MethodGet, w.sa1, "/staff/societies/"+society+"/onboardings/"+id, nil)
		o = onboardingOut{}
		fixture(t, jsonInto(r, &o), "the onboarding read back")
		// Both officers: the server records each notice as it sends it, so a
		// read between the two saw one (CI, 98b23ec: "1 officers told").
		busy := len(o.OfficersTold) < 2
		for _, p := range o.People {
			busy = busy || p.Status == "sending"
		}
		if !busy || time.Now().After(end) {
			return o
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func uniqueMail(who string) string { return fmt.Sprintf("%s%d@example.com", who, seq.Add(1)) }

// codeHeld: the digest of the member's latest code, as the database holds it.
func codeHeld(t *testing.T, member string) string {
	t.Helper()
	var d string
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(code_digest, '') FROM enrolment_codes WHERE member_id = $1 ORDER BY issued_at DESC LIMIT 1`, member).Scan(&d), "the code held")
	return d
}

// aFoundedSheet: a society founded through the API, and its sheet onboarded:
// a chairman and a secretary with emails, a member with only a phone.
func (w *sapi) aFoundedSheet(t *testing.T) (society string, r resp, chair, sec, phone string) {
	t.Helper()
	society = w.founded(t)
	chair, sec, phone = uniqueMail("chair"), uniqueMail("sec"), newPhone()
	r = w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+society+"/onboardings", onboardBody(t, stepUp(t, w.sa1, "founding_officer"),
		sheetPerson{"fullName": "Tunde Chair", "phone": newPhone(), "email": chair, "post": "chairman", "signatory": true},
		sheetPerson{"fullName": "Ngozi Sec", "phone": newPhone(), "email": sec, "post": "secretary", "signatory": true},
		sheetPerson{"fullName": "Bola Member", "phone": "0" + phone[4:]}))
	return
}

func TestApiStaffOnboard01_EachIsSentTheirOwnIdAndCodeStaffSeeNone(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society, r, chair, _, phone := w.aFoundedSheet(t)
	var o onboardingOut
	fixture(t, jsonInto(r, &o), "the onboarding")
	if r.status != http.StatusAccepted || len(o.People) != 3 {
		t.Fatalf("NOT ADDED — %d %s; want 202 and three people", r.status, r.body)
	}
	if codeShape.Match(r.body) {
		t.Fatalf("CODE SHOWN — the answer to staff carries a code: %s", r.body)
	}
	if o.People[0].Delivery != "email" || o.People[2].Delivery != "sms" || !strings.HasSuffix(o.People[0].ArgonId, "-0001") {
		t.Fatalf("WRONG WAY — %s; want the chairman by email as -0001, the member with no email by SMS", r.body)
	}
	got := w.settled(t, society, o.OnboardingId)
	var mails []email.Message // the chairman's own details; the officers' notice comes too, with no code
	for _, m := range testMail.to(chair) {
		if codeShape.MatchString(m.Text) {
			mails = append(mails, m)
		}
	}
	if len(mails) != 1 {
		t.Fatalf("NOT EMAILED — %d messages with a code to the chairman's email; want 1", len(mails))
	}
	code := codeShape.FindString(mails[0].Text)
	if !strings.Contains(mails[0].Text, o.People[0].ArgonId) || code == "" || wholeDigest(code) != codeHeld(t, o.People[0].MemberId) {
		t.Fatalf("WRONG DETAILS — the chairman's email does not carry their Argon ID %s and the code the database holds: %q", o.People[0].ArgonId, mails[0].Text)
	}
	texts := testNoticeSMS.to(phone)
	if len(texts) != 1 {
		t.Fatalf("NOT TEXTED — %d texts to the member's phone %s; want 1", len(texts), phone)
	}
	code = codeShape.FindString(texts[0])
	if !strings.Contains(texts[0], o.People[2].ArgonId) || code == "" || wholeDigest(code) != codeHeld(t, o.People[2].MemberId) {
		t.Fatalf("WRONG DETAILS — the member's text does not carry their Argon ID %s and the code the database holds: %q", o.People[2].ArgonId, texts[0])
	}
	if len(got.People) != 3 {
		t.Fatalf("UNREAD — the onboarding read back has %d people; want 3", len(got.People))
	}
	for _, p := range got.People {
		if p.Status != "sent" {
			t.Fatalf("UNRECORDED — line %d reads %q after its send; want sent", p.Line, p.Status)
		}
	}
}

func TestApiStaffOnboard02_TheChairmanAndSecretaryAreToldMaskedNeverACode(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society, r, _, sec, phone := w.aFoundedSheet(t)
	var o onboardingOut
	fixture(t, jsonInto(r, &o), "the onboarding")
	if r.status != http.StatusAccepted {
		t.Fatalf("FIXTURE: the sheet: %d %s", r.status, r.body)
	}
	got := w.settled(t, society, o.OnboardingId)
	if len(got.OfficersTold) != 2 {
		t.Fatalf("UNTOLD — %d officers told; want the chairman and the secretary", len(got.OfficersTold))
	}
	mails := testMail.to(sec)
	var told string
	for _, m := range mails {
		if strings.Contains(m.Text, o.People[2].ArgonId) { // the notice; the secretary's own details name only theirs
			told += m.Text
		}
	}
	if !strings.Contains(told, o.People[2].ArgonId) || !strings.Contains(told, phone[len(phone)-4:]) {
		t.Fatalf("UNTOLD — the secretary's notice does not list the member %s and where (…%s): %q", o.People[2].ArgonId, phone[len(phone)-4:], told)
	}
	if codeShape.MatchString(told) || strings.Contains(told, phone[:len(phone)-4]) {
		t.Fatalf("CODE OR ADDRESS SHOWN — the secretary's notice carries a code or a whole number: %q", told)
	}
}

func TestApiStaffOnboard03_ARefusedRowAddsNobodyAndIsSaidWithItsLine(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society := w.founded(t)
	mail := uniqueMail("first")
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+society+"/onboardings", onboardBody(t, stepUp(t, w.sa1, "founding_officer"),
		sheetPerson{"fullName": "Fine First", "phone": newPhone(), "email": mail},
		sheetPerson{"fullName": "Bad Phone", "phone": "12345"}))
	if r.status != http.StatusUnprocessableEntity || !strings.Contains(string(r.body), "line 2") {
		t.Fatalf("NOT SAID — %d %s; want 422 naming line 2", r.status, r.body)
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM members WHERE society_id = $1 AND full_name = 'Fine First'`, society).Scan(&n), "the members")
	if n != 0 || len(testMail.to(mail)) != 0 {
		t.Fatalf("PARTLY ADDED — line 1 was added (%d) or sent details (%d) though line 2 was refused", n, len(testMail.to(mail)))
	}
}

func TestApiStaffOnboard04_ASheetNeedingAMissingSenderAddsNobody(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society := w.founded(t)
	w.srv = apiServerNoEmail(t)
	r := w.call(t, http.MethodPost, w.sa1, "/staff/societies/"+society+"/onboardings", onboardBody(t, stepUp(t, w.sa1, "founding_officer"),
		sheetPerson{"fullName": "Has Mail", "phone": newPhone(), "email": uniqueMail("nomail")}))
	if r.status != http.StatusServiceUnavailable || codeOf(r) != "email_unavailable" {
		t.Fatalf("NOT REFUSED — %d %s; want 503 email_unavailable", r.status, r.body)
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM members WHERE society_id = $1 AND full_name = 'Has Mail'`, society).Scan(&n), "the members")
	if n != 0 {
		t.Fatalf("ADDED UNSENT — the person was added with no way to send their details")
	}
}

func TestApiStaffOnboard05_OnlyStaffWhoMayActOrReadDo(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society, r, _, _, _ := w.aFoundedSheet(t)
	var o onboardingOut
	fixture(t, jsonInto(r, &o), "the onboarding")
	if r.status != http.StatusAccepted {
		t.Fatalf("FIXTURE: the sheet: %d %s", r.status, r.body)
	}
	r = w.call(t, http.MethodPost, w.staffer, "/staff/societies/"+society+"/onboardings", onboardBody(t, stepUp(t, w.staffer, "founding_officer"),
		sheetPerson{"fullName": "Not Theirs", "phone": newPhone()}))
	if r.status != http.StatusNotFound {
		t.Fatalf("ACTED — staff not assigned the society loaded a sheet: %d %s", r.status, r.body)
	}
	r = w.call(t, http.MethodGet, w.staffer, "/staff/societies/"+society+"/onboardings/"+o.OnboardingId, nil)
	if r.status != http.StatusNotFound {
		t.Fatalf("READ — staff not assigned the society read its onboarding: %d %s", r.status, r.body)
	}
	r = w.call(t, http.MethodGet, w.sa2, "/staff/societies/"+society+"/onboardings/"+o.OnboardingId, nil)
	if r.status != http.StatusOK {
		t.Fatalf("FIXTURE: a super admin reading the onboarding: %d %s", r.status, r.body)
	}
}

func TestApiStaffOnboard06_AResendGoesToTheAddressOnRecordNeverAnswered(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	society, r, _, _, phone := w.aFoundedSheet(t)
	var o onboardingOut
	fixture(t, jsonInto(r, &o), "the onboarding")
	if r.status != http.StatusAccepted {
		t.Fatalf("FIXTURE: the sheet: %d %s", r.status, r.body)
	}
	w.settled(t, society, o.OnboardingId)
	r = w.call(t, http.MethodPost, w.sa1, "/staff/members/"+o.People[2].MemberId+"/login-details", map[string]any{"reason": "the member says the text never came"})
	if r.status != http.StatusCreated || gjson(r, "status") != "sent" {
		t.Fatalf("NOT RESENT — %d %s; want 201, sent", r.status, r.body)
	}
	if codeShape.Match(r.body) {
		t.Fatalf("CODE SHOWN — the resend's answer carries a code: %s", r.body)
	}
	texts := testNoticeSMS.to(phone)
	if len(texts) != 2 {
		t.Fatalf("NOT TEXTED — %d texts to the phone on record; want 2", len(texts))
	}
	if c := codeShape.FindString(texts[1]); c == "" || wholeDigest(c) != codeHeld(t, o.People[2].MemberId) {
		t.Fatalf("WRONG CODE — the resent text does not carry the code now held: %q", texts[1])
	}
	r = w.call(t, http.MethodPost, w.sa1, "/staff/members/"+w.member+"/login-details", map[string]any{"reason": "a member staff never onboarded"})
	if r.status != http.StatusUnprocessableEntity && r.status != http.StatusNotFound {
		t.Fatalf("SENT — a code to someone staff never onboarded: %d %s", r.status, r.body)
	}
}
