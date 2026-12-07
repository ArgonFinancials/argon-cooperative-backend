//go:build tier1

// ACCEPTANCE TESTS — THE CALLER'S NOTIFICATIONS OVER HTTP (0058).
// GET /me/notifications: their own, newest first, from what happened: money
// in and out, signatures on and failures of their withdrawals, the answer to
// their account request, their PIN changed, a device removed; never another
// member's. unread counts what is newer than their read mark; PUT
// /me/notifications/seen moves the mark, never back and never past now.
package tier1

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type notifOut struct {
	Id          string  `json:"id"`
	Kind        string  `json:"kind"`
	At          string  `json:"at"`
	SocietyName *string `json:"societyName"`
	AmountKobo  *string `json:"amountKobo"`
	Detail      *string `json:"detail"`
}

type notifList struct {
	Unread   int        `json:"unread"`
	SeenUpTo *string    `json:"seenUpTo"`
	Items    []notifOut `json:"items"`
}

func (w *mapi) notifications(t *testing.T, tok string) notifList {
	t.Helper()
	r := w.onTok(t, http.MethodGet, tok, "/me/notifications", nil)
	if r.status != http.StatusOK {
		t.Fatalf("REFUSED — GET /me/notifications: %d %s", r.status, r.body)
	}
	var l notifList
	fixture(t, json.Unmarshal(r.body, &l), "the notifications")
	return l
}

func (w *mapi) seen(t *testing.T, tok string, upTo time.Time) {
	t.Helper()
	if r := w.onTok(t, http.MethodPut, tok, "/me/notifications/seen", map[string]string{"upTo": upTo.UTC().Format(time.RFC3339Nano)}); r.status != http.StatusNoContent {
		t.Fatalf("REFUSED — PUT /me/notifications/seen: %d %s", r.status, r.body)
	}
}

