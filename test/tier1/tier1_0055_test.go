//go:build tier1

// ACCEPTANCE TESTS — 0055, A MEMBER OPENS THEIR OWN VFD ACCOUNT, FROM THEIR
// OWN PHONE (the reviewer, 2026-12-01 and 2026-12-04).
//
//   - the member asks, on their own member_vfd_account act taken with it;
//     nobody asks for someone else; an active member only;
//   - the BVN arrives sealed for the wallet, never empty; the sealed copy is
//     emptied at the outcome, whatever it was, and only then;
//   - one request waiting at a time; none once they have their own account;
//   - a request and an outcome are never edited or deleted;
//   - opened names the member's own account, opened here; an account opened
//     here for a member rests on their waiting request;
//   - one BVN opens one account (a keyed hash, unique among opened).
package tier1

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
)

// openWorld: a society on VFD (the wallet world) and a member of it who can
// sign in, active.
type openWorld struct {
	*vworld
	user, member string
}

func newOpenWorld(t *testing.T) *openWorld {
	t.Helper()
	w := &openWorld{vworld: newWalletWorld(t)}
	w.user, w.member = openingMember(t, w.vworld, "active")
	return w
}

// openingMember: a member of w's society with a PIN, in the given status.
func openingMember(t *testing.T, w *vworld, status string) (user, member string) {
	t.Helper()
	user = w.c.s.user(fmt.Sprintf("Opener %d", seq.Add(1)))
	fixture(t, db.QueryRow(bg(), `INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id)
		VALUES ($1, $2, $3, 'Adaeze Okonkwo', $4, $5, 'cash', '2020-01-01', $6) RETURNING id`,
		w.c.s.id, w.c.s.branch, fmt.Sprintf("O-%d", seq.Add(1)), fmt.Sprintf("+23480%08d", seq.Add(1)), status, user).Scan(&member), "the member")
	fixture(t, one(`INSERT INTO auth_credentials (user_id, pin_hash) VALUES ($1, $2)`, user, hashPIN("4827")), "the member's PIN")
	return
}

// sealedBlob: what the API stores (its shape only matters here: 48 to 512 bytes).
func sealedBlob() []byte { return []byte(fmt.Sprintf("%-80d", seq.Add(1))) }

type ask struct {
	actor, member string
	kind          string // "" = member_vfd_account
	apart         bool   // the act in a transaction of its own
	sealed        []byte // nil = a fresh blob; use noSeal for none
}

var noSeal = []byte{}

