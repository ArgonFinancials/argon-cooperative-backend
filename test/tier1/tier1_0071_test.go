//go:build tier1

// 0071 — TWO PLANS. A society is on Argon's wallet or on its own bank. One on
// its own bank has no VFD account, its own or a member's, and its members do
// not ask for one; one with VFD accounts stays on the wallet. Its own bank's
// details are named and kept on that plan only. Staff set it on their PIN; an
// approved payout says to pay from the society's bank.
package tier1

import (
	"strings"
	"testing"
)

const planWhy = "the society banks with its own bank and will keep its money there"

func setPlan(society, plan, bank, number, name string) error {
	return one(`SELECT operator_set_society_plan($1, $2, nullif($3, ''), nullif($4, ''), nullif($5, ''), $6, $7, $8)`,
		society, plan, bank, number, name, opName, opHost, planWhy)
}

func ownBank(society string) error {
	return setPlan(society, "own_bank", "First Bank", "3012345678", "ARGON TEST COOPERATIVE")
}

func TestOwnBank01_ASocietyOnItsOwnBankHasNoVFDAccount(t *testing.T) {
	w := newMoneyWorld(t)
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
	refused(t, err, "a VFD account recorded for a society on its own bank", refusedAs("society_plan_own_bank"))
}

// planOpener: a society with no VFD account yet, and an active member who
// could ask for their own.
func planOpener(t *testing.T) (w *vworld, user, member string) {
	t.Helper()
	w = &vworld{mworld: newMoneyWorld(t)}
	user, member = openingMember(t, w, "active")
	return
}

func TestOwnBank02_ItsMembersDoNotAskForAVFDAccount(t *testing.T) {
	w, user, member := planOpener(t)
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	_, err := askOpen(t, ask{actor: user, member: member})
	refused(t, err, "a member's request for a VFD account in a society on its own bank (their BVN would go to VFD)", refusedAs("society_plan_own_bank"))
}

func TestOwnBank03_ASocietyWithVFDAccountsStaysOnTheWallet(t *testing.T) {
	w := newMoneyWorld(t)
	_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
	fixture(t, err, "the society's VFD account")
	refused(t, ownBank(w.c.s.id), "a society with a VFD account moved to its own bank", refusedAs("society_plan_has_wallet"))

	o, user, member := planOpener(t)
	_, err = askOpen(t, ask{actor: user, member: member})
	fixture(t, err, "a member's request for their VFD account")
	refused(t, ownBank(o.c.s.id), "a society where a member has asked for a VFD account moved to its own bank", refusedAs("society_plan_has_wallet"))
}

func TestOwnBank04_ItsOwnBankIsNamedAndKeptOnThatPlanOnly(t *testing.T) {
	w := newMoneyWorld(t)
	refused(t, setPlan(w.c.s.id, "own_bank", "", "3012345678", "ARGON TEST COOPERATIVE"), "own bank without the bank's name", refusedAs("society_plan_bank_details"))
	refused(t, setPlan(w.c.s.id, "own_bank", "First Bank", "", "ARGON TEST COOPERATIVE"), "own bank without an account number", refusedAs("society_plan_bank_details"))
	refused(t, setPlan(w.c.s.id, "own_bank", "First Bank", "3012345678", ""), "own bank without the account's name", refusedAs("society_plan_bank_details"))
	refused(t, setPlan(w.c.s.id, "own_bank", "First Bank", "301234567", "ARGON TEST COOPERATIVE"), "a nine-digit account number", refusedAs("society_plan_bank_number"))
	refused(t, setPlan(w.c.s.id, "savings_box", "", "", ""), "a plan that does not exist", refusedAs("society_plan_known"))
	accepted(t, ownBank(w.c.s.id), "own bank with its details")
	var plan, number, log string
	fixture(t, db.QueryRow(bg(), `SELECT plan, coalesce(own_bank_account_number, ''),
		(SELECT new_value FROM society_settings_log WHERE society_id = $1 AND setting = 'plan' ORDER BY at DESC LIMIT 1)
		FROM societies WHERE id = $1`, w.c.s.id).Scan(&plan, &number, &log), "the plan")
	if plan != "own_bank" || number != "3012345678" || !strings.Contains(log, "3012345678") {
		t.Fatalf("NOT KEPT — plan %q, account %q, logged %q; want own_bank, 3012345678, logged", plan, number, log)
	}
	accepted(t, setPlan(w.c.s.id, "wallet", "", "", ""), "back to the wallet")
	fixture(t, db.QueryRow(bg(), `SELECT plan, coalesce(own_bank_account_number, '') FROM societies WHERE id = $1`, w.c.s.id).Scan(&plan, &number), "the plan")
	if plan != "wallet" || number != "" {
		t.Fatalf("NOT CLEARED — back on the wallet, plan %q still names account %q", plan, number)
	}
}

func TestOwnBank05_StaffSetThePlanOnTheirPIN(t *testing.T) {
	sa, staff := newStaff(t, true), newStaff(t, false)
	soc, err := foundAs(sa, staffProof(t, sa, "society_founding"))
	fixture(t, err, "a society")
	set := func(who, proof string) error {
		return one(`SELECT staff_set_society_plan($1, $2, $3, 'own_bank', 'First Bank', '3012345678', 'IN-APP COOPERATIVE', $4)`, who, proof, soc, planWhy)
	}
	refused(t, set(staff, staffProof(t, staff, "society_setting")), "the plan set by staff not assigned the society", refusedAs("staff_acts_assigned"))
	refused(t, set(sa, staffProof(t, sa, "founding_officer")), "the plan set on a PIN entered for another act", refusedAs("act_needs_pin_proof"))
	accepted(t, set(sa, staffProof(t, sa, "society_setting")), "the plan set by a super admin")
	var plan string
	var acts int
	fixture(t, db.QueryRow(bg(), `SELECT plan, (SELECT count(*) FROM staff_acts WHERE society_id = $1 AND act = 'setting' AND subject = 'plan = own_bank')
		FROM societies WHERE id = $1`, soc).Scan(&plan, &acts), "the plan")
	if plan != "own_bank" || acts != 1 {
		t.Fatalf("NOT SET — plan %q with %d staff acts; want own_bank, one act", plan, acts)
	}
}

func TestOwnBank06_AnApprovedPayoutSaysToPayFromTheSocietysBank(t *testing.T) {
	w := &vworld{mworld: newMoneyWorld(t)}
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	hold := w.lastSignatureHold(t)
	got := holdException(t, w.c.s.id, hold)
	if !strings.Contains(got, "own bank") || strings.Contains(got, "VFD") {
		t.Fatalf("WRONG WORD — an approved payout in a society on its own bank says %q; want: pay it from the society's own bank and record it (no VFD account will ever come)", got)
	}
}

func TestOwnBank_Control_ASocietyOnTheWalletKeepsItsVFDAccounts(t *testing.T) {
	w := newMoneyWorld(t)
	_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
	accepted(t, err, "a society on the wallet recording its VFD account")
	_, user, member := planOpener(t)
	_, err = askOpen(t, ask{actor: user, member: member})
	accepted(t, err, "a member of a society on the wallet asking for their VFD account")
}
