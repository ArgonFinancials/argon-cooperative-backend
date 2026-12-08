//go:build tier1

// 0064 — A MONTHLY CONTRIBUTION TARGET PER SOCIETY, AND REMINDING WHO IS SHORT.
// Staff set it on the society's resolution; a current signatory changes it on
// their own act with a reason, recorded with who. Any current officer reminds
// an active member who is short this month, once a day at most, the shortfall
// the database's.
package tier1

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

type targetWorld struct {
	*lworld
	sec, secMem string // the secretary: an officer who does not sign
	day, month  string // Lagos today, and the first of its month
}

func newTargetWorld(t *testing.T) *targetWorld {
	t.Helper()
	w := &targetWorld{lworld: newLoanWorld(t)}
	w.sec = w.c.s.user("Secretary (not a signatory)")
	w.secMem = w.c.s.member(w.sec)
	fixture(t, w.c.s.appoint(w.secMem, "secretary", false, "2020-01-01", ""), "the secretary's appointment")
	fixture(t, one(`UPDATE members SET status = 'active' WHERE id = $1`, w.secMem), "an active secretary")
	for _, m := range []string{w.bMem, w.g1Mem, w.g2Mem} {
		fixture(t, one(`UPDATE members SET status = 'active' WHERE id = $1`, m), "an active member")
	}
	fixture(t, db.QueryRow(bg(), `SELECT ((auth_now() AT TIME ZONE 'Africa/Lagos')::date)::text,
		(date_trunc('month', (auth_now() AT TIME ZONE 'Africa/Lagos')::date)::date)::text`).Scan(&w.day, &w.month), "Lagos today")
	return w
}

// actThen: an act of kind by actor, then write(act) — in one transaction, or
// the act committed first (apart).
func actThen(t *testing.T, actor, kind string, apart bool, write func(x pgx.Tx, act string) error) error {
	t.Helper()
	proof := stepUp(t, actor, kind)
	const act = `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ($1, $2, $3) RETURNING id`
	if apart {
		var a string
		if err := db.QueryRow(bg(), act, kind, actor, proof).Scan(&a); err != nil {
			t.Fatalf("FIXTURE: the act: %v", err)
		}
		return tx(func(x pgx.Tx) error { return write(x, a) })
	}
	return tx(func(x pgx.Tx) error {
		var a string
		if err := x.QueryRow(bg(), act, kind, actor, proof).Scan(&a); err != nil {
			return fmt.Errorf("FIXTURE: the act: %w", err)
		}
		return write(x, a)
	})
}

func (w *targetWorld) change(t *testing.T, actor string, kobo int64, reason string, apart bool) error {
	return actThen(t, actor, "monthly_target", apart, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `INSERT INTO monthly_target_changes (act_id, society_id, new_kobo, reason) VALUES ($1, $2, $3, $4)`, a, w.c.s.id, kobo, reason)
		return err
	})
}

// remind: the caller's values for month, day and shortfall are junk the
// database must replace.
func (w *targetWorld) remind(t *testing.T, actor, member string) error {
	return actThen(t, actor, "contribution_reminder", false, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `INSERT INTO contribution_reminders (act_id, society_id, member_id, month, on_day, target_kobo, shortfall_kobo)
			VALUES ($1, $2, $3, '2000-01-01', '2000-01-01', 1, 1)`, a, w.c.s.id, member)
		return err
	})
}

func (w *targetWorld) contribute(t *testing.T, member string, kobo int64) {
	t.Helper()
	_, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: w.day},
		line{acct: w.c.bank, kobo: kobo}, line{acct: w.c.savings, kobo: -kobo, member: member})
	fixture(t, err, "a contribution today")
}

func (w *targetWorld) target(t *testing.T) int64 {
	t.Helper()
	var k *int64
	fixture(t, db.QueryRow(bg(), `SELECT monthly_target_kobo FROM societies WHERE id = $1`, w.c.s.id).Scan(&k), "the target")
	if k == nil {
		return 0
	}
	return *k
}

const targetWhy = "The general meeting agreed ₦5,000 a month from January"

func TestTarget01_ASignatoryChangesItOnTheirOwnActAndIsRecorded(t *testing.T) {
	w := newTargetWorld(t)
	accepted(t, w.change(t, w.s1, 500000, targetWhy, false), "a signatory sets ₦5,000")
	if got := w.target(t); got != 500000 {
		t.Fatalf("NOT SET — the society's target is %d kobo; want 500000", got)
	}
	var setting, newValue, reason string
	var by *string
	if err := db.QueryRow(bg(), `SELECT setting, new_value, coalesce(reason, ''), signatory_user_id::text FROM society_settings_log
		WHERE society_id = $1 ORDER BY at DESC, id DESC LIMIT 1`, w.c.s.id).Scan(&setting, &newValue, &reason, &by); err != nil {
		t.Fatalf("NOT RECORDED — no change in the society's settings log: %v", err)
	}
	if setting != "monthly_target_kobo" || newValue != "500000" || reason != targetWhy || by == nil || *by != w.s1 {
		t.Fatalf("NOT RECORDED — the log reads %s = %s (%q) by %v; want monthly_target_kobo = 500000, the reason, by the signatory", setting, newValue, reason, by)
	}
}

