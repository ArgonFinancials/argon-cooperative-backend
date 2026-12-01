//go:build tier1

// ACCEPTANCE TESTS — 0049, ARGON'S STAFF (stage 5, piece A; the reviewer's
// decisions of 2026-11-28 and 2026-11-30, LEDGER_CONTRACT §12):
//
//   - a staff account is never a member, both ways;
//   - accounts are the operator's: named, the login, why;
//   - Argon keeps at least two super admins: ending one that would leave
//     fewer is refused, saying what to do;
//   - a society is assigned to staff by a current super admin, on their own
//     fresh PIN for that act, with a reason, never of themselves; only a
//     current staff account is assigned; one open assignment a society;
//     ended, never deleted;
//   - who reads: a current super admin, or current staff with an open
//     assignment; every read is recorded first, and a read the record refuses
//     is refused; the record names a member of the society read;
//   - the record is never edited or deleted, except past three years by
//     staff_reads_prune();
//   - officers see who is assigned, and a daily count of reads, never data.
package tier1

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

type staffWorld struct {
	s                      *soc
	sa1, sa2, sa3, staffer string
	member                 string
}

func newStaff(t *testing.T, super bool) string {
	t.Helper()
	var id string
	fixture(t, db.QueryRow(bg(), `SELECT operator_create_staff($1, $2, $3, 'Test Operator', 'tester@host', 'a staff account for the tests')::text`,
		fmt.Sprintf("Staff %d", seq.Add(1)), fmt.Sprintf("staff%d@example.com", seq.Add(1)), super).Scan(&id), "a staff account")
	return id
}

func newStaffWorld(t *testing.T) *staffWorld {
	t.Helper()
	w := &staffWorld{s: newSociety(t)}
	w.sa1, w.sa2, w.sa3, w.staffer = newStaff(t, true), newStaff(t, true), newStaff(t, true), newStaff(t, false)
	w.member = w.s.member(w.s.user("A member"))
	return w
}

// staffProof: the actor's PIN, entered for kind, in a transaction of its own.
func staffProof(t *testing.T, user, kind string) string {
	t.Helper()
	var id string
	fixture(t, db.QueryRow(bg(), `INSERT INTO auth_proofs (user_id, method, act_kind) VALUES ($1, 'pin', $2) RETURNING id::text`, user, kind).Scan(&id), "a PIN proof")
	return id
}

const staffWhy = "assigned to help this society onboard its members"

func assignStaff(t *testing.T, by, staff, society, proof string) error {
	t.Helper()
	return one(`INSERT INTO staff_assignments (staff_user, society_id, assigned_by, assigned_proof, reason) VALUES ($1, $2, $3, $4, $5)`,
		staff, society, by, proof, staffWhy)
}

