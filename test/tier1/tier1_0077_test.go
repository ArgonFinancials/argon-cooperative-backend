//go:build tier1

// 0077 — A SOCIETY'S CONTRIBUTION AND PROJECT RULES. Through its own rule
// change a society sets its monthly target, the day contributions are due,
// how many days before it the society reminds everyone short by itself, the
// signatures a project payout needs and a new project's default deadline;
// each within its bounds, 0 clearing. On its day the society reminds every
// active member short of the month's target, once; nothing else writes a
// reminder without an executive's act.
package tier1

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (w *targetWorld) proposeRule(t *testing.T, setting string, value int64) (string, error) {
	fixture(t, one(`UPDATE societies SET signatures_required = 2 WHERE id = $1`, w.c.s.id), "two signatures")
	var id string
	err := actThen(t, w.sec, "rule_change_proposal", false, func(x pgx.Tx, a string) error {
		return x.QueryRow(bg(), `SELECT rule_change_propose($1, $2, $3, $4, 'AGM-2026-12', '2026-11-30', 'the members agreed')`,
			w.c.s.id, a, setting, value).Scan(&id)
	})
	return id, err
}

func (w *targetWorld) ruleApproved(t *testing.T, setting string, value int64) {
	t.Helper()
	req, err := w.proposeRule(t, setting, value)
	accepted(t, err, fmt.Sprintf("the secretary proposes %s = %d", setting, value))
	accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
}

// setRule: the operator's setter, for a fixture.
func setRule(t *testing.T, society, setting string, value int64) {
	t.Helper()
	fixture(t, one(`SELECT operator_set_society_rule($1, $2, $3, 'Test Operator', 'test', 'AGM-1', '2026-01-01', 'fixture')`,
		society, setting, value), "the operator sets "+setting)
}

func (w *targetWorld) col(t *testing.T, column string) *int64 {
	t.Helper()
	var v *int64
	fixture(t, db.QueryRow(bg(), `SELECT `+column+`::bigint FROM societies WHERE id = $1`, w.c.s.id).Scan(&v), column)
	return v
}

// onDay: a connection whose clock reads `day` of this month at noon in Lagos.
func onDay(t *testing.T, day int) *pgxpool.Conn {
	t.Helper()
	c, err := db.Acquire(bg())
	fixture(t, err, "a connection")
	t.Cleanup(func() { c.Exec(bg(), `RESET argon.test_now`); c.Release() })
	var first time.Time
	fixture(t, c.QueryRow(bg(), `SELECT date_trunc('month', (now() AT TIME ZONE 'Africa/Lagos'))::date::timestamp`).Scan(&first), "this month")
	at := time.Date(first.Year(), first.Month(), day, 11, 0, 0, 0, time.UTC) // noon WAT
	_, err = c.Exec(bg(), `SELECT set_config('argon.test_now', $1, false)`, at.Format(time.RFC3339))
	fixture(t, err, "the clock")
	return c
}

func remindDue(t *testing.T, c *pgxpool.Conn, society string) (int, error) {
	var n int
	err := c.QueryRow(bg(), `SELECT contribution_remind_due($1)`, society).Scan(&n)
	return n, err
}

func (w *targetWorld) autoReminders(t *testing.T, member string) (n int, shortfall int64) {
	t.Helper()
	fixture(t, db.QueryRow(bg(), `SELECT count(*), coalesce(max(shortfall_kobo), 0) FROM contribution_reminders
		WHERE member_id = $1 AND act_id IS NULL`, member).Scan(&n, &shortfall), "the member's automatic reminders")
	return n, shortfall
}

