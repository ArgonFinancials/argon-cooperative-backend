//go:build tier1

// The reference for PUT /me/pin, with its breaks (ARGON_TEST_API_FAKE):
//
//	ownpin_rule_skipped   a trivial new PIN taken
//	ownpin_phone_ok       the end of their own phone number taken as a PIN
//	ownpin_refusal_500    a proof that is not theirs for this act answered 500
//	ownpin_all_sessions   the session that changed it ended too
//	ownpin_pin_echoed     the new PIN given back in the answer
package tier1

import (
	"context"
	"net/http"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
)

func (f *fakeAPI) ChangeOwnPin(ctx context.Context, req api.ChangeOwnPinRequestObject) (api.ChangeOwnPinResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	tok, _ := ctx.Value(ctxToken{}).(string)
	b := req.Body
	rows, err := f.db.Query(ctx, `SELECT phone FROM members WHERE user_id = $1 AND phone IS NOT NULL`, caller)
	if err != nil {
		return nil, err
	}
	phones, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if f.brk == "ownpin_phone_ok" {
		phones = nil
	}
	if err := auth.CheckNewPIN(b.NewPin, phones...); err != nil && f.brk != "ownpin_rule_skipped" {
		return api.ChangeOwnPin422JSONResponse{Code: "pin_not_allowed", Message: "not allowed"}, nil
	}
	hash, err := auth.HashPINWith(testArgon, b.NewPin)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		_, err := x.Exec(ctx, `INSERT INTO credential_acts (kind, actor_user_id, target_user_id, proof_id, new_pin_hash, actor_session_id)
			VALUES ('pin_change', $1, $1, $2, $3, (SELECT id FROM auth_sessions WHERE token_digest = $4))`, caller, b.PinProofId.String(), hash, auth.TokenDigest(tok))
		return err
	})
	if err != nil {
		if c := pgConstraint(err); (lockStepUpRefused[c] || c == "session_ended_by_owner" || c == "reset_not_self") && f.brk != "ownpin_refusal_500" {
			return api.ChangeOwnPin403JSONResponse{Code: "step_up_required", Message: "a fresh PIN proof for pin_change"}, nil
		}
		return nil, err
	}
	if f.brk == "ownpin_all_sessions" {
		f.db.Exec(ctx, `UPDATE auth_sessions SET ended_at = now() WHERE token_digest = $1`, auth.TokenDigest(tok))
	}
	if f.brk == "ownpin_pin_echoed" {
		return echoed(b.NewPin), nil
	}
	return api.ChangeOwnPin204Response{}, nil
}

// echoed: a 204 that carries a body (the break's leak).
type echoed string

func (e echoed) VisitChangeOwnPinResponse(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusOK)
	_, err := w.Write([]byte(`{"newPin":"` + string(e) + `"}`))
	return err
}
