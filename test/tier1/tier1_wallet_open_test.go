//go:build tier1

// ACCEPTANCE TESTS — THE WALLET OPENS MEMBERS' OWN ACCOUNTS (0055). Each
// waiting request, sealed for the wallet alone: opened with its key, sent to
// VFD (POST /client/tier/individual) with the register's name the right way
// round, and the account recorded with the outcome. One BVN opens one
// account; VFD's refusal is said in the member's words; an answer nobody can
// read is "failed", never a refusal. The BVN is never logged.
package tier1

import (
	"math/rand/v2"
	"fmt"
	"strings"
	"testing"

	"github.com/argon/backend/internal/seal"
	"github.com/argon/backend/internal/wallet"
)

const openPath = "/client/tier/individual"

// freshBVN: a BVN no other test, and no one in the data, has opened an account
// on (opening_bvn_once). Random, not counted: the restore drill runs these
// suites on a copy of the live data, where a fixed test BVN had already opened
// an account (the drill of 2026-12-06 failed on "22212345678").
func freshBVN() string { return fmt.Sprintf("2%010d", rand.Int64N(10000000000)) }

// openReady: a member of the wallet world with their request waiting, sealed
// with the wallet's test key; and a worker holding that key.
func openReady(t *testing.T, w *vworld, bvn string) (member, opening string) {
	t.Helper()
	user, member := openingMember(t, w, "active")
	sealed, err := testSealer.Seal(seal.Details{BVN: bvn, DOB: vfdDOB})
	fixture(t, err, "the sealed BVN")
	opening, err = askOpen(t, ask{actor: user, member: member, sealed: sealed})
	fixture(t, err, "the member's request")
	return member, opening
}

func openWorker(t *testing.T, w *vworld, f *switchVFD) wallet.Worker {
	t.Helper()
	walletCfg = func(c *wallet.Config) { c.Opener = testOpener }
	return walletWorkerFor(t, w.c.s.id, f.srv.URL)
}

type openOutcome struct {
	result, code, detail string
	account, hash        bool
	sealed               bool
}

func outcomeOf(t *testing.T, opening string) openOutcome {
	t.Helper()
	var o openOutcome
	var code, detail *string
	err := db.QueryRow(bg(), `SELECT x.result, x.vfd_code, x.detail, x.vfd_account_id IS NOT NULL, x.bvn_hash IS NOT NULL, o.sealed IS NOT NULL
		FROM account_openings o LEFT JOIN account_opening_outcomes x ON x.opening_id = o.id WHERE o.id = $1`, opening).
		Scan(&o.result, &code, &detail, &o.account, &o.hash, &o.sealed)
	if err != nil {
		// No outcome: result is NULL.
		var sealed bool
		fixture(t, db.QueryRow(bg(), `SELECT sealed IS NOT NULL FROM account_openings WHERE id = $1`, opening).Scan(&sealed), "the request")
		return openOutcome{sealed: sealed}
	}
	if code != nil {
		o.code = *code
	}
	if detail != nil {
		o.detail = *detail
	}
	return o
}

func TestWalletWorker23_AMembersAccountIsOpenedAndRecorded(t *testing.T) {
	w := newWalletWorld(t)
	bvn := freshBVN()
	member, opening := openReady(t, w, bvn)
	f := newSwitchVFD(t, modes(map[string]string{openPath: "open_ok"}))
	r := tick(t, openWorker(t, w, f))
	if f.count(openPath) != 1 {
		t.Fatalf("NOT ASKED — VFD was asked %d times to open the account; want once", f.count(openPath))
	}
	var phone string
	fixture(t, db.QueryRow(bg(), `SELECT phone FROM members WHERE id = $1`, member).Scan(&phone), "the member's phone")
	for _, c := range f.all() {
		if c.Path != openPath {
			continue
		}
		for k, v := range map[string]string{"lastname": "Okonkwo", "firstname": "Adaeze", "bvn": bvn, "dob": vfdDOBText, "phone": "0" + phone[4:]} {
			if vfdStr(c.Body, k) != v {
				t.Fatalf("WRONG REQUEST — %s is %q; want %q (the register's Adaeze Okonkwo: Okonkwo the surname)", k, vfdStr(c.Body, k), v)
			}
		}
	}
	var number, how string
	if err := db.QueryRow(bg(), `SELECT account_number, how FROM vfd_accounts WHERE member_id = $1`, member).Scan(&number, &how); err != nil || number != memberAcct || how != "opened_here" {
		t.Fatalf("NOT RECORDED — the member's account: %q %q (%v); want %s, opened here", number, how, err, memberAcct)
	}
	if o := outcomeOf(t, opening); o.result != "opened" || !o.account || !o.hash || o.sealed || r.Opened != 1 {
		t.Fatalf("WRONG OUTCOME — %+v, round opened %d; want opened with the account and the BVN's hash, the sealed copy gone, counted", o, r.Opened)
	}
	if strings.Contains(walletLogs.String(), bvn) {
		t.Fatalf("LOGGED — the BVN is in the wallet's log")
	}
	tick(t, openWorker(t, w, f))
	if f.count(openPath) != 1 {
		t.Fatalf("ASKED AGAIN — VFD asked %d times; an opened request is done", f.count(openPath))
	}
}

