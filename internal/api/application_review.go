package api

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/argon/backend/internal/email"
	"github.com/jackc/pgx/v5"
)

// ARGON STAFF REVIEW A SOCIETY'S APPLICATION (0079). Staff read applications,
// every read recorded first; they send one back saying what to fix (its
// contact person is emailed); a super admin approves one on their own PIN,
// behind the backup gate as founding is, and everyone it names is onboarded
// and sent their login details as 0053's onboarding sends them.

var noApplication = Problem{Code: "not_found", Message: "no such application, or not one you may read"}

// readApplication: a staff read, recorded before anything is shown.
func (s *server) readApplication(ctx context.Context, app *string, what string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT application_read_by($1, $2, $3)`, callerOf(ctx), app, what).Scan(&ok)
	return ok, err
}

func (s *server) staffApplication(ctx context.Context, id string) (StaffApplication, bool, error) {
	var out StaffApplication
	var soc *string
	err := s.db.QueryRow(ctx, `SELECT decided_at, society_id::text FROM society_applications WHERE id = $1`, id).Scan(&out.DecidedAt, &soc)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	a, err := s.loadApplication(ctx, id, "")
	if err != nil {
		return out, false, err
	}
	out.Id, out.State, out.ContactName, out.ContactEmail, out.ContactPhone = a.Id, StaffApplicationState(a.State), a.ContactName, a.ContactEmail, a.ContactPhone
	out.SocietyName, out.RegistrationNumber, out.StateDirectorate, out.Plan = a.SocietyName, a.RegistrationNumber, a.StateDirectorate, a.Plan
	out.BankName, out.AccountNumber, out.AccountName = a.BankName, a.AccountNumber, a.AccountName
	out.WithdrawalQuorum, out.WriteOffQuorum, out.SignaturesRequired = a.WithdrawalQuorum, a.WriteOffQuorum, a.SignaturesRequired
	out.People, out.Documents, out.CreatedAt, out.SubmittedAt, out.SentBackReason = a.People, a.Documents, a.CreatedAt, a.SubmittedAt, a.SentBackReason
	if soc != nil {
		u := uuidOf(*soc)
		out.SocietyId = &u
	}
	return out, true, nil
}

func (s *server) ListApplications(ctx context.Context, req ListApplicationsRequestObject) (ListApplicationsResponseObject, error) {
	ok, err := s.readApplication(ctx, nil, "GET /staff/applications")
	if err != nil {
		return nil, err
	}
	if !ok {
		return ListApplications404JSONResponse(noApplication), nil
	}
	var state any
	if req.Params.State != nil {
		state = string(*req.Params.State)
	}
	rows, err := s.db.Query(ctx, `SELECT a.id::text, a.state, a.society_name, a.contact_name, a.contact_email, a.contact_phone, a.plan,
			(SELECT count(*) FROM application_people p WHERE p.application_id = a.id)::int, a.created_at, a.submitted_at
		FROM society_applications a WHERE $1::text IS NULL OR a.state = $1
		ORDER BY a.submitted_at DESC NULLS LAST, a.created_at DESC LIMIT 500`, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := ListApplications200JSONResponse{Applications: []StaffApplicationSummary{}}
	for rows.Next() {
		var a StaffApplicationSummary
		var id, st string
		if err := rows.Scan(&id, &st, &a.SocietyName, &a.ContactName, &a.ContactEmail, &a.ContactPhone, &a.Plan, &a.PeopleCount, &a.CreatedAt, &a.SubmittedAt); err != nil {
			return nil, err
		}
		a.Id, a.State = uuidOf(id), StaffApplicationSummaryState(st)
		out.Applications = append(out.Applications, a)
	}
	return out, rows.Err()
}

func (s *server) GetStaffApplication(ctx context.Context, req GetStaffApplicationRequestObject) (GetStaffApplicationResponseObject, error) {
	id := req.ApplicationId.String()
	ok, err := s.readApplication(ctx, &id, "GET /staff/applications/{applicationId}")
	if err != nil {
		return nil, err
	}
	if !ok {
		return GetStaffApplication404JSONResponse(noApplication), nil
	}
	a, found, err := s.staffApplication(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return GetStaffApplication404JSONResponse(noApplication), nil
	}
	return GetStaffApplication200JSONResponse(a), nil
}

func (s *server) GetStaffApplicationDocument(ctx context.Context, req GetStaffApplicationDocumentRequestObject) (GetStaffApplicationDocumentResponseObject, error) {
	id := req.ApplicationId.String()
	ok, err := s.readApplication(ctx, &id, "GET /staff/applications/{applicationId}/documents/"+string(req.Kind))
	if err != nil {
		return nil, err
	}
	if !ok {
		return GetStaffApplicationDocument404JSONResponse(noApplication), nil
	}
	var d ApplicationDocument
	var ct string
	var data []byte
	err = s.db.QueryRow(ctx, `SELECT file_name, content_type, data FROM application_documents WHERE application_id = $1 AND kind = $2`,
		id, string(req.Kind)).Scan(&d.FileName, &ct, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return GetStaffApplicationDocument404JSONResponse(notFound("document")), nil
	}
	if err != nil {
		return nil, err
	}
	d.ContentType = ApplicationDocumentContentType(ct)
	d.DataBase64 = base64.StdEncoding.EncodeToString(data)
	return GetStaffApplicationDocument200JSONResponse(d), nil
}

func (s *server) SendBackApplication(ctx context.Context, req SendBackApplicationRequestObject) (SendBackApplicationResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return SendBackApplication404JSONResponse(noApplication), nil
	}
	if req.Body == nil {
		return SendBackApplication400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	id := req.ApplicationId.String()
	reason := strings.TrimSpace(req.Body.Reason)
	if _, err := s.db.Exec(ctx, `SELECT application_send_back($1, $2, $3)`, callerOf(ctx), id, reason); err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			return SendBackApplication422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	a, _, err := s.staffApplication(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.email != nil {
		if _, err := s.email.Send(ctx, email.Message{To: a.ContactEmail, Subject: "Argon: your society's application needs a change",
			Text: "Argon has looked at the application for " + a.SocietyName + " and sent it back to you:\n\n" + reason +
				"\n\nSign in to your application with your email and phone, make the change and submit it again."}); err != nil {
			s.log.WarnContext(ctx, "the sent-back email was not sent", "application", id, "err", err)
		}
	}
	return SendBackApplication200JSONResponse(a), nil
}

func (s *server) ApproveApplication(ctx context.Context, req ApproveApplicationRequestObject) (ApproveApplicationResponseObject, error) {
	staff, super, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return ApproveApplication404JSONResponse(noApplication), nil
	}
	if !super {
		return ApproveApplication403JSONResponse(Problem{Code: "not_permitted", Message: "a new society is founded by a super admin (2026-12-02)"}), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return ApproveApplication400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	if !societyCodeShape.MatchString(b.Code) {
		return ApproveApplication400JSONResponse{Code: "bad_request", Message: "a society's code is 2 to 20 capital letters and digits"}, nil
	}
	guard, err := strconv.ParseInt(b.GuardThresholdKobo, 10, 64)
	if err != nil || !wholeNumber.MatchString(b.GuardThresholdKobo) {
		return ApproveApplication400JSONResponse{Code: "bad_request", Message: "guardThresholdKobo is a whole number of kobo"}, nil
	}
	if why := gateClosed(s.gateFile, time.Now()); why != "" {
		s.log.WarnContext(ctx, "an approval refused at the backup gate", "why", why)
		return ApproveApplication503JSONResponse(Problem{Code: "backup_gate_closed", Message: "No society can be founded now: " + why + ". Nothing was done."}), nil
	}
	id := req.ApplicationId.String()
	// Every sender the list needs, before anything is done.
	var needEmail, needSMS bool
	if err := s.db.QueryRow(ctx, `SELECT coalesce(bool_or(email IS NOT NULL), false), coalesce(bool_or(email IS NULL), false)
		FROM application_people WHERE application_id = $1`, id).Scan(&needEmail, &needSMS); err != nil {
		return nil, err
	}
	if s.auth == nil || (needEmail && s.email == nil) {
		return ApproveApplication503JSONResponse(Problem{Code: "email_unavailable", Message: "This server cannot send email yet, and the list gives email addresses. Nothing was done."}), nil
	}
	if needSMS && s.sms == nil {
		return ApproveApplication503JSONResponse(Problem{Code: "sms_unavailable", Message: "This server cannot send SMS yet, and some people have no email. Nothing was done."}), nil
	}
	reason := strings.TrimSpace(b.Reason)
	var society, onboarding, societyName string
	var sends []loginSend
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT application_approve($1, $2, $3, $4, $5, $6, $7)::text`,
			callerOf(ctx), b.PinProofId.String(), id, b.Code, b.RequestDays, guard, reason).Scan(&onboarding); err != nil {
			return err
		}
		if err := x.QueryRow(ctx, `SELECT o.society_id::text, s.registered_name FROM staff_onboardings o JOIN societies s ON s.id = o.society_id WHERE o.id = $1`,
			onboarding).Scan(&society, &societyName); err != nil {
			return err
		}
		rows, err := x.Query(ctx, `SELECT id::text FROM members WHERE onboarded_by = $1 ORDER BY onboarded_line`, onboarding)
		if err != nil {
			return err
		}
		var members []string
		for rows.Next() {
			var m string
			if err := rows.Scan(&m); err != nil {
				rows.Close()
				return err
			}
			members = append(members, m)
		}
		rows.Close()
		for _, m := range members {
			text, digest := s.auth.NewEnrolmentCode()
			ls := loginSend{member: m, code: text}
			if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, callerOf(ctx), m, digest, reason).Scan(&ls.codeID); err != nil {
				return err
			}
			if err := x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to FROM members m JOIN enrolment_codes c ON c.id = $2 WHERE m.id = $1`,
				m, ls.codeID).Scan(&ls.argonID, &ls.name, &ls.delivery, &ls.to); err != nil {
				return err
			}
			sends = append(sends, ls)
		}
		return nil
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return ApproveApplication403JSONResponse(stepUpProblem("society_founding")), nil
		case code == "staff_founds_super_admin":
			return ApproveApplication403JSONResponse(Problem{Code: "not_permitted", Message: msg}), nil
		case ok:
			return ApproveApplication422JSONResponse{Code: code, Message: msg}, nil
		}
		if uniqueViolation(err) {
			return ApproveApplication409JSONResponse{Code: "code_taken", Message: "a society already has the code " + b.Code}, nil
		}
		return nil, err
	}
	go func(ctx context.Context) {
		ok := make([]bool, len(sends))
		for i := range sends {
			ok[i] = s.sendLogin(ctx, societyName, sends[i])
			sends[i].code = ""
		}
		s.tellOfficers(ctx, onboarding, society, societyName, sends, ok)
	}(context.WithoutCancel(ctx))
	return ApproveApplication201JSONResponse{SocietyId: uuidOf(society), OnboardingId: uuidOf(onboarding)}, nil
}