func ofKind(l notifList, kind string) []notifOut {
	var out []notifOut
	for _, n := range l.Items {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func hasID(l notifList, id string) bool {
	for _, n := range l.Items {
		if n.Id == id {
			return true
		}
	}
	return false
}

func noticeOf(t *testing.T, col, id string) string {
	t.Helper()
	return mnFirst(t, col, id).id
}

func TestApiNotifications01_TheirMoneyAndNoOneElses(t *testing.T) {
	cw := newClaimWorld(t)
	w := &mapi{mworld: cw.mworld, srv: apiServer(t)}
	in := noticeOf(t, "inflow_posting_id", depositFor(t, cw, 300000))
	_, _, transfer := cw.heldTransfer(t)
	o, err := vfdPaid(t, transfer, payKobo)
	fixture(t, err, "the withdrawal paid")
	out := noticeOf(t, "transfer_outcome_id", o)
	l := w.notifications(t, signIn(t, cw.borrower))
	got := map[string]notifOut{}
	for _, n := range l.Items {
		got[n.Id] = n
	}
	if n, ok := got[in]; !ok || n.Kind != "money_in" || n.AmountKobo == nil || *n.AmountKobo != "300000" || n.SocietyName == nil || *n.SocietyName != societyName(t, cw.c.s.id) {
		t.Fatalf("NOT LISTED — the deposit: %+v; want money_in, 300000 kobo, their society", n)
	}
	if n, ok := got[out]; !ok || n.Kind != "money_out" || n.AmountKobo == nil || *n.AmountKobo != strconv.FormatInt(payKobo, 10) {
		t.Fatalf("NOT LISTED — the withdrawal paid: %+v; want money_out, %d kobo", n, payKobo)
	}
	signed := ofKind(l, "withdrawal_signed")
	if len(signed) == 0 || signed[0].Detail == nil || *signed[0].Detail == "" {
		t.Fatalf("NOT LISTED — the signatures on their withdrawal: %+v; want each, with the signer's post", signed)
	}
	other := w.notifications(t, signIn(t, cw.g1))
	if hasID(other, in) || hasID(other, out) || len(ofKind(other, "withdrawal_signed")) != 0 {
		t.Fatalf("TOLD — another member of the society sees this member's money")
	}
}

func TestApiNotifications02_TheirAccountPINAndDevices(t *testing.T) {
	ow := newOpenWorld(t)
	w := &mapi{mworld: ow.mworld, srv: apiServer(t)}
	opening := mustAsk(t, ow)
	fixture(t, walletSays(opening, "refused"), "VFD's refusal")
	tok := signIn(t, ow.user)
	dev := deviceOf(t, signIn(t, ow.user))
	if r := w.revokeDev(t, tok, dev, stepUp(t, ow.user, "device_revocation")); r.status != http.StatusNoContent {
		t.Fatalf("FIXTURE: removing a device: %d %s", r.status, r.body)
	}
	if r := w.changePin(t, tok, "583914", stepUp(t, ow.user, "pin_change")); r.status != http.StatusNoContent {
		t.Fatalf("FIXTURE: changing their PIN: %d %s", r.status, r.body)
	}
	l := w.notifications(t, tok)
	if n := ofKind(l, "account_not_opened"); len(n) != 1 || n[0].Id != opening || n[0].Detail == nil || !strings.Contains(*n[0].Detail, "date of birth") {
		t.Fatalf("NOT LISTED — the answer to their account request: %+v; want account_not_opened with VFD's words", n)
	}
	if n := ofKind(l, "device_removed"); len(n) != 1 {
		t.Fatalf("NOT LISTED — the device they removed: %+v", n)
	}
	if n := ofKind(l, "pin_changed"); len(n) != 1 || n[0].Detail == nil || *n[0].Detail != "by_you" {
		t.Fatalf("NOT LISTED — their PIN change: %+v; want pin_changed by_you", n)
	}
	other, _ := openingMember(t, ow.vworld, "active")
	if l := w.notifications(t, signIn(t, other)); len(l.Items) != 0 {
		t.Fatalf("TOLD — another member sees %d notifications that are not theirs: %+v", len(l.Items), l.Items)
	}
}

func TestApiNotifications03_AWithdrawalVFDDidNotPay(t *testing.T) {
	vw := newWalletWorld(t)
	w := &mapi{mworld: vw.mworld, srv: apiServer(t)}
	_, _, transfer := vw.heldTransfer(t)
	o, err := vfdOutcome(transfer, "failed", vfdFailEvidence(t, transfer))
	fixture(t, err, "the withdrawal failed")
	l := w.notifications(t, signIn(t, vw.borrower))
	if n := ofKind(l, "withdrawal_failed"); len(n) != 1 || n[0].Id != o || n[0].AmountKobo == nil || *n[0].AmountKobo != strconv.FormatInt(payKobo, 10) {
		t.Fatalf("NOT LISTED — the withdrawal VFD did not pay: %+v; want withdrawal_failed, %d kobo", n, payKobo)
	}
}

func TestApiNotifications04_UnreadIsWhatIsNewerThanTheirMark(t *testing.T) {
	cw := newClaimWorld(t)
	w := &mapi{mworld: cw.mworld, srv: apiServer(t)}
	tok := signIn(t, cw.borrower)
	depositFor(t, cw, 300000)
	depositFor(t, cw, 300000)
	if l := w.notifications(t, tok); l.Unread != 2 || l.SeenUpTo != nil {
		t.Fatalf("WRONG UNREAD — never read: %d unread, mark %v; want 2, none", l.Unread, l.SeenUpTo)
	}
	w.seen(t, tok, time.Now())
	if l := w.notifications(t, tok); l.Unread != 0 || l.SeenUpTo == nil {
		t.Fatalf("WRONG UNREAD — read up to now: %d unread; want 0", l.Unread)
	}
	w.seen(t, tok, time.Now().Add(-48*time.Hour))
	if l := w.notifications(t, tok); l.Unread != 0 {
		t.Fatalf("MOVED BACK — an older mark made %d read notifications unread again", l.Unread)
	}
	w.seen(t, tok, time.Now().Add(time.Hour))
	depositFor(t, cw, 300000)
	if l := w.notifications(t, tok); l.Unread != 1 {
		t.Fatalf("HIDDEN — a mark an hour ahead hid what came after it: %d unread; want the new deposit, 1", l.Unread)
	}
}
