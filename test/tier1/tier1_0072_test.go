//go:build tier1

// 0072 — A SOCIETY ON ITS OWN BANK RECORDS ITS LOANS' MONEY. Its treasurer or
// secretary records a loan paid out of the society's bank (on a
// withdrawal_payout step-up) and a repayment paid in (on a contribution_record
// step-up), naming the bank's reference. Only on its own bank; never by the
// borrower or a guarantor (LEDGER_CONTRACT §10); never a day still to come;
// a repayment split in the loan's ratio and never beyond what is owed. On its
// own bank a person's loan movement names its act; the borrower's own early
// repayment from savings still does. 0059's world: ₦20,000 at 10% over 10
// months, ₦2,200 an instalment.
package tier1

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const loanRef = "FBN/TRF/0012345"

type ownLoanWorld struct{ *flatWorld }

// newOwnLoanWorld: 0059's world, its society on its own bank (unless wallet).
func newOwnLoanWorld(t *testing.T, onOwnBank bool) *ownLoanWorld {
	t.Helper()
	w := &ownLoanWorld{newFlatWorld(t)}
	if onOwnBank {
		fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	}
	return w
}

// approved: a guaranteed loan at 10%, its disbursement approved by two signatures.
func (w *ownLoanWorld) approved(t *testing.T) string {
	t.Helper()
	loan, err := w.agreeFlat(even())
	fixture(t, err, "the loan at 10%")
	w.guaranteed(t, loan, w.g1, w.g1Mem)
	w.guaranteed(t, loan, w.g2, w.g2Mem)
	req, err := w.requestFor(loan, "loan_disbursement", w.bMem, flatPrincipal, `now() + interval '7 days'`)
	fixture(t, err, "the disbursement request")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "first signature")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "second signature")
	return loan
}

func lagosDay(days int) string {
	lagos := time.FixedZone("WAT", 3600)
	return time.Now().In(lagos).AddDate(0, 0, days).Format("2006-01-02")
}

// rec: one recording. Zero values are the honest ones: the treasurer (s1),
// today, the reference, the right act written in the record's transaction.
type rec struct {
	actor, post, kind string
	early             string // an act written in another transaction: used instead
	day, ref, key     string
	kobo              int64
	noRef             bool
}

func (w *ownLoanWorld) fill(r rec, kind string) rec {
	if r.actor == "" {
		r.actor, r.post = w.s1, "treasurer"
	}
	if r.kind == "" {
		r.kind = kind
	}
	if r.day == "" {
		r.day = lagosDay(0)
	}
	if r.ref == "" && !r.noRef {
		r.ref = loanRef
	}
	return r
}

func (w *ownLoanWorld) inTx(t *testing.T, r rec, call func(x pgx.Tx, act string) error) error {
	proof := ""
	if r.early == "" {
		proof = stepUp(t, r.actor, r.kind)
	}
	return pgx.BeginFunc(bg(), db, func(x pgx.Tx) error {
		act := r.early
		if act == "" {
			var err error
			if act, err = actIn(t, x, r.actor, r.kind, proof); err != nil {
				return err
			}
		}
		return call(x, act)
	})
}

func (w *ownLoanWorld) paidOut(t *testing.T, loan string, r rec) error {
	r = w.fill(r, "withdrawal_payout")
	return w.inTx(t, r, func(x pgx.Tx, act string) error {
		_, err := x.Exec(bg(), `SELECT loan_record_disbursement($1, $2, $3, $4::date, $5)`, loan, act, r.post, r.day, r.ref)
		return err
	})
}

func (w *ownLoanWorld) paidIn(t *testing.T, loan string, r rec) error {
	r = w.fill(r, "contribution_record")
	if r.key == "" {
		r.key = "repay-" + digest()[:16]
	}
	return w.inTx(t, r, func(x pgx.Tx, act string) error {
		_, err := x.Exec(bg(), `SELECT loan_record_repayment($1, $2, $3, $4::date, $5, $6, $7)`, loan, act, r.post, r.day, r.kobo, r.ref, r.key)
		return err
	})
}

