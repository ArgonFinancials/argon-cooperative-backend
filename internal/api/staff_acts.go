package api

// THE OPERATOR'S ACTS, BY STAFF IN THE APP (stage 5, piece C2; 0051; the
// reviewer's decisions of 2026-11-28 and 2026-12-02, LEDGER_CONTRACT §12).
//
// Founding a society: super admins, behind the backup gate (gate.go). The
// founding officers and the governance settings: staff who may read the
// society. Each on the staff member's own PIN for that act, each the
// operator's own function in the database (staff_* in 0051), recorded in
// staff_acts, which the society's officers read. A founding officer's code is
// drawn here, goes by SMS straight to the officer's recorded phone, and is
// never in a response: whoever sees a signatory's code can sign in as them.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/argon/backend/internal/auth"
)

var (
	societyCodeShape = regexp.MustCompile(`^[A-Z0-9]{2,20}$`)
	officerPhone     = regexp.MustCompile(`^\+234[0-9]{10}$`)
	wholeNumber      = regexp.MustCompile(`^[0-9]{1,18}$`)
	notActable       = Problem{Code: "not_found", Message: "no such society, or not one you may act on"}
)

// dbRefusal: a rule the database keeps (auth_refuse, or a CHECK), its name
// and its words, to show as written; ok false for anything else.
func dbRefusal(err error) (code, msg string, ok bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName != "" {
		return pe.ConstraintName, pe.Message, true
	}
	return "", "", false
}

func uniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ---- founding ----------------------------------------------------------------------

func (s *server) FoundSociety(ctx context.Context, req FoundSocietyRequestObject) (FoundSocietyResponseObject, error) {
	staff, super, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return FoundSociety404JSONResponse(notStaff), nil
	}
	if !super {
		return FoundSociety403JSONResponse(Problem{Code: "not_permitted", Message: "a new society is founded by a super admin (2026-12-02)"}), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return FoundSociety400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	if !societyCodeShape.MatchString(b.Code) {
		return FoundSociety400JSONResponse{Code: "bad_request", Message: "a society's code is 2 to 20 capital letters and digits"}, nil
	}
	guard, err := strconv.ParseInt(b.GuardThresholdKobo, 10, 64)
	if err != nil || !wholeNumber.MatchString(b.GuardThresholdKobo) {
		return FoundSociety400JSONResponse{Code: "bad_request", Message: "guardThresholdKobo is a whole number of kobo"}, nil
	}
	// The gate first: a refusal touches nothing, the PIN proof included.
	if why := gateClosed(s.gateFile, time.Now()); why != "" {
		s.log.WarnContext(ctx, "founding refused at the backup gate", "why", why)
		return FoundSociety503JSONResponse(Problem{Code: "backup_gate_closed", Message: "No society can be founded now: " + why + ". Nothing was done."}), nil
	}
	var id string
	err = s.db.QueryRow(ctx, `SELECT staff_found_society($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)::text`,
		callerOf(ctx), b.PinProofId.String(), b.Code, b.RegisteredName, b.RegistrationNumber, b.StateDirectorate,
		b.WithdrawalQuorum, b.WriteOffQuorum, b.SignatureCount, b.RequestDays, guard,
		b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), strings.TrimSpace(b.Reason)).Scan(&id)
	if err != nil {
		if uniqueViolation(err) {
			return FoundSociety409JSONResponse{Code: "code_taken", Message: "a society already has the code " + b.Code}, nil
		}
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return FoundSociety403JSONResponse(stepUpProblem("society_founding")), nil
		case code == "staff_founds_super_admin":
			return FoundSociety403JSONResponse(Problem{Code: "not_permitted", Message: msg}), nil
		case ok:
			return FoundSociety422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	out := FoundSociety201JSONResponse{SocietyId: uuidOf(id), Code: b.Code}
	var prefix string
	if err := s.db.QueryRow(ctx, `SELECT id_prefix FROM societies WHERE id = $1`, id).Scan(&prefix); err != nil {
		return nil, err
	}
	out.IdPrefix = &prefix
	return out, nil
}

// ---- the founding officers -----------------------------------------------------------

