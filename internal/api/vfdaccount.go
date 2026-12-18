package api

// A MEMBER OPENS THEIR OWN VFD ACCOUNT, FROM THEIR OWN PHONE (0055).
//
//   POST /members/{m}/vfd-account: the member, on their own step-up
//   (member_vfd_account), gives their BVN and date of birth. They are sealed
//   here for the wallet worker (internal/seal: this server can seal, never
//   open) and recorded with the BVN's last four digits only. The worker asks
//   VFD and records the account; this server never asks VFD (0040).
//   GET /members/{m}/vfd-account: the account, or where its opening stands.
//
// The BVN is never logged and never stored whole: it lives in this request's
// memory only until it is sealed.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/seal"
)

func (s *server) OpenMemberVfdAccount(ctx context.Context, req OpenMemberVfdAccountRequestObject) (OpenMemberVfdAccountResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return OpenMemberVfdAccount404JSONResponse(notFound("member")), nil
	}
	b := req.Body
	if b == nil {
		return OpenMemberVfdAccount400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	if !seal.ValidBVN(b.Bvn) {
		return OpenMemberVfdAccount422JSONResponse{Code: "bad_bvn", Message: "a BVN is eleven digits"}, nil
	}
	dob := b.DateOfBirth.Time
	if dob.IsZero() || dob.After(time.Now().AddDate(-16, 0, 0)) || dob.Before(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return OpenMemberVfdAccount422JSONResponse{Code: "bad_date_of_birth", Message: "the date of birth on your BVN: a real date, at least 16 years ago"}, nil
	}
	if s.sealer == nil {
		return OpenMemberVfdAccount503JSONResponse{Code: "opening_unavailable", Message: "accounts cannot be opened from the app yet: please try again later"}, nil
	}
	sealed, err := s.sealer.Seal(seal.Details{BVN: b.Bvn, DOB: dob})
	if err != nil {
		return nil, errors.New("api: sealing the BVN failed") // never the error itself: it may name the input
	}
	err = s.onStepUp(ctx, string(auth.ActMemberVfdAccount), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO account_openings (member_id, requested_by_act, bvn_last4, sealed) VALUES ($1, $2, $3, $4)`,
			member, act, seal.Last4(b.Bvn), sealed)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "opening_act" || c == "opening_by_member":
			return OpenMemberVfdAccount403JSONResponse(stepUpProblem(string(auth.ActMemberVfdAccount))), nil
		case c == "opening_member_active":
			return OpenMemberVfdAccount403JSONResponse(Problem{Code: "member_not_active", Message: dbMessage(err)}), nil
		case c == "opening_has_account":
			return OpenMemberVfdAccount409JSONResponse(Problem{Code: "account_exists", Message: dbMessage(err)}), nil
		case c == "opening_waiting":
			return OpenMemberVfdAccount409JSONResponse(Problem{Code: "opening_waiting", Message: dbMessage(err)}), nil
		}
		return nil, err
	}
	out, err := s.memberVfdAccount(ctx, member)
	if err != nil {
		return nil, err
	}
	return OpenMemberVfdAccount202JSONResponse(out), nil
}

func (s *server) GetMemberVfdAccount(ctx context.Context, req GetMemberVfdAccountRequestObject) (GetMemberVfdAccountResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return GetMemberVfdAccount404JSONResponse(notFound("member")), nil
	}
	out, err := s.memberVfdAccount(ctx, member)
	if err != nil {
		return nil, err
	}
	return GetMemberVfdAccount200JSONResponse(out), nil
}

// memberVfdAccount: their own account if they have one (however it was
// recorded), else their latest request's state, else none.
func (s *server) memberVfdAccount(ctx context.Context, member string) (MemberVfdAccount, error) {
	var number string
	err := s.db.QueryRow(ctx, `SELECT account_number FROM vfd_accounts WHERE member_id = $1`, member).Scan(&number)
	switch {
	case err == nil:
		out := MemberVfdAccount{State: MemberVfdAccountStateOpened, AccountNumber: &number, BankName: strp(vfdBankName)}
		// The request it came from, if any, for its dates and last four.
		var last4 string
		var asked time.Time
		var decided *time.Time
		if e := s.db.QueryRow(ctx, `SELECT bvn_last4, requested_at, decided_at FROM member_account_openings
			WHERE member_id = $1 AND state = 'opened' ORDER BY requested_at DESC LIMIT 1`, member).Scan(&last4, &asked, &decided); e == nil {
			out.BvnLast4, out.RequestedAt, out.DecidedAt = &last4, &asked, decided
		} else if !errors.Is(e, pgx.ErrNoRows) {
			return MemberVfdAccount{}, e
		}
		if err := s.withTier(ctx, member, &out); err != nil {
			return MemberVfdAccount{}, err
		}
		return out, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return MemberVfdAccount{}, err
	}
	var state, last4 string
	var asked time.Time
	var decided *time.Time
	var detail *string
	err = s.db.QueryRow(ctx, `SELECT state, bvn_last4, requested_at, decided_at, detail FROM member_account_openings
		WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&state, &last4, &asked, &decided, &detail)
	if errors.Is(err, pgx.ErrNoRows) {
		return MemberVfdAccount{State: MemberVfdAccountStateNone}, nil
	}
	if err != nil {
		return MemberVfdAccount{}, err
	}
	return MemberVfdAccount{State: MemberVfdAccountState(state), BvnLast4: &last4, RequestedAt: &asked, DecidedAt: decided, Detail: detail}, nil
}

