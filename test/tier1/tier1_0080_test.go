//go:build tier1

// ACCEPTANCE TESTS — 0080, A MEMBER MOVES THEIR OWN VFD ACCOUNT UP TO TIER 2
// WITH THEIR NIN (the user, 2026-12-18, on VFD's KYC notice).
//
//   - the member asks, on their own member_tier_upgrade act taken with it;
//     nobody asks for someone else; an active member only;
//   - on their own VFD account, which they have first; not once upgraded;
//   - the NIN arrives sealed for the wallet; the sealed copy is emptied at the
//     outcome, whatever it was, and only then;
//   - one request waiting at a time;
//   - a request and an outcome are never edited or deleted;
//   - one NIN upgrades one member (a keyed hash, unique among upgraded).
package tier1

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// upWorld: a member with their own VFD account, opened here.
type upWorld struct {
	*openWorld
}

func newUpWorld(t *testing.T) *upWorld {
	t.Helper()
	w := &upWorld{openWorld: newOpenWorld(t)}
	fixture(t, walletOpens(w.c.s.id, w.member, mustAsk(t, w.openWorld), freshBVN()), "the member's own account")
	return w
}

type upAsk struct {
	actor, member string
	kind          string // "" = member_tier_upgrade
	apart         bool
	sealed        []byte // nil = a fresh blob; noSeal for none
}

func askUpgrade(t *testing.T, a upAsk) (string, error) {
	t.Helper()
	if a.kind == "" {
		a.kind = "member_tier_upgrade"
	}
	var sealed any = a.sealed
	if a.sealed == nil {
		sealed = sealedBlob()
	} else if len(a.sealed) == 0 {
		sealed = nil
	}
	proof := stepUp(t, a.actor, a.kind)
	var act, id string
	mk := func(x pgx.Tx) error {
		return x.QueryRow(bg(), `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ($1, $2, $3) RETURNING id`, a.kind, a.actor, proof).Scan(&act)
	}
	rec := func(x pgx.Tx) error {
		return x.QueryRow(bg(), `INSERT INTO tier_upgrades (member_id, requested_by_act, nin_last4, sealed) VALUES ($1, $2, '6789', $3) RETURNING id::text`,
			a.member, act, sealed).Scan(&id)
	}
	if a.apart {
		if err := tx(mk); err != nil {
			return "", err
		}
		return id, tx(rec)
	}
	return id, tx(func(x pgx.Tx) error {
		if err := mk(x); err != nil {
			return err
		}
		return rec(x)
	})
}

func mustUpgradeAsk(t *testing.T, w *upWorld) string {
	t.Helper()
	id, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	fixture(t, err, "the member's upgrade request")
	return id
}

func ninHash(nin string) []byte { h := sha256.Sum256([]byte("n:" + nin)); return h[:] }

func freshNIN() string { return fmt.Sprintf("7%010d", seq.Add(1)) }

func walletUpgrades(upgrade, nin string) error {
	return one(`INSERT INTO tier_upgrade_outcomes (upgrade_id, result, tier, vfd_code, nin_hash) VALUES ($1, 'upgraded', 2, '00', $2)`, upgrade, ninHash(nin))
}

func walletUpgradeSays(upgrade, result string) error {
	return one(`INSERT INTO tier_upgrade_outcomes (upgrade_id, result, vfd_code, detail) VALUES ($1, $2, '199', 'Unable to upgrade account')`, upgrade, result)
}

func upSealed(t *testing.T, upgrade string) bool {
	t.Helper()
	var has bool
	fixture(t, db.QueryRow(bg(), `SELECT sealed IS NOT NULL FROM tier_upgrades WHERE id = $1`, upgrade).Scan(&has), "the upgrade request")
	return has
}

func TestUpgrade01_TheMemberAsksOnTheirOwnActTakenWithIt(t *testing.T) {
	w := newUpWorld(t)
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member, kind: "member_vfd_account"})
	refused(t, err, "an upgrade asked for on another kind of act", refusedAs("upgrade_act"))
	_, err = askUpgrade(t, upAsk{actor: w.user, member: w.member, apart: true})
	refused(t, err, "an upgrade asked for on an act taken in another transaction", refusedAs("upgrade_act"))
}

