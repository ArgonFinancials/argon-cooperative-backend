//go:build tier1

// ACCEPTANCE TESTS — A MEMBER APPLIES, ASKS GUARANTORS, AND REPAYS EARLY (0061).
// LEDGER_CONTRACT §10, applied before building: the application is the
// borrower's own act; a guarantee of an application is given only by a member
// it asked; an early repayment from savings is the borrower's own act, within
// what they may withdraw, never beyond what is owed, never ahead of terms that
// forbid it. 0059's world: ₦20,000 at 10% over 10 months.
package tier1

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// actIn writes `actor`'s act of `kind` on a fresh proof, inside x.
func actIn(t *testing.T, x pgx.Tx, actor, kind, proof string) (string, error) {
	var act string
	err := x.QueryRow(bg(), `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ($1, $2, $3) RETURNING id`,
		kind, actor, proof).Scan(&act)
	return act, err
}

type application struct {
	actor, kind string   // the act's author and kind; "" = the borrower, loan_application
	act         string   // an act already written (another transaction): used instead
	asks        []string // members asked to guarantee
	later       []string // members asked in a later transaction
}

// apply: the borrower's application for 0059's loan, with its schedule and asks.
func (w *flatWorld) apply(t *testing.T, a application) (string, error) {
	t.Helper()
	if a.actor == "" {
		a.actor = w.borrower
	}
	if a.kind == "" {
		a.kind = "loan_application"
	}
	var proof string
	if a.act == "" {
		proof = stepUp(t, a.actor, a.kind)
	}
	var id string
	due := schedule(flatPrincipal, flatTerm)
	err := tx(func(x pgx.Tx) error {
		act := a.act
		if act == "" {
			var err error
			if act, err = actIn(t, x, a.actor, a.kind, proof); err != nil {
				return fmt.Errorf("FIXTURE: the act: %w", err)
			}
		}
		if err := x.QueryRow(bg(), `INSERT INTO loans (society_id, member_id, product_id, principal_kobo, term_months, purpose,
			guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment, act_id)
			SELECT $1, $2, $3, $4, $5, 'School fees', p.guarantors_required, p.savings_multiple_pct, p.interest_rate_bp, p.allows_prepayment, $6
			  FROM loan_products p WHERE p.id = $3 RETURNING id`,
			w.c.s.id, w.bMem, w.product, flatPrincipal, flatTerm, act).Scan(&id); err != nil {
			return err
		}
		for i, in := range even() {
			if _, err := x.Exec(bg(), `INSERT INTO loan_instalments (loan_id, n, due_on, amount_kobo, interest_kobo) VALUES ($1, $2, $3, $4, $5)`,
				id, i+1, due[i].due, in.principal, in.interest); err != nil {
				return err
			}
		}
		return askIn(x, id, a.asks)
	})
	if err == nil && a.later != nil {
		err = tx(func(x pgx.Tx) error { return askIn(x, id, a.later) })
	}
	return id, err
}

func askIn(x pgx.Tx, loan string, members []string) error {
	for _, m := range members {
		if _, err := x.Exec(bg(), `INSERT INTO loan_guarantor_asks (loan_id, member_id) VALUES ($1, $2)`, loan, m); err != nil {
			return err
		}
	}
	return nil
}

func (w *flatWorld) both() []string { return []string{w.g1Mem, w.g2Mem} }

func TestBorrow01_AnApplicationIsTheBorrowersOwnAct(t *testing.T) {
	w := newFlatWorld(t)
	_, err := w.apply(t, application{actor: w.g1, asks: w.both()})
	refused(t, err, "an application on another member's step-up", refusedAs("loan_application_is_borrowers"))
	_, err = w.apply(t, application{kind: "guarantee", asks: w.both()})
	refused(t, err, "an application on a guarantee act", refusedAs("loan_application_act"))
	proof := stepUp(t, w.borrower, "loan_application")
	var early string
	fixture(t, tx(func(x pgx.Tx) error { var err error; early, err = actIn(t, x, w.borrower, "loan_application", proof); return err }), "an act written earlier")
	_, err = w.apply(t, application{act: early, asks: w.both()})
	refused(t, err, "an application resting on an act from another transaction", refusedAs("loan_application_same_transaction"))
}

func TestBorrow02_TheGuarantorsAskedAreNamedInTheApplication(t *testing.T) {
	w := newFlatWorld(t)
	_, err := w.apply(t, application{asks: []string{w.g1Mem}})
	refused(t, err, "one guarantor asked where the product needs two", refusedAs("loan_asks_enough"))
	_, err = w.apply(t, application{asks: []string{w.g1Mem, w.bMem}})
	refused(t, err, "the borrower asked to guarantee their own loan", refusedAs("loan_ask_of_member"))
	_, err = w.apply(t, application{asks: w.both(), later: []string{w.s1Mem}})
	refused(t, err, "a third guarantor asked after the application", refusedAs("loan_asks_closed"))
}

