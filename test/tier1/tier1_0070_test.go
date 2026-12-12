//go:build tier1

// 0070 — A SOCIETY'S LOAN RULES. Through its own rule change a society sets a
// loan product's rate, longest term, guarantors and savings multiple (a
// product of its own, named), and how many months a member belongs before
// applying; each within its bounds; one waiting change per rule and product.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

type loanRuleWorld struct {
	*flatWorld
	sec, secMem string
}

func newLoanRuleWorld(t *testing.T) *loanRuleWorld {
	t.Helper()
	w := &loanRuleWorld{flatWorld: newFlatWorld(t)}
	w.sec = w.c.s.user("Secretary (not a signatory)")
	w.secMem = w.c.s.member(w.sec)
	fixture(t, w.c.s.appoint(w.secMem, "secretary", false, "2020-01-01", ""), "the secretary's appointment")
	fixture(t, one(`UPDATE members SET status = 'active' WHERE id = $1`, w.secMem), "an active secretary")
	fixture(t, one(`UPDATE societies SET signatures_required = 2 WHERE id = $1`, w.c.s.id), "two signatures")
	return w
}

func (w *loanRuleWorld) propose(t *testing.T, setting string, value int64, product any) (string, error) {
	var id string
	err := actThen(t, w.sec, "rule_change_proposal", false, func(x pgx.Tx, a string) error {
		return x.QueryRow(bg(), `SELECT rule_change_propose($1, $2, $3, $4, 'AGM-2026-12', '2026-11-30', 'the members agreed', $5)`,
			w.c.s.id, a, setting, value, product).Scan(&id)
	})
	return id, err
}

func (w *loanRuleWorld) approve(t *testing.T, req string) {
	t.Helper()
	accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
}

func TestLendingRule01_TheSocietyChangesALoanProductsTerms(t *testing.T) {
	w := newLoanRuleWorld(t)
	for _, c := range []struct {
		setting, col string
		value        int64
	}{{"loan_rate_bp", "interest_rate_bp", 500}, {"loan_max_term_months", "max_term_months", 24},
		{"loan_guarantors", "guarantors_required", 1}, {"loan_savings_multiple_pct", "savings_multiple_pct", 200}} {
		req, err := w.propose(t, c.setting, c.value, w.product)
		accepted(t, err, "the secretary proposes "+c.setting)
		w.approve(t, req)
		var got int64
		fixture(t, db.QueryRow(bg(), `SELECT `+c.col+`::bigint FROM loan_products WHERE id = $1`, w.product).Scan(&got), "the product")
		if got != c.value {
			t.Fatalf("NOT CHANGED — %s is %d after approval; want %d", c.col, got, c.value)
		}
	}
	var logged string
	fixture(t, db.QueryRow(bg(), `SELECT new_value FROM society_settings_log WHERE society_id = $1 AND setting = 'loan_rate_bp'`, w.c.s.id).Scan(&logged), "the log")
	if logged != "flat: 500" {
		t.Fatalf("WRONG LOG — %q; want the product's code and the value", logged)
	}
}

func TestLendingRule02_AProductTermNamesOneOfTheSocietysProducts(t *testing.T) {
	w := newLoanRuleWorld(t)
	_, err := w.propose(t, "loan_rate_bp", 500, nil)
	refused(t, err, "a rate with no product", refusedAs("rule_change_product"))
	other := newFlatWorld(t)
	_, err = w.propose(t, "loan_rate_bp", 500, other.product)
	refused(t, err, "another society's product", refusedAs("rule_change_product"))
	_, err = w.propose(t, "withdrawal_request_days", 10, w.product)
	refused(t, err, "a society rule named on a product", refusedAs("rule_change_product"))
}

func TestLendingRule03_LoanRulesStayWithinTheirBounds(t *testing.T) {
	w := newLoanRuleWorld(t)
	for _, c := range []struct {
		setting string
		value   int64
		product any
		code    string
	}{{"loan_rate_bp", 10001, w.product, "rule_change_rate_sane"}, {"loan_max_term_months", 0, w.product, "rule_change_term_sane"},
		{"loan_guarantors", 10, w.product, "rule_change_guarantors_sane"}, {"loan_savings_multiple_pct", 0, w.product, "rule_change_multiple_sane"},
		{"loan_min_membership_months", 121, nil, "rule_change_membership_sane"}} {
		_, err := w.propose(t, c.setting, c.value, c.product)
		refused(t, err, c.setting+" out of bounds", refusedAs(c.code))
	}
}

func joinedMonthsAgo(t *testing.T, member string, months int) {
	t.Helper()
	fixture(t, one(`UPDATE members SET joined_on = (lagos_today() - make_interval(months => $2))::date WHERE id = $1`, member, months), "the borrower's joining date")
}

func TestLendingRule04_AMemberWhoJoinedTooRecentlyDoesNotApply(t *testing.T) {
	w := newLoanRuleWorld(t)
	_, err := db.Exec(bg(), `SELECT operator_set_loan_min_membership($1, 6, $2, $3, 'Minutes 2026/21', current_date, 'six months first')`, w.c.s.id, opName, opHost)
	fixture(t, err, "six months' membership before borrowing")
	joinedMonthsAgo(t, w.bMem, 1)
	_, err = w.apply(t, application{asks: w.both()})
	refused(t, err, "a member of one month", refusedAs("loan_membership_too_short"))
	joinedMonthsAgo(t, w.bMem, 6)
	_, err = w.apply(t, application{asks: w.both()})
	accepted(t, err, "a member of exactly six months")
}

func TestLendingRule05_OneWaitingChangePerRuleAndProduct(t *testing.T) {
	w := newLoanRuleWorld(t)
	_, err := w.propose(t, "loan_rate_bp", 500, w.product)
	fixture(t, err, "the first proposal")
	_, err = w.propose(t, "loan_rate_bp", 700, w.product)
	refused(t, err, "a second rate for the same product while the first waits", refusedAs("rule_change_one_at_a_time"))
	var second string
	fixture(t, db.QueryRow(bg(), `INSERT INTO loan_products (society_id, code, name, max_term_months, guarantors_required,
		savings_multiple_pct, interest_rate_bp, allows_prepayment) VALUES ($1, 'emergency', 'Emergency loan', 6, 1, 100, 0, true) RETURNING id`, w.c.s.id).Scan(&second), "a second product")
	_, err = w.propose(t, "loan_rate_bp", 300, second)
	accepted(t, err, "a rate for another product")
}

func TestLendingRule_Control_AnApplicationIsTaken(t *testing.T) {
	w := newLoanRuleWorld(t)
	_, err := w.apply(t, application{asks: w.both()})
	accepted(t, err, "an application with no membership rule set")
}
