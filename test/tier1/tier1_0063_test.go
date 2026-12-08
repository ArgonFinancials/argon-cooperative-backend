//go:build tier1

// ACCEPTANCE TESTS — A MEMBER MOVES THEIR WALLET TO THEIR BANK (0063,
// 2026-12-07). On their own wallet_withdrawal step-up, in its transaction,
// answering no request; within what the wallet holds less what is already on
// its way out, charges counted; to their own bank account, its name checked;
// never touching savings. Nobody else moves it (§10).
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// newWalletOutWorld: a society on VFD, its charges set, the borrower's bank
// details checked (bank = false leaves them out), and a loan paid into the
// borrower's wallet at the last signature (0062): ₦24,000.
func newWalletOutWorld(t *testing.T, bank bool) *vworld {
	t.Helper()
	w := &vworld{mworld: newMoneyWorld(t), socAcct: vfdNumber(), memAcct: vfdNumber()}
	_, err := recordSocietyAccount(w.c.s.id, w.socAcct, opName, opHost, socAcctReason)
	fixture(t, err, "the society's VFD account")
	fixture(t, memberAccount(w.c.s.id, w.bMem, w.memAcct, "C-MEM-"+w.memAcct), "the member's VFD account")
	if bank {
		bankFor(t, w.bMem, w.memAcct)
	}
	w.ready(t) // the last signature pays it into the wallet
	return w
}

// walletOut: a hold on `member`'s wallet resting on `actor`'s own
// wallet_withdrawal act. separate: the act written in an earlier transaction.
func walletOut(t *testing.T, w *vworld, actor, member string, kobo int64, separate bool) (string, error) {
	t.Helper()
	proof := stepUp(t, actor, "wallet_withdrawal")
	const act = `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ('wallet_withdrawal', $1, $2) RETURNING id`
	const hold = `INSERT INTO withdrawal_holds (request_id, society_id, member_id, amount_kobo, actor_user_id, act_id)
		VALUES (NULL, $1, $2, $3, $4, $5) RETURNING id`
	var a, h string
	if separate {
		fixture(t, tx(func(x pgx.Tx) error { return x.QueryRow(bg(), act, actor, proof).Scan(&a) }), "the act, earlier")
		err := tx(func(x pgx.Tx) error { return x.QueryRow(bg(), hold, w.c.s.id, member, kobo, actor, a).Scan(&h) })
		return h, err
	}
	err := tx(func(x pgx.Tx) error {
		if err := x.QueryRow(bg(), act, actor, proof).Scan(&a); err != nil {
			return err
		}
		return x.QueryRow(bg(), hold, w.c.s.id, member, kobo, actor, a).Scan(&h)
	})
	return h, err
}

func walletCharges(t *testing.T, w *vworld, kobo int64) int64 {
	t.Helper()
	var c int64
	fixture(t, db.QueryRow(bg(), `SELECT partner_fee_kobo + vat_kobo + statutory_levy_kobo + argon_margin_kobo
		FROM charge_quote($1, 'withdrawal_out', $2, current_date)`, w.c.s.id, kobo).Scan(&c), "the charges")
	return c
}

func withdrawable(t *testing.T, member string) int64 {
	t.Helper()
	var k int64
	fixture(t, db.QueryRow(bg(), `SELECT withdrawable_kobo FROM member_position($1)`, member).Scan(&k), "what may be withdrawn")
	return k
}

