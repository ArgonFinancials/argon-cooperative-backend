//go:build tier1

// 0073 — A SOCIETY ON ITS OWN BANK PAYS ITS PROJECTS FROM ITS OWN BANK. The
// payee an officer named is what the signatories sign, with no VFD check; the
// hold carries no Argon charges; the treasurer or secretary records the
// payment from the society's bank on their own PIN, naming the reference:
// never the payee's setter nor the signatory who placed the hold, never a day
// still to come, once, only on its own bank. A society on the wallet still
// waits for VFD to find the payee.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

const projFee = int64(5000) // ₦50: a transfer fee on the wallet, never on its own bank

type ownPayWorld struct{ *payWorld }

// newOwnPayWorld: 0067's world (a funded project; a secretary who names the
// payee; the treasurer and chairman sign), its society on its own bank, a ₦50
// transfer fee in the charge series.
func newOwnPayWorld(t *testing.T) *ownPayWorld {
	t.Helper()
	w := &ownPayWorld{newPayWorld(t)}
	_, err := chargeSeries(w.c.s.id, "withdrawal_out", "partner_fee", "2021-01-01", "TEST DATA ONLY: a ₦50 fee, to see it is not charged", band{flat: projFee})
	fixture(t, err, "a ₦50 transfer fee")
	fixture(t, ownBank(w.c.s.id), "the society on its own bank")
	return w
}

// asked: the secretary names the payee and asks for the payout; no VFD check.
func (w *ownPayWorld) asked(t *testing.T) string {
	t.Helper()
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the payee")
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	fixture(t, err, "the payout asked for")
	return req
}

// held: asked, then signed by the treasurer and, last, the chairman.
func (w *ownPayWorld) held(t *testing.T) string {
	t.Helper()
	req := w.asked(t)
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	var hold string
	fixture(t, db.QueryRow(bg(), `SELECT id FROM withdrawal_holds WHERE request_id = $1`, req).Scan(&hold), "the hold")
	return hold
}

type prec struct {
	actor, post, kind, day, ref string
	apart, noRef                bool
}

// paid records the project's payment; zero values are the treasurer, today,
// the reference, the right act in the record's transaction.
func recordProjectPayout(t *testing.T, w *payWorld, r prec) error {
	if r.actor == "" {
		r.actor, r.post = w.s1, "treasurer"
	}
	if r.kind == "" {
		r.kind = "withdrawal_payout"
	}
	if r.day == "" {
		r.day = lagosDay(0)
	}
	if r.ref == "" && !r.noRef {
		r.ref = "FBN/TRF/RICE-001"
	}
	return actThen(t, r.actor, r.kind, r.apart, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `SELECT project_record_payout($1, $2, $3, $4::date, $5)`, w.p, a, r.post, r.day, r.ref)
		return err
	})
}

func (w *ownPayWorld) paid(t *testing.T, r prec) error { return recordProjectPayout(t, w.payWorld, r) }

func TestOwnBankProject01_TheSignatoriesSignTheNamedPayeeAndNoChargeIsHeld(t *testing.T) {
	w := newOwnPayWorld(t)
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the payee")
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the payout asked for, the payee named and not checked by VFD, on its own bank")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last, placing the hold")
	var held, fee int64
	fixture(t, db.QueryRow(bg(), `SELECT amount_kobo, coalesce(partner_fee_kobo, 0) FROM withdrawal_holds WHERE request_id = $1`, req).Scan(&held, &fee), "the hold")
	if held != projTarget || fee != 0 {
		t.Fatalf("WRONG HOLD — %d kobo held, %d fee; want the whole %d and no fee: nothing moves through Argon", held, fee, projTarget)
	}
}

