//go:build tier1

// ACCEPTANCE TESTS — LOAN INTEREST, A FLAT RATE SPLIT IN PROPORTION (0059).
// The user, 2026-12-07: ₦100,000 at 10% over 10 months is ₦11,000 a month,
// ₦1,000 of it interest, always. Here at a fifth of the size (the borrower's
// savings allow ₦30,000): ₦20,000 at 10% over 10 months, ₦2,200 a month,
// ₦200 of it interest. An instalment's amount_kobo is its principal; its
// interest_kobo sits beside it; a repayment credits both, in the loan's ratio.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

const (
	flatPrincipal = int64(2000000) // ₦20,000
	flatTerm      = 10
	flatRate      = 1000 // 10%, flat on the principal for the whole loan
	flatEach      = int64(200000)
	flatInterest  = int64(20000) // ₦200 of each ₦2,200
)

type flatWorld struct {
	*lworld
	product  string // rated
	interest string // 4101, loan interest income
}

func newFlatWorld(t *testing.T) *flatWorld {
	t.Helper()
	w := &flatWorld{lworld: newLoanWorld(t)}
	fixture(t, db.QueryRow(bg(), `INSERT INTO loan_products (society_id, code, name, max_term_months, guarantors_required,
		savings_multiple_pct, interest_rate_bp, allows_prepayment) VALUES ($1, 'flat', 'Flat-rate loan', 12, 2, 300, $2, true)
		RETURNING id`, w.c.s.id, flatRate).Scan(&w.product), "a product at 10%")
	fixture(t, db.QueryRow(bg(), `INSERT INTO accounts (society_id, code, name, kind, role)
		VALUES ($1, '4101', 'Loan interest', 'income', 'loan_interest_income') RETURNING id`, w.c.s.id).Scan(&w.interest), "the loan interest account")
	return w
}

type flatInst struct{ principal, interest int64 }

// even: the user's example, ten instalments of ₦2,000 + ₦200.
func even() []flatInst {
	out := make([]flatInst, flatTerm)
	for i := range out {
		out[i] = flatInst{flatEach, flatInterest}
	}
	return out
}

