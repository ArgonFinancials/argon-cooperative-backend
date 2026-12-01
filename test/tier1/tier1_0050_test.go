//go:build tier1

// ACCEPTANCE TESTS — 0050, STAFF SIGN IN (stage 5, piece B; the reviewer,
// 2026-11-28: email and a one-time code that sets a PIN, never a password):
//
//   - a staff account's code is the operator's, whole, never an officer's or
//     a super admin's; it names no member record; it goes to the account's
//     own email, for the email window; an ended account gets none; a reissue
//     voids the last and names it;
//   - a new device's code goes to the staff account's own email, while the
//     account is current;
//   - an ended account's sessions end with it; a staff session lasts eight
//     hours, as an officer's does;
//   - the operator clears a forgotten PIN (the PIN, sessions, devices),
//     attributably;
//   - what was emailed to staff is recorded against the staff account.
package tier1

import (
	"testing"
	"time"
)

func staffEmail(t *testing.T, staff string) string {
	t.Helper()
	var e string
	fixture(t, db.QueryRow(bg(), `SELECT email FROM staff_accounts WHERE user_id = $1`, staff).Scan(&e), "the staff email")
	return e
}

func digest64() string {
	var d string
	db.QueryRow(bg(), `SELECT encode(sha256(gen_random_uuid()::text::bytea), 'hex')`).Scan(&d)
	return d
}

func issueStaffCode(staff string) (string, error) {
	var id string
	err := db.QueryRow(bg(), `SELECT operator_issue_staff_enrolment($1, $2, 'Test Operator', 'tester@host', 'their first PIN, as they join')::text`, staff, digest64()).Scan(&id)
	return id, err
}

// staffSession: a device and a session for the person, n hours old.
func staffSession(t *testing.T, user string, hoursAgo int) string {
	t.Helper()
	var dev, tok string
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_devices (user_id, token_digest) VALUES ($1, $2) RETURNING id::text`, user, digest64()).Scan(&dev), "a device")
	tok = digest64()
	fixture(t, one(`INSERT INTO auth_sessions (user_id, device_id, token_digest) VALUES ($1, $2, $3)`, user, dev, tok), "a session")
	if hoursAgo > 0 {
		fixture(t, one(`ALTER TABLE auth_sessions DISABLE TRIGGER USER`), "test scaffolding: date the session back")
		err := one(`UPDATE auth_sessions SET started_at = now() - make_interval(hours => $2) WHERE token_digest = $1`, tok, hoursAgo)
		fixture(t, one(`ALTER TABLE auth_sessions ENABLE TRIGGER USER`), "test scaffolding: the triggers back")
		fixture(t, err, "the session, dated back")
	}
	return tok
}

func sessionValid(t *testing.T, tok string) bool {
	t.Helper()
	var ok bool
	fixture(t, db.QueryRow(bg(), `SELECT session_valid($1)`, tok).Scan(&ok), "session_valid")
	return ok
}

func TestArgonStaff01_AStaffCodeIsTheOperatorsWhole(t *testing.T) {
	staff := newStaff(t, false)
	// A login and a reason, but no operator: only the issuer rule stands in the way.
	refused(t, one(`INSERT INTO enrolment_codes (user_id, code_digest, operator_login, operator_reason, delivery) VALUES ($1, $2, 'tester@host', 'no operator named', 'email')`, staff, digest64()),
		"a staff account's code with no operator behind it", refusedAs("staff_code_by_operator"))
	refused(t, one(`INSERT INTO enrolment_codes (user_id, first_half_digest, issued_by_operator, operator_login, operator_reason, delivery)
		VALUES ($1, $2, 'Test Operator', 'tester@host', 'in two halves, somehow', 'email')`, staff, digest64()),
		"a staff account's code in halves", refusedAs("staff_code_by_operator"))
}

func TestArgonStaff02_ItGoesToTheirOwnEmailForTheEmailWindow(t *testing.T) {
	staff := newStaff(t, false)
	id, err := issueStaffCode(staff)
	accepted(t, err, "the operator's code for a staff account")
	var to, delivery string
	var window time.Duration
	var secs float64
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(sent_to, ''), delivery, extract(epoch FROM expires_at - issued_at) FROM enrolment_codes WHERE id = $1`, id).Scan(&to, &delivery, &secs), "the code")
	window = time.Duration(secs) * time.Second
	if to != staffEmail(t, staff) || delivery != "email" || window != 72*time.Hour {
		t.Fatalf("WRONG CODE — sent to %q by %s for %s; want their own email %q, by email, for 72 hours", to, delivery, window, staffEmail(t, staff))
	}
	s := newSociety(t)
	m := s.member(s.user("Someone"))
	refused(t, one(`INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
		VALUES ($1, $2, $3, 'Test Operator', 'tester@host', 'naming a member record', 'email')`, staff, m, digest64()),
		"a staff account's code naming a member record", refusedAs("staff_code_no_member"))
}

func TestArgonStaff03_AnEndedAccountGetsNoCode(t *testing.T) {
	staff := newStaff(t, false)
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, staff), "the account, ended")
	_, err := issueStaffCode(staff)
	refused(t, err, "a code for an ended staff account", refusedAs("staff_code_current"))
}