func TestUpgrade02_OnlyTheMemberAsks(t *testing.T) {
	w := newUpWorld(t)
	_, err := askUpgrade(t, upAsk{actor: w.s1, member: w.member})
	refused(t, err, "an officer asking for a member's upgrade (the NIN is the member's to give)", refusedAs("upgrade_by_member"))
	other, _ := openingMember(t, w.vworld, "active")
	_, err = askUpgrade(t, upAsk{actor: other, member: w.member})
	refused(t, err, "another member asking for this member's upgrade", refusedAs("upgrade_by_member"))
}

func TestUpgrade03_AnActiveMember(t *testing.T) {
	w := newUpWorld(t)
	fixture(t, one(`UPDATE members SET status = 'suspended' WHERE id = $1`, w.member), "the member suspended")
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	refused(t, err, "a suspended member asking for an upgrade", refusedAs("upgrade_member_active"))
}

func TestUpgrade04_TheNINArrivesSealed(t *testing.T) {
	w := newUpWorld(t)
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member, sealed: noSeal})
	refused(t, err, "a request with nothing sealed for the wallet", refusedAs("upgrade_sealed"))
}

func TestUpgrade05_OnTheirOwnAccountOnly(t *testing.T) {
	w := newOpenWorld(t) // no account of their own yet
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	refused(t, err, "an upgrade for a member with no VFD account of their own", refusedAs("upgrade_no_account"))
}

func TestUpgrade06_OneWaitingAtATime(t *testing.T) {
	w := newUpWorld(t)
	first := mustUpgradeAsk(t, w)
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	refused(t, err, "a second request while the first waits", refusedAs("upgrade_waiting"))
	fixture(t, walletUpgradeSays(first, "refused"), "VFD's refusal")
	_, err = askUpgrade(t, upAsk{actor: w.user, member: w.member})
	accepted(t, err, "a new request after the last was refused")
}

func TestUpgrade07_NoneOnceUpgraded(t *testing.T) {
	w := newUpWorld(t)
	fixture(t, walletUpgrades(mustUpgradeAsk(t, w), freshNIN()), "the upgrade")
	_, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	refused(t, err, "a request from a member already on tier 2", refusedAs("upgrade_done"))
}

func TestUpgrade08_ARequestIsNeverEdited(t *testing.T) {
	w := newUpWorld(t)
	id := mustUpgradeAsk(t, w)
	refused(t, one(`UPDATE tier_upgrades SET nin_last4 = '0000' WHERE id = $1`, id), "a request's last four digits edited", refusedAs("upgrade_append_only"))
	refused(t, one(`UPDATE tier_upgrades SET sealed = NULL WHERE id = $1`, id), "the sealed copy emptied before any outcome", refusedAs("upgrade_append_only"))
	refused(t, one(`DELETE FROM tier_upgrades WHERE id = $1`, id), "a request deleted", refusedAs("upgrade_append_only"))
}

func TestUpgrade09_TheSealedCopyIsEmptiedAtTheOutcome(t *testing.T) {
	for _, result := range []string{"refused", "failed", "upgraded"} {
		w := newUpWorld(t)
		id := mustUpgradeAsk(t, w)
		if !upSealed(t, id) {
			t.Fatalf("FIXTURE — the request has no sealed copy before its outcome")
		}
		if result == "upgraded" {
			fixture(t, walletUpgrades(id, freshNIN()), "the upgrade")
		} else {
			fixture(t, walletUpgradeSays(id, result), "VFD's answer")
		}
		if upSealed(t, id) {
			t.Fatalf("SEALED KEPT — after a %s outcome the NIN's sealed copy is still stored; it is emptied at the outcome, whatever it was", result)
		}
	}
}