// agreeFlat writes the rated loan and its schedule in one transaction.
func (w *flatWorld) agreeFlat(sched []flatInst) (string, error) {
	var id string
	due := schedule(flatPrincipal, len(sched))
	err := tx(func(x pgx.Tx) error {
		if err := x.QueryRow(bg(), `INSERT INTO loans (society_id, member_id, product_id, principal_kobo, term_months, purpose,
			guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment)
			SELECT $1, $2, $3, $4, $5, 'School fees', p.guarantors_required, p.savings_multiple_pct, p.interest_rate_bp, p.allows_prepayment
			  FROM loan_products p WHERE p.id = $3 RETURNING id`,
			w.c.s.id, w.bMem, w.product, flatPrincipal, len(sched)).Scan(&id); err != nil {
			return err
		}
		for i, in := range sched {
			if _, err := x.Exec(bg(), `INSERT INTO loan_instalments (loan_id, n, due_on, amount_kobo, interest_kobo) VALUES ($1, $2, $3, $4, $5)`,
				id, i+1, due[i].due, in.principal, in.interest); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// disbursed: the user's example, agreed, guaranteed, signed and paid out.
func (w *flatWorld) disbursed(t *testing.T) string {
	t.Helper()
	loan, err := w.agreeFlat(even())
	fixture(t, err, "the loan at 10%")
	w.guaranteed(t, loan, w.g1, w.g1Mem)
	w.guaranteed(t, loan, w.g2, w.g2Mem)
	req, err := w.requestFor(loan, "loan_disbursement", w.bMem, flatPrincipal, `now() + interval '7 days'`)
	fixture(t, err, "the disbursement request")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "first signature")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "second signature")
	_, err = w.disburse(loan, flatPrincipal)
	fixture(t, err, "the disbursement")
	return loan
}

// repayFlat: money in, `principal` off the borrower's loan, `interest` to 4101.
func (w *flatWorld) repayFlat(loan string, principal, interest int64) error {
	ls := []line{{acct: w.c.bank, kobo: principal + interest}, {acct: w.c.loan, kobo: -principal, member: w.bMem}}
	if interest != 0 {
		ls = append(ls, line{acct: w.interest, kobo: -interest})
	}
	_, err := w.move("loan_repayment", loan, "", ls...)
	return err
}

func TestFlatRate01_ARateIsAPercentOfThePrincipalAtMost(t *testing.T) {
	w := newFlatWorld(t)
	for _, bp := range []int{10001, -1} {
		refused(t, one(`INSERT INTO loan_products (society_id, code, name, max_term_months, guarantors_required, savings_multiple_pct,
			interest_rate_bp, allows_prepayment) VALUES ($1, 'odd'||$2::text, 'Odd', 12, 2, 300, $2, true)`, w.c.s.id, bp),
			"a rate outside 0 to 100% of the principal", refusedAs("product_rate_sane"))
	}
}

func TestFlatRate02_TheScheduleCarriesTheInterestInProportion(t *testing.T) {
	w := newFlatWorld(t)
	_, err := w.agreeFlat(even())
	accepted(t, err, "₦20,000 at 10% over 10 months: ten instalments of ₦2,000 and ₦200")
	lumped := even()
	for i := range lumped {
		lumped[i].interest = 0
	}
	lumped[flatTerm-1].interest = flatInterest * flatTerm
	_, err = w.agreeFlat(lumped)
	refused(t, err, "the whole ₦2,000 of interest on the last instalment: the right total, out of proportion", refusedAs("loan_interest_in_proportion"))
	over := even()
	for i := range over {
		over[i].interest = flatInterest + 1
	}
	_, err = w.agreeFlat(over)
	refused(t, err, "a kobo more interest on every instalment than the rate gives", refusedAs("loan_interest_in_proportion"))
	none := even()
	for i := range none {
		none[i].interest = 0
	}
	_, err = w.agreeFlat(none)
	refused(t, err, "a loan at 10% whose schedule carries no interest at all", refusedAs("loan_interest_in_proportion"))
}

func TestFlatRate03_ARepaymentIsPrincipalAndInterestInTheLoansRatio(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	refused(t, w.repayFlat(loan, flatEach+flatInterest, 0),
		"₦2,200 repaid all as principal on a loan at 10%", refusedAs("loan_repaid_in_proportion"))
	refused(t, w.repayFlat(loan, flatEach-flatInterest, 2*flatInterest),
		"₦2,200 repaid with twice the interest the ratio gives", refusedAs("loan_repaid_in_proportion"))
	accepted(t, w.repayFlat(loan, flatEach, flatInterest), "₦2,200 repaid as ₦2,000 principal and ₦200 interest")
}

// The ratio is kept across repayments, not per payment: two payments of 11
// kobo on a 10:1 loan are 10 principal and 1 interest each, but two of 5
// kobo are 4 + 1 and then 5 + 0 (floor(10 × 10/11) = 9 principal so far).
func TestFlatRate04_TheKoboNeverDrift(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	accepted(t, w.repayFlat(loan, 4, 1), "5 kobo: 4 principal, 1 interest")
	refused(t, w.repayFlat(loan, 4, 1), "the next 5 kobo split as if it were the first: 2 kobo of interest on 10 repaid",
		refusedAs("loan_repaid_in_proportion"))
	accepted(t, w.repayFlat(loan, 5, 0), "the next 5 kobo: 9 principal of 10 repaid so far")
}

func TestFlatRate05_ALoanAtNoInterestIsAsBefore(t *testing.T) {
	w := newFlatWorld(t)
	loan, _ := w.ready(t) // the ordinary product, at 0%
	_, err := w.disburse(loan, loanPrincipal)
	fixture(t, err, "the disbursement at 0%")
	refused(t, w.repayFlat(loan, 100000, 1000), "interest taken on a loan at 0%", refusedAs("loan_repaid_in_proportion"))
	accepted(t, w.repayFlat(loan, 100000, 0), "a repayment at 0%: all principal")
}

// The control: the rule admits a repayment that is right, with interest in it.
func TestFlatRate_Control_ARightRepaymentIsTaken(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	accepted(t, w.repayFlat(loan, flatEach*2, flatInterest*2), "two instalments repaid together: ₦4,000 and ₦400")
}