func (w *staffWorld) assigned(t *testing.T) string {
	t.Helper()
	fixture(t, assignStaff(t, w.sa1, w.staffer, w.s.id, staffProof(t, w.sa1, "staff_assignment")), "the assignment")
	var id string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM staff_assignments WHERE staff_user = $1 AND society_id = $2 AND ended_at IS NULL`, w.staffer, w.s.id).Scan(&id), "the assignment's id")
	return id
}

func staffRead(staff, society, member string) error {
	return one(`INSERT INTO staff_reads (staff_user, society_id, member_id, endpoint) VALUES ($1, $2, $3, 'GET /societies/x/members')`, staff, society, nz(member))
}

func canRead(t *testing.T, staff, society string) bool {
	t.Helper()
	var ok bool
	fixture(t, db.QueryRow(bg(), `SELECT staff_can_read($1, $2)`, staff, society).Scan(&ok), "staff_can_read")
	return ok
}

func TestStaff01_AStaffAccountIsNeverAMember(t *testing.T) {
	w := newStaffWorld(t)
	_, err := db.Exec(bg(), `INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id)
		VALUES ($1, $2, $3, 'Staff as member', $4, 'pending', 'cash', '2020-01-01', $5)`,
		w.s.id, w.s.branch, fmt.Sprintf("M-%d", seq.Add(1)), fmt.Sprintf("+23470%08d", seq.Add(1)), w.staffer)
	refused(t, err, "a member record for a staff account", refusedAs("staff_never_a_member"))
	var memberUser string
	fixture(t, db.QueryRow(bg(), `SELECT user_id::text FROM members WHERE id = $1`, w.member).Scan(&memberUser), "the member's person")
	refused(t, one(`INSERT INTO staff_accounts (user_id, email, super_admin, created_by, created_login, created_reason)
		VALUES ($1, $2, false, 'Test Operator', 'tester@host', 'a member made staff')`, memberUser, fmt.Sprintf("m%d@example.com", seq.Add(1))),
		"a member's person made staff", refusedAs("staff_never_a_member"))
}

func TestStaff02_ArgonKeepsTwoSuperAdmins(t *testing.T) {
	w := newStaffWorld(t)
	// End every other super admin there is, leaving exactly the world's three.
	rows, err := db.Query(bg(), `SELECT user_id::text FROM staff_accounts WHERE super_admin AND ended_at IS NULL AND user_id NOT IN ($1, $2, $3)`, w.sa1, w.sa2, w.sa3)
	fixture(t, err, "the other super admins")
	var others []string
	for rows.Next() {
		var u string
		rows.Scan(&u)
		others = append(others, u)
	}
	rows.Close()
	for _, u := range others {
		fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'ended so the test sees three')`, u), "another test's super admin, ended")
	}
	accepted(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'leaving Argon this month')`, w.sa3), "ending one of three super admins")
	refused(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'leaving Argon this month')`, w.sa2),
		"ending one of the last two super admins", refusedAs("staff_two_super_admins"))
	refused(t, one(`UPDATE staff_accounts SET ended_at = now(), ended_by = 'x', ended_login = 'y', ended_reason = 'directly, past the operator' WHERE user_id = $1`, w.sa2),
		"ending one of the last two super admins by hand", refusedAs("staff_two_super_admins"))
}

