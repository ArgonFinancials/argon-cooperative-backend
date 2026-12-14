//go:build tier1

// 0075 — A MEMBER OF A SOCIETY ON ITS OWN BANK REPORTS A PAYMENT WITH ITS
// RECEIPT; THE TREASURER OR SECRETARY CONFIRMS OR REJECTS IT. The report is
// the member's own (their savings or their own loan), on its own bank only,
// a positive sum paid on a day that has come, its reference named, its
// receipt a JPEG, PNG or PDF of at most 700 KB; nothing moves when it is
// reported. Deciding it is the treasurer's or secretary's on their own PIN,
// never the reporter's, once; a rejection says why. A confirmed contribution
// credits their savings; a confirmed repayment is split in the loan's ratio.
package tier1

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

var jpegReceipt = []byte("\xff\xd8\xff\xe0 a photo of a bank teller's slip")

type report struct {
	user, member, purpose, loan, day, ref, kind string
	kobo                                        int64
	receipt                                     []byte
	noRef                                       bool
}

func (w *ownLoanWorld) report(t *testing.T, r report) (string, error) {
	t.Helper()
	if r.user == "" {
		r.user, r.member = w.borrower, w.bMem
	}
	if r.purpose == "" {
		r.purpose = "contribution"
	}
	if r.day == "" {
		r.day = lagosDay(0)
	}
	if r.ref == "" && !r.noRef {
		r.ref = "GTB/TRF/7788"
	}
	if r.kind == "" {
		r.kind = "image/jpeg"
	}
	if r.receipt == nil {
		r.receipt = jpegReceipt
	}
	if r.kobo == 0 {
		r.kobo = 500000
	}
	var id string
	err := db.QueryRow(bg(), `SELECT payment_report_file($1, $2, $3, nullif($4, '')::uuid, $5, $6::date, $7, $8, $9)`,
		r.user, r.member, r.purpose, r.loan, r.kobo, r.day, r.ref, r.receipt, r.kind).Scan(&id)
	return id, err
}

type decide struct {
	actor, post, kind, reason string
	apart, reject             bool
}

func (w *ownLoanWorld) decide(t *testing.T, id string, d decide) error {
	if d.actor == "" {
		d.actor, d.post = w.s1, "treasurer"
	}
	if d.kind == "" {
		d.kind = "contribution_record"
	}
	return actThen(t, d.actor, d.kind, d.apart, func(x pgx.Tx, a string) error {
		if d.reject {
			_, err := x.Exec(bg(), `SELECT payment_report_reject($1, $2, $3, $4)`, id, a, d.post, d.reason)
			return err
		}
		_, err := x.Exec(bg(), `SELECT payment_report_confirm($1, $2, $3)`, id, a, d.post)
		return err
	})
}

func (w *ownLoanWorld) savings(t *testing.T) int64 {
	t.Helper()
	return w.savingsOf(t)
}

func TestPayReport01_AMemberReportsTheirOwnPaymentAndNothingMoves(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	before := w.savings(t)
	_, err := w.report(t, report{})
	accepted(t, err, "the borrower reporting ₦5,000 paid into the society's bank, with the receipt")
	if w.savings(t) != before {
		t.Fatalf("MOVED — savings %d after a report, %d before; nothing moves until an executive confirms it", w.savings(t), before)
	}
	_, err = w.report(t, report{user: w.g1, member: w.bMem})
	refused(t, err, "a guarantor reporting a payment for the borrower's savings", refusedAs("payment_report_own"))
}

func TestPayReport02_OnlyOnItsOwnBank(t *testing.T) {
	w := newOwnLoanWorld(t, false)
	_, err := w.report(t, report{})
	refused(t, err, "a payment reported in a society on the wallet", refusedAs("payment_report_own_bank"))
}

func TestPayReport03_ARepaymentIsForTheirOwnLoan(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	_, err := w.report(t, report{user: w.g1, member: w.g1Mem, purpose: "loan_repayment", loan: loan})
	refused(t, err, "a guarantor reporting a repayment on someone else's loan", refusedAs("payment_report_own_loan"))
	_, err = w.report(t, report{purpose: "loan_repayment", loan: loan, kobo: flatDue})
	accepted(t, err, "the borrower reporting a repayment on their own loan")
}