// recorded: a loan approved and recorded as paid out by the treasurer.
func (w *ownLoanWorld) recorded(t *testing.T) string {
	t.Helper()
	loan := w.approved(t)
	fixture(t, w.paidOut(t, loan, rec{}), "the loan recorded as paid from the society's bank")
	return loan
}

// secretary: a current secretary (not a signatory), a new person unless member is given.
func (w *ownLoanWorld) secretary(t *testing.T, user, member string) string {
	t.Helper()
	if user == "" {
		user = w.c.s.user("Secretary")
		member = w.c.s.member(user)
	}
	fixture(t, w.c.s.appoint(member, "secretary", false, "2020-01-01", ""), "the secretary's appointment")
	return user
}

func TestOwnBankLoan01_TheTreasurerRecordsALoanPaidFromTheSocietysBank(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.approved(t)
	accepted(t, w.paidOut(t, loan, rec{}), "the treasurer recording the loan paid from the society's bank, on their PIN")
	var n int
	var loanSide, bankSide int64
	var ref, actor, actKind string
	fixture(t, db.QueryRow(bg(), `SELECT count(DISTINCT e.id)::int, coalesce(max(e.bank_reference), ''), coalesce(max(e.actor_user_id::text), ''),
		       coalesce(max(c.kind::text), ''),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_loan' AND l.member_id = $2), 0),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'bank'), 0)
		  FROM ledger_entries e JOIN ledger_lines l ON l.entry_id = e.id JOIN accounts a ON a.id = l.account_id
		  LEFT JOIN credential_acts c ON c.id = e.act_id
		 WHERE e.loan_id = $1 AND e.kind = 'loan_disbursement'`, loan, w.bMem).Scan(&n, &ref, &actor, &actKind, &loanSide, &bankSide), "the disbursement")
	if n != 1 || ref != loanRef || actor != w.s1 || actKind != "withdrawal_payout" || loanSide != flatPrincipal || bankSide != -flatPrincipal {
		t.Fatalf("WRONG RECORD — %d entries, reference %q, actor %s on %q, loan %+d, bank %+d; want 1, %q, the treasurer on withdrawal_payout, loan +%d, bank -%d",
			n, ref, actor, actKind, loanSide, bankSide, loanRef, flatPrincipal, flatPrincipal)
	}
	if walletOf(t, w.bMem) != 0 {
		t.Fatalf("PAID INTO THE WALLET — a society on its own bank has none: %d", walletOf(t, w.bMem))
	}
}

func TestOwnBankLoan02_OnlyASocietyOnItsOwnBankRecordsByHand(t *testing.T) {
	w := newOwnLoanWorld(t, false)
	loan := w.approved(t)
	refused(t, w.paidOut(t, loan, rec{}), "a loan recorded by hand in a society on Argon's wallet", refusedAs("loan_record_own_bank"))
}

func TestOwnBankLoan03_OnTheRecordersOwnStepUpOfItsKind(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	// A borrower's early-repayment step-up is an act a repayment may rest on
	// (0061), but not one the treasurer records cash on.
	refused(t, w.paidIn(t, loan, rec{kobo: flatDue, kind: "loan_prepayment"}), "the treasurer recording cash received on a loan_prepayment step-up", refusedAs("loan_record_act_kind"))
	loan = w.approved(t)
	proof := stepUp(t, w.s1, "withdrawal_payout")
	var early string
	fixture(t, tx(func(x pgx.Tx) error { var err error; early, err = actIn(t, x, w.s1, "withdrawal_payout", proof); return err }), "an act written earlier")
	refused(t, w.paidOut(t, loan, rec{early: early}), "a payout resting on an act from another transaction", refusedAs("loan_record_same_transaction"))
}

func TestOwnBankLoan04_ByTheTreasurerOrSecretaryInThePostTheyHold(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.approved(t)
	refused(t, w.paidOut(t, loan, rec{actor: w.s2, post: "chairman"}), "the chairman recording a loan's money", refusedAs("loan_record_by_recorder"))
	refused(t, w.paidOut(t, loan, rec{actor: w.s1, post: "secretary"}), "the treasurer recording as a secretary they are not", refusedAs("loan_record_by_recorder"))
	sec := w.secretary(t, "", "")
	accepted(t, w.paidOut(t, loan, rec{actor: sec, post: "secretary"}), "the secretary recording it")
}

