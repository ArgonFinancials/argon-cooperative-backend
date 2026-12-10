//go:build tier1

// 0066 — PROJECTS. A current officer opens one on their own act; an active
// member commits their own savings on their own act, within what they may
// withdraw and what the project still needs, before its deadline; a project
// that missed its deadline unfunded is refunded to savings by the system,
// once; a project account moves only by a project's own entry.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

type projWorld struct {
	*lworld
	proj string // the society's member_project account
}

const projTarget = int64(1000000) // ₦10,000

func newProjWorld(t *testing.T) *projWorld {
	t.Helper()
	w := &projWorld{lworld: newLoanWorld(t)}
	fixture(t, db.QueryRow(bg(), `INSERT INTO accounts (society_id, code, name, kind, role) VALUES ($1, '2301', 'Member project funds', 'liability', 'member_project') RETURNING id`,
		w.c.s.id).Scan(&w.proj), "the project account")
	fixture(t, one(`UPDATE societies SET account_floor_kobo = 0 WHERE id = $1`, w.c.s.id), "a zero floor")
	_, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: "2026-09-01"},
		line{acct: w.c.bank, kobo: 500000}, line{acct: w.c.savings, kobo: -500000, member: w.g1Mem})
	fixture(t, err, "the first guarantor's savings")
	return w
}

// open: actor opens a project of target kobo, due in `days` days (Lagos).
func (w *projWorld) open(t *testing.T, actor, kind, name string, target int64, days int, apart bool) (string, error) {
	var id string
	err := actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		return x.QueryRow(bg(), `INSERT INTO projects (act_id, society_id, name, description, target_kobo, deadline, opened_at)
			VALUES ($1, $2, $3, 'Bags of rice at the wholesale price', $4, lagos_today() + $5::int, '2000-01-01') RETURNING id`,
			a, w.c.s.id, name, target, days).Scan(&id)
	})
	return id, err
}

func (w *projWorld) project(t *testing.T) string {
	t.Helper()
	id, err := w.open(t, w.s1, "project_open", "Rice for December", projTarget, 30, false)
	fixture(t, err, "a project")
	return id
}

func (w *projWorld) commit(t *testing.T, actor, kind, project string, kobo int64, apart bool) error {
	return actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `SELECT project_commit($1, $2, $3)`, project, a, kobo)
		return err
	})
}

// lapse: the project's deadline was yesterday (written as a replica would:
// the record is otherwise never altered).
func lapse(t *testing.T, project string) {
	t.Helper()
	fixture(t, asReplica(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `UPDATE projects SET deadline = lagos_today() - 1 WHERE id = $1`, project)
		return err
	}), "the deadline passes")
}

func projSavings(t *testing.T, member string) int64 {
	t.Helper()
	var v int64
	fixture(t, db.QueryRow(bg(), `SELECT savings_kobo FROM member_position($1)`, member).Scan(&v), "savings")
	return v
}

func inProject(t *testing.T, project, member string) int64 {
	t.Helper()
	var v int64
	fixture(t, db.QueryRow(bg(), `SELECT project_member_kobo($1, $2)`, project, member).Scan(&v), "in the project")
	return v
}

