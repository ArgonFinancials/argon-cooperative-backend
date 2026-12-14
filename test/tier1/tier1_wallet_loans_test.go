//go:build tier1

// THE WALLET WORKER TAKES LOAN INSTALMENTS DUE FROM SAVINGS (0060), on every
// tick, as argon_wallet. 0059's world: ₦20,000 at 10% from 5 November 2026,
// ₦2,200 an instalment; by today (December 2026 or later) at least two are due.
package tier1

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWalletWorker32_InstalmentsDueAreTakenFromSavingsOnTheTick(t *testing.T) {
	w := newFlatWorld(t)
	loan := w.disbursed(t)
	w.floor(t, 0)
	var due int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM loan_instalments WHERE loan_id = $1 AND due_on <= (auth_now() AT TIME ZONE 'Africa/Lagos')::date`, loan).Scan(&due), "the instalments due")
	vfd := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(vfd.Close)
	worker := walletWorkerFor(t, w.c.s.id, vfd.URL)
	if r := tick(t, worker); r.Collected != due || len(collectionsOf(t, loan)) != due {
		t.Fatalf("NOT TAKEN — the tick collected %d (recorded %d); want the %d instalments due", r.Collected, len(collectionsOf(t, loan)), due)
	}
	if r := tick(t, worker); r.Collected != 0 {
		t.Fatalf("TAKEN TWICE — the next tick collected %d more", r.Collected)
	}
}

func TestWalletWorker33_AMembersWalletHoldIsPaidFromThePool(t *testing.T) {
	w := newWalletOutWorld(t, true)
	hold, err := walletOut(t, w, w.borrower, w.bMem, payKobo, false)
	fixture(t, err, "the member's hold on their wallet")
	f := newSwitchVFD(t, okModes)
	tick(t, walletWorkerFor(t, w.c.s.id, f.srv.URL))
	if p := paymentOf(t, hold); p.transfer == "" || p.outcome != "paid" || !p.posted {
		t.Fatalf("NOT PAID — the member's own hold on their wallet: %+v; want sent from the pool, paid and posted", p)
	}
	if got, want := walletOf(t, w.bMem), loanPrincipal-payKobo-walletCharges(t, w, payKobo); got != want {
		t.Fatalf("NOT FROM THE WALLET — it holds %d after the payout; want %d", got, want)
	}
}

// 0072: a society on its own bank has nothing at VFD; its loans' instalments
// are still taken from savings on the tick, as any society's.
func TestWalletWorker35_AnOwnBankSocietysInstalmentsAreTakenToo(t *testing.T) {
	w := newOwnLoanWorld(t, true)
	loan := w.recorded(t)
	w.floor(t, 0)
	var due int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM loan_instalments WHERE loan_id = $1 AND due_on <= (auth_now() AT TIME ZONE 'Africa/Lagos')::date`, loan).Scan(&due), "the instalments due")
	if due == 0 {
		t.Fatalf("FIXTURE: no instalment is due yet: the test would prove nothing")
	}
	vfd := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(vfd.Close)
	if r := tick(t, walletWorkerFor(t, w.c.s.id, vfd.URL)); r.Collected != due || len(collectionsOf(t, loan)) != due {
		t.Fatalf("NOT TAKEN — a society on its own bank: the tick collected %d (recorded %d); want the %d instalments due", r.Collected, len(collectionsOf(t, loan)), due)
	}
}
