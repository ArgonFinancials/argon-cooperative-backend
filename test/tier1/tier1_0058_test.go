//go:build tier1

// ACCEPTANCE TESTS — 0058: A MEMBER IS TOLD WHEN MONEY MOVES (the reviewer,
// 2026-12-06: an SMS for money only).
//
//	A NOTICE is written by the money event itself: money from VFD posted to a
//	member's savings, every way; a transfer VFD paid (not a failed one).
//	ITS MEMBER AND AMOUNT are the event's, never a caller's.
//	ONCE per event, never changed; WHAT CAME OF SENDING IT once, never changed.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

type moneyNotice struct {
	id, kind, member string
	amount           int64
}

// mnNotices: the notices of one event (col: inflow_posting_id or transfer_outcome_id).
func mnNotices(t *testing.T, col, id string) []moneyNotice {
	t.Helper()
	rows, err := db.Query(bg(), `SELECT id::text, kind, member_id::text, amount_kobo FROM money_notices WHERE `+col+` = $1`, id)
	fixture(t, err, "the notices")
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (moneyNotice, error) {
		var n moneyNotice
		return n, r.Scan(&n.id, &n.kind, &n.member, &n.amount)
	})
	fixture(t, err, "the notices")
	return out
}

func mnPosting(t *testing.T, inflow string) string {
	t.Helper()
	var id string
	fixture(t, db.QueryRow(bg(), `SELECT id::text FROM vfd_inflow_postings WHERE inflow_id = $1`, inflow).Scan(&id), "the inflow's posting")
	return id
}

// mnFirst: the event's notice; none is a red test, not a panic that ends the run.
func mnFirst(t *testing.T, col, id string) moneyNotice {
	t.Helper()
	got := mnNotices(t, col, id)
	if len(got) == 0 {
		t.Fatalf("NOT TOLD — the event has no notice")
	}
	return got[0]
}

func mnWantOne(t *testing.T, got []moneyNotice, kind, member string, amount int64, what string) moneyNotice {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("NOT TOLD — %s: %d notices; want one", what, len(got))
	}
	if n := got[0]; n.kind != kind || n.member != member || n.amount != amount {
		t.Fatalf("WRONG NOTICE — %s: %s for %s, %d kobo; want %s for %s, %d", what, n.kind, n.member, n.amount, kind, member, amount)
	}
	return got[0]
}

// mnUnnoticed: the event's notice removed as an earlier schema would have it
// (triggers off), so a caller's own notice can be tried against its rules.
func mnUnnoticed(t *testing.T, col, id string) {
	t.Helper()
	fixture(t, asReplica(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `DELETE FROM money_notices WHERE `+col+` = $1`, id)
		return err
	}), "the event's notice removed")
}

func mnGive(kind, member string, amount int64, col, id string) error {
	return tx(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `INSERT INTO money_notices (kind, member_id, amount_kobo, `+col+`) VALUES ($1, $2, $3, $4)`, kind, member, amount, id)
		return err
	})
}

func mnSend(notice, outcome, msg, code string) error {
	return tx(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `INSERT INTO money_notice_sends (notice_id, outcome, provider_message_id, provider_code) VALUES ($1, $2, $3, $4)`,
			notice, outcome, nz(msg), nz(code))
		return err
	})
}

func mnPaid(t *testing.T, w *vworld, amount int64) (outcome string) {
	t.Helper()
	_, _, transfer := w.heldTransfer(t)
	o, err := vfdPaid(t, transfer, amount)
	fixture(t, err, "the transfer paid")
	return o
}

func TestToldOfMoney01_MoneyIntoSavingsIsToldEveryWay(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "a deposit into the member's own account")
	mnWantOne(t, mnNotices(t, "inflow_posting_id", mnPosting(t, in)), "money_in", w.bMem, 300000, "a deposit")
	in, err = inflowFrom(w.c.s.id, w.socAcct, sessionNew(), w.memAcct, 200000)
	accepted(t, err, "money from the member's own account into the society's")
	mnWantOne(t, mnNotices(t, "inflow_posting_id", mnPosting(t, in)), "money_in", w.bMem, 200000, "money into the society's account, theirs")
}

