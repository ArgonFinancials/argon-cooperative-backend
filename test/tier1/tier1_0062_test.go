//go:build tier1

// ACCEPTANCE TESTS — A LOAN IS PAID INTO THE BORROWER'S WALLET (0062,
// 2026-12-07). In a society on VFD the signature that approves a loan's
// disbursement pays it, in its own transaction: the borrower's loan debited by
// the principal, their wallet (2201) credited, the last signatory its actor.
// Never their savings. A society not on VFD is as before: an officer records
// how the cash went.
package tier1

import (
	"testing"
)

type paidWorld struct{ *flatWorld }

func newPaidWorld(t *testing.T, onVFD bool) *paidWorld {
	t.Helper()
	w := &paidWorld{newFlatWorld(t)}
	if onVFD {
		_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
		fixture(t, err, "the society's VFD account")
	}
	return w
}

// requested: a guaranteed loan at 10%, its disbursement request raised (two signatures).
func (w *paidWorld) requested(t *testing.T) (loan, req string) {
	t.Helper()
	loan, err := w.agreeFlat(even())
	fixture(t, err, "the loan at 10%")
	w.guaranteed(t, loan, w.g1, w.g1Mem)
	w.guaranteed(t, loan, w.g2, w.g2Mem)
	req, err = w.requestFor(loan, "loan_disbursement", w.bMem, flatPrincipal, `now() + interval '7 days'`)
	fixture(t, err, "the disbursement request")
	return loan, req
}

type paidEntry struct {
	n                    int
	actor, act           string
	loan, wallet, others int64
}

func paidOf(t *testing.T, loan string) paidEntry {
	t.Helper()
	var p paidEntry
	fixture(t, db.QueryRow(bg(), `SELECT count(DISTINCT e.id)::int, coalesce(max(e.actor_user_id::text), ''), coalesce(max(e.act_id::text), ''),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_loan' AND l.member_id = lo.member_id), 0),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_wallet' AND l.member_id = lo.member_id), 0),
		       coalesce(sum(abs(l.amount_kobo)) FILTER (WHERE NOT (a.role IN ('member_loan', 'member_wallet') AND l.member_id = lo.member_id)), 0)
		  FROM loans lo
		  LEFT JOIN ledger_entries e ON e.loan_id = lo.id AND e.kind = 'loan_disbursement'
		  LEFT JOIN ledger_lines l ON l.entry_id = e.id LEFT JOIN accounts a ON a.id = l.account_id
		 WHERE lo.id = $1`, loan).Scan(&p.n, &p.actor, &p.act, &p.loan, &p.wallet, &p.others), "the disbursement")
	return p
}

func walletOf(t *testing.T, member string) int64 {
	t.Helper()
	var k int64
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(sum(-l.amount_kobo), 0) FROM ledger_lines l JOIN accounts a ON a.id = l.account_id
		WHERE l.member_id = $1 AND a.role = 'member_wallet'`, member).Scan(&k), "the member's wallet")
	return k
}

func TestPaidIn01_TheLastSignaturePaysTheLoanIntoTheWallet(t *testing.T) {
	w := newPaidWorld(t, true)
	loan, req := w.requested(t)
	before := w.savingsOf(t)
	if err := w.c.s.sign(req, w.s1Mem, "treasurer"); err != nil {
		t.Fatalf("REFUSED — the first of two signatures, which approves nothing and pays nothing: %v", err)
	}
	if err := w.c.s.sign(req, w.s2Mem, "chairman"); err != nil {
		t.Fatalf("REFUSED — the last signature on a guaranteed loan's disbursement: %v", err)
	}
	p := paidOf(t, loan)
	if p.n != 1 || p.loan != flatPrincipal || p.wallet != -flatPrincipal || p.others != 0 {
		t.Fatalf("NOT PAID INTO THE WALLET — %+v; want one disbursement: the loan debited ₦20,000, the borrower's wallet credited ₦20,000, nothing else", p)
	}
	var signer, act string
	fixture(t, db.QueryRow(bg(), `SELECT coalesce(a.actor_user_id::text, ''), coalesce(sa.act_id::text, '') FROM signatory_approvals sa
		JOIN credential_acts a ON a.id = sa.act_id WHERE sa.request_id = $1 AND sa.member_id = $2`, req, w.s2Mem).Scan(&signer, &act), "the last signature")
	if p.actor != signer || p.act != act {
		t.Fatalf("WRONG ACTOR — the disbursement names %q on act %q; want the last signatory %q on their signature %q", p.actor, p.act, signer, act)
	}
	if got := walletOf(t, w.bMem); got != flatPrincipal {
		t.Fatalf("WRONG WALLET — the borrower's wallet holds %d; want the principal, %d", got, flatPrincipal)
	}
	var fn int64
	fixture(t, db.QueryRow(bg(), `SELECT member_wallet_kobo($1)`, w.bMem).Scan(&fn), "member_wallet_kobo")
	if fn != flatPrincipal {
		t.Fatalf("WRONG READ — member_wallet_kobo says %d; want %d", fn, flatPrincipal)
	}
	if after := w.savingsOf(t); after != before {
		t.Fatalf("COUNTED AS SAVINGS — the borrower's savings went from %d to %d; a loan is never savings", before, after)
	}
}

func TestPaidIn02_NotBeforeTheRequestIsApproved(t *testing.T) {
	w := newPaidWorld(t, true)
	loan, req := w.requested(t)
	if err := w.c.s.sign(req, w.s1Mem, "treasurer"); err != nil {
		t.Fatalf("REFUSED — the first of two signatures, which approves nothing and pays nothing: %v", err)
	}
	if p := paidOf(t, loan); p.n != 0 || walletOf(t, w.bMem) != 0 {
		t.Fatalf("PAID EARLY — one signature of the two paid the loan: %+v", p)
	}
}

func TestPaidIn_Control_ASocietyNotOnVFDRecordsTheCash(t *testing.T) {
	w := newPaidWorld(t, false)
	loan, req := w.requested(t)
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "first signature")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "second signature")
	if p := paidOf(t, loan); p.n != 0 {
		t.Fatalf("PAID — a society not on VFD has no wallet to pay into: %+v; want nothing until an officer records the cash", p)
	}
	if _, err := w.disburse(loan, flatPrincipal); err != nil {
		t.Fatalf("REFUSED — the officer's record of the cash paid out: %v", err)
	}
}
