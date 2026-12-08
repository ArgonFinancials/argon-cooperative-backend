package api

import (
	"context"
	"strconv"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A member's wallet (0062, 0063): a loan paid to them, not savings; moved to
// their own bank on their own PIN, no signatory.

func (s *server) GetMemberWallet(ctx context.Context, req GetMemberWalletRequestObject) (GetMemberWalletResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return GetMemberWallet404JSONResponse(notFound("member")), nil
	}
	out, err := s.memberWallet(ctx, member)
	if err != nil {
		return nil, err
	}
	return GetMemberWallet200JSONResponse(out), nil
}

func (s *server) WithdrawFromWallet(ctx context.Context, req WithdrawFromWalletRequestObject) (WithdrawFromWalletResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return WithdrawFromWallet404JSONResponse(notFound("member")), nil
	}
	b := req.Body
	if b == nil {
		return WithdrawFromWallet400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	amount, err := strconv.ParseInt(string(b.AmountKobo), 10, 64)
	if err != nil {
		return WithdrawFromWallet400JSONResponse{Code: "bad_request", Message: "amountKobo is a whole number of kobo"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActWalletWithdrawal), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO withdrawal_holds (request_id, society_id, member_id, amount_kobo, actor_user_id, act_id)
			SELECT NULL, m.society_id, m.id, $2, $3, $4 FROM members m WHERE m.id = $1`, member, amount, callerOf(ctx), act)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "wallet_out_is_members" || c == "wallet_out_same_transaction":
			return WithdrawFromWallet403JSONResponse(stepUpProblem(string(auth.ActWalletWithdrawal))), nil
		case c == "wallet_out_within_balance" || c == "wallet_out_positive":
			return WithdrawFromWallet422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		case bankRefusals[c] != "":
			return WithdrawFromWallet422JSONResponse{Code: bankRefusals[c], Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	out, err := s.memberWallet(ctx, member)
	if err != nil {
		return nil, err
	}
	return WithdrawFromWallet201JSONResponse(out), nil
}

func (s *server) memberWallet(ctx context.Context, member string) (MemberWallet, error) {
	var balance, free int64
	if err := s.db.QueryRow(ctx, `SELECT member_wallet_kobo($1), member_wallet_free_kobo($1)`, member).Scan(&balance, &free); err != nil {
		return MemberWallet{}, err
	}
	out := MemberWallet{MemberId: uuid.MustParse(member), BalanceKobo: mag(balance), OnItsWayKobo: mag(balance - free), AvailableKobo: mag(max(free, 0)),
		Payouts: []WalletPayout{}}
	rows, err := s.db.Query(ctx, `SELECT h.id, h.amount_kobo, h.partner_fee_kobo + h.vat_kobo + h.statutory_levy_kobo + h.argon_margin_kobo, h.held_at,
		       CASE WHEN EXISTS (SELECT 1 FROM ledger_entries e WHERE e.hold_id = h.id) THEN 'paid'
		            WHEN EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = h.id) THEN 'failed'
		            ELSE 'on_its_way' END
		  FROM withdrawal_holds h WHERE h.member_id = $1 AND h.request_id IS NULL ORDER BY h.held_at DESC, h.id DESC LIMIT 100`, member)
	if err != nil {
		return MemberWallet{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var p WalletPayout
		var id uuid.UUID
		var amount, charges int64
		var at time.Time
		var state string
		if err := rows.Scan(&id, &amount, &charges, &at, &state); err != nil {
			return MemberWallet{}, err
		}
		p.Id, p.AmountKobo, p.ChargesKobo, p.AskedAt, p.State = id, mag(amount), mag(charges), at, WalletPayoutState(state)
		out.Payouts = append(out.Payouts, p)
	}
	return out, rows.Err()
}

func mag(k int64) Magnitude { return Magnitude(strconv.FormatInt(k, 10)) }
