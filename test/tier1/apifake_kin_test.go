//go:build tier1

// The REFERENCE for next of kin over HTTP (0065): test code, not the service.
// Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	kin_anyones_read   a member reads another member's next of kin
//	kin_anyones_write  a member's change for another reaches the database (403, not 404)
//	kin_refusal_500    a next of kin that is not whole is answered 500, not 422 by name
//	kin_phone_raw      the phone is not put in +234 form before the database sees it
package tier1

import (
	"context"
	"errors"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (f *fakeAPI) refMine(ctx context.Context, member string) bool {
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, ctx.Value(ctxUser{}).(string)).Scan(&mine)
	return mine
}

func (f *fakeAPI) refKin(ctx context.Context, member openapi_types.UUID) (api.MemberNextOfKin, error) {
	out := api.MemberNextOfKin{MemberId: member}
	var name, phone, rel *string
	var at *time.Time
	if err := f.db.QueryRow(ctx, `SELECT next_of_kin_name, next_of_kin_phone, next_of_kin_relationship,
		(SELECT max(at) FROM next_of_kin_changes WHERE member_id = $1) FROM members WHERE id = $1`, member.String()).Scan(&name, &phone, &rel, &at); err != nil {
		return out, err
	}
	if name != nil && phone != nil && rel != nil {
		out.NextOfKin = &api.NextOfKin{FullName: *name, Phone: *phone, Relationship: *rel}
	}
	out.ChangedAt = at
	return out, nil
}

func (f *fakeAPI) GetNextOfKin(ctx context.Context, req api.GetNextOfKinRequestObject) (api.GetNextOfKinResponseObject, error) {
	if !f.refMine(ctx, req.MemberId.String()) && f.brk != "kin_anyones_read" {
		return api.GetNextOfKin404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	out, err := f.refKin(ctx, req.MemberId)
	if err != nil {
		return nil, err
	}
	return api.GetNextOfKin200JSONResponse(out), nil
}

func (f *fakeAPI) SetNextOfKin(ctx context.Context, req api.SetNextOfKinRequestObject) (api.SetNextOfKinResponseObject, error) {
	if !f.refMine(ctx, req.MemberId.String()) && f.brk != "kin_anyones_write" {
		return api.SetNextOfKin404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	phone := req.Body.Phone
	if f.brk != "kin_phone_raw" {
		s := strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(phone))
		switch {
		case strings.HasPrefix(s, "0") && len(s) == 11:
			s = "+234" + s[1:]
		case strings.HasPrefix(s, "234") && len(s) == 13:
			s = "+" + s
		}
		phone = s
	}
	err := f.onAct(ctx, "next_of_kin", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO next_of_kin_changes (act_id, member_id, full_name, phone, relationship) VALUES ($1, $2, $3, $4, $5)`,
			act, req.MemberId.String(), req.Body.FullName, phone, req.Body.Relationship)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; {
		case (c == "next_of_kin_whole" || c == "next_of_kin_member_here") && f.brk != "kin_refusal_500":
			return api.SetNextOfKin422JSONResponse{Code: c, Message: pe.Message}, nil
		case c != "" && c != "next_of_kin_whole" && c != "next_of_kin_member_here":
			return api.SetNextOfKin403JSONResponse(stepUpNeeded("next_of_kin")), nil
		}
		return nil, err
	}
	out, err := f.refKin(ctx, req.MemberId)
	if err != nil {
		return nil, err
	}
	return api.SetNextOfKin200JSONResponse(out), nil
}
