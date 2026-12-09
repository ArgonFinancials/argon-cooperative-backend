package api

import (
	"context"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// Next of kin (0065): who inherits a member's savings. Only the member reads
// and names them, on their own PIN; every change is kept.

func (s *server) nextOfKin(ctx context.Context, member openapi_types.UUID) (MemberNextOfKin, error) {
	out := MemberNextOfKin{MemberId: member}
	var name, phone, rel *string
	var at *time.Time
	err := s.db.QueryRow(ctx, `SELECT m.next_of_kin_name, m.next_of_kin_phone, m.next_of_kin_relationship,
		(SELECT max(c.at) FROM next_of_kin_changes c WHERE c.member_id = m.id)
		FROM members m WHERE m.id = $1`, member.String()).Scan(&name, &phone, &rel, &at)
	if err != nil {
		return out, err
	}
	if name != nil && phone != nil && rel != nil {
		out.NextOfKin = &NextOfKin{FullName: *name, Phone: *phone, Relationship: *rel}
	}
	out.ChangedAt = at
	return out, nil
}

func (s *server) GetNextOfKin(ctx context.Context, req GetNextOfKinRequestObject) (GetNextOfKinResponseObject, error) {
	society, err := s.ownMember(ctx, req.MemberId.String())
	if err != nil {
		return nil, err
	}
	if society == "" {
		return GetNextOfKin404JSONResponse(notFound("member")), nil
	}
	out, err := s.nextOfKin(ctx, req.MemberId)
	if err != nil {
		return nil, err
	}
	return GetNextOfKin200JSONResponse(out), nil
}

func (s *server) SetNextOfKin(ctx context.Context, req SetNextOfKinRequestObject) (SetNextOfKinResponseObject, error) {
	society, err := s.ownMember(ctx, req.MemberId.String())
	if err != nil {
		return nil, err
	}
	if society == "" {
		return SetNextOfKin404JSONResponse(notFound("member")), nil
	}
	b := req.Body
	if b == nil {
		return SetNextOfKin400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActNextOfKin), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO next_of_kin_changes (act_id, member_id, full_name, phone, relationship) VALUES ($1, $2, $3, $4, $5)`,
			act, req.MemberId.String(), b.FullName, nigerianPhone(b.Phone), b.Relationship)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "next_of_kin_act" || c == "next_of_kin_same_transaction" || c == "next_of_kin_by_member":
			return SetNextOfKin403JSONResponse(stepUpProblem(string(auth.ActNextOfKin))), nil
		case c == "next_of_kin_whole" || c == "next_of_kin_member_here":
			return SetNextOfKin422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	out, err := s.nextOfKin(ctx, req.MemberId)
	if err != nil {
		return nil, err
	}
	return SetNextOfKin200JSONResponse(out), nil
}