func TestOwnBankProject02_TheTreasurerRecordsThePaymentFromTheSocietysBank(t *testing.T) {
	w := newOwnPayWorld(t)
	hold := w.held(t)
	accepted(t, w.paid(t, prec{}), "the treasurer recording the supplier paid from the society's bank")
	var n int
	var bank, project int64
	var ref, actor string
	fixture(t, db.QueryRow(bg(), `SELECT count(DISTINCT e.id)::int, coalesce(max(e.bank_reference), ''), coalesce(max(e.actor_user_id::text), ''),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'bank'), 0),
		       coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_project' AND l.member_id = $2), 0)
		  FROM ledger_entries e JOIN ledger_lines l ON l.entry_id = e.id JOIN accounts a ON a.id = l.account_id
		 WHERE e.hold_id = $1`, hold, w.bMem).Scan(&n, &ref, &actor, &bank, &project), "the payment")
	if n != 1 || ref != "FBN/TRF/RICE-001" || actor != w.s1 || bank != -projTarget || project != projTarget {
		t.Fatalf("WRONG RECORD — %d entries, reference %q, actor %s, bank %+d, the borrower's project money %+d; want 1, the reference, the treasurer, -%d, +%d",
			n, ref, actor, bank, project, projTarget, projTarget)
	}
}

func TestOwnBankProject03_OnlyASocietyOnItsOwnBankRecordsByHand(t *testing.T) {
	w := newPayWorld(t)
	w.approved(t)
	refused(t, recordProjectPayout(t, w, prec{}), "a project's payment recorded by hand in a society on the wallet", refusedAs("project_record_own_bank"))
}

func TestOwnBankProject04_OnTheRecordersOwnStepUpOfItsKind(t *testing.T) {
	w := newOwnPayWorld(t)
	w.held(t)
	refused(t, w.paid(t, prec{kind: "contribution_record"}), "a payment recorded on a contribution's step-up", refusedAs("project_record_act_kind"))
	refused(t, w.paid(t, prec{apart: true}), "a payment resting on an act from another transaction", refusedAs("project_record_same_transaction"))
}

func TestOwnBankProject05_ByTheTreasurerOrSecretaryNeverThePayeesSetter(t *testing.T) {
	w := newOwnPayWorld(t)
	req := w.asked(t)
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs, the last, placing the hold")
	refused(t, w.paid(t, prec{actor: w.s2, post: "chairman"}), "the chairman recording the payment", refusedAs("project_record_by_recorder"))
	refused(t, w.paid(t, prec{actor: w.sec, post: "secretary"}), "the secretary who named the payee recording that it was paid", refusedAs("project_record_not_payee_setter"))
	// The signatory whose signature placed the hold never records it (0015).
	refused(t, w.paid(t, prec{}), "the treasurer who placed the hold recording its payment", refusedAs("authoriser_never_records"))
}

func TestOwnBankProject06_OnlyAnApprovedPayoutAndOnce(t *testing.T) {
	w := newOwnPayWorld(t)
	req := w.asked(t)
	refused(t, w.paid(t, prec{}), "a payment recorded before the signatories approve", refusedAs("project_record_needs_hold"))
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	fixture(t, w.paid(t, prec{}), "the payment, recorded")
	refused(t, w.paid(t, prec{ref: "FBN/TRF/RICE-002"}), "the same payout recorded again", refusedAs("project_record_needs_hold"))
}

func TestOwnBankProject07_OnADayThatHasComeNamingTheReference(t *testing.T) {
	w := newOwnPayWorld(t)
	w.held(t)
	refused(t, w.paid(t, prec{day: lagosDay(2)}), "a payment recorded on a day still to come", refusedAs("project_record_not_future"))
	refused(t, w.paid(t, prec{noRef: true}), "a payment naming no reference", refusedAs("project_record_reference"))
}

func TestOwnBankProject08_AWalletSocietysPayeeStillWaitsForVFD(t *testing.T) {
	w := newPayWorld(t)
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the payee")
	_, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	refused(t, err, "a payout asked for on the wallet before VFD has found the payee", refusedAs("project_payout_needs_payee"))
}

func TestOwnBankProject_Control_AnOwnBankProjectIsAskedSignedAndRecorded(t *testing.T) {
	w := newOwnPayWorld(t)
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the payee")
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the payout asked for")
	accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	accepted(t, w.paid(t, prec{}), "the payment recorded")
}
