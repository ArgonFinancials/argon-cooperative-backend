//go:build tier1

// 0079 — ARGON STAFF REVIEW A SOCIETY'S APPLICATION. Staff read it, every read
// recorded, and send it back saying what to fix; a super admin approves it on
// their own PIN, and in that one transaction the society is founded from it,
// put on its plan, and everyone on its list onboarded through 0053, the
// executives in their posts. The onboarding rests on the approval's proof,
// in its transaction, and nowhere else.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func submittedApplication(t *testing.T, plan string) (applicant, string) {
	t.Helper()
	a := newApplicant()
	app, _ := a.opened(t)
	a.complete(t, app)
	if plan == "own_bank" {
		fixture(t, appUpdate(app, `{"plan":"own_bank","bankName":"Zenith Bank","accountNumber":"0123456789","accountName":"Unity Staff Coop"}`), "own bank")
	}
	fixture(t, appSubmit(app), "submitted")
	return a, app
}

func approveApp(staff, proof, app string) (string, error) {
	var onb string
	err := db.QueryRow(bg(), `SELECT application_approve($1, $2, $3, $4, 7, 10000000, 'the documents match the people named')::text`,
		staff, proof, app, "AP"+appRand(8)).Scan(&onb)
	return onb, err
}

func sendBack(staff, app, reason string) error {
	return one(`SELECT application_send_back($1, $2, $3)`, staff, app, reason)
}

func TestReview01_ASuperAdminApprovesAndTheSocietyIsFoundedWithItsPeople(t *testing.T) {
	a, app := submittedApplication(t, "wallet")
	sa := newStaff(t, true)
	onb, err := approveApp(sa, staffProof(t, sa, "society_founding"), app)
	accepted(t, err, "a super admin approves a submitted application")
	var state, soc string
	fixture(t, db.QueryRow(bg(), `SELECT state, society_id::text FROM society_applications WHERE id = $1`, app).Scan(&state, &soc), "the application")
	if state != "approved" {
		t.Fatalf("approved: %s", state)
	}
	var name, reg string
	var wq int
	fixture(t, db.QueryRow(bg(), `SELECT registered_name, registration_number, withdrawal_signatures_required FROM societies WHERE id = $1`, soc).Scan(&name, &reg, &wq), "the society")
	if name != "Unity Staff Cooperative" || reg != "LAG/COOP/1234" || wq != 2 {
		t.Fatalf("the society is the application's: %s %s %d", name, reg, wq)
	}
	var people, onboarded, signing int
	fixture(t, db.QueryRow(bg(), `SELECT count(*), count(*) FILTER (WHERE onboarded_by = $2),
		(SELECT count(*) FROM appointments ap WHERE ap.society_id = $1 AND ap.is_signatory AND ap.post IN ('chairman','secretary','treasurer'))
		FROM members WHERE society_id = $1 AND status = 'active'`, soc, onb).Scan(&people, &onboarded, &signing), "the people")
	if people != 4 || onboarded != 4 || signing != 3 {
		t.Fatalf("everyone on the list, onboarded by the approval, the three executives signing: %d %d %d", people, onboarded, signing)
	}
	var chair bool
	fixture(t, db.QueryRow(bg(), `SELECT EXISTS (SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
		WHERE ap.society_id = $1 AND ap.post = 'chairman' AND m.phone = $2)`, soc, a.phone).Scan(&chair), "the chairman")
	if !chair {
		t.Fatalf("the contact person is the chairman they named themselves")
	}
}

func TestReview02_OnlyASuperAdminApproves(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	st := newStaff(t, false)
	_, err := approveApp(st, staffProof(t, st, "society_founding"), app)
	refused(t, err, "staff who are not super admins", refusedAs("staff_founds_super_admin"))
}

func TestReview03_OnlyASubmittedApplicationIsApprovedOnce(t *testing.T) {
	a := newApplicant()
	draft, _ := a.opened(t)
	sa := newStaff(t, true)
	_, err := approveApp(sa, staffProof(t, sa, "society_founding"), draft)
	refused(t, err, "a draft", refusedAs("application_not_submitted"))
	_, app := submittedApplication(t, "wallet")
	_, err = approveApp(sa, staffProof(t, sa, "society_founding"), app)
	fixture(t, err, "approved once")
	_, err = approveApp(sa, staffProof(t, sa, "society_founding"), app)
	refused(t, err, "approved twice", refusedAs("application_not_submitted"))
}

func TestReview04_TheApprovalSpendsTheSuperAdminsOwnPIN(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	sa, other := newStaff(t, true), newStaff(t, true)
	_, err := approveApp(sa, staffProof(t, sa, "founding_officer"), app)
	refused(t, err, "a PIN entered for another act", refusedAs("act_needs_pin_proof"))
	_, err = approveApp(sa, staffProof(t, other, "society_founding"), app)
	refused(t, err, "another super admin's PIN", refusedAs("act_needs_pin_proof"))
	proof := staffProof(t, sa, "society_founding")
	_, err = approveApp(sa, proof, app)
	accepted(t, err, "their own PIN, for founding")
	var spent bool
	fixture(t, db.QueryRow(bg(), `SELECT consumed_at IS NOT NULL FROM auth_proofs WHERE id = $1`, proof).Scan(&spent), "the proof")
	if !spent {
		t.Fatalf("the proof is spent by the approval")
	}
}

