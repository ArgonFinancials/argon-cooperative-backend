//go:build tier1

// The reference for a member opening their own VFD account (0055), with its
// breaks (ARGON_TEST_API_FAKE):
//
//	vfd_anyone          any caller asks for or reads a member's account
//	vfd_not_sealed      the BVN stored readable, not sealed for the wallet
//	vfd_bvn_in_answer   the whole BVN given back in the answer
//	vfd_child_ok        a date of birth under 16 years taken
//	vfd_waiting_500     a second request while one waits answered 500
//	vfd_state_stale     the read never moves past "opening"
//	vfd_no_key_opens    a server with no key records the request anyway
//	vfd_refusals_500    a member not active, or with an account, answered 500
//	up_anyone           any caller asks to upgrade a member's account (0080)
//	up_not_sealed       the NIN stored readable, not sealed for the wallet
//	up_nin_in_answer    the whole NIN given back in the answer
//	up_refusals_500     no account, one waiting, or already upgraded answered 500
//	up_tier_stale       the read always says tier 1, whatever VFD upgraded
//	up_no_key_records   a server with no key records the upgrade anyway
package tier1

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/seal"
	"github.com/jackc/pgx/v5"
)

// The tests' seal keys: the API's public half, the wallet's private half.
var testSealer, testOpener = func() (*seal.Sealer, *seal.Opener) {
	pub, priv, err := seal.NewKeyPair()
	if err != nil {
		panic(err)
	}
	s, _ := seal.NewSealer(pub)
	o, _ := seal.NewOpener(priv)
	return &s, &o
}()

func (f *fakeAPI) OpenMemberVfdAccount(ctx context.Context, req api.OpenMemberVfdAccountRequestObject) (api.OpenMemberVfdAccountResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	member := req.MemberId.String()
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, caller).Scan(&mine)
	if !mine && f.brk != "vfd_anyone" {
		return api.OpenMemberVfdAccount404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	b := req.Body
	if !seal.ValidBVN(b.Bvn) {
		return api.OpenMemberVfdAccount422JSONResponse{Code: "bad_bvn", Message: "eleven digits"}, nil
	}
	dob := b.DateOfBirth.Time
	if (dob.After(time.Now().AddDate(-16, 0, 0)) && f.brk != "vfd_child_ok") || dob.Before(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return api.OpenMemberVfdAccount422JSONResponse{Code: "bad_date_of_birth", Message: "a real date, at least 16 years ago"}, nil
	}
	if f.noSeal && f.brk != "vfd_no_key_opens" {
		return api.OpenMemberVfdAccount503JSONResponse{Code: "opening_unavailable", Message: "not yet"}, nil
	}
	sealed, err := testSealer.Seal(seal.Details{BVN: b.Bvn, DOB: dob})
	if err != nil {
		return nil, err
	}
	if f.brk == "vfd_not_sealed" {
		sealed, _ = json.Marshal(map[string]string{"bvn": b.Bvn, "dob": dob.Format("2006-01-02"), "pad": "........................................"})
	}
	err = pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		var act string
		if err := x.QueryRow(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ('member_vfd_account', $1, $2) RETURNING id`, caller, b.PinProofId.String()).Scan(&act); err != nil {
			return err
		}
		_, err := x.Exec(ctx, `INSERT INTO account_openings (member_id, requested_by_act, bvn_last4, sealed) VALUES ($1, $2, $3, $4)`, member, act, seal.Last4(b.Bvn), sealed)
		return err
	})
	if err != nil {
		switch c := pgConstraint(err); {
		case lockStepUpRefused[c] || c == "opening_act" || c == "opening_by_member":
			return api.OpenMemberVfdAccount403JSONResponse{Code: "step_up_required", Message: "a fresh PIN proof for member_vfd_account"}, nil
		case c == "opening_member_active" && f.brk != "vfd_refusals_500":
			return api.OpenMemberVfdAccount403JSONResponse{Code: "member_not_active", Message: "an active member"}, nil
		case c == "opening_has_account" && f.brk != "vfd_refusals_500":
			return api.OpenMemberVfdAccount409JSONResponse{Code: "account_exists", Message: "already theirs"}, nil
		case c == "opening_waiting" && f.brk != "vfd_waiting_500":
			return api.OpenMemberVfdAccount409JSONResponse{Code: "opening_waiting", Message: "being opened"}, nil
		}
		return nil, err
	}
	out, err := f.vfdAccountOf(ctx, member)
	if err != nil {
		return nil, err
	}
	if f.brk == "vfd_bvn_in_answer" {
		out.Detail = &b.Bvn
	}
	return api.OpenMemberVfdAccount202JSONResponse(out), nil
}

func (f *fakeAPI) GetMemberVfdAccount(ctx context.Context, req api.GetMemberVfdAccountRequestObject) (api.GetMemberVfdAccountResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	member := req.MemberId.String()
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, caller).Scan(&mine)
	if !mine && f.brk != "vfd_anyone" {
		return api.GetMemberVfdAccount404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	out, err := f.vfdAccountOf(ctx, member)
	if err != nil {
		return nil, err
	}
	return api.GetMemberVfdAccount200JSONResponse(out), nil
}

func (f *fakeAPI) vfdAccountOf(ctx context.Context, member string) (api.MemberVfdAccount, error) {
	var number string
	err := f.db.QueryRow(ctx, `SELECT account_number FROM vfd_accounts WHERE member_id = $1`, member).Scan(&number)
	if err == nil && f.brk != "vfd_state_stale" {
		bank := "VFD Microfinance Bank"
		out := api.MemberVfdAccount{State: api.MemberVfdAccountStateOpened, AccountNumber: &number, BankName: &bank}
		return out, f.tierOf(ctx, member, &out)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return api.MemberVfdAccount{}, err
	}
	var state, last4 string
	var asked time.Time
	var decided *time.Time
	var detail *string
	err = f.db.QueryRow(ctx, `SELECT state, bvn_last4, requested_at, decided_at, detail FROM member_account_openings
		WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&state, &last4, &asked, &decided, &detail)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.MemberVfdAccount{State: api.MemberVfdAccountStateNone}, nil
	}
	if err != nil {
		return api.MemberVfdAccount{}, err
	}
	if f.brk == "vfd_state_stale" {
		state, decided, detail = "opening", nil, nil
	}
	return api.MemberVfdAccount{State: api.MemberVfdAccountState(state), BvnLast4: &last4, RequestedAt: &asked, DecidedAt: decided, Detail: detail}, nil
}