func TestWalletOut01_TheMemberMovesTheirWalletOnTheirOwnAct(t *testing.T) {
	w := newWalletOutWorld(t, true)
	if got := walletOf(t, w.bMem); got != loanPrincipal {
		t.Fatalf("FIXTURE — the wallet holds %d; want the loan, %d", got, loanPrincipal)
	}
	savings := withdrawable(t, w.bMem)
	h, err := walletOut(t, w, w.borrower, w.bMem, payKobo, false)
	if err != nil {
		t.Fatalf("REFUSED — the member moving ₦6,000 of their own wallet to their bank: %v", err)
	}
	var fee *int64
	fixture(t, db.QueryRow(bg(), `SELECT partner_fee_kobo FROM withdrawal_holds WHERE id = $1`, h).Scan(&fee), "the hold's charges")
	if fee == nil {
		t.Fatalf("UNCHARGED — the hold carries no charges; want the withdrawal series'")
	}
	var free int64
	fixture(t, db.QueryRow(bg(), `SELECT member_wallet_free_kobo($1)`, w.bMem).Scan(&free), "the wallet still free")
	if want := loanPrincipal - payKobo - walletCharges(t, w, payKobo); free != want {
		t.Fatalf("WRONG FREE — %d of the wallet is free after the hold; want %d", free, want)
	}
	if after := withdrawable(t, w.bMem); after != savings {
		t.Fatalf("COUNTED AGAINST SAVINGS — what may be withdrawn from savings went from %d to %d; a wallet's hold is the wallet's", savings, after)
	}
}

func TestWalletOut02_NoOneElseMovesIt(t *testing.T) {
	w := newWalletOutWorld(t, true)
	_, err := walletOut(t, w, w.s1, w.bMem, payKobo, false)
	refused(t, err, "a signatory moving the borrower's wallet on their own act", refusedAs("wallet_out_is_members"))
	_, err = walletOut(t, w, w.borrower, w.bMem, payKobo, true)
	refused(t, err, "a hold resting on an act written in another transaction", refusedAs("wallet_out_same_transaction"))
}

func TestWalletOut03_NeverMoreThanTheWalletHolds(t *testing.T) {
	w := newWalletOutWorld(t, true)
	_, err := walletOut(t, w, w.borrower, w.bMem, loanPrincipal, false)
	refused(t, err, "the whole wallet, with its charges on top", refusedAs("wallet_out_within_balance"))
	if _, err := walletOut(t, w, w.borrower, w.bMem, payKobo, false); err != nil {
		t.Fatalf("REFUSED — ₦6,000 of a ₦24,000 wallet: %v", err)
	}
	_, err = walletOut(t, w, w.borrower, w.bMem, 3*payKobo, false)
	refused(t, err, "₦18,000 more while ₦6,000 and its charges are on their way out", refusedAs("wallet_out_within_balance"))
}

func TestWalletOut04_PaidFromTheWalletNotSavings(t *testing.T) {
	w := newWalletOutWorld(t, true)
	h, err := walletOut(t, w, w.borrower, w.bMem, payKobo, false)
	if err != nil {
		t.Fatalf("REFUSED — the member's hold on their own wallet: %v", err)
	}
	tr, err := w.transfer(xfer{hold: h})
	fixture(t, err, "the transfer")
	savings := savingsOf(t, w.bMem)
	if _, err := vfdPaid(t, tr, payKobo); err != nil {
		t.Fatalf("REFUSED — VFD's confirmation of the wallet's payout: %v", err)
	}
	if got, want := walletOf(t, w.bMem), loanPrincipal-payKobo-walletCharges(t, w, payKobo); got != want {
		t.Fatalf("NOT FROM THE WALLET — it holds %d after the payout; want %d", got, want)
	}
	if after := savingsOf(t, w.bMem); after != savings {
		t.Fatalf("FROM SAVINGS — the borrower's savings went from %d to %d", savings, after)
	}
}

func TestWalletOut05_OnlyToTheirOwnCheckedBank(t *testing.T) {
	w := newWalletOutWorld(t, false)
	_, err := walletOut(t, w, w.borrower, w.bMem, payKobo, false)
	refused(t, err, "a wallet's payout with no bank details recorded", refusedAs("payout_needs_bank_account"))
}

func TestWalletOut_Control_ASavingsWithdrawalIsAsBefore(t *testing.T) {
	w := newWalletWorld(t)
	req, err := w.raise(w.bMem, payKobo, 2)
	fixture(t, err, "the request")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the first signature")
	accepted(t, w.signAndHold(t, req, w.s2Mem, "chairman", req, payKobo), "a savings withdrawal's last signature, carrying its hold")
}
