//go:build tier1

// ACCEPTANCE TESTS — 0051, THE OPERATOR'S ACTS IN THE APP, FOR STAFF (stage 5,
// piece C2; the reviewer, 2026-11-28 and 2026-12-02):
//
//   - founding a new society is a super admin's, on their own PIN for it;
//   - the founding officers and the settings: staff who may read the society
//     (assigned, or a super admin), on their own PIN for that act;
//   - each act is the operator's own function, the staff member named as the
//     operator, and is recorded in staff_acts, kept, which officers read;
//   - a founding officer's code goes by SMS to their own phone, from the
//     operator's branch only, for the email window; never an officer's act.
package tier1

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const inAppWhy = "the founding resolution of the society, minuted"

// foundAs: a new society, founded in the app by a super admin.
func foundAs(staff, proof string) (string, error) {
	var id string
	err := db.QueryRow(bg(), `SELECT staff_found_society($1, $2, $3, 'In-App Cooperative', 'REG-APP', 'Lagos', 2, 3, 2, 7, 10000000,
		'Founding resolution 1', DATE '2026-11-01', $4)::text`, staff, proof, fmt.Sprintf("APP%d", seq.Add(1)), inAppWhy).Scan(&id)
	return id, err
}

func appointAs(staff, proof, society string) (string, error) {
	var id string
	err := db.QueryRow(bg(), `SELECT staff_appoint_founding_officer($1, $2, $3, 'Ngozi Eze', $4, $5, DATE '2026-11-01',
		'secretary', true, 'Founding resolution 1', DATE '2026-11-01', $6)::text`,
		staff, proof, society, fmt.Sprintf("+23480%08d", seq.Add(1)), fmt.Sprintf("FO-%d", seq.Add(1)), inAppWhy).Scan(&id)
	return id, err
}

func TestInAppActs01_FoundingIsASuperAdminsOnTheirOwnPIN(t *testing.T) {
	sa, staff := newStaff(t, true), newStaff(t, false)
	_, err := foundAs(staff, staffProof(t, staff, "society_founding"))
	refused(t, err, "founding by staff who are not super admins", refusedAs("staff_founds_super_admin"))
	_, err = foundAs(sa, staffProof(t, sa, "society_setting"))
	refused(t, err, "founding on a PIN entered for another act", refusedAs("act_needs_pin_proof"))
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	accepted(t, err, "a super admin founding a society")
	var op string
	var acts int
	fixture(t, db.QueryRow(bg(), `SELECT (SELECT operator_name FROM society_settings_log WHERE society_id = $1 LIMIT 1),
		(SELECT count(*) FROM staff_acts WHERE society_id = $1 AND staff_user = $2 AND act = 'founding')`, soc, sa).Scan(&op, &acts), "the founding's record")
	if !strings.HasSuffix(op, "(Argon staff)") || acts != 1 {
		t.Fatalf("UNATTRIBUTED — the founding is recorded by %q, with %d staff acts; want the super admin named as Argon staff, and one act", op, acts)
	}
}

