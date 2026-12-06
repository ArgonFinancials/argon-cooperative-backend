package api

// THE CALLER'S OWN DEVICES (0057). GET /me/devices lists them; POST
// /me/devices/{d}/revocation revokes one on a step-up (device_revocation).
// The app writes no device and no session: the act's own effect, in the
// database, revokes the device and ends its sessions.

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/argon/backend/internal/auth"
)

func (s *server) ListOwnDevices(ctx context.Context, _ ListOwnDevicesRequestObject) (ListOwnDevicesResponseObject, error) {
	tok, _ := ctx.Value(tokenKey{}).(string)
	rows, err := s.db.Query(ctx, `
		SELECT d.id, d.trusted_at, d.revoked_at,
		       (SELECT max(se.started_at) FROM auth_sessions se WHERE se.device_id = d.id),
		       EXISTS (SELECT 1 FROM auth_sessions se WHERE se.device_id = d.id AND se.ended_at IS NULL AND session_valid(se.token_digest)),
		       EXISTS (SELECT 1 FROM auth_sessions se WHERE se.device_id = d.id AND se.token_digest = $2)
		  FROM auth_devices d
		 WHERE d.user_id = $1
		 ORDER BY d.trusted_at DESC, d.id`, callerOf(ctx), auth.TokenDigest(tok))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (OwnDevice, error) {
		var d OwnDevice
		var revoked, last *time.Time
		err := r.Scan(&d.DeviceId, &d.TrustedAt, &revoked, &last, &d.SignedIn, &d.Current)
		d.RevokedAt, d.LastSignedInAt = revoked, last
		return d, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []OwnDevice{}
	}
	return ListOwnDevices200JSONResponse(out), nil
}

func (s *server) RevokeOwnDevice(ctx context.Context, req RevokeOwnDeviceRequestObject) (RevokeOwnDeviceResponseObject, error) {
	if req.Body == nil {
		return RevokeOwnDevice400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	var mine bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_devices WHERE id = $1 AND user_id = $2)`, req.DeviceId, callerOf(ctx)).Scan(&mine); err != nil {
		return nil, err
	}
	if !mine {
		return RevokeOwnDevice404JSONResponse(notFound("device")), nil
	}
	tok, _ := ctx.Value(tokenKey{}).(string)
	err := pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		_, err := x.Exec(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id, actor_session_id, target_device_id)
			VALUES ('device_revocation', $1, $2, (SELECT id FROM auth_sessions WHERE token_digest = $3), $4)`,
			callerOf(ctx), req.Body.PinProofId.String(), auth.TokenDigest(tok), req.DeviceId)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "device_revocation_from_own_session":
			return RevokeOwnDevice403JSONResponse(stepUpProblem(string(auth.ActDeviceRevocation))), nil
		case c == "device_not_this_one":
			return RevokeOwnDevice409JSONResponse(Problem{Code: "device_not_this_one", Message: "this is the device you are using: sign out instead"}), nil
		case c == "device_revoked_already" || c == "device_revocation_is_final":
			return RevokeOwnDevice409JSONResponse(Problem{Code: "device_revoked_already", Message: "this device is already revoked"}), nil
		}
		return nil, err
	}
	return RevokeOwnDevice204Response{}, nil
}