// strp: a pointer to s.
func strp(s string) *string { return &s }

// A MEMBER MOVES THEIR OWN VFD ACCOUNT TO TIER 2 WITH THEIR NIN (0080).
//
//	POST /members/{m}/vfd-account/upgrade: the member, on their own step-up
//	(member_tier_upgrade), gives their NIN. It is sealed here for the wallet
//	worker and recorded with its last four digits only; the worker asks VFD.
//
// The NIN is never logged and never stored whole.
func (s *server) UpgradeMemberVfdAccount(ctx context.Context, req UpgradeMemberVfdAccountRequestObject) (UpgradeMemberVfdAccountResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return UpgradeMemberVfdAccount404JSONResponse(notFound("member")), nil
	}
	b := req.Body
	if b == nil {
		return UpgradeMemberVfdAccount400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	if !seal.ValidNIN(b.Nin) {
		return UpgradeMemberVfdAccount422JSONResponse{Code: "bad_nin", Message: "a NIN is eleven digits"}, nil
	}
	if s.sealer == nil {
		return UpgradeMemberVfdAccount503JSONResponse{Code: "upgrade_unavailable", Message: "accounts cannot be upgraded from the app yet: please try again later"}, nil
	}
	sealed, err := s.sealer.SealNIN(b.Nin)
	if err != nil {
		return nil, errors.New("api: sealing the NIN failed") // never the error itself: it may name the input
	}
	err = s.onStepUp(ctx, string(auth.ActMemberTierUpgrade), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO tier_upgrades (member_id, requested_by_act, nin_last4, sealed) VALUES ($1, $2, $3, $4)`,
			member, act, seal.Last4(b.Nin), sealed)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "upgrade_act" || c == "upgrade_by_member":
			return UpgradeMemberVfdAccount403JSONResponse(stepUpProblem(string(auth.ActMemberTierUpgrade))), nil
		case c == "upgrade_member_active":
			return UpgradeMemberVfdAccount403JSONResponse(Problem{Code: "member_not_active", Message: dbMessage(err)}), nil
		case c == "upgrade_no_account":
			return UpgradeMemberVfdAccount409JSONResponse(Problem{Code: "no_account", Message: dbMessage(err)}), nil
		case c == "upgrade_done":
			return UpgradeMemberVfdAccount409JSONResponse(Problem{Code: "already_upgraded", Message: dbMessage(err)}), nil
		case c == "upgrade_waiting":
			return UpgradeMemberVfdAccount409JSONResponse(Problem{Code: "upgrade_waiting", Message: dbMessage(err)}), nil
		}
		return nil, err
	}
	out, err := s.memberVfdAccount(ctx, member)
	if err != nil {
		return nil, err
	}
	return UpgradeMemberVfdAccount202JSONResponse(out), nil
}

// withTier: the account's tier (VFD's word on its latest upgrade, else 1) and
// the latest upgrade request, if any.
func (s *server) withTier(ctx context.Context, member string, out *MemberVfdAccount) error {
	tier := MemberVfdAccountTier(1)
	var up MemberTierUpgrade
	var state string
	var t *int
	err := s.db.QueryRow(ctx, `SELECT state, tier, nin_last4, requested_at, decided_at, detail FROM member_tier_upgrades
		WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&state, &t, &up.NinLast4, &up.RequestedAt, &up.DecidedAt, &up.Detail)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	default:
		up.State = MemberTierUpgradeState(state)
		out.Upgrade = &up
	}
	var best *int
	if err := s.db.QueryRow(ctx, `SELECT max(tier) FROM member_tier_upgrades WHERE member_id = $1 AND state = 'upgraded'`, member).Scan(&best); err != nil {
		return err
	}
	if best != nil {
		tier = MemberVfdAccountTier(*best)
	}
	out.Tier = &tier
	return nil
}
