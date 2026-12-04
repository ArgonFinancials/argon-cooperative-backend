//go:build tier1

// ACCEPTANCE TESTS — 0053, STAFF ONBOARD A SOCIETY FROM ITS SHEET; LOGIN
// DETAILS ARE SENT (the user, 2026-12-04):
//
//   - staff who may act on the society, on their own PIN proof and a reason,
//     add its people in the order of its sheet: active, with their Argon IDs
//     in that order, the email the sheet gave, an executive's post while the
//     society is being founded; a member number the sheet gave none of is
//     their Argon number;
//   - every row or none; only in the onboarding's own transaction; never
//     moved after;
//   - a person's login code goes, whole, by email to the sheet's address, or
//     by SMS to their phone when it gave none: the database writes where.
//     Staff issue it only to people they onboarded;
//   - after the sheet, an email changes only as before (the secretary's act).
package tier1

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

const onboardWhy = "the society's sheet, agreed at its founding meeting"

type sheetRow struct {
	name, phone, email, number, post string
	signatory                        bool
}

func phoneN() string { return fmt.Sprintf("+23480%08d", seq.Add(1)) }

// onboard: one onboarding of rows by staff on proof, in one transaction.
// The members added, in order.
func onboard(staff, society, proof string, rows ...sheetRow) ([]string, error) {
	var out []string
	err := tx(func(x pgx.Tx) error {
		var o string
		if err := x.QueryRow(bg(), `INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason) VALUES ($1, $2, $3, $4) RETURNING id::text`,
			society, staff, proof, onboardWhy).Scan(&o); err != nil {
			return err
		}
		for i, r := range rows {
			var m string
			if err := x.QueryRow(bg(), `SELECT staff_onboard_person($1, $2, $3, $4, $5, $6, '2020-01-01', $7::officer_post, $8)::text`,
				o, i+1, r.name, r.phone, nz(r.email), nz(r.number), nz(r.post), r.signatory).Scan(&m); err != nil {
				return err
			}
			out = append(out, m)
		}
		return nil
	})
	return out, err
}

type onboarded struct {
	argonNo               int
	number, status, email string
	emailSet              bool
	posts                 int
}

func onboardedAs(t *testing.T, member string) onboarded {
	t.Helper()
	var o onboarded
	var email *string
	fixture(t, db.QueryRow(bg(), `SELECT m.argon_no, m.member_number, m.status::text, m.email, m.email_set_at IS NOT NULL,
		(SELECT count(*) FROM appointments a WHERE a.member_id = m.id) FROM members m WHERE m.id = $1`, member).
		Scan(&o.argonNo, &o.number, &o.status, &email, &o.emailSet, &o.posts), "the onboarded person")
	if email != nil {
		o.email = *email
	}
	return o
}

func TestOnboard01_StaffAddTheSheetInItsOrder(t *testing.T) {
	w := newStaffWorld(t)
	ms, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"),
		sheetRow{name: "Chair", phone: phoneN(), email: " Chair@Example.COM ", number: "C-1", post: "chairman", signatory: true},
		sheetRow{name: "Secretary", phone: phoneN(), post: "secretary", signatory: true},
		sheetRow{name: "Member", phone: phoneN(), email: "member@example.com"})
	accepted(t, err, "a sheet of three, by a super admin")
	a, b, c := onboardedAs(t, ms[0]), onboardedAs(t, ms[1]), onboardedAs(t, ms[2])
	if b.argonNo != a.argonNo+1 || c.argonNo != b.argonNo+1 {
		t.Fatalf("OUT OF ORDER — Argon numbers %d, %d, %d for lines 1-3; want consecutive, in the sheet's order", a.argonNo, b.argonNo, c.argonNo)
	}
	if a.status != "active" || c.status != "active" || a.posts != 1 || b.posts != 1 || c.posts != 0 {
		t.Fatalf("NOT AS THE SHEET — %+v %+v %+v: want all active, the chairman and secretary appointed, the member not", a, b, c)
	}
	if a.email != "chair@example.com" || !a.emailSet || b.email != "" || c.email != "member@example.com" {
		t.Fatalf("EMAIL NOT RECORDED — %q (set %v), %q, %q: want the sheet's, trimmed and lower-cased, its time recorded", a.email, a.emailSet, b.email, c.email)
	}
	if a.number != "C-1" || b.number != fmt.Sprintf("%04d", b.argonNo) {
		t.Fatalf("WRONG NUMBER — %q and %q: want the sheet's, or the Argon number (%04d) when it gave none", a.number, b.number, b.argonNo)
	}
}