func TestInAppActs02_StaffActOnlyOnTheirSociety(t *testing.T) {
	sa, staff := newStaff(t, true), newStaff(t, false)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	_, err = appointAs(staff, staffProof(t, staff, "founding_officer"), soc)
	refused(t, err, "a founding officer appointed by staff not assigned the society", refusedAs("staff_acts_assigned"))
	other := newStaff(t, true)
	fixture(t, assignStaff(t, other, staff, soc, staffProof(t, other, "staff_assignment")), "the assignment")
	m, err := appointAs(staff, staffProof(t, staff, "founding_officer"), soc)
	accepted(t, err, "a founding officer appointed by assigned staff")
	var acts int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM staff_acts WHERE society_id = $1 AND staff_user = $2 AND act = 'founding_officer'`, soc, staff).Scan(&acts), "the act")
	if m == "" || acts != 1 {
		t.Fatalf("UNRECORDED — %d acts for the appointment", acts)
	}
}

func TestInAppActs03_AFoundingOfficersCodeGoesByTextToTheirPhone(t *testing.T) {
	sa := newStaff(t, true)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	m, err := appointAs(sa, staffProof(t, sa, "founding_officer"), soc)
	fixture(t, err, "a founding officer")
	var code string
	err = db.QueryRow(bg(), `SELECT staff_issue_founding_code($1, $2, $3, $4, $5)::text`, sa, staffProof(t, sa, "founding_officer"), m, digest64(), inAppWhy).Scan(&code)
	accepted(t, err, "the founding officer's code, issued in the app")
	var to, phone, delivery, by string
	var secs float64
	fixture(t, db.QueryRow(bg(), `SELECT c.sent_to, m.phone, c.delivery, c.issued_by_operator, extract(epoch FROM c.expires_at - c.issued_at)
		FROM enrolment_codes c JOIN members m ON m.id = c.member_id WHERE c.id = $1`, code).Scan(&to, &phone, &delivery, &by, &secs), "the code")
	if delivery != "sms" || to != phone || time.Duration(secs)*time.Second != 72*time.Hour || !strings.HasSuffix(by, "(Argon staff)") {
		t.Fatalf("WRONG CODE — by %s to %q (their phone %q), for %v, issued by %q; want SMS to their own phone, 72 hours, by the staff member", delivery, to, phone, time.Duration(secs)*time.Second, by)
	}
}

func TestInAppActs04_NoOfficersActSendsACodeByText(t *testing.T) {
	w := newEnrolWorld(t)
	_, d := slip()
	// A real officer's act for this member, in its transaction: only the SMS
	// rule stands in the way.
	_, err := issueBy(t, issueSpec{actor: w.officer, actMember: w.personMem, user: w.person, member: w.personMem, digest: d,
		extraCol: ", delivery", extra: ", 'sms'"})
	if noSlips(t) { // 0054 (2026-12-04): officers send codes by SMS now
		accepted(t, err, "an officer's act sending a code by SMS, as 0054 has it")
		return
	}
	refused(t, err, "an officer's act sending a code by SMS", refusedAs("enrolment_sms_by_operator"))
}

func TestInAppActs05_SettingsOnTheSocietysResolution(t *testing.T) {
	sa := newStaff(t, true)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	accepted(t, one(`SELECT staff_set_society_setting($1, $2, $3, 'withdrawal_quorum', 3, 'Resolution 4', DATE '2026-11-20', $4)`,
		sa, staffProof(t, sa, "society_setting"), soc, inAppWhy), "a quorum set in the app")
	var q int
	fixture(t, db.QueryRow(bg(), `SELECT withdrawal_signatures_required FROM societies WHERE id = $1`, soc).Scan(&q), "the quorum")
	if q != 3 {
		t.Fatalf("NOT SET — the withdrawal quorum is %d; want 3", q)
	}
	refused(t, one(`SELECT staff_set_society_setting($1, $2, $3, 'everything', 1, 'Resolution 4', DATE '2026-11-20', $4)`,
		sa, staffProof(t, sa, "society_setting"), soc, inAppWhy), "a setting that does not exist", refusedAs("staff_setting_known"))
}

func TestInAppActs06_WhatStaffDidIsKeptAndOfficersSeeIt(t *testing.T) {
	sa := newStaff(t, true)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	refused(t, one(`UPDATE staff_acts SET reason = 'rewritten afterwards' WHERE society_id = $1`, soc), "a staff act rewritten", refusedAs("staff_act_kept"))
	refused(t, one(`DELETE FROM staff_acts WHERE society_id = $1`, soc), "a staff act removed", refusedAs("staff_act_kept"))
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM society_staff_acts WHERE society_id = $1 AND staff_user = $2`, soc, sa).Scan(&n), "what officers see")
	if n != 1 {
		t.Fatalf("UNSEEN — the officers see %d staff acts; want the founding", n)
	}
}

// What must not change: the operator's slip, outside the app, still lasts
// thirty days, and is still the operator's.
func TestInAppActs_Control_TheOperatorsSlipStillLastsThirtyDays(t *testing.T) {
	sa := newStaff(t, true)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	m, err := appointAs(sa, staffProof(t, sa, "founding_officer"), soc)
	fixture(t, err, "a founding officer")
	var code string
	err = db.QueryRow(bg(), `SELECT operator_issue_enrolment($1, $2, 'Test Operator', 'tester@host', 'the slip, handed over in person')::text`, m, digest64()).Scan(&code)
	accepted(t, err, "the operator's slip for a founding officer")
	var secs float64
	var delivery string
	fixture(t, db.QueryRow(bg(), `SELECT delivery, extract(epoch FROM expires_at - issued_at) FROM enrolment_codes WHERE id = $1`, code).Scan(&delivery, &secs), "the slip")
	if delivery != "slip" || time.Duration(secs)*time.Second != 30*24*time.Hour {
		t.Fatalf("SLIP CHANGED — %s for %v; want a slip for thirty days", delivery, time.Duration(secs)*time.Second)
	}
}