// One BVN, one account: a second member on the same BVN is refused here.
func TestWalletWorker24_ABVNThatOpenedAnAccountNeverOpensAnother(t *testing.T) {
	w := newWalletWorld(t)
	bvn := freshBVN()
	_, first := openReady(t, w, bvn)
	f := newSwitchVFD(t, modes(map[string]string{openPath: "open_fresh"}))
	tick(t, openWorker(t, w, f))
	if o := outcomeOf(t, first); o.result != "opened" {
		t.Fatalf("FIXTURE: the first member's account: %+v", o)
	}
	_, second := openReady(t, w, bvn)
	tick(t, openWorker(t, w, f))
	if o := outcomeOf(t, second); o.result != "refused" || o.code != "bvn_used" || o.account || f.count(openPath) != 1 {
		t.Fatalf("OPENED TWICE — the second member on the same BVN: %+v, VFD asked %d times; want refused bvn_used, VFD not asked", o, f.count(openPath))
	}
}

// VFD's refusal, in the member's words; the sealed copy is gone either way.
func TestWalletWorker25_VFDsRefusalIsSaidInTheMembersWords(t *testing.T) {
	w := newWalletWorld(t)
	member, opening := openReady(t, w, freshBVN())
	f := newSwitchVFD(t, modes(map[string]string{openPath: "open_103"}))
	r := tick(t, openWorker(t, w, f))
	o := outcomeOf(t, opening)
	if o.result != "refused" || o.code != "103" || !strings.Contains(o.detail, "date of birth") || o.sealed || r.OpenRefused != 1 {
		t.Fatalf("WRONG OUTCOME — %+v; want refused 103, the date of birth named, the sealed copy gone, counted", o)
	}
	var n int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM vfd_accounts WHERE member_id = $1`, member).Scan(&n), "the member's accounts")
	if n != 0 {
		t.Fatalf("RECORDED — %d accounts after a refusal; want none", n)
	}
}

// An answer nobody can read is "failed" (ask again); VFD's 929 is a refusal a
// person looks into.
func TestWalletWorker26_AnUnclearAnswerFailsAndAnExistingClientIsRefused(t *testing.T) {
	w := newWalletWorld(t)
	_, opening := openReady(t, w, freshBVN())
	f := newSwitchVFD(t, modes(map[string]string{openPath: "garbage"}))
	tick(t, openWorker(t, w, f))
	if o := outcomeOf(t, opening); o.result != "failed" || o.account || o.sealed {
		t.Fatalf("WRONG OUTCOME — VFD's unreadable answer recorded as %+v; want failed, so the member asks again", o)
	}
	_, opening = openReady(t, w, freshBVN())
	f.set(openPath, "open_929")
	tick(t, openWorker(t, w, f))
	if o := outcomeOf(t, opening); o.result != "refused" || o.code != "929" || !strings.Contains(o.detail, "officer") {
		t.Fatalf("WRONG OUTCOME — VFD's 929 recorded as %+v; want refused 929, an officer to look into it", o)
	}
}

// 0056: money VFD confirms into a member's own account is theirs, their
// savings, at once (the database posts it; the worker records VFD's word).
func TestWalletWorker27_MoneyIntoAMembersOwnAccountIsTheirSavings(t *testing.T) {
	w := newWalletWorld(t)
	ref := vfdRefNew()
	note := arrived(t, ref, w.memAcct)
	f := newSwitchVFD(t, map[string]string{"/transactions": "requery_inflow:" + w.memAcct})
	tick(t, walletWorkerFor(t, w.c.s.id, f.srv.URL))
	n, kobo, acct := inflowsOf(t, ref)
	if n != 1 || kobo != 600000 || acct != w.memAcct {
		t.Fatalf("NOT RECORDED — %d inflow(s) of %d kobo to %s; want one, ₦6,000 as VFD says, to the member's own account (attempts %v)", n, kobo, acct, inflowAttempts(t, note))
	}
	var member, how string
	fixture(t, db.QueryRow(bg(), `SELECT p.member_id::text, p.how FROM vfd_inflow_postings p JOIN vfd_inflows i ON i.id = p.inflow_id WHERE i.vfd_reference = $1`, ref).Scan(&member, &how), "the posting")
	if member != w.bMem || how != "deposit" {
		t.Fatalf("WRONG POSTING — credited to %s as %q; want the account's member %s, a deposit", member, how, w.bMem)
	}
}
