//go:build tier1

// 0067 — A FUNDED PROJECT IS PAID TO ITS SUPPLIER. An officer names the payee
// on their own act and VFD's name enquiry confirms it; an officer asks for the
// payout of a funded project, once at a time; the withdrawal quorum signs,
// never its raiser nor the payee's setter; the last signature holds the
// project's money less the charges; the transfer goes only to the confirmed
// payee; VFD's confirmation moves every member's project money out. A project
// being paid takes no more money and is never refunded.
package tier1

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

type payWorld struct {
	*projWorld
	sec, secMem string // an officer who does not sign
	p           string // a funded project
	banked      bool   // the society's VFD account is recorded
}

const payeeAcct = "0123456789"

func newPayWorld(t *testing.T) *payWorld {
	t.Helper()
	w := &payWorld{projWorld: newProjWorld(t)}
	w.sec = w.c.s.user("Secretary (not a signatory)")
	w.secMem = w.c.s.member(w.sec)
	fixture(t, w.c.s.appoint(w.secMem, "secretary", false, "2020-01-01", ""), "the secretary's appointment")
	fixture(t, one(`UPDATE members SET status = 'active' WHERE id = $1`, w.secMem), "an active secretary")
	w.c.s.readyToWithdraw(w.g1Mem, 0) // zero charges on withdrawal_out (fixture data)
	fixture(t, one(`UPDATE societies SET withdrawal_signatures_required = 2 WHERE id = $1`, w.c.s.id), "two signatures")
	w.p = w.project(t)
	fixture(t, w.commit(t, w.borrower, "project_commitment", w.p, projTarget, false), "the borrower funds the project")
	return w
}

func (w *payWorld) payee(t *testing.T, actor, kind, project string, apart bool) error {
	return actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		_, err := x.Exec(bg(), `INSERT INTO project_payees (act_id, project_id, account_number, bank_code, payee_name, set_by_user)
			VALUES ($1, $2, $3, $4, 'Rice Merchants Ltd', $5)`, a, project, payeeAcct, testBank, w.borrower)
		return err
	})
}

// vfdSays: VFD's name enquiry on the project's current payee.
func vfdSays(t *testing.T, project string, found bool) {
	t.Helper()
	var name any
	if found {
		name = "RICE MERCHANTS LTD"
	}
	fixture(t, one(`INSERT INTO project_payee_checks (payee_id, found, vfd_code, vfd_name)
		SELECT id, $2, '00', $3 FROM project_payee_current WHERE project_id = $1`, project, found, name), "VFD's answer on the payee")
}

func (w *payWorld) ready(t *testing.T) {
	t.Helper()
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the secretary names the payee")
	vfdSays(t, w.p, true)
}

func (w *payWorld) ask(t *testing.T, actor, kind, project string, apart bool) (string, error) {
	var id string
	err := actThen(t, actor, kind, apart, func(x pgx.Tx, a string) error {
		return x.QueryRow(bg(), `SELECT project_request_payout($1, $2)`, project, a).Scan(&id)
	})
	return id, err
}