func TestTarget02_NoOneElseChangesIt(t *testing.T) {
	w := newTargetWorld(t)
	refused(t, w.change(t, w.sec, 500000, targetWhy, false), "an officer who does not sign", refusedAs("monthly_target_by_signatory"))
	refused(t, w.change(t, w.borrower, 500000, targetWhy, false), "a member with no post", refusedAs("monthly_target_by_signatory"))
	refused(t, w.change(t, w.s1, 500000, targetWhy, true), "a signatory's act from an earlier transaction", refusedAs("monthly_target_same_transaction"))
	refused(t, w.change(t, w.s1, 500000, "because", false), "no reason worth the name", refusedAs("monthly_target_reason"))
	refused(t, w.change(t, w.s1, 0, targetWhy, false), "a target of nothing", refusedAs("monthly_target_positive"))
	if got := w.target(t); got != 0 {
		t.Fatalf("CHANGED — the target is %d after only refusals", got)
	}
}

func TestTarget03_AReminderGoesToTheShortWithTheDatabasesShortfall(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	w.contribute(t, w.g1Mem, 500000)
	w.contribute(t, w.g2Mem, 200000)
	accepted(t, w.remind(t, w.sec, w.bMem), "the borrower, who has paid nothing this month")
	accepted(t, w.remind(t, w.sec, w.g2Mem), "a member who has paid ₦2,000")
	refused(t, w.remind(t, w.sec, w.g1Mem), "a member who has paid the target", refusedAs("contribution_reminder_only_short"))
	for member, want := range map[string]int64{w.bMem: 500000, w.g2Mem: 300000} {
		var month, day string
		var short int64
		fixture(t, db.QueryRow(bg(), `SELECT month::text, on_day::text, shortfall_kobo FROM contribution_reminders WHERE member_id = $1`, member).
			Scan(&month, &day, &short), "the reminder")
		if month != w.month || day != w.day || short != want {
			t.Fatalf("WRONG REMINDER — %s, %s, short %d; want %s, %s, short %d (the database's, not the caller's)", month, day, short, w.month, w.day, want)
		}
	}
}

func TestTarget04_OnceADay(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	accepted(t, w.remind(t, w.sec, w.bMem), "the first reminder today")
	refused(t, w.remind(t, w.s1, w.bMem), "a second reminder the same day", want{codes: []string{"23505"}, constraint: "contribution_reminder_once_a_day"})
}

func TestTarget05_AnOfficerRemindsAnActiveMemberOfATargetedSociety(t *testing.T) {
	w := newTargetWorld(t)
	refused(t, w.remind(t, w.sec, w.bMem), "a reminder with no target set", refusedAs("contribution_reminder_needs_target"))
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	refused(t, w.remind(t, w.g1, w.bMem), "a reminder from a member with no post", refusedAs("contribution_reminder_by_officer"))
	fixture(t, one(`UPDATE members SET status = 'exited' WHERE id = $1`, w.g2Mem), "an exited member")
	refused(t, w.remind(t, w.sec, w.g2Mem), "a reminder to an exited member", refusedAs("contribution_reminder_to_member"))
}

func TestTarget06_RecordsAreNeverEdited(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	accepted(t, w.remind(t, w.sec, w.bMem), "a reminder")
	refused(t, one(`UPDATE contribution_reminders SET shortfall_kobo = 1 WHERE member_id = $1`, w.bMem), "a reminder rewritten", refusedAs("monthly_target_records_immutable"))
	refused(t, one(`DELETE FROM contribution_reminders WHERE member_id = $1`, w.bMem), "a reminder removed", refusedAs("monthly_target_records_immutable"))
}

func TestTarget07_StaffSetItOnTheSocietysResolution(t *testing.T) {
	w := newTargetWorld(t)
	accepted(t, one(`SELECT operator_set_monthly_target($1, 400000, $2, $3, 'Minutes 2026/9', current_date, 'The founding meeting set ₦4,000 a month')`,
		w.c.s.id, opName, opHost), "the operator sets ₦4,000 on the founding resolution")
	var op *string
	if err := db.QueryRow(bg(), `SELECT operator_name FROM society_settings_log WHERE society_id = $1 AND setting = 'monthly_target_kobo'
		ORDER BY at DESC, id DESC LIMIT 1`, w.c.s.id).Scan(&op); err != nil {
		t.Fatalf("NOT RECORDED — the operator's target is not in the settings log: %v", err)
	}
	if got := w.target(t); got != 400000 || op == nil || *op != opName {
		t.Fatalf("NOT SET — the target %d, logged by %v; want 400000 by the operator", got, op)
	}
}

func TestTarget_Control_AnOfficerRemindsAShortMember(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	accepted(t, w.remind(t, w.sec, w.bMem), "the secretary reminds a member who has paid nothing this month")
}
