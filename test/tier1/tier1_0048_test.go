//go:build tier1

// ACCEPTANCE TESTS — 0048, A PAYOUT WAITS FOR ITS SOCIETY'S VFD ACCOUNT
// (the reviewer, 2026-12-01; LEDGER_CONTRACT §12):
//
//   - no transfer is admitted for a hold whose society's own VFD account is
//     not recorded: none of that society's money is in the pool. A member's
//     VFD account in that society is not the society's;
//   - its officers are told at once, and why: the hold is on wallet_exceptions
//     saying it waits for the society's account;
//   - once the account is recorded, the same hold is paid as any other.
//
// The world is 0028's money world with the member's bank details settled,
// and the society's VFD account NOT recorded (newUnopenedWalletWorld).
package tier1

import (
	"strings"
	"testing"
)

// newUnopenedWalletWorld: 0028's wallet world without the society's account.
// The member's own VFD account is recorded: it must not count for the society.
func newUnopenedWalletWorld(t *testing.T) *vworld {
	t.Helper()
	w := &vworld{mworld: newMoneyWorld(t), memAcct: vfdNumber()}
	fixture(t, memberAccount(w.c.s.id, w.bMem, w.memAcct, "C-MEM-"+w.memAcct), "the member's VFD account")
	bankFor(t, w.bMem, w.memAcct)
	return w
}

// holdException: what wallet_exceptions says about a hold, "" when nothing.
func holdException(t *testing.T, society, hold string) string {
	t.Helper()
	var detail string
	rows, err := db.Query(bg(), `SELECT detail FROM wallet_exceptions WHERE society_id = $1 AND kind = 'hold_not_sent' AND subject_id = $2`, society, hold)
	fixture(t, err, "the exceptions")
	defer rows.Close()
	for rows.Next() {
		fixture(t, rows.Scan(&detail), "an exception")
	}
	return detail
}

func TestUnopenedSociety01_NoTransferWhileTheSocietysAccountIsUnrecorded(t *testing.T) {
	w := newUnopenedWalletWorld(t)
	hold := w.lastSignatureHold(t)
	_, err := w.transfer(xfer{hold: hold})
	refused(t, err, "a transfer for a society whose VFD account is not recorded (the member's own account recorded is not the society's)",
		refusedAs("vfd_transfer_society_account"))
}

func TestUnopenedSociety02_OfficersSeeAtOnceThatItWaitsForTheAccount(t *testing.T) {
	w := newUnopenedWalletWorld(t)
	hold := w.lastSignatureHold(t)
	got := holdException(t, w.c.s.id, hold)
	if got == "" {
		t.Fatalf("UNSEEN — a hold that cannot be paid until the society's VFD account is recorded is not on wallet_exceptions now; the officers would wait ten minutes to be told \"no transfer sent\", and never why")
	}
	if !strings.Contains(got, "VFD account is not recorded") {
		t.Fatalf("NOT SAID WHY — the officers are told %q; want it to say the society's VFD account is not recorded", got)
	}
}

// What the rule must NOT stop: a society on VFD is paid as before, and an
// unopened society's hold is paid once its account is recorded; a hold placed
// a moment ago in a society on VFD is not yet anyone's exception.
func TestUnopenedSociety_Control_ARecordedSocietyIsPaid(t *testing.T) {
	w := newUnopenedWalletWorld(t)
	hold := w.lastSignatureHold(t)
	w.socAcct = vfdNumber()
	_, err := recordSocietyAccount(w.c.s.id, w.socAcct, opName, opHost, socAcctReason)
	fixture(t, err, "the society's VFD account, recorded after the hold")
	_, err = w.transfer(xfer{hold: hold})
	accepted(t, err, "the transfer, once the society's VFD account is recorded")

	on := newWalletWorld(t)
	fresh := on.lastSignatureHold(t)
	if got := holdException(t, on.c.s.id, fresh); got != "" {
		t.Fatalf("EARLY — a hold placed a moment ago in a society on VFD is already an exception (%q): the worker has not had its minute", got)
	}
}
