//go:build tier1

// The REFERENCE for staff reviewing a society's application over HTTP (0079):
// test code, not the service. Each break is one rule the real handlers keep.
package tier1

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/email"
	"github.com/jackc/pgx/v5"
)

var faNoApp = api.Problem{Code: "not_found", Message: "no such application"}

// faRead: the read recorded first; false when the caller is not staff.
func (f *fakeAPI) faRead(ctx context.Context, app *string, what string) (bool, error) {
	if f.brk == "staffapp_member_reads" {
		return true, nil
	}
	if f.brk == "staffapp_read_unrecorded" {
		staff, _ := f.staffOf(ctx)
		return staff, nil
	}
	var ok bool
	err := f.db.QueryRow(ctx, `SELECT application_read_by($1, $2, $3)`, ctx.Value(ctxUser{}).(string), app, what).Scan(&ok)
	return ok, err
}

func (f *fakeAPI) faStaffApp(ctx context.Context, id string) (api.StaffApplication, error) {
	a, err := f.faLoad(ctx, id, "")
	if err != nil {
		return api.StaffApplication{}, err
	}
	out := api.StaffApplication{Id: a.Id, State: api.StaffApplicationState(a.State), ContactName: a.ContactName, ContactEmail: a.ContactEmail,
		ContactPhone: a.ContactPhone, SocietyName: a.SocietyName, RegistrationNumber: a.RegistrationNumber, StateDirectorate: a.StateDirectorate,
		Plan: a.Plan, BankName: a.BankName, AccountNumber: a.AccountNumber, AccountName: a.AccountName, WithdrawalQuorum: a.WithdrawalQuorum,
		WriteOffQuorum: a.WriteOffQuorum, SignaturesRequired: a.SignaturesRequired, People: a.People, Documents: a.Documents,
		CreatedAt: a.CreatedAt, SubmittedAt: a.SubmittedAt, SentBackReason: a.SentBackReason}
	var soc *string
	if err := f.db.QueryRow(ctx, `SELECT decided_at, society_id::text FROM society_applications WHERE id = $1`, id).Scan(&out.DecidedAt, &soc); err != nil {
		return out, err
	}
	if soc != nil {
		u := uuidOf(*soc)
		out.SocietyId = &u
	}
	return out, nil
}

func (f *fakeAPI) ListApplications(ctx context.Context, req api.ListApplicationsRequestObject) (api.ListApplicationsResponseObject, error) {
	ok, err := f.faRead(ctx, nil, "GET /staff/applications")
	if err != nil || !ok {
		return api.ListApplications404JSONResponse(faNoApp), err
	}
	var state any
	if req.Params.State != nil {
		state = string(*req.Params.State)
	}
	rows, err := f.db.Query(ctx, `SELECT a.id::text, a.state, a.society_name, a.contact_name, a.contact_email, a.contact_phone, a.plan,
			(SELECT count(*) FROM application_people p WHERE p.application_id = a.id)::int, a.created_at, a.submitted_at
		FROM society_applications a WHERE $1::text IS NULL OR a.state = $1 ORDER BY a.submitted_at DESC NULLS LAST, a.created_at DESC LIMIT 500`, state)
	if err != nil {
		return nil, err
	}
	out := api.ListApplications200JSONResponse{Applications: []api.StaffApplicationSummary{}}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.StaffApplicationSummary, error) {
		var a api.StaffApplicationSummary
		var id, st string
		err := r.Scan(&id, &st, &a.SocietyName, &a.ContactName, &a.ContactEmail, &a.ContactPhone, &a.Plan, &a.PeopleCount, &a.CreatedAt, &a.SubmittedAt)
		a.Id, a.State = uuidOf(id), api.StaffApplicationSummaryState(st)
		return a, err
	})
	out.Applications = append(out.Applications, list...)
	return out, err
}

func (f *fakeAPI) GetStaffApplication(ctx context.Context, req api.GetStaffApplicationRequestObject) (api.GetStaffApplicationResponseObject, error) {
	id := req.ApplicationId.String()
	ok, err := f.faRead(ctx, &id, "GET /staff/applications/{applicationId}")
	if err != nil || !ok {
		return api.GetStaffApplication404JSONResponse(faNoApp), err
	}
	a, err := f.faStaffApp(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.GetStaffApplication404JSONResponse(faNoApp), nil
	}
	if err != nil {
		return nil, err
	}
	return api.GetStaffApplication200JSONResponse(a), nil
}