func TestBorrow03_OnlyAMemberAskedGuaranteesAnApplication(t *testing.T) {
	w := newFlatWorld(t)
	loan, err := w.apply(t, application{asks: w.both()})
	fixture(t, err, "the application")
	_, err = w.guarantee(t, loan, w.s1, w.s1Mem)
	refused(t, err, "a guarantee from a member the application did not ask", refusedAs("guarantee_was_asked"))
	_, err = w.guarantee(t, loan, w.g1, w.g1Mem)
	accepted(t, err, "a guarantee from a member it asked")
}

// prepay: `actor`'s loan_prepayment act and the repayment, in one transaction
// (or, with `early`, an act already written).
func (w *flatWorld) prepay(t *testing.T, loan, actor, early string, kobo int64) error {
	return w.prepayOn(t, db, loan, actor, early, kobo)
}

func (w *flatWorld) prepayOn(t *testing.T, pool *pgxpool.Pool, loan, actor, early string, kobo int64) error {
	proof := ""
	if early == "" {
		proof = stepUp(t, actor, "loan_prepayment")
	}
	return pgx.BeginFunc(bg(), pool, func(x pgx.Tx) error {
		act := early
		if act == "" {
			var err error
			if act, err = actIn(t, x, actor, "loan_prepayment", proof); err != nil {
				return fmt.Errorf("FIXTURE: the act: %w", err)
			}
		}
		_, err := x.Exec(bg(), `SELECT loan_prepay($1, $2, $3)`, loan, act, kobo)
		return err
	})
}

func TestBorrow04_AnEarlyRepaymentIsTheBorrowersOwnFromSavings(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	refused(t, w.prepay(t, loan, w.g1, "", flatDue), "a repayment from savings on another member's step-up", refusedAs("prepay_is_borrowers"))
	proof := stepUp(t, w.borrower, "loan_prepayment")
	var early string
	fixture(t, tx(func(x pgx.Tx) error { var err error; early, err = actIn(t, x, w.borrower, "loan_prepayment", proof); return err }), "an act written earlier")
	refused(t, w.prepay(t, loan, w.borrower, early, flatDue), "a repayment resting on an act from another transaction", refusedAs("prepay_same_transaction"))
	before := w.savingsOf(t)
	accepted(t, w.prepay(t, loan, w.borrower, "", flatDue), "₦2,200 repaid from the borrower's savings on their own step-up")
	var principal, interest int64
	fixture(t, db.QueryRow(bg(), `SELECT principal, interest FROM loan_repaid($1)`, loan).Scan(&principal, &interest), "what was repaid")
	if before-w.savingsOf(t) != flatDue || principal != flatEach || interest != flatInterest {
		t.Fatalf("WRONG REPAYMENT — savings down %d, %d principal and %d interest repaid; want %d, %d and %d", before-w.savingsOf(t), principal, interest, flatDue, flatEach, flatInterest)
	}
}

func TestBorrow05_NeverBeyondWhatIsOwedOrMayBeWithdrawn(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	_, err := w.c.s.postEntry(entry{kind: "contribution_in", valueDate: "2026-09-02"},
		line{acct: w.c.bank, kobo: 3000000}, line{acct: w.c.savings, kobo: -3000000, member: w.bMem})
	fixture(t, err, "₦30,000 more savings: the whole loan could be repaid from them")
	refused(t, w.prepay(t, loan, w.borrower, "", flatPrincipal+flatInterest*flatTerm+1), "a kobo more than the loan owes", refusedAs("prepay_within_owed"))
	w.floor(t, w.savingsOf(t)-flatDue+1)
	refused(t, w.prepay(t, loan, w.borrower, "", flatDue), "a kobo more than the borrower may withdraw above the floor", refusedAs("prepay_within_withdrawable"))
}

func TestBorrow06_NotAheadOfTermsThatForbidIt(t *testing.T) {
	w := newFlatWorld(t)
	fixture(t, db.QueryRow(bg(), `INSERT INTO loan_products (society_id, code, name, max_term_months, guarantors_required,
		savings_multiple_pct, interest_rate_bp, allows_prepayment) VALUES ($1, 'fixed', 'Fixed-term loan', 12, 2, 300, $2, false)
		RETURNING id`, w.c.s.id, flatRate).Scan(&w.product), "a product that forbids early repayment")
	loan := w.disbursed(t)
	w.floor(t, 0)
	// 6 December 2026: two instalments due, ₦4,400, none repaid.
	at, err := time.Parse("2006-01-02 15:04 -0700", "2026-12-06 12:00 +0100")
	fixture(t, err, "the day")
	then := shifted(t, db, time.Until(at))
	refused(t, w.prepayOn(t, then, loan, w.borrower, "", 2*flatDue+1), "a kobo more than is due, on terms that forbid early repayment", refusedAs("prepay_not_ahead_of_terms"))
	accepted(t, w.prepayOn(t, then, loan, w.borrower, "", 2*flatDue), "what is due and unpaid, on those terms")
}

func TestBorrow_Control_AnApplicationIsTaken(t *testing.T) {
	w := newFlatWorld(t)
	_, err := w.apply(t, application{asks: w.both()})
	accepted(t, err, "the borrower's application, on their own step-up, asking two guarantors")
}