func TestToldOfMoney02_APaidWithdrawalIsToldWhatVFDPaid(t *testing.T) {
	w := newWalletWorld(t)
	o := mnPaid(t, w, payKobo-100)
	mnWantOne(t, mnNotices(t, "transfer_outcome_id", o), "money_out", w.bMem, payKobo-100, "a paid withdrawal")
	// VFD's 00 to the send is the payment (0039): no amount of VFD's, the transfer's.
	w = newWalletWorld(t)
	_, _, transfer := w.heldTransfer(t)
	ev := mustEvent(t, transfer, "sent", "accepted", "00", 0, "")
	o, err := vfdOutcome(transfer, "paid", ev)
	accepted(t, err, "a transfer paid on VFD's 00 to the send")
	mnWantOne(t, mnNotices(t, "transfer_outcome_id", o), "money_out", w.bMem, payKobo, "a withdrawal paid on the send's 00")
}

func TestToldOfMoney03_AFailedTransferIsNotMoneyThatMoved(t *testing.T) {
	w := newWalletWorld(t)
	_, _, transfer := w.heldTransfer(t)
	o, err := vfdOutcome(transfer, "failed", vfdFailEvidence(t, transfer))
	accepted(t, err, "a failed transfer")
	if n := mnNotices(t, "transfer_outcome_id", o); len(n) != 0 {
		t.Fatalf("TOLD — a failed transfer was told as paid money (%d notices)", len(n))
	}
}

func TestToldOfMoney04_ANoticeIsItsEventsNeverACallers(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "a deposit")
	p := mnPosting(t, in)
	mnUnnoticed(t, "inflow_posting_id", p)
	refused(t, mnGive("money_in", w.otherMem, 300000, "inflow_posting_id", p), "a notice of a deposit for another member", refusedAs("money_notice_is_its_events"))
	refused(t, mnGive("money_in", w.bMem, 9900000, "inflow_posting_id", p), "a notice of a deposit for another amount", refusedAs("money_notice_is_its_events"))
	_, _, transfer := w.heldTransfer(t)
	o, err := vfdOutcome(transfer, "failed", vfdFailEvidence(t, transfer))
	accepted(t, err, "a failed transfer")
	refused(t, mnGive("money_out", w.bMem, payKobo, "transfer_outcome_id", o), "a notice of a failed transfer", refusedAs("money_notice_paid_only"))
}

func TestToldOfMoney05_OnceAndNeverChanged(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "a deposit")
	p := mnPosting(t, in)
	refused(t, mnGive("money_in", w.bMem, 300000, "inflow_posting_id", p), "a second notice of one deposit", uniqueOrCheck("money_notice_inflow_once"))
	n := mnFirst(t, "inflow_posting_id", p)
	refused(t, one(`UPDATE money_notices SET amount_kobo = 1 WHERE id = $1`, n.id), "a notice changed", refusedAs("money_notice_append_only"))
	refused(t, one(`DELETE FROM money_notices WHERE id = $1`, n.id), "a notice removed", refusedAs("money_notice_append_only"))
}

func TestToldOfMoney06_WhatCameOfSendingItOnce(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "a deposit")
	n := mnFirst(t, "inflow_posting_id", mnPosting(t, in))
	refused(t, mnSend(n.id, "accepted", "", ""), "accepted without Termii's message id", refusedAs("money_send_accepted_has_message_id"))
	refused(t, mnSend(n.id, "unknown", "", "21"), "a provider's code on anything but a refusal", refusedAs("money_send_provider_code_on_refusal"))
	accepted(t, mnSend(n.id, "unknown", "", ""), "the send, unknown")
	refused(t, mnSend(n.id, "accepted", "MSG-1", ""), "the notice sent again", uniqueOrCheck("money_notice_sent_once"))
	refused(t, one(`UPDATE money_notice_sends SET outcome = 'too_late' WHERE notice_id = $1`, n.id), "a send's outcome changed", refusedAs("money_notice_append_only"))
}

func TestToldOfMoney_Control_ASendIsRecorded(t *testing.T) {
	w := newClaimWorld(t)
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", 300000)
	accepted(t, err, "a deposit")
	p := mnPosting(t, in)
	mnUnnoticed(t, "inflow_posting_id", p)
	accepted(t, mnGive("money_in", w.bMem, 300000, "inflow_posting_id", p), "the deposit's own notice, its member and amount")
	n := mnFirst(t, "inflow_posting_id", p)
	accepted(t, mnSend(n.id, "refused", "", "21"), "a refused send, with Termii's code")
}
