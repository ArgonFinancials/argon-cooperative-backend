package api

// THE CALLER CHANGES THEIR OWN PIN (PUT /me/pin). The database has carried
// the act since 0003 (pin_change: the person's own, from their own live
// session, an argon2id hash; its effect sets the PIN and ends every OTHER
// session). What this adds is the way in: the step-up proves the CURRENT
// PIN, the new one meets auth.CheckNewPIN (the only place the rule lives)
// before the proof is spent, and only its hash leaves this function.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/argon/backend/internal/auth"
)

func (s *server) ChangeOwnPin(ctx context.Context, req ChangeOwnPinRequestObject) (ChangeOwnPinResponseObject, error) {
	b := req.Body
	if b == nil {
		return ChangeOwnPin400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	caller := callerOf(ctx)
	// The rule names the caller's own phone numbers (the end of one is no PIN).
	var phones []string
	rows, err := s.db.Query(ctx, `SELECT phone FROM members WHERE user_id = $1 AND phone IS NOT NULL`, caller)
	if err != nil {
		return nil, err
	}
	phones, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if err := auth.CheckNewPIN(b.NewPin, phones...); err != nil {
		return ChangeOwnPin422JSONResponse{Code: "pin_not_allowed",
			Message: "a PIN is six digits, not all one digit, not a run like 123456 or 112233, and not the end of your own phone number"}, nil
	}
	hash, err := auth.HashPINWith(s.argon, b.NewPin)
	if err != nil {
		return nil, errors.New("api: hashing the new PIN failed")
	}
	tok, _ := ctx.Value(tokenKey{}).(string)
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		_, err := x.Exec(ctx, `INSERT INTO credential_acts (kind, actor_user_id, target_user_id, proof_id, new_pin_hash, actor_session_id)
			VALUES ('pin_change', $1, $1, $2, $3, (SELECT id FROM auth_sessions WHERE token_digest = $4))`,
			caller, b.PinProofId.String(), hash, auth.TokenDigest(tok))
		return err
	})
	if err != nil {
		if c := refusedBy(err); stepUpRefused[c] || c == "session_ended_by_owner" || c == "reset_not_self" {
			return ChangeOwnPin403JSONResponse(stepUpProblem(string(auth.ActPinChange))), nil
		}
		return nil, err
	}
	return ChangeOwnPin204Response{}, nil
}
