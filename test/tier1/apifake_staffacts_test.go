//go:build tier1

// THE MUTATION VEHICLE FOR THE STAFF'S ACTS (stage 5, piece C2; 0051) — test
// code, NOT the handlers. The reference for TestApiStaffActs*, broken one
// named way per run (ARGON_TEST_API_FAKE=<break>):
//
//	gate_ignored          founding without reading the backup gate
//	gate_any_store        backups kept on the instance pass the gate
//	gate_old_drill_ok     a drill of any age passes the gate
//	gate_old_file_ok      a gate record of any age passes
//	found_by_any_staff    the API lets any staff found (the database's refusal shown as a 422)
//	appoint_refusals_500  an appointment's refusals not told
//	code_in_response      the founding officer's code in the response
//	code_to_wrong_phone   the code sent somewhere but the officer's phone
//	code_not_the_issued   the text carries a code other than the one issued
//	sms_unrecorded        what came of the send not recorded
//	refusal_said_sent     a provider's refusal answered as sent
//	setting_refusals_500  a setting's refusals not told
//	staff_acts_open       what staff did, to anyone
package tier1

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
)

// fakeGateOpen: the gate's rule, written again (gate.go is under test).
func (f *fakeAPI) fakeGateOpen() bool {
	if f.brk == "gate_ignored" {
		return true
	}
	b, err := os.ReadFile(testGateFile)
	if err != nil {
		return false
	}
	v := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, x, ok := strings.Cut(l, "="); ok {
			v[k] = x
		}
	}
	now := time.Now()
	written, err1 := strconv.ParseInt(v["written_at"], 10, 64)
	drill, err2 := strconv.ParseInt(v["drill_at"], 10, 64)
	fileOk := err1 == nil && now.Sub(time.Unix(written, 0)) <= 26*time.Hour
	storeOk := strings.HasPrefix(v["store"], "s3://")
	drillOk := v["drill"] != "" && err2 == nil && now.Sub(time.Unix(drill, 0)) <= 8*24*time.Hour
	if f.brk == "gate_old_file_ok" {
		fileOk = true
	}
	if f.brk == "gate_any_store" {
		storeOk = true
	}
	if f.brk == "gate_old_drill_ok" {
		drillOk = v["drill"] != ""
	}
	return fileOk && storeOk && drillOk
}

func fakeRefusal(err error) (string, string, bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName != "" {
		return pe.ConstraintName, pe.Message, true
	}
	return "", "", false
}