func TestArgonStaff04_AReissueVoidsTheLastAndNamesIt(t *testing.T) {
	staff := newStaff(t, false)
	first, err := issueStaffCode(staff)
	fixture(t, err, "the first code")
	second, err := issueStaffCode(staff)
	accepted(t, err, "a second code, reissued")
	var voided bool
	var replaces string
	fixture(t, db.QueryRow(bg(), `SELECT (SELECT voided_at IS NOT NULL FROM enrolment_codes WHERE id = $1), coalesce((SELECT replaces_id::text FROM enrolment_codes WHERE id = $2), '')`, first, second).Scan(&voided, &replaces), "the codes")
	if !voided || replaces != first {
		t.Fatalf("NOT REPLACED — the first code voided=%v, the second replaces %q; want the first voided and named", voided, replaces)
	}
}

func TestArgonStaff05_ANewDevicesCodeGoesToTheirEmail(t *testing.T) {
	staff := newStaff(t, false)
	var dest *string
	fixture(t, db.QueryRow(bg(), `SELECT otp_destination($1)`, staff).Scan(&dest), "the destination")
	if dest == nil || *dest != staffEmail(t, staff) {
		t.Fatalf("NOWHERE — a staff account's new-device code goes to %v; want its own email", dest)
	}
	accepted(t, one(`INSERT INTO auth_codes (user_id, purpose, code_digest, sent_to) VALUES ($1, 'new_device', $2, $3)`, staff, digest64(), staffEmail(t, staff)),
		"a new device's code to the staff account's email")
	gone := newStaff(t, false)
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, gone), "an account, ended")
	fixture(t, db.QueryRow(bg(), `SELECT otp_destination($1)`, gone).Scan(&dest), "the destination")
	if dest != nil {
		t.Fatalf("STILL REACHABLE — an ended staff account's code would go to %q", *dest)
	}
}

func TestArgonStaff06_AnEndedAccountsSessionsEndWithIt(t *testing.T) {
	staff := newStaff(t, false)
	tok := staffSession(t, staff, 0)
	if !sessionValid(t, tok) {
		t.Fatalf("FIXTURE: a new staff session is not valid")
	}
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, staff), "the account, ended")
	if sessionValid(t, tok) {
		t.Fatalf("STILL IN — the staff account was ended and its session is still valid")
	}
}

func TestArgonStaff07_AStaffSessionLastsEightHours(t *testing.T) {
	staff := newStaff(t, false)
	if sessionValid(t, staffSession(t, staff, 9)) {
		t.Fatalf("TOO LONG — a staff session nine hours old is still valid; staff read many societies: eight hours, as an officer's")
	}
}

func TestArgonStaff08_TheOperatorClearsAForgottenPIN(t *testing.T) {
	staff := newStaff(t, false)
	fixture(t, one(`INSERT INTO auth_credentials (user_id, pin_hash) VALUES ($1, $2)`, staff, hashPIN("482913")), "their PIN")
	tok := staffSession(t, staff, 0)
	refused(t, one(`SELECT operator_reset_staff_pin($1, 'Test Operator', 'tester@host', '')`, staff), "a reset that says nothing", refusedAs("operator_gives_reason"))
	accepted(t, one(`SELECT operator_reset_staff_pin($1, 'Test Operator', 'tester@host', 'they forgot it, and asked by phone')`, staff), "the operator's reset")
	var pins, resets int
	fixture(t, db.QueryRow(bg(), `SELECT (SELECT count(*) FROM auth_credentials WHERE user_id = $1), (SELECT count(*) FROM staff_pin_resets WHERE staff_user = $1)`, staff).Scan(&pins, &resets), "after the reset")
	if pins != 0 || resets != 1 || sessionValid(t, tok) {
		t.Fatalf("NOT CLEARED — %d PINs, %d resets recorded, session valid=%v; want the PIN gone, the reset recorded, the session ended", pins, resets, sessionValid(t, tok))
	}
}

func TestArgonStaff09_WhatWasEmailedIsTheirs(t *testing.T) {
	staff := newStaff(t, false)
	code, err := issueStaffCode(staff)
	fixture(t, err, "the code")
	accepted(t, one(`INSERT INTO email_sends (staff_user, code_id, kind, sent_to, outcome, provider_id) VALUES ($1, $2, 'whole', $3, 'sent', 'ses-1')`, staff, code, staffEmail(t, staff)),
		"a staff account's code, recorded as sent")
	s := newSociety(t)
	m := s.member(s.user("Someone"))
	refused(t, one(`INSERT INTO email_sends (staff_user, member_id, code_id, kind, sent_to, outcome, provider_id) VALUES ($1, $2, $3, 'whole', $4, 'sent', 'ses-2')`, staff, m, code, staffEmail(t, staff)),
		"one send recorded against a staff account and a member", refusedAs("email_send_one_person"))
}

// What must not change: a member's code still goes to their phone, and a
// member's session still lasts thirty days.
func TestArgonStaff_Control_MembersAreUntouched(t *testing.T) {
	s := newSociety(t)
	u := s.user("A member")
	s.member(u)
	var dest *string
	fixture(t, db.QueryRow(bg(), `SELECT otp_destination($1)`, u).Scan(&dest), "the destination")
	if dest == nil || len(*dest) < 10 || (*dest)[0] != '+' {
		t.Fatalf("MEMBER UNREACHABLE — a member's code goes to %v; want their phone", dest)
	}
	if !sessionValid(t, staffSession(t, u, 9)) {
		t.Fatalf("MEMBER CUT SHORT — a member's session nine hours old is no longer valid; it lasts thirty days")
	}
}
