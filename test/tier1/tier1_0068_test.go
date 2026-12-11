//go:build tier1

// 0068 — A SOCIETY CHANGES ITS OWN RULES. An executive proposes a new value on
// their own act, with the meeting's resolution and a reason; the value is one
// the rule may take and not today's; one proposal per rule at a time; the
// society's signature count signs it, never its proposer, and it is refused at
// the start if it could never be approved; the last signature carries it out
// through the operator's setter, logged with the resolution.
package tier1

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type ruleWorld struct {
	*lworld
	sec, secMem string // an executive who does not sign
}

func newRuleWorld(t *testing.T) *ruleWorld {
	t.Helper()
	w := &ruleWorld{lworld: newLoanWorld(t)}
	w.sec = w.c.s.user("Secretary (not a signatory)")
	w.secMem = w.c.s.member(w.sec)
	fixture(t, w.c.s.appoint(w.secMem, "secretary", false, "2020-01-01", ""), "the secretary's appointment")
	fixture(t, one(`UPDATE members SET status = 'active' WHERE id = $1`, w.secMem), "an active secretary")
	fixture(t, one(`UPDATE societies SET signatures_required = 2, withdrawal_request_days = 7 WHERE id = $1`, w.c.s.id), "two signatures, seven days")
	return w
}

type ruleProposal struct {
	setting, ref, date, reason string
	value                      any
}

func ruleDays(v int64) ruleProposal {
	return ruleProposal{setting: "withdrawal_request_days", value: v, ref: "AGM-2026-11", date: "2026-11-30", reason: "members asked for longer"}
}

func (w *ruleWorld) propose(t *testing.T, actor, kind string, p ruleProposal, apart bool) (string, error) {
	var id string
	err := actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		return x.QueryRow(bg(), `SELECT rule_change_propose($1, $2, $3, $4, nullif($5, ''), nullif($6, '')::date, nullif($7, ''))`,
			w.c.s.id, a, p.setting, p.value, p.ref, p.date, p.reason).Scan(&id)
	})
	return id, err
}

func (w *ruleWorld) requestDays(t *testing.T) int {
	t.Helper()
	var d int
	fixture(t, db.QueryRow(bg(), `SELECT withdrawal_request_days FROM societies WHERE id = $1`, w.c.s.id).Scan(&d), "the request days")
	return d
}

func TestRuleChange01_TheLastSignatureChangesTheRule(t *testing.T) {
	w := newRuleWorld(t)
	req, err := w.propose(t, w.sec, "rule_change_proposal", ruleDays(10), false)
	accepted(t, err, "the secretary proposes ten days")
	var required int
	var raiser, kind string
	fixture(t, db.QueryRow(bg(), `SELECT required, raised_by_user_id::text, kind::text FROM approval_requests WHERE id = $1`, req).Scan(&required, &raiser, &kind), "the request")
	if required != 2 || raiser != w.sec || kind != "rule_change" {
		t.Fatalf("WRONG REQUEST — %d signatures, raised by %s, kind %s; want 2, the secretary, rule_change", required, raiser, kind)
	}
	accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	if d := w.requestDays(t); d != 7 {
		t.Fatalf("CHANGED EARLY — %d days after one of two signatures; want 7", d)
	}
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	if d := w.requestDays(t); d != 10 {
		t.Fatalf("NOT CHANGED — %d days after the last signature; want 10", d)
	}
	var ref, op, login string
	if err := db.QueryRow(bg(), `SELECT resolution_ref, operator_name, server_login FROM society_settings_log
		WHERE society_id = $1 AND setting = 'withdrawal_request_days' ORDER BY at DESC LIMIT 1`, w.c.s.id).Scan(&ref, &op, &login); err != nil {
		t.Fatalf("NOT LOGGED — no settings log row: %v", err)
	}
	if ref != "AGM-2026-11" || !strings.Contains(op, "Secretary") || !strings.HasPrefix(login, "society request RULE-") {
		t.Fatalf("WRONG LOG — %q, %q, %q; want the resolution, the proposer, the request", ref, op, login)
	}
}