func TestStaff03_OnlyACurrentSuperAdminAssigns(t *testing.T) {
	w := newStaffWorld(t)
	other := newStaff(t, false)
	refused(t, assignStaff(t, w.staffer, other, w.s.id, staffProof(t, w.staffer, "staff_assignment")),
		"staff who are not super admins assigning a society", refusedAs("staff_assigned_by_super_admin"))
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'leaving Argon this month')`, w.sa3), "a super admin, ended")
	refused(t, assignStaff(t, w.sa3, other, w.s.id, staffProof(t, w.sa3, "staff_assignment")),
		"an ended super admin assigning a society", refusedAs("staff_assigned_by_super_admin"))
}

func TestStaff04_ASuperAdminNeverAssignsThemselves(t *testing.T) {
	w := newStaffWorld(t)
	refused(t, assignStaff(t, w.sa1, w.sa1, w.s.id, staffProof(t, w.sa1, "staff_assignment")),
		"a super admin assigning themselves", refusedAs("staff_assign_not_self"))
}

func TestStaff05_AnAssignmentNeedsTheAssignersOwnPINForIt(t *testing.T) {
	w := newStaffWorld(t)
	refused(t, assignStaff(t, w.sa1, w.staffer, w.s.id, staffProof(t, w.sa2, "staff_assignment")),
		"an assignment on another super admin's PIN", refusedAs("act_needs_pin_proof"))
	refused(t, assignStaff(t, w.sa1, w.staffer, w.s.id, staffProof(t, w.sa1, "member_reset")),
		"an assignment on a PIN entered for another act", refusedAs("act_needs_pin_proof"))
	used := staffProof(t, w.sa1, "staff_assignment")
	fixture(t, assignStaff(t, w.sa1, w.staffer, w.s.id, used), "the assignment")
	other := newStaff(t, false)
	refused(t, assignStaff(t, w.sa1, other, w.s.id, used), "a second assignment on one PIN entry", refusedAs("act_needs_pin_proof"))
}

func TestStaff06_OnlyCurrentStaffAreAssignedOnce(t *testing.T) {
	w := newStaffWorld(t)
	w.assigned(t)
	refused(t, assignStaff(t, w.sa2, w.staffer, w.s.id, staffProof(t, w.sa2, "staff_assignment")),
		"a second open assignment of one society to one staff member", uniqueOrCheck("staff_assigned_once"))
	gone := newStaff(t, false)
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, gone), "a staff account, ended")
	refused(t, assignStaff(t, w.sa1, gone, w.s.id, staffProof(t, w.sa1, "staff_assignment")),
		"assigning an ended staff account", refusedAs("staff_assign_current"))
}

func TestStaff07_AnAssignmentIsEndedNeverDeletedOrRewritten(t *testing.T) {
	w := newStaffWorld(t)
	a := w.assigned(t)
	refused(t, one(`DELETE FROM staff_assignments WHERE id = $1`, a), "an assignment deleted", refusedAs("staff_assignment_never_deleted"))
	// Moved to another society while being properly ended: only "nothing
	// else changes" stands in the way.
	refused(t, one(`UPDATE staff_assignments SET society_id = $4, ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = 'no longer needed here' WHERE id = $1`,
		a, w.sa2, staffProof(t, w.sa2, "staff_unassignment"), newSociety(t).id), "an assignment moved to another society as it ends", refusedAs("staff_assignment_fixed"))
	refused(t, one(`UPDATE staff_assignments SET ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = 'no longer needed here' WHERE id = $1`,
		a, w.staffer, staffProof(t, w.staffer, "staff_unassignment")), "staff ending their own assignment", refusedAs("staff_assigned_by_super_admin"))
	accepted(t, one(`UPDATE staff_assignments SET ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = 'no longer needed here' WHERE id = $1`,
		a, w.sa2, staffProof(t, w.sa2, "staff_unassignment")), "a super admin ending an assignment")
}

func TestStaff08_WhoMayRead(t *testing.T) {
	w := newStaffWorld(t)
	if canRead(t, w.staffer, w.s.id) {
		t.Fatalf("READS UNASSIGNED — staff with no assignment may read the society")
	}
	if !canRead(t, w.sa1, w.s.id) {
		t.Fatalf("SUPER ADMIN BLIND — a current super admin may not read a society")
	}
	a := w.assigned(t)
	if !canRead(t, w.staffer, w.s.id) {
		t.Fatalf("ASSIGNED BLIND — staff assigned the society may not read it")
	}
	fixture(t, one(`UPDATE staff_assignments SET ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = 'no longer needed here' WHERE id = $1`,
		a, w.sa2, staffProof(t, w.sa2, "staff_unassignment")), "the assignment, ended")
	if canRead(t, w.staffer, w.s.id) {
		t.Fatalf("READS AFTER THE END — staff whose assignment ended may still read the society")
	}
	w.assigned(t)
	fixture(t, one(`SELECT operator_end_staff($1, 'Test Operator', 'tester@host', 'left Argon last week')`, w.staffer), "the staff account, ended")
	if canRead(t, w.staffer, w.s.id) {
		t.Fatalf("READS AFTER LEAVING — an ended staff account, still assigned, may read the society")
	}
}

func TestStaff09_AReadIsRecordedOrRefused(t *testing.T) {
	w := newStaffWorld(t)
	refused(t, staffRead(w.staffer, w.s.id, w.member), "a read by staff not assigned the society", refusedAs("staff_read_not_assigned"))
	w.assigned(t)
	elsewhere := newSociety(t)
	refused(t, staffRead(w.staffer, w.s.id, elsewhere.member(elsewhere.user("Elsewhere"))),
		"a read naming a member of another society", refusedAs("staff_read_member_of_society"))
	accepted(t, staffRead(w.staffer, w.s.id, w.member), "an assigned staff member's read")
}

func TestStaff10_TheRecordIsKeptThreeYears(t *testing.T) {
	w := newStaffWorld(t)
	w.assigned(t)
	fixture(t, staffRead(w.staffer, w.s.id, w.member), "a read")
	refused(t, one(`UPDATE staff_reads SET endpoint = 'GET /nothing' WHERE staff_user = $1`, w.staffer), "a read rewritten", refusedAs("staff_reads_kept"))
	refused(t, one(`DELETE FROM staff_reads WHERE staff_user = $1`, w.staffer), "a read deleted", refusedAs("staff_reads_kept"))
	// One read dated past three years (test scaffolding), one recent.
	fixture(t, staffRead(w.staffer, w.s.id, ""), "a second read")
	fixture(t, one(`ALTER TABLE staff_reads DISABLE TRIGGER USER`), "test scaffolding: date a read back")
	err := one(`UPDATE staff_reads SET at = now() - interval '3 years 1 day' WHERE id = (SELECT id FROM staff_reads WHERE staff_user = $1 AND member_id IS NULL)`, w.staffer)
	fixture(t, one(`ALTER TABLE staff_reads ENABLE TRIGGER USER`), "test scaffolding: the triggers back")
	fixture(t, err, "the read, dated back")
	refused(t, one(`DELETE FROM staff_reads WHERE staff_user = $1 AND member_id IS NULL`, w.staffer), "a three-year-old read deleted by hand", refusedAs("staff_reads_kept"))
	// The prune's own switch does not reach a recent read.
	refused(t, tx(func(x pgx.Tx) error {
		if _, err := x.Exec(bg(), `SELECT set_config('argon.staff_reads_prune', 'on', true)`); err != nil {
			return err
		}
		_, err := x.Exec(bg(), `DELETE FROM staff_reads WHERE staff_user = $1 AND member_id IS NOT NULL`, w.staffer)
		return err
	}), "a recent read deleted under the prune's switch", refusedAs("staff_reads_kept"))
	fixture(t, one(`SELECT staff_reads_prune()`), "the prune")
	var old, recent int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FILTER (WHERE member_id IS NULL), count(*) FILTER (WHERE member_id IS NOT NULL) FROM staff_reads WHERE staff_user = $1`, w.staffer).Scan(&old, &recent), "the reads left")
	if old != 0 || recent != 1 {
		t.Fatalf("PRUNED WRONG — %d three-year-old reads and %d recent left; want the old one gone and the recent one kept", old, recent)
	}
}

