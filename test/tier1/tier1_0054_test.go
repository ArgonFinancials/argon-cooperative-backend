//go:build tier1

// TIER 1 — 0054: NOTHING HANDWRITTEN (the user, 2026-12-04: "I dont want
// anything hand written given process to the members"). An officer's code
// goes to the member's own email, or by SMS to their own phone; never on a
// slip. Whoever recorded the phone does not text the code, or a half of it,
// to it: another officer does (as 0034 has it for the email). The operator's
// shell path for founding officers stands.
package tier1

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// noSlips: whether this schema carries 0054 (an officer's slip goes by SMS).
// The suites written before it run their GREEN on every migration: where
// they assert what 0054 replaced, they assert 0054's instead.
func noSlips(t *testing.T) bool {
	t.Helper()
	var b bool
	fixture(t, db.QueryRow(bg(), `SELECT coalesce((SELECT prosrc LIKE '%0054: nothing handwritten%' FROM pg_proc
		WHERE oid = to_regprocedure('enrolment_code_admissible()')), false)`).Scan(&b), "which rules this schema has")
	return b
}

// officerSlipLife: what an officer's code asked for as a slip lives: 30 days,
// or (0054) 72 hours, by SMS.
func officerSlipLife(t *testing.T) time.Duration {
	if noSlips(t) {
		return 72 * time.Hour
	}
	return 30 * 24 * time.Hour
}

// issueAs: `actor`, on their own step-up for this member, issues `member` a
// code by `delivery`: whole, or (half) a first half.
func issueAs(t *testing.T, actor, member, delivery string, half bool) error {
	t.Helper()
	proof := stepUp(t, actor, "enrolment_issue")
	return tx(func(x pgx.Tx) error {
		var act, user string
		if err := x.QueryRow(bg(), `SELECT user_id::text FROM members WHERE id = $1`, member).Scan(&user); err != nil {
			return err
		}
		if err := x.QueryRow(bg(), `INSERT INTO credential_acts (kind, actor_user_id, proof_id, target_user_id, target_member_id)
			VALUES ('enrolment_issue', $1, $2, $3, $4) RETURNING id`, actor, proof, user, member).Scan(&act); err != nil {
			return err
		}
		col := "code_digest"
		if half {
			col = "first_half_digest"
		}
		_, err := x.Exec(bg(), `INSERT INTO enrolment_codes (user_id, member_id, `+col+`, issued_by_act, delivery) VALUES ($1, $2, $3, $4, $5)`,
			user, member, digest64(), act, delivery)
		return err
	})
}

// secondHalfAs: `actor` issues the other half of member's waiting code.
func secondHalfAs(t *testing.T, actor, member string) error {
	t.Helper()
	proof := stepUp(t, actor, "enrolment_issue")
	return tx(func(x pgx.Tx) error {
		var act, user string
		if err := x.QueryRow(bg(), `SELECT user_id::text FROM members WHERE id = $1`, member).Scan(&user); err != nil {
			return err
		}
		if err := x.QueryRow(bg(), `INSERT INTO credential_acts (kind, actor_user_id, proof_id, target_user_id, target_member_id)
			VALUES ('enrolment_issue', $1, $2, $3, $4) RETURNING id`, actor, proof, user, member).Scan(&act); err != nil {
			return err
		}
		_, err := x.Exec(bg(), `UPDATE enrolment_codes SET second_half_digest = $2, second_by_act = $3 WHERE member_id = $1 AND pending`, member, digest64(), act)
		return err
	})
}

// slipWorld: a register world whose secretary signs, and a member the
// secretary registered (so recorded the phone of).
func slipWorld(t *testing.T, secretarySigns bool) (w *rworld, member string) {
	t.Helper()
	w = &rworld{s: newSociety(t)}
	w.secretary = w.s.user("Secretary")
	fixture(t, w.s.appoint(w.s.member(w.secretary), "secretary", secretarySigns, "2020-01-01", ""), "the secretary")
	w.treasurer = w.s.user("Treasurer")
	fixture(t, w.s.appoint(w.s.member(w.treasurer), "treasurer", true, "2020-01-01", ""), "the treasurer")
	member, err := w.register(t, aNewMember())
	fixture(t, err, "a member the secretary registered")
	return w, member
}

func TestNoSlip01_AnOfficersCodeIsNeverASlip(t *testing.T) {
	w, member := slipWorld(t, false)
	accepted(t, issueAs(t, w.treasurer, member, "slip", false), "an officer's code, a slip asked for")
	var delivery, to, phone string
	var hours float64
	fixture(t, db.QueryRow(bg(), `SELECT c.delivery, coalesce(c.sent_to, ''), m.phone, extract(epoch FROM c.expires_at - c.issued_at) / 3600 FROM enrolment_codes c JOIN members m ON m.id = c.member_id
		WHERE c.member_id = $1 AND c.voided_at IS NULL`, member).Scan(&delivery, &to, &phone, &hours), "the code")
	if delivery != "sms" || to != phone || hours != 72 {
		t.Fatalf("HANDWRITTEN — an officer's code goes by %s to %q (their phone %q) for %v hours; want SMS to their own phone, 72 hours", delivery, to, phone, hours)
	}
}

func TestNoSlip02_WhoRecordedThePhoneDoesNotTextTheCode(t *testing.T) {
	w, member := slipWorld(t, false)
	toldWhy(t, issueAs(t, w.secretary, member, "sms", false), "the code texted by the officer who recorded the phone", "enrolment_sms_set_by_issuer")
}

func TestNoSlip03_NorEitherHalf(t *testing.T) {
	w, member := slipWorld(t, true)
	fixture(t, w.s.appoint(member, "branch_officer", true, "2020-01-01", ""), "a signing post for the member")
	toldWhy(t, issueAs(t, w.secretary, member, "sms", true), "a first half texted by the officer who recorded the phone", "enrolment_sms_set_by_issuer")
	fixture(t, issueAs(t, w.treasurer, member, "sms", true), "the treasurer's first half")
	toldWhy(t, secondHalfAs(t, w.secretary, member), "a second half texted by the officer who recorded the phone", "enrolment_sms_set_by_issuer")
}

func TestNoSlip_Control_TheOperatorsSlipStands(t *testing.T) {
	w, _ := slipWorld(t, false)
	var officer string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM members WHERE user_id = $1`, w.treasurer).Scan(&officer), "the treasurer's record")
	accepted(t, one(`INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason)
		VALUES ($1, $2, $3, 'Ada Operator', 'ubuntu', 'a founding officer''s code, from the shell')`, w.treasurer, officer, digest64()),
		"the operator's slip for a founding officer, as before")
	var delivery string
	fixture(t, db.QueryRow(bg(), `SELECT delivery FROM enrolment_codes WHERE member_id = $1 AND voided_at IS NULL`, officer).Scan(&delivery), "the code")
	if delivery != "slip" {
		t.Fatalf("CHANGED — the operator's slip became %s", delivery)
	}
}