func TestRuleChange02_OnlyAnExecutiveProposesOnTheirOwnAct(t *testing.T) {
	w := newRuleWorld(t)
	_, err := w.propose(t, w.borrower, "rule_change_proposal", ruleDays(10), false)
	refused(t, err, "a member who holds no post", refusedAs("rule_change_by_officer"))
	_, err = w.propose(t, w.sec, "monthly_target", ruleDays(10), false)
	refused(t, err, "another act's kind", refusedAs("rule_change_act"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleDays(10), true)
	refused(t, err, "an act from another transaction", refusedAs("rule_change_same_transaction"))
}

func TestRuleChange03_TheValueIsOneTheRuleMayTake(t *testing.T) {
	w := newRuleWorld(t)
	_, err := w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "withdrawal_quorum", value: int64(1), ref: "R1", date: "2026-11-30", reason: "fewer"}, false)
	refused(t, err, "one signature", refusedAs("rule_change_quorum_at_least_two"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "signature_count", value: int64(1), ref: "R1", date: "2026-11-30", reason: "fewer"}, false)
	refused(t, err, "one signature for decisions", refusedAs("rule_change_quorum_at_least_two"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleDays(0), false)
	refused(t, err, "a request open no days", refusedAs("rule_change_days_sane"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "account_floor", value: int64(-1), ref: "R1", date: "2026-11-30", reason: "less"}, false)
	refused(t, err, "a negative floor", refusedAs("rule_change_not_negative"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "id_prefix", value: int64(5), ref: "R1", date: "2026-11-30", reason: "rename"}, false)
	refused(t, err, "a setting the society does not set", refusedAs("rule_change_setting_known"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleDays(7), false)
	refused(t, err, "today's value", refusedAs("rule_change_no_change"))
}

func TestRuleChange04_TheResolutionIsNamedDatedAndExplained(t *testing.T) {
	w := newRuleWorld(t)
	p := ruleDays(10)
	p.ref = "   " // blank, not missing: the rule, not the column, refuses it
	_, err := w.propose(t, w.sec, "rule_change_proposal", p, false)
	refused(t, err, "no resolution reference", refusedAs("rule_change_resolution"))
	p = ruleDays(10)
	p.date = "2099-01-01"
	_, err = w.propose(t, w.sec, "rule_change_proposal", p, false)
	refused(t, err, "a resolution dated in the future", refusedAs("rule_change_resolution_not_future"))
	p = ruleDays(10)
	p.reason = "   "
	_, err = w.propose(t, w.sec, "rule_change_proposal", p, false)
	refused(t, err, "no reason", refusedAs("rule_change_reason"))
}

func TestRuleChange05_OneProposalPerRuleAtATime(t *testing.T) {
	w := newRuleWorld(t)
	req, err := w.propose(t, w.sec, "rule_change_proposal", ruleDays(10), false)
	fixture(t, err, "the first proposal")
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleDays(14), false)
	refused(t, err, "a second change to the same rule while the first waits", refusedAs("rule_change_one_at_a_time"))
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "guard_threshold", value: int64(5000000), ref: "R2", date: "2026-11-30", reason: "lower friction"}, false)
	accepted(t, err, "a change to another rule")
	fixture(t, onStepUp(t, "approval_rejections", "approval_rejection", w.s1,
		"request_id, member_id, user_id, post_at_rejection, reason, note", req, w.s1Mem, w.s1, "treasurer", "documents_missing", "the minutes are not attached"), "the first is rejected")
	_, err = w.propose(t, w.sec, "rule_change_proposal", ruleDays(14), false)
	accepted(t, err, "once the first is decided, a new proposal")
}

func TestRuleChange06_AChangeThatCouldNeverBeApprovedIsRefusedAtTheStart(t *testing.T) {
	w := newRuleWorld(t)
	// The treasurer proposes: only the chairman may sign it, and two are needed.
	_, err := w.propose(t, w.s1, "rule_change_proposal", ruleDays(10), false)
	refused(t, err, "a proposal only one signatory may sign", refusedAs("rule_change_cannot_reach_quorum"))
}

func TestRuleChange_Control_AChangeIsProposed(t *testing.T) {
	w := newRuleWorld(t)
	_, err := w.propose(t, w.sec, "rule_change_proposal", ruleDays(10), false)
	accepted(t, err, "the secretary proposes ten days")
}