func (s *server) AppointFoundingOfficer(ctx context.Context, req AppointFoundingOfficerRequestObject) (AppointFoundingOfficerResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society := req.SocietyId.String()
	if !staff {
		return AppointFoundingOfficer404JSONResponse(notActable), nil
	}
	if !s.societyExists(ctx, society) {
		return AppointFoundingOfficer404JSONResponse(notActable), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return AppointFoundingOfficer400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	if !officerPhone.MatchString(b.Phone) {
		return AppointFoundingOfficer400JSONResponse{Code: "bad_request", Message: "the officer's phone is +234 and ten digits: their code goes to it by SMS"}, nil
	}
	var m string
	err = s.db.QueryRow(ctx, `SELECT staff_appoint_founding_officer($1, $2, $3, $4, $5, $6, $7, $8::officer_post, $9, $10, $11, $12)::text`,
		callerOf(ctx), b.PinProofId.String(), society, b.FullName, b.Phone, b.MemberNumber, b.JoinedOn.Time.Format("2006-01-02"),
		string(b.Post), b.Signatory, b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), strings.TrimSpace(b.Reason)).Scan(&m)
	if err != nil {
		if uniqueViolation(err) {
			return AppointFoundingOfficer409JSONResponse{Code: "number_taken", Message: "the society already has a member numbered " + b.MemberNumber}, nil
		}
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return AppointFoundingOfficer403JSONResponse(stepUpProblem("founding_officer")), nil
		case code == "staff_acts_assigned":
			return AppointFoundingOfficer404JSONResponse(notActable), nil
		case ok:
			return AppointFoundingOfficer422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	out := AppointFoundingOfficer201JSONResponse{MemberId: uuidOf(m)}
	var argonID string
	if err := s.db.QueryRow(ctx, `SELECT argon_id FROM members WHERE id = $1`, m).Scan(&argonID); err != nil {
		return nil, err
	}
	out.ArgonId = &argonID
	return out, nil
}

// foundingCodeText: the SMS. The code, what it is for, and that nobody asks for it.
func foundingCodeText(society, code string) string {
	return fmt.Sprintf("Argon: your one-time code to set up your officer's account for %s is %s. It works once, for 72 hours. Nobody from Argon or your society will ever ask you for it.", society, code)
}

func (s *server) IssueFoundingCode(ctx context.Context, req IssueFoundingCodeRequestObject) (IssueFoundingCodeResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society, member := req.SocietyId.String(), req.MemberId.String()
	none := IssueFoundingCode404JSONResponse(Problem{Code: "not_found", Message: "no such member of that society, or not one you may act on"})
	if !staff {
		return none, nil
	}
	var societyName string
	if err := s.db.QueryRow(ctx, `SELECT s.registered_name FROM members m JOIN societies s ON s.id = m.society_id WHERE m.id = $1 AND m.society_id = $2`,
		member, society).Scan(&societyName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return IssueFoundingCode400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	// No sender: nothing issued, the PIN proof unspent.
	if s.sms == nil || s.auth == nil {
		return IssueFoundingCode503JSONResponse(Problem{Code: "sms_unavailable",
			Message: "This server cannot send codes by SMS yet. Nothing was issued; the operator can issue this officer's code on a slip (47-founding-officer.sh)."}), nil
	}
	text, digest := s.auth.NewEnrolmentCode()
	var id, sentTo string
	var expires time.Time
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT staff_issue_founding_code($1, $2, $3, $4, $5)::text`,
			callerOf(ctx), b.PinProofId.String(), member, digest, strings.TrimSpace(b.Reason)).Scan(&id); err != nil {
			return err
		}
		return x.QueryRow(ctx, `SELECT sent_to, expires_at FROM enrolment_codes WHERE id = $1`, id).Scan(&sentTo, &expires)
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return IssueFoundingCode403JSONResponse(stepUpProblem("founding_officer")), nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return IssueFoundingCode422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	// Issued: sent to the phone the database recorded (the officer's own),
	// whatever the caller does next, and what came of it recorded, once.
	ctx = context.WithoutCancel(ctx)
	outcome, msgID, provCode := string(auth.SendUnknown), "", ""
	sent, err := s.sms.Send(ctx, sentTo, foundingCodeText(societyName, text))
	switch {
	case errors.Is(err, auth.ErrSMSUnavailable):
		outcome = "no_sender"
	case sent.Outcome != "":
		outcome, msgID, provCode = string(sent.Outcome), sent.MessageID, sent.ProviderCode
	}
	if outcome != string(auth.SendAccepted) {
		msgID = ""
	}
	if outcome != string(auth.SendRefused) {
		provCode = ""
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO enrolment_sms_sends (code_id, sent_to, outcome, provider_message_id, provider_code) VALUES ($1, $2, $3, $4, $5)`,
		id, sentTo, outcome, nilIfEmpty(msgID), nilIfEmpty(provCode)); err != nil {
		s.log.ErrorContext(ctx, "what came of a founding officer's code could not be recorded", "code_id", id, "outcome", outcome, "err", err)
	}
	if outcome != string(auth.SendAccepted) {
		s.log.WarnContext(ctx, "a founding officer's code was NOT sent", "code_id", id, "outcome", outcome)
		return IssueFoundingCode502JSONResponse{Code: "code_not_sent",
			Message: fmt.Sprintf("The SMS provider did not accept the code (%s). It is live but nobody has it: send it again (a new code voids it), or the operator issues a slip.", outcome)}, nil
	}
	return IssueFoundingCode201JSONResponse{CodeId: uuidOf(id), ExpiresAt: expires, SentTo: "•••• " + last4Of(sentTo)}, nil
}

// ---- governance settings ----------------------------------------------------------------

func (s *server) SetSocietySetting(ctx context.Context, req SetSocietySettingRequestObject) (SetSocietySettingResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society := req.SocietyId.String()
	if !staff {
		return SetSocietySetting404JSONResponse(notActable), nil
	}
	if !s.societyExists(ctx, society) {
		return SetSocietySetting404JSONResponse(notActable), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return SetSocietySetting400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	switch b.Setting {
	case SetSocietySettingSettingWithdrawalQuorum, SetSocietySettingSettingWriteOffQuorum, SetSocietySettingSettingSignatureCount, SetSocietySettingSettingAccountFloor, SetSocietySettingSettingGuardThreshold:
	default:
		return SetSocietySetting400JSONResponse{Code: "bad_request", Message: "no such setting"}, nil
	}
	value, err := strconv.ParseInt(b.Value, 10, 64)
	if err != nil || !wholeNumber.MatchString(b.Value) {
		return SetSocietySetting400JSONResponse{Code: "bad_request", Message: "value is a whole number"}, nil
	}
	var act StaffAct
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if _, err := x.Exec(ctx, `SELECT staff_set_society_setting($1, $2, $3, $4, $5, $6, $7, $8)`,
			callerOf(ctx), b.PinProofId.String(), society, string(b.Setting), value, b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), strings.TrimSpace(b.Reason)); err != nil {
			return err
		}
		acts, err := s.staffActs(ctx, x, `society_id = $1 AND staff_user = $2 AND act = 'setting' ORDER BY at DESC, act_id LIMIT 1`, society, callerOf(ctx))
		if err == nil && len(acts) == 1 {
			act = acts[0]
		} else if err == nil {
			err = errors.New("staff acts: the setting's act was not recorded")
		}
		return err
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return SetSocietySetting403JSONResponse(stepUpProblem("society_setting")), nil
		case code == "staff_acts_assigned":
			return SetSocietySetting404JSONResponse(notActable), nil
		case ok:
			return SetSocietySetting422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return SetSocietySetting200JSONResponse(act), nil
}

// ---- what officers see ----------------------------------------------------------------------

func (s *server) staffActs(ctx context.Context, q querier, where string, args ...any) ([]StaffAct, error) {
	rows, err := q.Query(ctx, `SELECT act_id::text, staff_user::text, full_name, act, subject, reason, at FROM society_staff_acts WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StaffAct{}
	for rows.Next() {
		var x StaffAct
		var id, user, act string
		if err := rows.Scan(&id, &user, &x.StaffName, &act, &x.Subject, &x.Reason, &x.At); err != nil {
			return nil, err
		}
		x.ActId, x.StaffUserId, x.Act = uuidOf(id), uuidOf(user), StaffActAct(act)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *server) ListStaffActs(ctx context.Context, req ListStaffActsRequestObject) (ListStaffActsResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return ListStaffActs404JSONResponse(notFound("society")), nil
	}
	items, err := s.staffActs(ctx, s.db, `society_id = $1 ORDER BY at DESC, act_id`, society)
	if err != nil {
		return nil, err
	}
	return ListStaffActs200JSONResponse(StaffActList{Items: items}), nil
}