func TestOnboard02_OnlyStaffWhoMayActOnTheirOwnPIN(t *testing.T) {
	w := newStaffWorld(t)
	row := sheetRow{name: "Someone", phone: phoneN()}
	_, err := onboard(w.staffer, w.s.id, staffProof(t, w.staffer, "founding_officer"), row)
	refused(t, err, "staff not assigned the society", refusedAs("staff_acts_assigned"))
	_, err = onboard(w.sa1, w.s.id, staffProof(t, w.sa2, "founding_officer"), row)
	refused(t, err, "on another's PIN proof", refusedAs("act_needs_pin_proof"))
	w.assigned(t)
	_, err = onboard(w.staffer, w.s.id, staffProof(t, w.staffer, "founding_officer"), row)
	accepted(t, err, "staff assigned the society")
}

func TestOnboard03_OneRefusedRowRefusesTheSheet(t *testing.T) {
	w := newStaffWorld(t)
	var before int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM members WHERE society_id = $1`, w.s.id).Scan(&before), "members before")
	for _, bad := range []sheetRow{
		{name: "Bad phone", phone: "08031234567"},
		{name: "", phone: phoneN()},
		{name: "Bad email", phone: phoneN(), email: "not-an-email"},
	} {
		_, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), sheetRow{name: "Fine", phone: phoneN()}, bad)
		if err == nil {
			t.Fatalf("ACCEPTED — a sheet with a bad line 2: %+v", bad)
		}
	}
	var after int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM members WHERE society_id = $1`, w.s.id).Scan(&after), "members after")
	if after != before {
		t.Fatalf("PART OF A SHEET — %d people added from refused sheets; want none", after-before)
	}
}

func TestOnboard04_OnlyInItsOwnTransactionAndNeverMoved(t *testing.T) {
	w := newStaffWorld(t)
	ms, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), sheetRow{name: "First", phone: phoneN()})
	fixture(t, err, "an onboarding")
	var o string
	fixture(t, db.QueryRow(bg(), `SELECT onboarded_by::text FROM members WHERE id = $1`, ms[0]).Scan(&o), "its onboarding")
	var m string
	err = db.QueryRow(bg(), `SELECT staff_onboard_person($1, 2, 'Later', $2, NULL, NULL, '2020-01-01', NULL, false)::text`, o, phoneN()).Scan(&m)
	refused(t, err, "a person added to an onboarding after it", refusedAs("member_onboarded_now"))
	err = one(`INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, onboarded_by)
		VALUES ($1, $2, $3, 'Slipped in', $4, 'active', 'cash', '2020-01-01', $5)`, w.s.id, w.s.branch, fmt.Sprintf("S-%d", seq.Add(1)), phoneN(), o)
	refused(t, err, "a member inserted as an old onboarding's", refusedAs("member_onboarded_now"))
	refused(t, one(`UPDATE members SET onboarded_by = NULL WHERE id = $1`, ms[0]), "who onboarded a person, changed", refusedAs("member_onboarded_fixed"))
	refused(t, one(`UPDATE staff_onboardings SET reason = 'changed afterwards, quietly' WHERE id = $1`, o), "an onboarding edited", refusedAs("staff_onboarding_kept"))
}

