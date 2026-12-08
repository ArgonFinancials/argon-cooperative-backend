//go:build tier1

// The REFERENCE for a member's wallet over HTTP (0062, 0063): test code, not
// the service. Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	wallet_anyones          anyone reads or moves a member's wallet
//	wallet_refusal_500      a refusal by the database answers 500, not 422 by name
//	wallet_savings_shown    the wallet's balance is the member's savings
//	wallet_free_ignored     what may be moved ignores what is on its way out
//	wallet_payouts_anyones  the payouts listed are every member's
package tier1

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (f *fakeAPI) refOwnsMember(ctx context.Context, member string) bool {
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, ctx.Value(ctxUser{}).(string)).Scan(&mine)
	return mine || f.brk == "wallet_anyones"
}

func (f *fakeAPI) GetMemberWallet(ctx context.Context, req api.GetMemberWalletRequestObject) (api.GetMemberWalletResponseObject, error) {
	member := req.MemberId.String()
	if !f.refOwnsMember(ctx, member) {
		return api.GetMemberWallet404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	out, err := f.refWallet(ctx, member)
	if err != nil {
		return nil, err
	}
	return api.GetMemberWallet200JSONResponse(out), nil
}

func (f *fakeAPI) WithdrawFromWallet(ctx context.Context, req api.WithdrawFromWalletRequestObject) (api.WithdrawFromWalletResponseObject, error) {
	member := req.MemberId.String()
	if !f.refOwnsMember(ctx, member) {
		return api.WithdrawFromWallet404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	amount, err := strconv.ParseInt(string(req.Body.AmountKobo), 10, 64)
	if err != nil {
		return api.WithdrawFromWallet400JSONResponse{Code: "bad_request", Message: "amountKobo"}, nil
	}
	err = f.onAct(ctx, "wallet_withdrawal", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO withdrawal_holds (request_id, society_id, member_id, amount_kobo, actor_user_id, act_id)
			SELECT NULL, m.society_id, m.id, $2, $3, $4 FROM members m WHERE m.id = $1`, member, amount, ctx.Value(ctxUser{}).(string), act)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || f.brk == "wallet_refusal_500" {
			return nil, err
		}
		bank := map[string]string{"payout_needs_bank_account": "needs_bank_account", "payout_bank_not_checked": "bank_not_checked",
			"payout_bank_not_found": "bank_not_found", "payout_bank_name_unconfirmed": "bank_name_unconfirmed"}
		switch c := pe.ConstraintName; {
		case c == "wallet_out_within_balance" || c == "wallet_out_positive":
			return api.WithdrawFromWallet422JSONResponse{Code: c, Message: pe.Message}, nil
		case bank[c] != "":
			return api.WithdrawFromWallet422JSONResponse{Code: bank[c], Message: pe.Message}, nil
		case c != "":
			return api.WithdrawFromWallet403JSONResponse(stepUpNeeded("wallet_withdrawal")), nil
		}
		return nil, err
	}
	out, err := f.refWallet(ctx, member)
	if err != nil {
		return nil, err
	}
	return api.WithdrawFromWallet201JSONResponse(out), nil
}

func (f *fakeAPI) refWallet(ctx context.Context, member string) (api.MemberWallet, error) {
	var balance, free int64
	q := `SELECT member_wallet_kobo($1), member_wallet_free_kobo($1)`
	if f.brk == "wallet_savings_shown" {
		q = `SELECT savings_kobo, member_wallet_free_kobo($1) FROM member_position($1)`
	}
	if err := f.db.QueryRow(ctx, q, member).Scan(&balance, &free); err != nil {
		return api.MemberWallet{}, err
	}
	if f.brk == "wallet_free_ignored" {
		free = balance
	}
	k := func(v int64) api.Magnitude { return api.Magnitude(strconv.FormatInt(v, 10)) }
	out := api.MemberWallet{MemberId: uuid.MustParse(member), BalanceKobo: k(balance), OnItsWayKobo: k(balance - free), AvailableKobo: k(max(free, 0)),
		Payouts: []api.WalletPayout{}}
	rows, err := f.db.Query(ctx, `SELECT h.id, h.amount_kobo, h.partner_fee_kobo + h.vat_kobo + h.statutory_levy_kobo + h.argon_margin_kobo, h.held_at,
		       CASE WHEN EXISTS (SELECT 1 FROM ledger_entries e WHERE e.hold_id = h.id) THEN 'paid'
		            WHEN EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id) THEN 'failed'
		            ELSE 'on_its_way' END
		  FROM withdrawal_holds h WHERE (h.member_id = $1 OR $2) AND h.request_id IS NULL ORDER BY h.held_at DESC, h.id DESC LIMIT 100`,
		member, f.brk == "wallet_payouts_anyones")
	if err != nil {
		return api.MemberWallet{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p api.WalletPayout
		var id uuid.UUID
		var amount, charges int64
		var at time.Time
		var state string
		if err := rows.Scan(&id, &amount, &charges, &at, &state); err != nil {
			return api.MemberWallet{}, err
		}
		p.Id, p.AmountKobo, p.ChargesKobo, p.AskedAt, p.State = id, k(amount), k(charges), at, api.WalletPayoutState(state)
		out.Payouts = append(out.Payouts, p)
	}
	return out, rows.Err()
}
