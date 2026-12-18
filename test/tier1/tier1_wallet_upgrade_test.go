//go:build tier1

// ACCEPTANCE TESTS — THE WALLET MOVES MEMBERS' OWN ACCOUNTS TO TIER 2 (0080).
// Each waiting request, the NIN sealed for the wallet alone: opened with its
// key, sent to VFD (POST /client/update) with the member's own account
// number, and VFD's answer recorded. One NIN upgrades one member; VFD's
// refusal is said in the member's words; an answer naming no tier is
// "failed". The NIN is never logged.
package tier1

import (
	"strings"
	"testing"

	"github.com/argon/backend/internal/wallet"
)

const upgradePath = "/client/update"

// upgradeReady: a member of the wallet world with their own account and a
// waiting upgrade, the NIN sealed with the wallet's test key.
func upgradeReady(t *testing.T, w *vworld, nin string) (account, upgrade string) {
	t.Helper()
	user, member := openingMember(t, w, "active")
	_, opening := func() (string, string) {
		id, err := askOpen(t, ask{actor: user, member: member})
		fixture(t, err, "the member's opening")
		return member, id
	}()
	fixture(t, walletOpens(w.c.s.id, member, opening, freshBVN()), "the member's own account")
	fixture(t, db.QueryRow(bg(), `SELECT account_number FROM vfd_accounts WHERE member_id = $1`, member).Scan(&account), "the account")
	sealed, err := testSealer.SealNIN(nin)
	fixture(t, err, "the sealed NIN")
	upgrade, err = askUpgrade(t, upAsk{actor: user, member: member, sealed: sealed})
	fixture(t, err, "the member's upgrade request")
	return account, upgrade
}

type upgradeOutcome struct {
	result, code, detail string
	tier                 int
	hash, sealed         bool
}

func upgradeOutcomeOf(t *testing.T, upgrade string) upgradeOutcome {
	t.Helper()
	var o upgradeOutcome
	var result, code, detail *string
	var tier *int
	fixture(t, db.QueryRow(bg(), `SELECT x.result, x.vfd_code, x.detail, x.tier, x.nin_hash IS NOT NULL, u.sealed IS NOT NULL
		FROM tier_upgrades u LEFT JOIN tier_upgrade_outcomes x ON x.upgrade_id = u.id WHERE u.id = $1`, upgrade).
		Scan(&result, &code, &detail, &tier, &o.hash, &o.sealed), "the upgrade")
	for p, v := range map[*string]*string{&o.result: result, &o.code: code, &o.detail: detail} {
		if v != nil {
			*p = *v
		}
	}
	if tier != nil {
		o.tier = *tier
	}
	return o
}

func upgradeWorker(t *testing.T, w *vworld, f *switchVFD) wallet.Worker {
	t.Helper()
	walletCfg = func(c *wallet.Config) { c.Opener = testOpener }
	return walletWorkerFor(t, w.c.s.id, f.srv.URL)
}

func TestWalletWorker37_AMembersAccountIsUpgradedToTheTierVFDNames(t *testing.T) {
	w := newWalletWorld(t)
	nin := freshNIN()
	account, upgrade := upgradeReady(t, w, nin)
	f := newSwitchVFD(t, modes(map[string]string{upgradePath: "upgrade_ok"}))
	r := tick(t, upgradeWorker(t, w, f))
	if f.count(upgradePath) != 1 {
		t.Fatalf("NOT ASKED — VFD was asked %d times to upgrade the account; want once", f.count(upgradePath))
	}
	for _, c := range f.all() {
		if c.Path == upgradePath && (vfdStr(c.Body, "accountNo") != account || vfdStr(c.Body, "nin") != nin) {
			t.Fatalf("WRONG REQUEST — accountNo %q, nin %q; want the member's own account %s and their NIN", vfdStr(c.Body, "accountNo"), vfdStr(c.Body, "nin"), account)
		}
	}
	if o := upgradeOutcomeOf(t, upgrade); o.result != "upgraded" || o.tier != 2 || !o.hash || o.sealed || r.Upgraded != 1 {
		t.Fatalf("WRONG OUTCOME — %+v, round upgraded %d; want upgraded to tier 2 with the NIN's hash, the sealed copy gone, counted", o, r.Upgraded)
	}
	if strings.Contains(walletLogs.String(), nin) {
		t.Fatalf("LOGGED — the NIN is in the wallet's log")
	}
	tick(t, upgradeWorker(t, w, f))
	if f.count(upgradePath) != 1 {
		t.Fatalf("ASKED AGAIN — VFD asked %d times; an upgraded request is done", f.count(upgradePath))
	}
}

// One NIN, one member: a second member on the same NIN is refused here.
func TestWalletWorker38_ANINThatUpgradedOneMemberNeverUpgradesAnother(t *testing.T) {
	w := newWalletWorld(t)
	nin := freshNIN()
	_, first := upgradeReady(t, w, nin)
	f := newSwitchVFD(t, modes(map[string]string{upgradePath: "upgrade_ok"}))
	tick(t, upgradeWorker(t, w, f))
	if o := upgradeOutcomeOf(t, first); o.result != "upgraded" {
		t.Fatalf("FIXTURE: the first member's upgrade: %+v", o)
	}
	_, second := upgradeReady(t, w, nin)
	tick(t, upgradeWorker(t, w, f))
	if o := upgradeOutcomeOf(t, second); o.result != "refused" || o.code != "nin_used" || f.count(upgradePath) != 1 {
		t.Fatalf("UPGRADED TWICE — the second member on the same NIN: %+v, VFD asked %d times; want refused nin_used, VFD not asked", o, f.count(upgradePath))
	}
}

// VFD's refusal, in the member's words; an answer naming no tier is failed.
// The sealed copy is gone either way.
func TestWalletWorker39_AnUpgradeRefusedIsSaidInTheMembersWords(t *testing.T) {
	w := newWalletWorld(t)
	_, upgrade := upgradeReady(t, w, freshNIN())
	f := newSwitchVFD(t, modes(map[string]string{upgradePath: "upgrade_199"}))
	r := tick(t, upgradeWorker(t, w, f))
	o := upgradeOutcomeOf(t, upgrade)
	if o.result != "refused" || o.code != "199" || !strings.Contains(o.detail, "NIN") || o.sealed || o.tier != 0 || r.UpgradeRefused != 1 {
		t.Fatalf("WRONG OUTCOME — %+v; want refused 199, the NIN named, the sealed copy gone, no tier, counted", o)
	}
	_, unclear := upgradeReady(t, w, freshNIN())
	f.set(upgradePath, "upgrade_no_tier")
	tick(t, upgradeWorker(t, w, f))
	if o := upgradeOutcomeOf(t, unclear); o.result != "failed" || o.tier != 0 || o.sealed {
		t.Fatalf("WRONG OUTCOME — VFD's success naming no tier: %+v; want failed, no tier assumed, the sealed copy gone", o)
	}
}
