//go:build tier1

// 0069 — A SOCIETY'S WITHDRAWAL LIMITS. A request above the society's
// per-request limit is refused; a member's requests this month (waiting or
// approved, never rejected) plus this one stay within the monthly limit; the
// society sets either through its own rule change, and 0 means none.
package tier1

import "testing"

func newLimitWorld(t *testing.T) *ruleWorld {
	t.Helper()
	w := newRuleWorld(t)
	w.c.s.readyToWithdraw(w.g1Mem, 0)
	return w
}

func setCap(t *testing.T, society, which string, kobo int64) error {
	t.Helper()
	_, err := db.Exec(bg(), `SELECT operator_set_withdrawal_cap_`+which+`($1, $2, $3, $4, 'Minutes 2026/20', current_date, 'the members agreed a limit')`,
		society, kobo, opName, opHost)
	return err
}

func (w *ruleWorld) ask(kobo int64) (string, error) {
	return w.c.s.withdrawalRequest(wreq{member: w.g1Mem, amount: kobo, topUp: true})
}

func TestWithdrawLimit01_ARequestAboveTheSocietysLimitIsRefused(t *testing.T) {
	w := newLimitWorld(t)
	fixture(t, setCap(t, w.c.s.id, "request", 100000), "a limit of ₦1,000 a request")
	_, err := w.ask(100001)
	refused(t, err, "a request one kobo above the limit", refusedAs("withdrawal_over_request_limit"))
	_, err = w.ask(100000)
	accepted(t, err, "a request at the limit")
}

func TestWithdrawLimit02_AMonthsRequestsStayWithinTheMonthlyLimit(t *testing.T) {
	w := newLimitWorld(t)
	fixture(t, setCap(t, w.c.s.id, "month", 150000), "a limit of ₦1,500 a month")
	_, err := w.ask(100000)
	accepted(t, err, "₦1,000 this month")
	_, err = w.ask(60000)
	refused(t, err, "₦600 more: ₦1,600 this month", refusedAs("withdrawal_over_month_limit"))
	_, err = w.ask(50000)
	accepted(t, err, "₦500 more: exactly the limit")
}

func TestWithdrawLimit03_ARejectedRequestDoesNotCountAgainstTheMonth(t *testing.T) {
	w := newLimitWorld(t)
	fixture(t, setCap(t, w.c.s.id, "month", 150000), "a limit of ₦1,500 a month")
	first, err := w.ask(100000)
	fixture(t, err, "₦1,000 this month")
	fixture(t, onStepUp(t, "approval_rejections", "approval_rejection", w.s1,
		"request_id, member_id, user_id, post_at_rejection, reason, note", first, w.s1Mem, w.s1, "treasurer", "documents_missing", "no form"), "the first is rejected")
	_, err = w.ask(100000)
	accepted(t, err, "₦1,000 again once the first was rejected")
}

func TestWithdrawLimit04_TheSocietySetsItsLimitsThroughItsOwnRuleChange(t *testing.T) {
	w := newLimitWorld(t)
	read := func() *int64 {
		var v *int64
		fixture(t, db.QueryRow(bg(), `SELECT withdrawal_cap_request_kobo FROM societies WHERE id = $1`, w.c.s.id).Scan(&v), "the limit")
		return v
	}
	approve := func(kobo int64) {
		req, err := w.propose(t, w.sec, "rule_change_proposal", ruleProposal{setting: "withdrawal_cap_request", value: kobo,
			ref: "AGM-2026-12", date: "2026-11-30", reason: "the members agreed"}, false)
		accepted(t, err, "the secretary proposes a limit")
		accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
		accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	}
	approve(50000)
	if v := read(); v == nil || *v != 50000 {
		t.Fatalf("NOT SET — the limit after approval is %v; want 50000", v)
	}
	approve(0)
	if v := read(); v != nil {
		t.Fatalf("NOT LIFTED — a limit of 0 left %d; want none", *v)
	}
}

func TestWithdrawLimit_Control_ARequestWithinTheLimitsIsRaised(t *testing.T) {
	w := newLimitWorld(t)
	fixture(t, setCap(t, w.c.s.id, "request", 100000), "a per-request limit")
	fixture(t, setCap(t, w.c.s.id, "month", 300000), "a monthly limit")
	_, err := w.ask(50000)
	accepted(t, err, "₦500, well within both")
}
