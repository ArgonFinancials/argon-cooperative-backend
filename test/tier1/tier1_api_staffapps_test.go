//go:build tier1

// Staff review a society's application over HTTP (0079): every read recorded,
// members kept out, a sent-back application's contact told why, an approval
// behind the backup gate that founds the society and issues everyone's login.
package tier1

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"
)

func approveBody(t *testing.T, w *sapi, as string) map[string]any {
	t.Helper()
	return map[string]any{"code": "AP" + appRand(8), "requestDays": 7, "guardThresholdKobo": "10000000",
		"reason": "the documents match the people named", "pinProofId": stepUp(t, as, "society_founding")}
}

func TestApiReview01_AnApprovalFoundsTheSocietyAndIssuesEveryLogin(t *testing.T) {
	w := newStaffAPI(t)
	gateOpen(t)
	_, app := submittedApplication(t, "wallet")
	r := w.call(t, http.MethodPost, w.sa1, "/staff/applications/"+app+"/approval", approveBody(t, w, w.sa1))
	var x struct{ SocietyId, OnboardingId string }
	fixture(t, jsonInto(r, &x), "the approval")
	if r.status != http.StatusCreated || x.SocietyId == "" {
		t.Fatalf("NOT APPROVED — a super admin, the gate open: %d %s; want 201", r.status, r.body)
	}
	var state, soc string
	fixture(t, db.QueryRow(bg(), `SELECT state, coalesce(society_id::text, '') FROM society_applications WHERE id = $1`, app).Scan(&state, &soc), "the application")
	if state != "approved" || soc != x.SocietyId {
		t.Fatalf("WRONG ANSWER — the application is approved and names the society the answer names: %s %s %s", state, soc, x.SocietyId)
	}
	var members, codes int
	fixture(t, db.QueryRow(bg(), `SELECT count(DISTINCT m.id), count(c.id) FROM members m LEFT JOIN enrolment_codes c ON c.member_id = m.id
		WHERE m.society_id = $1`, soc).Scan(&members, &codes), "the logins")
	if members != 4 || codes != 4 {
		t.Fatalf("LOGINS NOT ISSUED — everyone on the list is a member with a login on its way: %d members, %d codes", members, codes)
	}
}

func TestApiReview02_NoApprovalPastTheBackupGate(t *testing.T) {
	w := newStaffAPI(t)
	_, app := submittedApplication(t, "wallet")
	writeGate(t, "s3://argon-backups/prod", -1, time.Hour)
	r := w.call(t, http.MethodPost, w.sa1, "/staff/applications/"+app+"/approval", approveBody(t, w, w.sa1))
	if r.status != http.StatusServiceUnavailable || codeOf(r) != "backup_gate_closed" {
		t.Fatalf("APPROVED PAST THE GATE — no passing drill: %d %s; want 503 backup_gate_closed", r.status, r.body)
	}
	if appState(t, app) != "submitted" {
		t.Fatalf("refused at the gate, the application is as it was: %s", appState(t, app))
	}
}

func TestApiReview03_EveryReadIsRecordedFirst(t *testing.T) {
	w := newStaffAPI(t)
	_, app := submittedApplication(t, "wallet")
	for _, p := range []string{"/staff/applications?state=submitted", "/staff/applications/" + app, "/staff/applications/" + app + "/documents/cac"} {
		if r := w.call(t, http.MethodGet, w.staffer, p, nil); r.status != http.StatusOK {
			t.Fatalf("WRONG ANSWER — staff read %s: %d %s", p, r.status, r.body)
		}
	}
	var all, this int
	fixture(t, db.QueryRow(bg(), `SELECT count(*), count(*) FILTER (WHERE application_id = $2) FROM application_reads WHERE staff_user = $1`, w.staffer, app).Scan(&all, &this), "the reads")
	if all != 3 || this != 2 {
		t.Fatalf("READS NOT RECORDED — three reads, two of this application: %d %d", all, this)
	}
}

func TestApiReview04_ADocumentComesWhole(t *testing.T) {
	w := newStaffAPI(t)
	_, app := submittedApplication(t, "wallet")
	var want []byte
	fixture(t, db.QueryRow(bg(), `SELECT data FROM application_documents WHERE application_id = $1 AND kind = 'bye_laws'`, app).Scan(&want), "the document")
	r := w.call(t, http.MethodGet, w.staffer, "/staff/applications/"+app+"/documents/bye_laws", nil)
	var d struct{ DataBase64, ContentType string }
	fixture(t, jsonInto(r, &d), "the document")
	got, _ := base64.StdEncoding.DecodeString(d.DataBase64)
	if r.status != http.StatusOK || string(got) != string(want) || len(want) != 1000 {
		t.Fatalf("WRONG ANSWER — the bye-laws as uploaded: %d, %d bytes of %d", r.status, len(got), len(want))
	}
}

func TestApiReview05_AMemberReadsNoApplication(t *testing.T) {
	w := newStaffAPI(t)
	_, app := submittedApplication(t, "wallet")
	for _, p := range []string{"/staff/applications", "/staff/applications/" + app} {
		if r := w.call(t, http.MethodGet, w.officer, p, nil); r.status != http.StatusNotFound || strings.Contains(string(r.body), app) {
			t.Fatalf("A MEMBER READ AN APPLICATION — %s: %d %s; want 404", p, r.status, r.body)
		}
	}
}

func TestApiReview06_ASentBackApplicationsContactIsToldWhy(t *testing.T) {
	w := newStaffAPI(t)
	a, app := submittedApplication(t, "wallet")
	why := "the CAC document is not readable, upload it again " + appRand(6)
	r := w.call(t, http.MethodPost, w.staffer, "/staff/applications/"+app+"/send-back", map[string]any{"reason": why})
	if r.status != http.StatusOK || appState(t, app) != "sent_back" {
		t.Fatalf("NOT SENT BACK — staff, a reason: %d %s", r.status, r.body)
	}
	told := false
	for _, m := range testMail.to(a.email) {
		told = told || strings.Contains(m.Text, why)
	}
	if !told {
		t.Fatalf("THE CONTACT WAS NOT TOLD — no email to the application's contact gives the reason")
	}
}

func TestApiReview07_RefusalsAreNamed(t *testing.T) {
	w := newStaffAPI(t)
	a := newApplicant()
	app, _ := a.opened(t)
	r := w.call(t, http.MethodPost, w.staffer, "/staff/applications/"+app+"/send-back", map[string]any{"reason": "nothing to send back yet, it is a draft"})
	if r.status != http.StatusUnprocessableEntity || codeOf(r) != "application_not_submitted" {
		t.Fatalf("WRONG ANSWER — a draft sent back: %d %s; want 422 application_not_submitted", r.status, r.body)
	}
}