func (f *fakeAPI) FoundSociety(ctx context.Context, req api.FoundSocietyRequestObject) (api.FoundSocietyResponseObject, error) {
	staff, super := f.staffOf(ctx)
	if !staff {
		return api.FoundSociety404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	if !super && f.brk != "found_by_any_staff" {
		return api.FoundSociety403JSONResponse{Code: "not_permitted", Message: "super admins found"}, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.FoundSociety400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	guard, err := strconv.ParseInt(b.GuardThresholdKobo, 10, 64)
	if err != nil {
		return api.FoundSociety400JSONResponse{Code: "bad_request", Message: "kobo"}, nil
	}
	if !f.fakeGateOpen() {
		return api.FoundSociety503JSONResponse{Code: "backup_gate_closed", Message: "the gate is closed"}, nil
	}
	var id string
	err = f.db.QueryRow(ctx, `SELECT staff_found_society($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)::text`,
		ctx.Value(ctxUser{}).(string), b.PinProofId.String(), b.Code, b.RegisteredName, b.RegistrationNumber, b.StateDirectorate,
		b.WithdrawalQuorum, b.WriteOffQuorum, b.SignatureCount, b.RequestDays, guard, b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), b.Reason).Scan(&id)
	if err != nil {
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.FoundSociety403JSONResponse{Code: "step_up_required", Message: "society_founding"}, nil
		case code == "staff_founds_super_admin" && f.brk != "found_by_any_staff":
			return api.FoundSociety403JSONResponse{Code: "not_permitted", Message: msg}, nil
		case ok:
			return api.FoundSociety422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return api.FoundSociety201JSONResponse{SocietyId: uuidOf(id), Code: b.Code}, nil
}

func (f *fakeAPI) AppointFoundingOfficer(ctx context.Context, req api.AppointFoundingOfficerRequestObject) (api.AppointFoundingOfficerResponseObject, error) {
	none := api.AppointFoundingOfficer404JSONResponse{Code: "not_found", Message: "no such society"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.AppointFoundingOfficer400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	var m string
	err := f.db.QueryRow(ctx, `SELECT staff_appoint_founding_officer($1, $2, $3, $4, $5, $6, $7, $8::officer_post, $9, $10, $11, $12)::text`,
		ctx.Value(ctxUser{}).(string), b.PinProofId.String(), req.SocietyId.String(), b.FullName, b.Phone, b.MemberNumber,
		b.JoinedOn.Time.Format("2006-01-02"), string(b.Post), b.Signatory, b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), b.Reason).Scan(&m)
	if err != nil {
		if f.brk == "appoint_refusals_500" {
			return nil, err
		}
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.AppointFoundingOfficer403JSONResponse{Code: "step_up_required", Message: "founding_officer"}, nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.AppointFoundingOfficer422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return api.AppointFoundingOfficer201JSONResponse{MemberId: uuidOf(m)}, nil
}

func (f *fakeAPI) IssueFoundingCode(ctx context.Context, req api.IssueFoundingCodeRequestObject) (api.IssueFoundingCodeResponseObject, error) {
	none := api.IssueFoundingCode404JSONResponse{Code: "not_found", Message: "no such member"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.IssueFoundingCode400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	key := []byte("test-code-key-not-a-secret")
	text, digest := auth.DrawEnrolmentCode(key)
	var id, to string
	var expires time.Time
	err := pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT staff_issue_founding_code($1, $2, $3, $4, $5)::text`,
			ctx.Value(ctxUser{}).(string), b.PinProofId.String(), req.MemberId.String(), digest, b.Reason).Scan(&id); err != nil {
			return err
		}
		return x.QueryRow(ctx, `SELECT sent_to, expires_at FROM enrolment_codes WHERE id = $1`, id).Scan(&to, &expires)
	})
	if err != nil {
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.IssueFoundingCode403JSONResponse{Code: "step_up_required", Message: "founding_officer"}, nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.IssueFoundingCode422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	sendTo, sendText := to, text
	if f.brk == "code_to_wrong_phone" {
		sendTo = "+2348000000000"
	}
	if f.brk == "code_not_the_issued" {
		sendText, _ = auth.DrawEnrolmentCode(key)
	}
	outcome, msgID, prov := "unknown", "", ""
	sent, err := testNoticeSMS.Send(ctx, sendTo, fmt.Sprintf("Argon: your one-time code is %s.", sendText))
	if sent.Outcome != "" {
		outcome, msgID, prov = string(sent.Outcome), sent.MessageID, sent.ProviderCode
	}
	_ = err
	if f.brk != "sms_unrecorded" {
		f.db.Exec(ctx, `INSERT INTO enrolment_sms_sends (code_id, sent_to, outcome, provider_message_id, provider_code) VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''))`,
			id, to, outcome, msgID, prov)
	}
	if outcome != "accepted" && f.brk != "refusal_said_sent" {
		return api.IssueFoundingCode502JSONResponse{Code: "code_not_sent", Message: outcome}, nil
	}
	shown := "•••• " + to[len(to)-4:]
	if f.brk == "code_in_response" {
		shown = text
	}
	return api.IssueFoundingCode201JSONResponse{CodeId: uuidOf(id), ExpiresAt: expires, SentTo: shown}, nil
}

func (f *fakeAPI) SetSocietySetting(ctx context.Context, req api.SetSocietySettingRequestObject) (api.SetSocietySettingResponseObject, error) {
	none := api.SetSocietySetting404JSONResponse{Code: "not_found", Message: "no such society"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.SetSocietySetting400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	value, err := strconv.ParseInt(b.Value, 10, 64)
	if err != nil {
		return api.SetSocietySetting400JSONResponse{Code: "bad_request", Message: "a number"}, nil
	}
	society, me := req.SocietyId.String(), ctx.Value(ctxUser{}).(string)
	var act api.StaffAct
	err = pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		if _, err := x.Exec(ctx, `SELECT staff_set_society_setting($1, $2, $3, $4, $5, $6, $7, $8)`,
			me, b.PinProofId.String(), society, string(b.Setting), value, b.ResolutionRef, b.ResolutionDate.Time.Format("2006-01-02"), b.Reason); err != nil {
			return err
		}
		var id, user, kind string
		err := x.QueryRow(ctx, `SELECT act_id::text, staff_user::text, full_name, act, subject, reason, at FROM society_staff_acts
			WHERE society_id = $1 AND staff_user = $2 AND act = 'setting' ORDER BY at DESC LIMIT 1`, society, me).
			Scan(&id, &user, &act.StaffName, &kind, &act.Subject, &act.Reason, &act.At)
		act.ActId, act.StaffUserId, act.Act = uuidOf(id), uuidOf(user), api.StaffActAct(kind)
		return err
	})
	if err != nil {
		if f.brk == "setting_refusals_500" {
			return nil, err
		}
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.SetSocietySetting403JSONResponse{Code: "step_up_required", Message: "society_setting"}, nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.SetSocietySetting422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return api.SetSocietySetting200JSONResponse(act), nil
}

func (f *fakeAPI) ListStaffActs(ctx context.Context, req api.ListStaffActsRequestObject) (api.ListStaffActsResponseObject, error) {
	society := req.SocietyId.String()
	if officer, _ := f.officerKind(ctx, ctx.Value(ctxUser{}).(string), society); !officer && f.brk != "staff_acts_open" {
		return api.ListStaffActs404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, `SELECT act_id::text, staff_user::text, full_name, act, subject, reason, at FROM society_staff_acts WHERE society_id = $1 ORDER BY at DESC`, society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.StaffActList{Items: []api.StaffAct{}}
	for rows.Next() {
		var x api.StaffAct
		var id, user, kind string
		if err := rows.Scan(&id, &user, &x.StaffName, &kind, &x.Subject, &x.Reason, &x.At); err != nil {
			return nil, err
		}
		x.ActId, x.StaffUserId, x.Act = uuidOf(id), uuidOf(user), api.StaffActAct(kind)
		out.Items = append(out.Items, x)
	}
	return api.ListStaffActs200JSONResponse(out), rows.Err()
}

func (f *fakeAPI) SetSocietyPlan(ctx context.Context, req api.SetSocietyPlanRequestObject) (api.SetSocietyPlanResponseObject, error) {
	none := api.SetSocietyPlan404JSONResponse{Code: "not_found", Message: "no such society"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.SetSocietyPlan400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	society, me := req.SocietyId.String(), ctx.Value(ctxUser{}).(string)
	var act api.StaffAct
	err := pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		if _, err := x.Exec(ctx, `SELECT staff_set_society_plan($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), nullif($7, ''), $8)`,
			me, b.PinProofId.String(), society, string(b.Plan), str(b.BankName), str(b.AccountNumber), str(b.AccountName), b.Reason); err != nil {
			return err
		}
		var id, user, kind string
		err := x.QueryRow(ctx, `SELECT act_id::text, staff_user::text, full_name, act, subject, reason, at FROM society_staff_acts
			WHERE society_id = $1 AND staff_user = $2 AND act = 'setting' ORDER BY at DESC LIMIT 1`, society, me).
			Scan(&id, &user, &act.StaffName, &kind, &act.Subject, &act.Reason, &act.At)
		act.ActId, act.StaffUserId, act.Act = uuidOf(id), uuidOf(user), api.StaffActAct(kind)
		return err
	})
	if err != nil {
		if f.brk == "plan_refusals_500" {
			return nil, err
		}
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "act_needs_pin_proof":
			return api.SetSocietyPlan403JSONResponse{Code: "step_up_required", Message: "society_setting"}, nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.SetSocietyPlan422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return api.SetSocietyPlan200JSONResponse(act), nil
}
