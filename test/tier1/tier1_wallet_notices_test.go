//go:build tier1

// ACCEPTANCE TESTS — THE WALLET WORKER TELLS A MEMBER OF THEIR MONEY (0058).
// Each notice the money events wrote goes out once, by SMS, to the member's
// phone: money in their savings, a withdrawal paid (to which account). What
// came of it is recorded once; an unclear answer is never sent again. No
// sender, or a day late: recorded so, and nothing sent.
package tier1

import (
	"strings"
	"testing"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/wallet"
	"github.com/jackc/pgx/v5"
)

// withPhone: the member's phone, as an earlier schema would have set it
// (triggers off: a changed number is otherwise an act, with its own notice).
func withPhone(t *testing.T, member, phone string) {
	t.Helper()
	fixture(t, asReplica(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `UPDATE members SET phone = $2 WHERE id = $1`, member, nz(phone))
		return err
	}), "the member's phone")
}

func smsWorker(t *testing.T, w *vworld, sms auth.SMS) wallet.Worker {
	t.Helper()
	f := newSwitchVFD(t, nil)
	walletCfg = func(c *wallet.Config) { c.SMS = sms }
	return walletWorkerFor(t, w.c.s.id, f.srv.URL)
}

type sendRecord struct{ outcome, msg, code string }

func sendsOf(t *testing.T, col, id string) []sendRecord {
	t.Helper()
	rows, err := db.Query(bg(), `SELECT x.outcome, coalesce(x.provider_message_id, ''), coalesce(x.provider_code, '')
		FROM money_notice_sends x JOIN money_notices n ON n.id = x.notice_id WHERE n.`+col+` = $1`, id)
	fixture(t, err, "the sends")
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sendRecord, error) {
		var s sendRecord
		return s, r.Scan(&s.outcome, &s.msg, &s.code)
	})
	fixture(t, err, "the sends")
	return out
}

func societyName(t *testing.T, society string) string {
	t.Helper()
	var n string
	fixture(t, db.QueryRow(bg(), `SELECT registered_name FROM societies WHERE id = $1`, society).Scan(&n), "the society's name")
	return n
}

func depositFor(t *testing.T, w *cworld, kobo int64) (posting string) {
	t.Helper()
	in, err := inflowFrom(w.c.s.id, w.memAcct, sessionNew(), "0123456789", kobo)
	fixture(t, err, "a deposit into the member's own account")
	return mnPosting(t, in)
}

func TestWalletWorker28_ADepositIsToldOnceToTheirPhone(t *testing.T) {
	w := newClaimWorld(t)
	withPhone(t, w.bMem, "+2348031234567")
	p := depositFor(t, w, 1234500)
	sms := &noticeSMS{outcome: auth.SendAccepted}
	wk := smsWorker(t, w.vworld, sms)
	tick(t, wk)
	got := sms.to("+2348031234567")
	if len(got) != 1 {
		t.Fatalf("NOT TOLD — %d SMS to the member's phone for a deposit; want one (all: %d)", len(got), len(sms.sent))
	}
	if want := "NGN 12,345.00"; !strings.Contains(got[0], want) || !strings.Contains(got[0], "savings") || !strings.Contains(got[0], societyName(t, w.c.s.id)) {
		t.Fatalf("WRONG WORDS — %q; want the amount (%s), their savings and their society", got[0], want)
	}
	if s := sendsOf(t, "inflow_posting_id", p); len(s) != 1 || s[0].outcome != "accepted" || s[0].msg == "" {
		t.Fatalf("NOT RECORDED — the send: %+v; want accepted, with Termii's message id", s)
	}
	tick(t, wk)
	if n := len(sms.to("+2348031234567")); n != 1 {
		t.Fatalf("TOLD TWICE — %d SMS for one deposit after a second tick", n)
	}
}

func TestWalletWorker29_APaidWithdrawalIsToldWithItsAccount(t *testing.T) {
	w := newWalletWorld(t)
	withPhone(t, w.bMem, "+2348031234568")
	o := mnPaid(t, w, payKobo)
	var last4 string
	fixture(t, db.QueryRow(bg(), `SELECT right(t.to_account, 4) FROM vfd_transfer_outcomes o JOIN vfd_transfers t ON t.id = o.transfer_id WHERE o.id = $1`, o).Scan(&last4), "the account paid")
	sms := &noticeSMS{outcome: auth.SendAccepted}
	tick(t, smsWorker(t, w, sms))
	got := sms.to("+2348031234568")
	if len(got) != 1 || !strings.Contains(got[0], "NGN 6,000.00") || !strings.Contains(got[0], "paid to your bank account ending "+last4) {
		t.Fatalf("NOT TOLD — %q; want one SMS: NGN 6,000.00 paid to the account ending %s", got, last4)
	}
}

func TestWalletWorker30_AnUnclearAnswerIsNeverSentAgain(t *testing.T) {
	w := newClaimWorld(t)
	withPhone(t, w.bMem, "+2348031234569")
	p := depositFor(t, w, 300000)
	sms := &noticeSMS{outcome: auth.SendUnknown}
	wk := smsWorker(t, w.vworld, sms)
	tick(t, wk)
	tick(t, wk)
	if n := len(sms.to("+2348031234569")); n != 1 {
		t.Fatalf("SENT AGAIN — %d SMS for one deposit after an unclear answer; want the one, never repeated", n)
	}
	if s := sendsOf(t, "inflow_posting_id", p); len(s) != 1 || s[0].outcome != "unknown" {
		t.Fatalf("NOT RECORDED — %+v; want unknown", s)
	}
	refusedSMS := &noticeSMS{outcome: auth.SendRefused}
	p = depositFor(t, w, 300000)
	tick(t, smsWorker(t, w.vworld, refusedSMS))
	if s := sendsOf(t, "inflow_posting_id", p); len(s) != 1 || s[0].outcome != "refused" || s[0].code != "R07" {
		t.Fatalf("NOT RECORDED — a refusal: %+v; want refused, with Termii's code", s)
	}
}

func TestWalletWorker31_NoSenderOrADayLateIsRecordedNotSent(t *testing.T) {
	w := newClaimWorld(t)
	sms := &noticeSMS{outcome: auth.SendAccepted}
	withPhone(t, w.bMem, "+2348031234570")
	p := depositFor(t, w, 300000)
	tick(t, smsWorker(t, w.vworld, nil))
	if s := sendsOf(t, "inflow_posting_id", p); len(s) != 1 || s[0].outcome != "no_sender" {
		t.Fatalf("WRONG — no sender: %+v; want no_sender, so nothing waits to go out late", s)
	}
	p = depositFor(t, w, 300000)
	fixture(t, asReplica(func(x pgx.Tx) error {
		_, err := x.Exec(bg(), `UPDATE money_notices SET at = now() - interval '25 hours' WHERE inflow_posting_id = $1`, p)
		return err
	}), "a notice a day old")
	tick(t, smsWorker(t, w.vworld, sms))
	if s := sendsOf(t, "inflow_posting_id", p); len(s) != 1 || s[0].outcome != "too_late" || len(sms.sent) != 0 {
		t.Fatalf("SENT LATE — a day-old notice: %+v, %d SMS; want too_late and nothing sent", s, len(sms.sent))
	}
}