func TestOwnBankLoan05_NeverTheBorrowerNorAGuarantor(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.approved(t)
	w.secretary(t, w.borrower, w.bMem)
	refused(t, w.paidOut(t, loan, rec{actor: w.borrower, post: "secretary"}), "the borrower, their society's secretary, recording their own loan paid", refusedAs("loan_record_not_borrowers"))

	v := newOwnLoanWorld(t, true)
	vloan := v.approved(t)
	v.secretary(t, v.g1, v.g1Mem)
	refused(t, v.paidOut(t, vloan, rec{actor: v.g1, post: "secretary"}), "a guarantor, the secretary, recording the loan they guarantee", refusedAs("loan_record_not_guarantors"))
}

func TestOwnBankLoan06_ARepaymentIsSplitInTheLoansRatio(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	accepted(t, w.paidIn(t, loan, rec{kobo: flatDue}), "₦2,200 paid into the society's bank, recorded by the treasurer")
	var principal, interest int64
	fixture(t, db.QueryRow(bg(), `SELECT principal, interest FROM loan_repaid($1)`, loan).Scan(&principal, &interest), "what was repaid")
	if principal != flatEach || interest != flatInterest {
		t.Fatalf("WRONG SPLIT — %d principal and %d interest; want %d and %d", principal, interest, flatEach, flatInterest)
	}
	var bank int64
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(sum(l.amount_kobo), 0) FROM ledger_entries e JOIN ledger_lines l ON l.entry_id = e.id
		JOIN accounts a ON a.id = l.account_id WHERE e.loan_id = $1 AND e.kind = 'loan_repayment' AND a.role = 'bank'`, loan).Scan(&bank), "the bank's side")
	if bank != flatDue {
		t.Fatalf("WRONG BANK — the society's bank received %d; want %d", bank, flatDue)
	}
}

func TestOwnBankLoan07_SomethingAndNeverBeyondWhatIsOwed(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	refused(t, w.paidIn(t, loan, rec{kobo: -100}), "a repayment of minus ₦1", refusedAs("loan_record_positive"))
	refused(t, w.paidIn(t, loan, rec{kobo: flatPrincipal + flatInterest*flatTerm + 1}), "a kobo more than the loan owes", refusedAs("loan_record_within_owed"))
	accepted(t, w.paidIn(t, loan, rec{kobo: flatPrincipal + flatInterest*flatTerm}), "the whole loan repaid at once")
}

func TestOwnBankLoan08_OnADayThatHasComeNamingTheReference(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.approved(t)
	refused(t, w.paidOut(t, loan, rec{day: lagosDay(2)}), "a payout recorded on a day still to come", refusedAs("loan_record_not_future"))
	refused(t, w.paidOut(t, loan, rec{noRef: true}), "a payout naming no reference", refusedAs("loan_record_reference"))
	accepted(t, w.paidOut(t, loan, rec{day: lagosDay(-1)}), "a payout made yesterday, recorded today")
	refused(t, w.paidIn(t, loan, rec{kobo: flatDue, day: lagosDay(2)}), "a repayment recorded on a day still to come", refusedAs("loan_record_not_future"))
	refused(t, w.paidIn(t, loan, rec{kobo: flatDue, ref: "   "}), "a repayment naming a blank reference", refusedAs("loan_record_reference"))
}

func TestOwnBankLoan09_APersonsLoanMovementNamesItsAct(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.approved(t)
	_, err := w.disburse(loan, flatPrincipal)
	refused(t, err, "a loan's payout written by hand, naming no act, in a society on its own bank", refusedAs("own_bank_loan_needs_act"))
	fixture(t, w.paidOut(t, loan, rec{}), "the payout, recorded")
	refused(t, w.repayFlat(loan, flatEach, flatInterest), "a repayment written by hand, naming no act", refusedAs("own_bank_loan_needs_act"))
}

func TestOwnBankLoan_Control_TheBorrowerStillRepaysFromSavings(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	w.floor(t, 0)
	accepted(t, w.prepay(t, loan, w.borrower, "", flatDue), "the borrower repaying ₦2,200 from their savings on their own step-up")
}