func TestReview05_AnOwnBankApplicationIsFoundedOnItsOwnBank(t *testing.T) {
	_, app := submittedApplication(t, "own_bank")
	sa := newStaff(t, true)
	_, err := approveApp(sa, staffProof(t, sa, "society_founding"), app)
	accepted(t, err, "approved")
	var plan, acct string
	fixture(t, db.QueryRow(bg(), `SELECT s.plan, coalesce(s.own_bank_account_number, '') FROM societies s
		JOIN society_applications a ON a.society_id = s.id WHERE a.id = $1`, app).Scan(&plan, &acct), "the plan")
	if plan != "own_bank" || acct != "0123456789" {
		t.Fatalf("the society is on its own bank, its account the application's: %s %s", plan, acct)
	}
}

func TestReview06_AnOnboardingRestsOnItsApprovalInItsTransaction(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	sa := newStaff(t, true)
	_, err := approveApp(sa, staffProof(t, sa, "society_founding"), app)
	fixture(t, err, "approved")
	var soc string
	fixture(t, db.QueryRow(bg(), `SELECT society_id::text FROM society_applications WHERE id = $1`, app).Scan(&soc), "the society")
	err = one(`INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason, application_id) VALUES ($1, $2, $3, 'another onboarding on the approval', $4)`,
		soc, sa, staffProof(t, sa, "society_founding"), app)
	refused(t, err, "an onboarding naming the approval, after it", refusedAs("onboarding_by_approval_now"))
	err = one(`INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason) VALUES ($1, $2, $3, 'an ordinary onboarding of new members')`,
		soc, sa, staffProof(t, sa, "society_founding"))
	refused(t, err, "an ordinary onboarding still spends a PIN entered for it", refusedAs("act_needs_pin_proof"))
	err = one(`INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason) VALUES ($1, $2, $3, 'an ordinary onboarding of new members')`,
		soc, sa, staffProof(t, sa, "founding_officer"))
	accepted(t, err, "an ordinary onboarding on its own PIN")

	// In the approval's own transaction, by anyone but its super admin.
	_, app2 := submittedApplication(t, "wallet")
	other := newStaff(t, true)
	p1, p2 := staffProof(t, sa, "society_founding"), staffProof(t, other, "society_founding")
	err = tx(func(x pgx.Tx) error {
		if _, err := x.Exec(bg(), `SELECT application_approve($1, $2, $3, $4, 7, 10000000, 'the documents match the people named')`, sa, p1, app2, "AP"+appRand(8)); err != nil {
			return err
		}
		_, err := x.Exec(bg(), `INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason, application_id)
			SELECT society_id, $2, $3, 'a second onboarding by another super admin', id FROM society_applications WHERE id = $1`, app2, other, p2)
		return err
	})
	refused(t, err, "another super admin's onboarding on the approval", refusedAs("onboarding_by_approval_now"))
}

func TestReview07_SentBackSayingWhatToFixAndOpenAgain(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	st := newStaff(t, false)
	refused(t, sendBack(st, app, "fix it"), "a reason too short to act on", refusedAs("application_sent_back_says_why"))
	refused(t, sendBack(notStaffUser(t), app, "the CAC documents are unreadable"), "someone not on Argon's staff", refusedAs("application_reviewed_by_staff"))
	accepted(t, sendBack(st, app, "the CAC documents are unreadable: upload a clearer copy"), "sent back by any staff member")
	var state, why string
	fixture(t, db.QueryRow(bg(), `SELECT state, sent_back_reason FROM society_applications WHERE id = $1`, app).Scan(&state, &why), "the application")
	if state != "sent_back" || why != "the CAC documents are unreadable: upload a clearer copy" {
		t.Fatalf("sent back, saying why: %s %q", state, why)
	}
	accepted(t, appDoc(app, "cac", 1500), "a clearer copy")
	accepted(t, appSubmit(app), "submitted again")
	refused(t, sendBack(st, newDraft(t), "the CAC documents are unreadable"), "a draft is not sent back", refusedAs("application_not_submitted"))
}

func notStaffUser(t *testing.T) string {
	t.Helper()
	var u string
	fixture(t, db.QueryRow(bg(), `INSERT INTO users (full_name) VALUES ('Not staff') RETURNING id::text`).Scan(&u), "a user")
	return u
}

func newDraft(t *testing.T) string { app, _ := newApplicant().opened(t); return app }

func TestReview08_EveryStaffReadIsRecorded(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	st := newStaff(t, false)
	var ok bool
	fixture(t, db.QueryRow(bg(), `SELECT application_read_by($1, $2, 'GET /staff/applications/{id}')`, st, app).Scan(&ok), "a staff read")
	if !ok {
		t.Fatalf("a current staff member reads")
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM application_reads WHERE application_id = $1 AND staff_user = $2`, app, st).Scan(&n), "the record")
	if n != 1 {
		t.Fatalf("the read is recorded: %d", n)
	}
	var user string
	fixture(t, db.QueryRow(bg(), `INSERT INTO users (full_name) VALUES ('Not staff') RETURNING id::text`).Scan(&user), "a user")
	err := db.QueryRow(bg(), `SELECT application_read_by($1, $2, 'GET')`, user, app).Scan(&ok)
	if err != nil || ok {
		t.Fatalf("someone not on Argon's staff reads nothing")
	}
}

func TestReview_Control_ASuperAdminApproves(t *testing.T) {
	_, app := submittedApplication(t, "wallet")
	sa := newStaff(t, true)
	_, err := approveApp(sa, staffProof(t, sa, "society_founding"), app)
	accepted(t, err, "approved")
}
