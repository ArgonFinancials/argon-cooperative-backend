//go:build tier1

// ACCEPTANCE TESTS — 0056: MONEY INTO A MEMBER'S OWN ACCOUNT IS THEIR SAVINGS
// (the reviewer, 2026-12-01 and 2026-12-05).
//
//	A DEPOSIT: money VFD confirms into a member's own VFD account is posted at
//	once as their contribution, by the system, no claim.
//	WHERE: the society's account or one of its own members'; nothing else.
//	ARGON'S OWN MONEY (the pool, a society's account) is never a deposit: it
//	waits for an officer, and says so.
//	A CLAIM never takes money that went into a member's account.
//	A notification for a member's account is their society's to see.
package tier1

import (
	"strings"
	"testing"
)

func postingHow(t *testing.T, inflow string) string {
	t.Helper()
	var how string
	db.QueryRow(bg(), `SELECT how FROM vfd_inflow_postings WHERE inflow_id = $1`, inflow).Scan(&how)
	return how
}

func exceptionOf(t *testing.T, kind, subject string) (society, detail string) {
	t.Helper()
	db.QueryRow(bg(), `SELECT coalesce(society_id::text, ''), detail FROM wallet_exceptions WHERE kind = $1 AND subject_id = $2`, kind, subject).Scan(&society, &detail)
	return
}

func TestDeposit01_MoneyIntoTheirOwnAccountIsTheirSavings(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "money from a bank into the member's own account")
	p := wantPosted(t, in, w.bMem, 300000, "a deposit into the member's own account")
	if p.actor != nil || p.label != "Argon system, on VFD's confirmation" {
		t.Fatalf("ATTRIBUTED — the posting names user %v, label %q: VFD's confirmation posts it, no person", p.actor, p.label)
	}
	if how := postingHow(t, in); how != "deposit" {
		t.Fatalf("WRONG RECORD — posted as %q; want deposit", how)
	}
}

func TestDeposit02_OnlyTheSocietysOwnAccounts(t *testing.T) {
	w := newClaimWorld(t)
	refused(t, second(inflowFrom(w.c.s.id, vfdNumber(), sessionNew(), "0123456789", 300000)), "money into an account nobody recorded", refusedAs("vfd_inflow_to_society_account"))
	// The other society's member's own account, recorded as this society's money.
	otherAcct := vfdNumber()
	fixture(t, memberAccount(w.other.id, w.otherMem, otherAcct, "C-"+otherAcct), "the other society's member's account")
	refused(t, second(inflowFrom(w.c.s.id, otherAcct, sessionNew(), "0123456789", 300000)), "money into another society's member's account, as this society's", refusedAs("vfd_inflow_to_society_account"))
}

func TestDeposit03_ArgonsOwnMoneyIsNotADeposit(t *testing.T) {
	w := newClaimWorld(t)
	for what, from := range map[string]string{"Argon's pool": ensurePool(), "the society's own account": w.socAcct, "another society's account": w.otherAcct} {
		in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), from, 300000)
		accepted(t, err, "money from "+what+" into the member's own account")
		if _, n := postingOf(t, in); n != 0 {
			t.Fatalf("CREDITED — money from %s into the member's account was posted as their savings: the books already hold it", what)
		}
		soc, detail := exceptionOf(t, "inflow_unclaimed", in)
		if soc != w.c.s.id || !strings.Contains(detail, "Argon's own money") {
			t.Fatalf("NOT SAID — money from %s waits for an officer: exception %q for society %q; want it said, for %s", what, detail, soc, w.c.s.id)
		}
	}
}

func TestDeposit04_AClaimNeverTakesADeposit(t *testing.T) {
	w := newClaimWorld(t)
	s := sessionNew()
	in, err := inflowFrom(w.c.s.id, w.memAcct, s, w.socAcct, 300000)
	accepted(t, err, "money from the society's account into the member's own (waiting for an officer)")
	user, member := openingMember(t, w.vworld, "active")
	_, err = claim(w.c.s.id, member, user, s, 300000)
	accepted(t, err, "another member claiming that payment's session")
	db.Exec(bg(), `SELECT contribution_rematch()`)
	if p, n := postingOf(t, in); n != 0 {
		t.Fatalf("TAKEN — money into member %s's own account was credited to %s by a claim", w.bMem, p.member)
	}
}

func TestDeposit05_ANotificationForAMembersAccountIsTheirSocietys(t *testing.T) {
	w := newClaimWorld(t)
	var note string
	fixture(t, db.QueryRow(bg(), `INSERT INTO vfd_notifications (kind, reference, account_number, raw, signed, source, received_at)
		VALUES ('inflow', $1, $2, '{}', true, 'webhook', now() - interval '11 minutes') RETURNING id::text`, vfdRefNew(), w.memAcct).Scan(&note), "a notification for the member's account")
	if soc, _ := exceptionOf(t, "notification_unconfirmed", note); soc != w.c.s.id {
		t.Fatalf("NOBODY'S — an unconfirmed notification for a member's own account is shown for society %q; want theirs, %s", soc, w.c.s.id)
	}
}

// Into the society's own account, as before (0032): from a member's own
// account it is theirs; from anyone else it waits for a claim.
func TestDeposit_Control_TheSocietysAccountAsBefore(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.socAcct, sessionNew(), w.memAcct, 200000)
	accepted(t, err, "money from the member's own account into the society's")
	wantPosted(t, in, w.bMem, 200000, "money from the member's own account into the society's")
	in, err = inflowFrom(w.c.s.id, w.socAcct, sessionNew(), "0123456789", 200000)
	accepted(t, err, "money from a bank into the society's account")
	if _, n := postingOf(t, in); n != 0 {
		t.Fatalf("GUESSED — money from a bank into the society's account was credited with nobody's claim")
	}
}