func TestStaff11_OfficersSeeWhoIsAssignedAndADailyCount(t *testing.T) {
	w := newStaffWorld(t)
	w.assigned(t)
	fixture(t, staffRead(w.staffer, w.s.id, w.member), "a read")
	fixture(t, staffRead(w.staffer, w.s.id, w.member), "another read")
	var by string
	fixture(t, db.QueryRow(bg(), `SELECT assigned_by::text FROM society_staff WHERE society_id = $1 AND staff_user = $2 AND ended_at IS NULL`, w.s.id, w.staffer).Scan(&by), "who is assigned")
	if by != w.sa1 {
		t.Fatalf("UNATTRIBUTED — the assignment shows assigned by %s; want the super admin who made it", by)
	}
	var reads, members int
	fixture(t, db.QueryRow(bg(), `SELECT reads, members_read FROM staff_reads_daily WHERE society_id = $1 AND staff_user = $2`, w.s.id, w.staffer).Scan(&reads, &members), "the day's reads")
	if reads != 2 || members != 1 {
		t.Fatalf("MISCOUNTED — the day shows %d reads of %d members; want 2 reads of 1 member", reads, members)
	}
}

// What the rules must NOT stop: two super admins and their staff working.
func TestStaff_Control_ASuperAdminAssignsAndStaffRead(t *testing.T) {
	w := newStaffWorld(t)
	accepted(t, assignStaff(t, w.sa1, w.staffer, w.s.id, staffProof(t, w.sa1, "staff_assignment")), "a super admin assigning another staff member")
	accepted(t, assignStaff(t, w.sa2, w.sa1, w.s.id, staffProof(t, w.sa2, "staff_assignment")), "a super admin assigning another super admin")
	accepted(t, staffRead(w.staffer, w.s.id, w.member), "the assigned staff member's read")
	accepted(t, staffRead(w.sa3, w.s.id, ""), "a super admin's read of any society")
}
