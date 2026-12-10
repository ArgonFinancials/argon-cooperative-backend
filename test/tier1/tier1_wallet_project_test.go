//go:build tier1

// ACCEPTANCE TESTS — THE WALLET WORKER PAYS A FUNDED PROJECT'S SUPPLIER
// (0067, 2026-12-10). It asks VFD for the name on the payee an officer named;
// once the signatories approve, it sends the project's money from the pool to
// that account, and VFD's confirmation closes the project.
package tier1

import "testing"

func TestWalletWorker34_AFundedProjectIsPaidToItsSupplier(t *testing.T) {
	w := newPayWorld(t)
	_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
	fixture(t, err, "the society's VFD account")
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the supplier's account")
	f := newSwitchVFD(t, okModes)
	wk := walletWorkerFor(t, w.c.s.id, f.srv.URL)
	tick(t, wk)
	var checked, found bool
	fixture(t, db.QueryRow(bg(), `SELECT checked, found FROM project_payee_current WHERE project_id = $1`, w.p).Scan(&checked, &found), "the payee")
	if !checked || !found {
		t.Fatalf("NOT CHECKED — the payee after a tick: checked %v, found %v; want VFD's name on it", checked, found)
	}
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	fixture(t, err, "the payout asked for")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs")
	var hold string
	fixture(t, db.QueryRow(bg(), `SELECT id FROM withdrawal_holds WHERE request_id = $1`, req).Scan(&hold), "the hold")
	tick(t, wk)
	if p := paymentOf(t, hold); p.transfer == "" || p.outcome != "paid" || !p.posted {
		t.Fatalf("NOT PAID — the project's payout after the signatures: %+v; want sent from the pool, paid and posted", p)
	}
}