func TestOnboard05_ExecutivesOnlyWhileFounding(t *testing.T) {
	w := newStaffWorld(t)
	fixture(t, one(`UPDATE societies SET lifecycle = 'active' WHERE id = $1`, w.s.id), "an active society")
	_, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), sheetRow{name: "New chair", phone: phoneN(), post: "chairman", signatory: true})
	refused(t, err, "an executive onboarded after founding", refusedAs("founding_officer_while_founding"))
	_, err = onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), sheetRow{name: "New member", phone: phoneN()})
	accepted(t, err, "a member onboarded after founding")
}

func TestOnboard06_LoginDetailsGoWhereTheSheetSaid(t *testing.T) {
	w := newStaffWorld(t)
	emailed, texted := sheetRow{name: "Emailed", phone: phoneN(), email: "emailed@example.com"}, sheetRow{name: "Texted", phone: phoneN()}
	ms, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), emailed, texted)
	fixture(t, err, "an onboarding")
	issue := func(staff, member string) (delivery, sentTo string, err error) {
		var code string
		if err = db.QueryRow(bg(), `SELECT staff_issue_login($1, $2, $3, 'their login details, from the sheet')::text`, staff, member, digest()).Scan(&code); err != nil {
			return
		}
		fixture(t, db.QueryRow(bg(), `SELECT delivery, coalesce(sent_to, '') FROM enrolment_codes WHERE id = $1`, code).Scan(&delivery, &sentTo), "the code")
		return
	}
	d, to, err := issue(w.sa1, ms[0])
	accepted(t, err, "login details for the emailed person")
	if d != "email" || to != emailed.email {
		t.Fatalf("WRONG WAY — the person with an email: %s to %q; want email to %q", d, to, emailed.email)
	}
	d, to, err = issue(w.sa1, ms[1])
	accepted(t, err, "login details for the person with no email")
	if d != "sms" || to != texted.phone {
		t.Fatalf("WRONG WAY — the person with no email: %s to %q; want sms to %q", d, to, texted.phone)
	}
	_, _, err = issue(w.sa1, w.member)
	refused(t, err, "staff sending a code to someone they did not onboard", refusedAs("enrolment_operator_for_officers"))
	_, _, err = issue(w.staffer, ms[0])
	refused(t, err, "staff not assigned the society", refusedAs("staff_acts_assigned"))
}

func TestOnboard07_AnEmailIsTheSheetsThenTheSecretarys(t *testing.T) {
	w := newStaffWorld(t)
	ms, err := onboard(w.sa1, w.s.id, staffProof(t, w.sa1, "founding_officer"), sheetRow{name: "Emailed", phone: phoneN(), email: "first@example.com"})
	fixture(t, err, "an onboarding")
	refused(t, one(`UPDATE members SET email = 'other@example.com' WHERE id = $1`, ms[0]), "an onboarded person's email changed without the secretary", refusedAs("email_act"))
	err = one(`INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, email)
		VALUES ($1, $2, $3, 'No sheet', $4, 'active', 'cash', '2020-01-01', 'nosheet@example.com')`, w.s.id, w.s.branch, fmt.Sprintf("E-%d", seq.Add(1)), phoneN())
	refused(t, err, "an email recorded with no sheet and no act", refusedAs("email_act"))
}

func TestOnboard_Control_TheOldWaysStand(t *testing.T) {
	w := newStaffWorld(t)
	accepted(t, one(`INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on)
		VALUES ($1, $2, $3, 'As before', $4, 'pending', 'cash', '2020-01-01')`, w.s.id, w.s.branch, fmt.Sprintf("P-%d", seq.Add(1)), phoneN()), "a member added as before")
	sa := newStaff(t, true)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	accepted(t, err, "a society founded as before")
	m, err := appointAs(sa, staffProof(t, sa, "founding_officer"), soc)
	accepted(t, err, "a founding officer appointed as before")
	var code string
	accepted(t, db.QueryRow(bg(), `SELECT staff_issue_founding_code($1, $2, $3, $4, $5)::text`, sa, staffProof(t, sa, "founding_officer"), m, digest64(), inAppWhy).Scan(&code),
		"a founding officer's code, issued as before (not someone staff onboarded)")
}