func (f *fakeAPI) GetStaffApplicationDocument(ctx context.Context, req api.GetStaffApplicationDocumentRequestObject) (api.GetStaffApplicationDocumentResponseObject, error) {
	id := req.ApplicationId.String()
	ok, err := f.faRead(ctx, &id, "GET /staff/applications/{applicationId}/documents/"+string(req.Kind))
	if err != nil || !ok {
		return api.GetStaffApplicationDocument404JSONResponse(faNoApp), err
	}
	var d api.ApplicationDocument
	var ct string
	var data []byte
	err = f.db.QueryRow(ctx, `SELECT file_name, content_type, data FROM application_documents WHERE application_id = $1 AND kind = $2`,
		id, string(req.Kind)).Scan(&d.FileName, &ct, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.GetStaffApplicationDocument404JSONResponse(faNoApp), nil
	}
	if err != nil {
		return nil, err
	}
	if f.brk == "staffapp_document_cut" && len(data) > 512 {
		data = data[:512]
	}
	d.ContentType, d.DataBase64 = api.ApplicationDocumentContentType(ct), base64.StdEncoding.EncodeToString(data)
	return api.GetStaffApplicationDocument200JSONResponse(d), nil
}

func (f *fakeAPI) SendBackApplication(ctx context.Context, req api.SendBackApplicationRequestObject) (api.SendBackApplicationResponseObject, error) {
	if staff, _ := f.staffOf(ctx); !staff {
		return api.SendBackApplication404JSONResponse(faNoApp), nil
	}
	if req.Body == nil {
		return api.SendBackApplication400JSONResponse{Code: "bad_request", Message: "a body"}, nil
	}
	id, reason := req.ApplicationId.String(), strings.TrimSpace(req.Body.Reason)
	if _, err := f.db.Exec(ctx, `SELECT application_send_back($1, $2, $3)`, ctx.Value(ctxUser{}).(string), id, reason); err != nil {
		if code, msg, ok := fakeRefusal(err); ok && f.brk != "staffapp_refusal_500" {
			return api.SendBackApplication422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	a, err := f.faStaffApp(ctx, id)
	if err != nil {
		return nil, err
	}
	if f.brk != "staffapp_sendback_silent" {
		testMail.Send(ctx, email.Message{To: a.ContactEmail, Subject: "Argon: your society's application needs a change", Text: reason})
	}
	return api.SendBackApplication200JSONResponse(a), nil
}

func (f *fakeAPI) ApproveApplication(ctx context.Context, req api.ApproveApplicationRequestObject) (api.ApproveApplicationResponseObject, error) {
	staff, super := f.staffOf(ctx)
	if !staff {
		return api.ApproveApplication404JSONResponse(faNoApp), nil
	}
	if !super {
		return api.ApproveApplication403JSONResponse{Code: "not_permitted", Message: "super admins approve"}, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.ApproveApplication400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	guard, err := strconv.ParseInt(b.GuardThresholdKobo, 10, 64)
	if err != nil {
		return api.ApproveApplication400JSONResponse{Code: "bad_request", Message: "kobo"}, nil
	}
	if f.brk != "staffapp_gate_ignored" && !f.fakeGateOpen() {
		return api.ApproveApplication503JSONResponse{Code: "backup_gate_closed", Message: "the gate is closed"}, nil
	}
	caller, id, reason := ctx.Value(ctxUser{}).(string), req.ApplicationId.String(), strings.TrimSpace(b.Reason)
	var onb, society, name string
	var sends []fakeSend
	err = pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT application_approve($1, $2, $3, $4, $5, $6, $7)::text`,
			caller, b.PinProofId.String(), id, b.Code, b.RequestDays, guard, reason).Scan(&onb); err != nil {
			return err
		}
		if err := x.QueryRow(ctx, `SELECT o.society_id::text, s.registered_name FROM staff_onboardings o JOIN societies s ON s.id = o.society_id WHERE o.id = $1`,
			onb).Scan(&society, &name); err != nil {
			return err
		}
		if f.brk == "staffapp_no_logins" {
			return nil
		}
		rows, err := x.Query(ctx, `SELECT id::text FROM members WHERE onboarded_by = $1 ORDER BY onboarded_line`, onb)
		if err != nil {
			return err
		}
		members, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, m := range members {
			text, digest := auth.DrawEnrolmentCode(fakeCodeKey)
			s := fakeSend{member: m, code: text}
			if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, caller, m, digest, reason).Scan(&s.codeID); err != nil {
				return err
			}
			if err := x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to, m.phone FROM enrolment_codes c JOIN members m ON m.id = c.member_id WHERE c.id = $1`,
				s.codeID).Scan(&s.argon, &s.name, &s.delivery, &s.to, &s.phone); err != nil {
				return err
			}
			sends = append(sends, s)
		}
		return nil
	})
	if err != nil {
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.ApproveApplication403JSONResponse(stepUpProblem("society_founding")), nil
		case ok && f.brk != "staffapp_refusal_500":
			return api.ApproveApplication422JSONResponse{Code: code, Message: msg}, nil
		case !ok && strings.Contains(err.Error(), "23505"):
			return api.ApproveApplication409JSONResponse{Code: "code_taken", Message: "the code is taken"}, nil
		}
		return nil, err
	}
	for _, s := range sends {
		f.fakeSendLogin(ctx, name, s)
	}
	return api.ApproveApplication201JSONResponse{SocietyId: uuidOf(society), OnboardingId: uuidOf(onb)}, nil
}