func (f *fakeAPI) tierOf(ctx context.Context, member string, out *api.MemberVfdAccount) error {
	tier := api.MemberVfdAccountTier(1)
	var up api.MemberTierUpgrade
	var state string
	err := f.db.QueryRow(ctx, `SELECT state, nin_last4, requested_at, decided_at, detail FROM member_tier_upgrades
		WHERE member_id = $1 ORDER BY requested_at DESC LIMIT 1`, member).Scan(&state, &up.NinLast4, &up.RequestedAt, &up.DecidedAt, &up.Detail)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		up.State = api.MemberTierUpgradeState(state)
		out.Upgrade = &up
	}
	var best *int
	if err := f.db.QueryRow(ctx, `SELECT max(tier) FROM member_tier_upgrades WHERE member_id = $1 AND state = 'upgraded'`, member).Scan(&best); err != nil {
		return err
	}
	if best != nil && f.brk != "up_tier_stale" {
		tier = api.MemberVfdAccountTier(*best)
	}
	out.Tier = &tier
	return nil
}

func (f *fakeAPI) UpgradeMemberVfdAccount(ctx context.Context, req api.UpgradeMemberVfdAccountRequestObject) (api.UpgradeMemberVfdAccountResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	member := req.MemberId.String()
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, caller).Scan(&mine)
	if !mine && f.brk != "up_anyone" {
		return api.UpgradeMemberVfdAccount404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	b := req.Body
	if !seal.ValidNIN(b.Nin) {
		return api.UpgradeMemberVfdAccount422JSONResponse{Code: "bad_nin", Message: "eleven digits"}, nil
	}
	if f.noSeal && f.brk != "up_no_key_records" {
		return api.UpgradeMemberVfdAccount503JSONResponse{Code: "upgrade_unavailable", Message: "not yet"}, nil
	}
	sealed, err := testSealer.SealNIN(b.Nin)
	if err != nil {
		return nil, err
	}
	if f.brk == "up_not_sealed" {
		sealed, _ = json.Marshal(map[string]string{"nin": b.Nin, "pad": "........................................................"})
	}
	err = pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		var act string
		if err := x.QueryRow(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ('member_tier_upgrade', $1, $2) RETURNING id`, caller, b.PinProofId.String()).Scan(&act); err != nil {
			return err
		}
		_, err := x.Exec(ctx, `INSERT INTO tier_upgrades (member_id, requested_by_act, nin_last4, sealed) VALUES ($1, $2, $3, $4)`, member, act, seal.Last4(b.Nin), sealed)
		return err
	})
	if err != nil {
		r500 := f.brk == "up_refusals_500"
		switch c := pgConstraint(err); {
		case lockStepUpRefused[c] || c == "upgrade_act" || c == "upgrade_by_member":
			return api.UpgradeMemberVfdAccount403JSONResponse{Code: "step_up_required", Message: "a fresh PIN proof for member_tier_upgrade"}, nil
		case c == "upgrade_member_active" && !r500:
			return api.UpgradeMemberVfdAccount403JSONResponse{Code: "member_not_active", Message: "an active member"}, nil
		case c == "upgrade_no_account" && !r500:
			return api.UpgradeMemberVfdAccount409JSONResponse{Code: "no_account", Message: "open your own account first"}, nil
		case c == "upgrade_done" && !r500:
			return api.UpgradeMemberVfdAccount409JSONResponse{Code: "already_upgraded", Message: "on tier 2 already"}, nil
		case c == "upgrade_waiting" && !r500:
			return api.UpgradeMemberVfdAccount409JSONResponse{Code: "upgrade_waiting", Message: "being asked for"}, nil
		}
		return nil, err
	}
	out, err := f.vfdAccountOf(ctx, member)
	if err != nil {
		return nil, err
	}
	if f.brk == "up_nin_in_answer" {
		out.Detail = &b.Nin
	}
	return api.UpgradeMemberVfdAccount202JSONResponse(out), nil
}
