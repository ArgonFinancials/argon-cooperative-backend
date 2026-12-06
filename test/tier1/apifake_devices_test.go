//go:build tier1

// The reference for GET /me/devices and POST /me/devices/{d}/revocation,
// with its breaks (ARGON_TEST_API_FAKE):
//
//	devices_everyones      every person's devices listed, not only the caller's
//	devices_ended_live     a device whose sessions all ended still "signed in"
//	devices_no_current     no device marked as the one in use
//	devices_revoked_hidden a revoked device listed without its revocation
//	devices_others_found   another person's device not 404 (the database's refusal answered 500)
//	devices_refusal_500    a proof that is not theirs for this act answered 500
//	devices_this_one_500   the device in use answered 500, not 409
//	devices_again_500      a revoked device revoked again answered 500, not 409
package tier1

import (
	"context"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
)

func (f *fakeAPI) ListOwnDevices(ctx context.Context, _ api.ListOwnDevicesRequestObject) (api.ListOwnDevicesResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	tok, _ := ctx.Value(ctxToken{}).(string)
	who := `d.user_id = $1`
	if f.brk == "devices_everyones" {
		who = `$1::uuid IS NOT NULL`
	}
	live := `se.ended_at IS NULL AND session_valid(se.token_digest)`
	if f.brk == "devices_ended_live" {
		live = `true`
	}
	rows, err := f.db.Query(ctx, `
		SELECT d.id, d.trusted_at, d.revoked_at,
		       (SELECT max(se.started_at) FROM auth_sessions se WHERE se.device_id = d.id),
		       EXISTS (SELECT 1 FROM auth_sessions se WHERE se.device_id = d.id AND `+live+`),
		       EXISTS (SELECT 1 FROM auth_sessions se WHERE se.device_id = d.id AND se.token_digest = $2)
		  FROM auth_devices d
		 WHERE `+who+`
		 ORDER BY d.trusted_at DESC, d.id`, caller, auth.TokenDigest(tok))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.OwnDevice, error) {
		var d api.OwnDevice
		var revoked, last *time.Time
		err := r.Scan(&d.DeviceId, &d.TrustedAt, &revoked, &last, &d.SignedIn, &d.Current)
		d.RevokedAt, d.LastSignedInAt = revoked, last
		if f.brk == "devices_revoked_hidden" {
			d.RevokedAt = nil
		}
		if f.brk == "devices_no_current" {
			d.Current = false
		}
		return d, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []api.OwnDevice{}
	}
	return api.ListOwnDevices200JSONResponse(out), nil
}

func (f *fakeAPI) RevokeOwnDevice(ctx context.Context, req api.RevokeOwnDeviceRequestObject) (api.RevokeOwnDeviceResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	tok, _ := ctx.Value(ctxToken{}).(string)
	if req.Body == nil {
		return api.RevokeOwnDevice400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	var mine bool
	if err := f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_devices WHERE id = $1 AND user_id = $2)`, req.DeviceId, caller).Scan(&mine); err != nil {
		return nil, err
	}
	if !mine && f.brk != "devices_others_found" {
		return api.RevokeOwnDevice404JSONResponse{Code: "not_found", Message: "no such device"}, nil
	}
	err := pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		_, err := x.Exec(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id, actor_session_id, target_device_id)
			VALUES ('device_revocation', $1, $2, (SELECT id FROM auth_sessions WHERE token_digest = $3), $4)`,
			caller, req.Body.PinProofId.String(), auth.TokenDigest(tok), req.DeviceId)
		return err
	})
	if err != nil {
		switch c := pgConstraint(err); {
		case (lockStepUpRefused[c] || c == "device_revocation_from_own_session") && f.brk != "devices_refusal_500":
			return api.RevokeOwnDevice403JSONResponse(stepUpProblem("device_revocation")), nil
		case c == "device_not_this_one" && f.brk != "devices_this_one_500":
			return api.RevokeOwnDevice409JSONResponse{Code: "device_not_this_one", Message: "the device in use"}, nil
		case (c == "device_revoked_already" || c == "device_revocation_is_final") && f.brk != "devices_again_500":
			return api.RevokeOwnDevice409JSONResponse{Code: "device_revoked_already", Message: "already revoked"}, nil
		}
		return nil, err
	}
	return api.RevokeOwnDevice204Response{}, nil
}