func (w *payWorld) approved(t *testing.T) (req, hold string) {
	t.Helper()
	w.ready(t)
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	fixture(t, err, "the payout asked for")
	fixture(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	fixture(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs")
	fixture(t, db.QueryRow(bg(), `SELECT id FROM withdrawal_holds WHERE request_id = $1`, req).Scan(&hold), "the hold")
	return
}

func (w *payWorld) send(t *testing.T, hold string, to string) (string, error) {
	t.Helper()
	if !w.banked {
		_, err := recordSocietyAccount(w.c.s.id, vfdNumber(), opName, opHost, socAcctReason)
		fixture(t, err, "the society's VFD account")
		w.banked = true
	}
	from := ensurePool()
	var amount int64
	fixture(t, db.QueryRow(bg(), `SELECT amount_kobo FROM withdrawal_holds WHERE id = $1`, hold).Scan(&amount), "the held amount")
	var id string
	err := tx(func(x pgx.Tx) error {
		return x.QueryRow(bg(), `INSERT INTO vfd_transfers (hold_id, reference, from_account, to_account, amount_kobo, to_bank)
			VALUES ($1, vfd_transfer_reference($1), $2, $3, $4, $5) RETURNING id`, hold, from, to, amount, testBank).Scan(&id)
	})
	return id, err
}

func TestProjPayout01_TheLastSignatureHoldsTheProjectsMoney(t *testing.T) {
	w := newPayWorld(t)
	w.ready(t)
	req, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the secretary asks for the payout")
	var amount int64
	var required int
	var raiser string
	fixture(t, db.QueryRow(bg(), `SELECT amount_kobo, required, raised_by_user_id::text FROM approval_requests WHERE id = $1`, req).Scan(&amount, &required, &raiser), "the request")
	if amount != projTarget || required != 2 || raiser != w.sec {
		t.Fatalf("WRONG REQUEST — %d kobo, %d signatures, raised by %s; want %d, 2, the secretary", amount, required, raiser, projTarget)
	}
	accepted(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the treasurer signs")
	var holds int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM withdrawal_holds WHERE request_id = $1`, req).Scan(&holds), "holds")
	if holds != 0 {
		t.Fatalf("HELD EARLY — %d hold(s) after one of two signatures", holds)
	}
	accepted(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the chairman signs, the last")
	var held int64
	var project string
	if err := db.QueryRow(bg(), `SELECT amount_kobo, project_id::text FROM withdrawal_holds WHERE request_id = $1 AND member_id IS NULL`, req).Scan(&held, &project); err != nil {
		t.Fatalf("NOT HELD — no project hold after the last signature: %v", err)
	}
	if held != projTarget || project != w.p {
		t.Fatalf("WRONG HOLD — %d kobo for %s; want %d (no charges here) for the project", held, project, projTarget)
	}
}

func TestProjPayout02_AnOfficerAsksForAFundedProjectWithAConfirmedPayee(t *testing.T) {
	w := newPayWorld(t)
	_, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	refused(t, err, "no payee named", refusedAs("project_payout_needs_payee"))
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the payee")
	_, err = w.ask(t, w.sec, "project_payout_request", w.p, false)
	refused(t, err, "a payee VFD has not checked", refusedAs("project_payout_needs_payee"))
	vfdSays(t, w.p, false)
	_, err = w.ask(t, w.sec, "project_payout_request", w.p, false)
	refused(t, err, "a payee VFD did not find", refusedAs("project_payout_needs_payee"))
	fixture(t, w.payee(t, w.sec, "project_payee", w.p, false), "the payee again")
	vfdSays(t, w.p, true)
	_, err = w.ask(t, w.g1, "project_payout_request", w.p, false)
	refused(t, err, "a member with no post", refusedAs("project_payout_by_officer"))
	_, err = w.ask(t, w.sec, "project_payout_request", w.p, true)
	refused(t, err, "an act from an earlier transaction", refusedAs("project_payout_same_transaction"))
	_, err = w.ask(t, w.sec, "project_open", w.p, false)
	refused(t, err, "an act of another kind", refusedAs("project_payout_act"))
	unfunded := w.project(t)
	fixture(t, w.commit(t, w.g1, "project_commitment", unfunded, 100000, false), "₦1,000 of its ₦10,000")
	fixture(t, w.payee(t, w.sec, "project_payee", unfunded, false), "a payee for the unfunded project")
	vfdSays(t, unfunded, true)
	_, err = w.ask(t, w.sec, "project_payout_request", unfunded, false)
	refused(t, err, "a project not funded", refusedAs("project_payout_funded"))
}

func TestProjPayout03_OnceAtATime(t *testing.T) {
	w := newPayWorld(t)
	w.ready(t)
	_, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the payout asked for")
	_, err = w.ask(t, w.s1, "project_payout_request", w.p, false)
	refused(t, err, "a second request while the first waits", refusedAs("project_payout_once"))
}

func TestProjPayout04_NeitherThePayeesSetterNorTheRaiserSigns(t *testing.T) {
	w := newPayWorld(t)
	fixture(t, w.payee(t, w.s1, "project_payee", w.p, false), "the treasurer names the payee")
	vfdSays(t, w.p, true)
	req, err := w.ask(t, w.s2, "project_payout_request", w.p, false)
	fixture(t, err, "the chairman asks for the payout")
	refused(t, w.c.s.sign(req, w.s1Mem, "treasurer"), "the payee's setter signing", refusedAs("project_payee_setter_never_signs"))
	refused(t, w.c.s.sign(req, w.s2Mem, "chairman"), "the raiser signing", refusedAs("raiser_never_signs"))
}

func TestProjPayout05_ThePayeeIsAnOfficersAndStaysPutOnceAsked(t *testing.T) {
	w := newPayWorld(t)
	refused(t, w.payee(t, w.g1, "project_payee", w.p, false), "a member with no post", refusedAs("project_payee_by_officer"))
	w.ready(t)
	var setter string
	fixture(t, db.QueryRow(bg(), `SELECT set_by_user::text FROM project_payee_current WHERE project_id = $1`, w.p).Scan(&setter), "the setter")
	if setter != w.sec {
		t.Fatalf("WRONG SETTER — the payee names %s as its setter; want the secretary, the act's", setter)
	}
	_, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	fixture(t, err, "the payout asked for")
	refused(t, w.payee(t, w.sec, "project_payee", w.p, false), "a new payee once the payout is asked for", refusedAs("project_payee_settled"))
}

func TestProjPayout06_TheTransferGoesOnlyToTheConfirmedPayee(t *testing.T) {
	w := newPayWorld(t)
	_, hold := w.approved(t)
	_, err := w.send(t, hold, "0999999999")
	refused(t, err, "a transfer to another account", refusedAs("vfd_transfer_to_payee"))
	_, err = w.send(t, hold, payeeAcct)
	accepted(t, err, "the transfer to the payee")
}

func TestProjPayout07_VFDsConfirmationPaysEveryMembersShareAndClosesTheProject(t *testing.T) {
	w := newPayWorld(t)
	_, hold := w.approved(t)
	tr, err := w.send(t, hold, payeeAcct)
	fixture(t, err, "the transfer")
	_, err = vfdPaid(t, tr, projTarget)
	accepted(t, err, "VFD confirms the payment")
	if in := inProject(t, w.p, w.bMem); in != 0 {
		t.Fatalf("NOT PAID OUT — the borrower still has %d in the paid project; want 0", in)
	}
	var bank int64
	fixture(t, db.QueryRow(bg(), `SELECT -sum(l.amount_kobo) FROM ledger_lines l JOIN ledger_entries e ON e.id = l.entry_id
		JOIN accounts a ON a.id = l.account_id WHERE e.hold_id = $1 AND a.role = 'bank'`, hold).Scan(&bank), "the bank line")
	if bank != projTarget {
		t.Fatalf("WRONG ENTRY — the bank paid %d; want %d", bank, projTarget)
	}
	lapse(t, w.p)
	refundRun(t)
	var refunds int
	fixture(t, db.QueryRow(bg(), `SELECT count(*) FROM project_refunds WHERE project_id = $1`, w.p).Scan(&refunds), "refunds")
	if refunds != 0 {
		t.Fatalf("REFUNDED — a paid project past its deadline was refunded")
	}
}

func TestProjPayout_Control_APayoutIsAskedFor(t *testing.T) {
	w := newPayWorld(t)
	w.ready(t)
	_, err := w.ask(t, w.sec, "project_payout_request", w.p, false)
	accepted(t, err, "the secretary asks for the payout")
}