func TestUpgrade10_AnOutcomeIsNeverEdited(t *testing.T) {
	w := newUpWorld(t)
	id := mustUpgradeAsk(t, w)
	fixture(t, walletUpgradeSays(id, "refused"), "VFD's refusal")
	refused(t, one(`UPDATE tier_upgrade_outcomes SET result = 'failed' WHERE upgrade_id = $1`, id), "an outcome edited", refusedAs("vfd_records_append_only"))
	refused(t, one(`DELETE FROM tier_upgrade_outcomes WHERE upgrade_id = $1`, id), "an outcome deleted", refusedAs("vfd_records_append_only"))
}

func TestUpgrade11_OneNINUpgradesOneMember(t *testing.T) {
	w := newUpWorld(t)
	nin := freshNIN()
	fixture(t, walletUpgrades(mustUpgradeAsk(t, w), nin), "the first upgrade")
	w2 := &upWorld{openWorld: &openWorld{vworld: w.vworld}}
	w2.user, w2.member = openingMember(t, w.vworld, "active")
	fixture(t, walletOpens(w.c.s.id, w2.member, mustAsk(t, w2.openWorld), freshBVN()), "the second member's account")
	refused(t, walletUpgrades(mustUpgradeAsk(t, w2), nin), "a second member upgraded on the same NIN", want{codes: []string{"23505"}, constraint: "upgrade_nin_once"})
}

func TestUpgrade12_UpgradedSaysItsTierAndKeepsTheHash(t *testing.T) {
	w := newUpWorld(t)
	id := mustUpgradeAsk(t, w)
	refused(t, one(`INSERT INTO tier_upgrade_outcomes (upgrade_id, result, vfd_code, nin_hash) VALUES ($1, 'upgraded', '00', $2)`, id, ninHash(freshNIN())),
		"upgraded with no tier", want{codes: []string{"23514"}, constraint: "upgrade_upgraded_tier"})
	refused(t, one(`INSERT INTO tier_upgrade_outcomes (upgrade_id, result, tier, vfd_code) VALUES ($1, 'upgraded', 2, '00')`, id),
		"upgraded with no hash of the NIN", want{codes: []string{"23514"}, constraint: "upgrade_upgraded_keeps_hash"})
}

func TestUpgrade_Control_AMemberMovesToTier2(t *testing.T) {
	w := newUpWorld(t)
	id, err := askUpgrade(t, upAsk{actor: w.user, member: w.member})
	accepted(t, err, "the member asks to move to tier 2")
	accepted(t, walletUpgrades(id, freshNIN()), "the wallet records VFD's upgrade")
	var state string
	var tier int
	fixture(t, db.QueryRow(bg(), `SELECT state, coalesce(tier, 0) FROM member_tier_upgrades WHERE id = $1`, id).Scan(&state, &tier), "the request read back")
	if state != "upgraded" || tier != 2 {
		t.Fatalf("NOT UPGRADED — the request reads %q, tier %d; want upgraded, tier 2", state, tier)
	}
}

// 0055's hole, closed here: an opened account outcome keeps its BVN's hash,
// or "one BVN, one account" cannot see it.
func TestUpgrade13_AnOpenedAccountKeepsItsBVNHash(t *testing.T) {
	w := newOpenWorld(t)
	id := mustAsk(t, w)
	err := tx(func(x pgx.Tx) error {
		var acct string
		n := vfdNumber()
		if err := x.QueryRow(bg(), `INSERT INTO vfd_accounts (society_id, member_id, account_number, vfd_client_id, how)
			VALUES ($1, $2, $3, $4, 'opened_here') RETURNING id`, w.c.s.id, w.member, n, "C-"+n).Scan(&acct); err != nil {
			return err
		}
		_, err := x.Exec(bg(), `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id) VALUES ($1, 'opened', '00', $2)`, id, acct)
		return err
	})
	refused(t, err, "an account recorded opened with no hash of its BVN", want{codes: []string{"23514"}, constraint: "opening_opened_keeps_hash"})
}