func refundRun(t *testing.T) {
	t.Helper()
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT project_refund_expired()`).Scan(&n), "the refund run")
}

func TestProject01_AnOfficerOpensOne(t *testing.T) {
	w := newProjWorld(t)
	id, err := w.open(t, w.s1, "project_open", "  Rice for December ", projTarget, 30, false)
	accepted(t, err, "the treasurer opens a project")
	var name string
	var recent bool
	fixture(t, db.QueryRow(bg(), `SELECT name, opened_at > '2001-01-01' FROM projects WHERE id = $1`, id).Scan(&name, &recent), "the project")
	if name != "Rice for December" || !recent {
		t.Fatalf("WRONG — the project is %q (opened by the database's clock: %v); want Rice for December, the database's time", name, recent)
	}
}

func TestProject02_NoOneElseOpensOneAndItIsWhole(t *testing.T) {
	w := newProjWorld(t)
	_, err := w.open(t, w.borrower, "project_open", "Rice", projTarget, 30, false)
	refused(t, err, "a member with no post", refusedAs("project_open_by_officer"))
	_, err = w.open(t, w.s1, "project_open", "Rice", projTarget, 30, true)
	refused(t, err, "an act from an earlier transaction", refusedAs("project_open_same_transaction"))
	_, err = w.open(t, w.s1, "loan_application", "Rice", projTarget, 30, false)
	refused(t, err, "an act of another kind", refusedAs("project_open_act"))
	_, err = w.open(t, w.s1, "project_open", "Rice", projTarget, 0, false)
	refused(t, err, "a deadline of today", refusedAs("project_deadline_ahead"))
	_, err = w.open(t, w.s1, "project_open", "Rice", 0, 30, false)
	refused(t, err, "a target of nothing", refusedAs("project_target_positive"))
	_, err = w.open(t, w.s1, "project_open", "  ", projTarget, 30, false)
	refused(t, err, "no name", refusedAs("project_named"))
}

func TestProject03_AMemberCommitsTheirOwnSavings(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, 300000, false), "the borrower commits ₦3,000")
	if s, in := projSavings(t, w.bMem), inProject(t, p, w.bMem); s != loanSavings-300000 || in != 300000 {
		t.Fatalf("WRONG — savings %d and %d in the project; want %d and 300000", s, in, loanSavings-300000)
	}
	var actor string
	fixture(t, db.QueryRow(bg(), `SELECT actor_user_id::text FROM ledger_entries WHERE project_id = $1`, p).Scan(&actor), "the entry")
	if actor != w.borrower {
		t.Fatalf("WRONG — the commitment names %s; want the member", actor)
	}
}

func TestProject04_OnlyTheMemberWithinWhatTheyMayAndWhatItNeeds(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	outsider := w.c.s.user("Not a member")
	refused(t, w.commit(t, outsider, "project_commitment", p, 100000, false), "someone with no member record", refusedAs("project_commit_by_member"))
	refused(t, w.commit(t, w.borrower, "project_commitment", p, 100000, true), "an act from an earlier transaction", refusedAs("project_commit_same_transaction"))
	refused(t, w.commit(t, w.borrower, "loan_prepayment", p, 100000, false), "an act of another kind", refusedAs("project_commit_act"))
	refused(t, w.commit(t, w.g2, "project_commitment", p, 100000, false), "a member with no savings", refusedAs("project_commit_within_withdrawable"))
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, 800000, false), "the borrower commits ₦8,000")
	refused(t, w.commit(t, w.g1, "project_commitment", p, 300000, false), "more than the ₦2,000 still needed", refusedAs("project_commit_within_target"))
	fixture(t, one(`UPDATE members SET status = 'exited' WHERE id = $1`, w.g1Mem), "the guarantor leaves")
	refused(t, w.commit(t, w.g1, "project_commitment", p, 100000, false), "a member who has left", refusedAs("project_commit_by_member"))
}

func TestProject05_NotAfterTheDeadline(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	lapse(t, p)
	refused(t, w.commit(t, w.borrower, "project_commitment", p, 100000, false), "a project past its deadline", refusedAs("project_commit_open"))
}

func TestProject06_UnfundedAtTheDeadlineEveryoneIsRefundedOnce(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, 300000, false), "the borrower commits ₦3,000")
	accepted(t, w.commit(t, w.g1, "project_commitment", p, 200000, false), "the guarantor commits ₦2,000")
	refundRun(t)
	if in := inProject(t, p, w.bMem); in != 300000 {
		t.Fatalf("REFUNDED EARLY — %d left in the project before its deadline; want 300000", in)
	}
	lapse(t, p)
	refundRun(t)
	refundRun(t)
	if s, in := projSavings(t, w.bMem), inProject(t, p, w.bMem); s != loanSavings || in != 0 {
		t.Fatalf("NOT REFUNDED — the borrower has savings %d and %d in the project; want %d and 0", s, in, loanSavings)
	}
	if s := projSavings(t, w.g1Mem); s != 500000 {
		t.Fatalf("NOT REFUNDED — the guarantor has savings %d; want 500000", s)
	}
	var members int
	var kobo int64
	fixture(t, db.QueryRow(bg(), `SELECT members, refunded_kobo FROM project_refunds WHERE project_id = $1`, p).Scan(&members, &kobo), "the refund")
	if members != 2 || kobo != 500000 {
		t.Fatalf("WRONG REFUND — %d members, %d kobo; want 2 and 500000", members, kobo)
	}
	var entries int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM ledger_entries WHERE project_id = $1 AND actor_user_id IS NULL`, p).Scan(&entries), "the refund entries")
	if entries != 2 {
		t.Fatalf("WRONG REFUND — %d refund entries after two runs; want 2 (one per member, once)", entries)
	}
}

func TestProject07_AFundedProjectIsNotRefunded(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, projTarget, false), "the borrower funds it all")
	lapse(t, p)
	refundRun(t)
	if in := inProject(t, p, w.bMem); in != projTarget {
		t.Fatalf("REFUNDED — a funded project gave back its money: %d left; want %d", in, projTarget)
	}
}

func TestProject08_AProjectAccountMovesOnlyByAProject(t *testing.T) {
	w := newProjWorld(t)
	_, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: "2026-09-02"},
		line{acct: w.c.bank, kobo: 100000}, line{acct: w.proj, kobo: -100000, member: w.bMem})
	refused(t, err, "a contribution straight into a project account", refusedAs("member_project_line_by_project"))
}

func TestProject09_RecordsAreNeverEdited(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	refused(t, one(`UPDATE projects SET target_kobo = 1 WHERE id = $1`, p), "a project rewritten", refusedAs("project_records_immutable"))
	refused(t, one(`DELETE FROM projects WHERE id = $1`, p), "a project removed", refusedAs("project_records_immutable"))
}

func TestProject_Control_AMemberCommitsToAnOpenProject(t *testing.T) {
	w := newProjWorld(t)
	p := w.project(t)
	accepted(t, w.commit(t, w.borrower, "project_commitment", p, 100000, false), "the borrower commits ₦1,000")
}