func TestContribRule01_TheSocietySetsItsContributionAndProjectRules(t *testing.T) {
	w := newTargetWorld(t)
	for _, c := range []struct {
		setting, column string
		value           int64
	}{{"monthly_target", "monthly_target_kobo", 500000}, {"contribution_due_day", "contribution_due_day", 12},
		{"contribution_reminder_days", "contribution_reminder_days", 2}, {"project_payout_quorum", "project_payout_signatures_required", 3},
		{"project_deadline_days", "project_deadline_days", 30}} {
		w.ruleApproved(t, c.setting, c.value)
		if got := w.col(t, c.column); got == nil || *got != c.value {
			t.Fatalf("NOT CHANGED — %s is %v after the signatories approved %d", c.column, got, c.value)
		}
	}
	w.ruleApproved(t, "contribution_due_day", 0)
	if got := w.col(t, "contribution_due_day"); got != nil {
		t.Fatalf("NOT CLEARED — contribution_due_day is %d after 0 was approved; want no due day", *got)
	}
	var logged int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM society_settings_log WHERE society_id = $1 AND setting = 'contribution_due_day'
		AND resolution_ref = 'AGM-2026-12'`, w.c.s.id).Scan(&logged), "the log")
	if logged != 2 {
		t.Fatalf("NOT LOGGED — %d due-day changes logged with the resolution; want 2", logged)
	}
}

func TestContribRule02_EachWithinItsBounds(t *testing.T) {
	w := newTargetWorld(t)
	for _, c := range []struct {
		setting string
		value   int64
		code    string
	}{
		{"monthly_target", 0, "rule_change_target_positive"},
		{"contribution_due_day", 29, "rule_change_due_day_sane"},
		{"contribution_due_day", -1, "rule_change_due_day_sane"},
		{"contribution_reminder_days", 28, "rule_change_reminder_days_sane"},
		{"contribution_reminder_days", -1, "rule_change_reminder_days_sane"},
		{"project_payout_quorum", 1, "rule_change_quorum_at_least_two"},
		{"project_payout_quorum", 10, "rule_change_quorum_at_least_two"},
		{"project_deadline_days", 367, "rule_change_deadline_days_sane"},
		{"project_deadline_days", -1, "rule_change_deadline_days_sane"},
	} {
		_, err := w.proposeRule(t, c.setting, c.value)
		refused(t, err, fmt.Sprintf("%s = %d", c.setting, c.value), refusedAs(c.code))
	}
}

func TestContribRule03_OnItsDayTheSocietyRemindsEveryoneShortOnce(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	setRule(t, w.c.s.id, "contribution_due_day", 12)
	setRule(t, w.c.s.id, "contribution_reminder_days", 2)
	w.contribute(t, w.g1Mem, 500000)
	w.contribute(t, w.g2Mem, 200000)

	n, err := remindDue(t, onDay(t, 11), w.c.s.id)
	accepted(t, err, "the run on the 11th")
	if n != 0 {
		t.Fatalf("REMINDED ON THE WRONG DAY — %d reminders on the 11th; the society reminds on the 10th (due the 12th, 2 days before)", n)
	}
	ten := onDay(t, 10)
	n, err = remindDue(t, ten, w.c.s.id)
	accepted(t, err, "the run on the 10th")
	if got, _ := w.autoReminders(t, w.g1Mem); got != 0 {
		t.Fatalf("REMINDED THE PAID — the first guarantor paid the ₦5,000 and has %d reminders", got)
	}
	if got, short := w.autoReminders(t, w.g2Mem); got != 1 || short != 300000 {
		t.Fatalf("NOT REMINDED — the second guarantor, ₦3,000 short: %d reminders, shortfall %d; want one of 300000", got, short)
	}
	if got, short := w.autoReminders(t, w.bMem); got != 1 || short != 500000 {
		t.Fatalf("NOT REMINDED — the borrower, who paid nothing: %d reminders, shortfall %d; want one of 500000", got, short)
	}
	if n < 2 {
		t.Fatalf("MISCOUNTED — the run says %d reminded; at least the two short members were", n)
	}
	again, err := remindDue(t, ten, w.c.s.id)
	accepted(t, err, "a second run on the 10th")
	if again != 0 {
		t.Fatalf("TWICE — a second run the same day reminded %d more", again)
	}
}

func TestContribRule04_TheReminderDayIsTheDueDayLessItsDaysNeverBeforeTheFirst(t *testing.T) {
	w := newTargetWorld(t)
	day := func(on string) string {
		var d *string
		fixture(t, db.QueryRow(bg(), `SELECT contribution_reminder_day($1, $2::date)::text`, w.c.s.id, on).Scan(&d), "the reminder day")
		if d == nil {
			return "none"
		}
		return *d
	}
	if got := day("2026-12-20"); got != "none" {
		t.Fatalf("A DAY WITH NO RULE — %s; want none until the society sets a due day and reminder days", got)
	}
	setRule(t, w.c.s.id, "contribution_due_day", 12)
	setRule(t, w.c.s.id, "contribution_reminder_days", 2)
	if got := day("2026-12-20"); got != "2026-12-10" {
		t.Fatalf("WRONG DAY — %s; due the 12th, 2 days before, is the 10th", got)
	}
	setRule(t, w.c.s.id, "contribution_due_day", 3)
	setRule(t, w.c.s.id, "contribution_reminder_days", 5)
	if got := day("2026-12-20"); got != "2026-12-01" {
		t.Fatalf("BEFORE THE FIRST — %s; due the 3rd, 5 days before, is the 1st", got)
	}
}

func TestContribRule05_NoReminderWithoutAnActButTheDaysOwnRun(t *testing.T) {
	w := newTargetWorld(t)
	fixture(t, one(`UPDATE societies SET monthly_target_kobo = 500000 WHERE id = $1`, w.c.s.id), "a ₦5,000 target")
	const bare = `INSERT INTO contribution_reminders (act_id, society_id, member_id, month, on_day, target_kobo, shortfall_kobo)
		VALUES (NULL, $1, $2, '2000-01-01', '2000-01-01', 1, 1)`
	refused(t, one(bare, w.c.s.id, w.bMem), "a reminder with no act and no run", refusedAs("contribution_reminder_act"))
	fixture(t, one(`INSERT INTO contribution_reminder_runs (society_id, on_day) VALUES ($1, lagos_today())`, w.c.s.id), "a run, in its own transaction")
	refused(t, one(bare, w.c.s.id, w.bMem), "a reminder with no act, the day's run already over", refusedAs("contribution_reminder_act"))
	other := newTargetWorld(t)
	refused(t, tx(func(x pgx.Tx) error {
		if _, err := x.Exec(bg(), `INSERT INTO contribution_reminder_runs (society_id, on_day) VALUES ($1, lagos_today())`, other.c.s.id); err != nil {
			return err
		}
		_, err := x.Exec(bg(), bare, w.c.s.id, w.bMem)
		return err
	}), "a reminder with no act, under another society's run", refusedAs("contribution_reminder_act"))
}

func TestContribRule06_AProjectPayoutNeedsTheSocietysOwnCount(t *testing.T) {
	w := newPayWorld(t)
	w.ready(t)
	setRule(t, w.c.s.id, "project_payout_quorum", 3)
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the secretary asks for the payout")
	var required int
	fixture(t, db.QueryRow(bg(), `SELECT required FROM approval_requests WHERE id = $1`, req).Scan(&required), "the request")
	if required != 3 {
		t.Fatalf("THE WITHDRAWAL COUNT — the payout needs %d signatures; the society set 3 for project payouts", required)
	}
}

func TestContribRule_Control_ADueDayIsSet(t *testing.T) {
	w := newTargetWorld(t)
	w.ruleApproved(t, "contribution_due_day", 12)
}