func TestPayReport04_ASumPaidOnADayThatHasComeNamedWithItsReceipt(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	for _, c := range []struct {
		r    report
		code string
		what string
	}{
		{report{kobo: -100}, "payment_report_positive", "minus ₦1"},
		{report{day: lagosDay(2)}, "payment_report_not_future", "a payment on a day still to come"},
		{report{noRef: true}, "payment_report_reference", "no reference"},
		{report{receipt: []byte{}}, "payment_report_receipt", "no receipt"},
		{report{receipt: make([]byte, 716801)}, "payment_report_receipt", "a receipt a byte over 700 KB"},
		{report{kind: "image/gif"}, "payment_report_receipt", "a GIF"},
	} {
		_, err := w.report(t, c.r)
		refused(t, err, c.what, refusedAs(c.code))
	}
	_, err := w.report(t, report{receipt: make([]byte, 716800), kind: "application/pdf"})
	accepted(t, err, "a PDF receipt of exactly 700 KB")
}

func TestPayReport05_TheTreasurerConfirmsAndTheirSavingsAreCredited(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	id, err := w.report(t, report{})
	fixture(t, err, "the report")
	before := w.savings(t)
	accepted(t, w.decide(t, id, decide{}), "the treasurer confirming it")
	if got := w.savings(t) - before; got != 500000 {
		t.Fatalf("NOT CREDITED — savings up %d; want the ₦5,000 reported", got)
	}
	var ref, decision string
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(e.bank_reference, ''), d.decision FROM payment_report_decisions d JOIN ledger_entries e ON e.id = d.entry_id
		WHERE d.report_id = $1`, id).Scan(&ref, &decision), "the decision and its entry")
	if ref != "GTB/TRF/7788" || decision != "confirmed" {
		t.Fatalf("WRONG RECORD — reference %q, decision %q; want the member's reference, confirmed", ref, decision)
	}
}

func TestPayReport06_AConfirmedRepaymentIsSplitInTheLoansRatio(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	id, err := w.report(t, report{purpose: "loan_repayment", loan: loan, kobo: flatDue})
	fixture(t, err, "the borrower's report of ₦2,200 repaid")
	accepted(t, w.decide(t, id, decide{}), "the treasurer confirming it")
	var principal, interest int64
	fixture(t, db.QueryRow(bg(), `SELECT principal, interest FROM loan_repaid($1)`, loan).Scan(&principal, &interest), "what was repaid")
	if principal != flatEach || interest != flatInterest {
		t.Fatalf("WRONG REPAYMENT — %d principal and %d interest repaid; want %d and %d", principal, interest, flatEach, flatInterest)
	}
}

func TestPayReport07_OnTheDecidersOwnPINByTheTreasurerOrSecretary(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	id, err := w.report(t, report{})
	fixture(t, err, "the report")
	refused(t, w.decide(t, id, decide{kind: "withdrawal_payout", reject: true, reason: "not on the statement"}), "a rejection on another kind of step-up", refusedAs("payment_report_act"))
	refused(t, w.decide(t, id, decide{apart: true, reject: true, reason: "not on the statement"}), "a rejection resting on an act from another transaction", refusedAs("payment_report_act"))
	refused(t, w.decide(t, id, decide{actor: w.s2, post: "chairman", reject: true, reason: "not on the statement"}), "the chairman deciding it", refusedAs("payment_report_by_recorder"))
}

func TestPayReport08_NeverTheReportersOwn(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	w.secretary(t, w.borrower, w.bMem)
	id, err := w.report(t, report{})
	fixture(t, err, "the borrower, the secretary, reports their own payment")
	refused(t, w.decide(t, id, decide{actor: w.borrower, post: "secretary", reject: true, reason: "changed my mind"}), "the reporter deciding their own report", refusedAs("payment_report_not_reporters"))
}

func TestPayReport09_ARejectionSaysWhyAndIsFinal(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	id, err := w.report(t, report{})
	fixture(t, err, "the report")
	refused(t, w.decide(t, id, decide{reject: true, reason: strings.Repeat("x", 501)}), "a reason of 501 characters", refusedAs("payment_report_says_why"))
	refused(t, w.decide(t, id, decide{reject: true, reason: "  "}), "a rejection saying nothing", refusedAs("payment_report_says_why"))
	accepted(t, w.decide(t, id, decide{reject: true, reason: "No such transfer on the society's statement for that day"}), "the treasurer rejecting it, saying why")
	refused(t, w.decide(t, id, decide{}), "the rejected report confirmed after all", refusedAs("payment_report_once"))
}

func TestPayReport_Control_AReportIsFiledAndConfirmed(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	id, err := w.report(t, report{})
	accepted(t, err, "the report")
	accepted(t, w.decide(t, id, decide{}), "the treasurer confirming it")
}