// askOpen: the actor's act and the request, in one transaction (unless apart).
func askOpen(t *testing.T, a ask) (string, error) {
	t.Helper()
	if a.kind == "" {
		a.kind = "member_vfd_account"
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
		return x.QueryRow(bg(), `INSERT INTO account_openings (member_id, requested_by_act, bvn_last4, sealed) VALUES ($1, $2, '1234', $3) RETURNING id::text`,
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

func mustAsk(t *testing.T, w *openWorld) string {
	t.Helper()
	id, err := askOpen(t, ask{actor: w.user, member: w.member})
	fixture(t, err, "the member's request")
	return id
}

// bvnHash: the keyed hash the wallet records (any 32 bytes, distinct per BVN).
func bvnHash(bvn string) []byte { h := sha256.Sum256([]byte("k:" + bvn)); return h[:] }

// walletOpens: the wallet records the member's account and the opened outcome,
// in one transaction, as the worker does.
func walletOpens(society, member, opening, bvn string) error {
	return tx(func(x pgx.Tx) error {
		var acct string
		n := vfdNumber()
		if err := x.QueryRow(bg(), `INSERT INTO vfd_accounts (society_id, member_id, account_number, vfd_client_id, how)
			VALUES ($1, $2, $3, $4, 'opened_here') RETURNING id`, society, member, n, "C-"+n).Scan(&acct); err != nil {
			return err
		}
		_, err := x.Exec(bg(), `INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id, bvn_hash) VALUES ($1, 'opened', '00', $2, $3)`,
			opening, acct, bvnHash(bvn))
		return err
	})
}

// walletSays: an outcome without an account (refused, needs_consent, failed).
func walletSays(opening, result string) error {
	return one(`INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, detail) VALUES ($1, $2, '103', 'the date of birth does not match')`, opening, result)
}

func sealedOf(t *testing.T, opening string) bool {
	t.Helper()
	var has bool
	fixture(t, db.QueryRow(bg(), `SELECT sealed IS NOT NULL FROM account_openings WHERE id = $1`, opening).Scan(&has), "the request")
	return has
}

func TestOpening01_TheMemberAsksOnTheirOwnActTakenWithIt(t *testing.T) {
	w := newOpenWorld(t)
	_, err := askOpen(t, ask{actor: w.user, member: w.member, kind: "member_bank_account"})
	refused(t, err, "an account asked for on another kind of act", refusedAs("opening_act"))
	_, err = askOpen(t, ask{actor: w.user, member: w.member, apart: true})
	refused(t, err, "an account asked for on an act taken in another transaction", refusedAs("opening_act"))
}

func TestOpening02_OnlyTheMemberAsks(t *testing.T) {
	w := newOpenWorld(t)
	_, err := askOpen(t, ask{actor: w.s1, member: w.member})
	refused(t, err, "an officer asking for a member's account (the BVN is the member's to give)", refusedAs("opening_by_member"))
	other, _ := openingMember(t, w.vworld, "active")
	_, err = askOpen(t, ask{actor: other, member: w.member})
	refused(t, err, "another member asking for this member's account", refusedAs("opening_by_member"))
}

func TestOpening03_AnActiveMember(t *testing.T) {
	w := newOpenWorld(t)
	user, member := openingMember(t, w.vworld, "suspended")
	_, err := askOpen(t, ask{actor: user, member: member})
	refused(t, err, "a suspended member asking for an account", refusedAs("opening_member_active"))
}

func TestOpening04_TheBVNArrivesSealed(t *testing.T) {
	w := newOpenWorld(t)
	_, err := askOpen(t, ask{actor: w.user, member: w.member, sealed: noSeal})
	refused(t, err, "a request with nothing sealed for the wallet", refusedAs("opening_sealed"))
}

func TestOpening05_OneWaitingAtATime(t *testing.T) {
	w := newOpenWorld(t)
	first := mustAsk(t, w)
	_, err := askOpen(t, ask{actor: w.user, member: w.member})
	refused(t, err, "a second request while the first waits", refusedAs("opening_waiting"))
	// Once the first has an outcome without an account, they may ask again.
	fixture(t, walletSays(first, "refused"), "VFD's refusal")
	_, err = askOpen(t, ask{actor: w.user, member: w.member})
	accepted(t, err, "a new request after the last was refused")
}

func TestOpening06_NoneOnceTheyHaveTheirOwn(t *testing.T) {
	w := newOpenWorld(t)
	fixture(t, walletOpens(w.c.s.id, w.member, mustAsk(t, w), "22212345678"), "the account opened")
	_, err := askOpen(t, ask{actor: w.user, member: w.member})
	refused(t, err, "a request from a member who has their own account", refusedAs("opening_has_account"))
}

func TestOpening07_ARequestIsNeverEdited(t *testing.T) {
	w := newOpenWorld(t)
	id := mustAsk(t, w)
	refused(t, one(`UPDATE account_openings SET bvn_last4 = '9999' WHERE id = $1`, id), "a request's last four digits edited", refusedAs("opening_append_only"))
	refused(t, one(`UPDATE account_openings SET sealed = NULL WHERE id = $1`, id), "the sealed copy emptied before any outcome", refusedAs("opening_append_only"))
	refused(t, one(`DELETE FROM account_openings WHERE id = $1`, id), "a request deleted", refusedAs("opening_append_only"))
}

func TestOpening08_TheSealedCopyIsEmptiedAtTheOutcome(t *testing.T) {
	for _, result := range []string{"refused", "needs_consent", "failed", "opened"} {
		w := newOpenWorld(t)
		id := mustAsk(t, w)
		if !sealedOf(t, id) {
			t.Fatalf("FIXTURE — the request has no sealed copy before its outcome")
		}
		if result == "opened" {
			fixture(t, walletOpens(w.c.s.id, w.member, id, fmt.Sprintf("222%08d", seq.Add(1))), "the account opened")
		} else {
			fixture(t, walletSays(id, result), "VFD's answer")
		}
		if sealedOf(t, id) {
			t.Fatalf("SEALED KEPT — after a %s outcome the BVN's sealed copy is still stored; it is emptied at the outcome, whatever it was", result)
		}
	}
}

func TestOpening09_AnOutcomeIsNeverEdited(t *testing.T) {
	w := newOpenWorld(t)
	id := mustAsk(t, w)
	fixture(t, walletSays(id, "refused"), "VFD's refusal")
	refused(t, one(`UPDATE account_opening_outcomes SET result = 'failed' WHERE opening_id = $1`, id), "an outcome edited", refusedAs("vfd_records_append_only"))
	refused(t, one(`DELETE FROM account_opening_outcomes WHERE opening_id = $1`, id), "an outcome deleted", refusedAs("vfd_records_append_only"))
}

func TestOpening10_OpenedNamesTheMembersOwnAccount(t *testing.T) {
	w := newOpenWorld(t)
	id := mustAsk(t, w)
	// w.bMem's account (the wallet world's), not this member's.
	var theirs string
	fixture(t, db.QueryRow(bg(), `SELECT id FROM vfd_accounts WHERE member_id = $1`, w.bMem).Scan(&theirs), "another member's account")
	err := one(`INSERT INTO account_opening_outcomes (opening_id, result, vfd_code, vfd_account_id, bvn_hash) VALUES ($1, 'opened', '00', $2, $3)`, id, theirs, bvnHash("22200000001"))
	refused(t, err, "opened, naming another member's account", refusedAs("opening_names_members_account"))
}

func TestOpening11_AnAccountOpenedHereRestsOnTheirRequest(t *testing.T) {
	w := newOpenWorld(t)
	n := vfdNumber()
	err := one(`INSERT INTO vfd_accounts (society_id, member_id, account_number, vfd_client_id, how) VALUES ($1, $2, $3, 'C-1', 'opened_here')`, w.c.s.id, w.member, n)
	refused(t, err, "a member's account opened here with no request of theirs", refusedAs("vfd_account_on_request"))
}

func TestOpening12_OneBVNOpensOneAccount(t *testing.T) {
	w := newOpenWorld(t)
	bvn := fmt.Sprintf("223%08d", seq.Add(1))
	fixture(t, walletOpens(w.c.s.id, w.member, mustAsk(t, w), bvn), "the first account")
	user, member := openingMember(t, w.vworld, "active")
	id, err := askOpen(t, ask{actor: user, member: member})
	fixture(t, err, "the second member's request")
	refused(t, walletOpens(w.c.s.id, member, id, bvn), "a second account opened on the same BVN", want{codes: []string{"23505"}, constraint: "opening_bvn_once"})
}

func TestOpening_Control_AMemberOpensTheirAccount(t *testing.T) {
	w := newOpenWorld(t)
	id, err := askOpen(t, ask{actor: w.user, member: w.member})
	accepted(t, err, "the member asks for their own account")
	accepted(t, walletOpens(w.c.s.id, w.member, id, fmt.Sprintf("224%08d", seq.Add(1))), "the wallet records the account opened")
	var state, number string
	fixture(t, db.QueryRow(bg(), `SELECT state, coalesce(account_number, '') FROM member_account_openings WHERE id = $1`, id).Scan(&state, &number), "the request read back")
	if state != "opened" || number == "" {
		t.Fatalf("NOT OPENED — the request reads %q with account %q; want opened, with its number", state, number)
	}
}
