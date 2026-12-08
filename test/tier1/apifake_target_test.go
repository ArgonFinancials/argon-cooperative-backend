//go:build tier1

// The REFERENCE for the monthly target over HTTP (0064): test code, not the
// service. Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	target_not_signatory_500  an officer who does not sign is answered 500, not 403 not_a_signatory
//	target_refusal_500        a reason too short is answered 500, not 422 by name
//	month_any_reader          a member with no post reads who is short
//	month_met_ignores_target  met is "paid anything" even when there is a target
//	reminders_any_reader      a member with no post reaches the reminders
//	reminders_paid_too        members who met the target are reminded too
//	reminders_twice           a member reminded today is reminded again
//	member_target_anyones     a member reads another's paid against the target
//	(notif_no_reminder, in the notifications reference)
package tier1

import (
	"context"
	"errors"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (f *fakeAPI) refOfficer(ctx context.Context, society string) bool {
	var ok bool
	f.db.QueryRow(ctx, `SELECT person_holds_post($1, $2)`, ctx.Value(ctxUser{}).(string), society).Scan(&ok)
	return ok
}

func (f *fakeAPI) SetMonthlyTarget(ctx context.Context, req api.SetMonthlyTargetRequestObject) (api.SetMonthlyTargetResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refOfficer(ctx, society) {
		return api.SetMonthlyTarget404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	kobo, err := strconv.ParseInt(string(req.Body.TargetKobo), 10, 64)
	if err != nil {
		return api.SetMonthlyTarget400JSONResponse{Code: "bad_request", Message: "targetKobo"}, nil
	}
	err = f.onAct(ctx, "monthly_target", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO monthly_target_changes (act_id, society_id, new_kobo, reason) VALUES ($1, $2, $3, $4)`, act, society, kobo, req.Body.Reason)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; {
		case c == "monthly_target_by_signatory" && f.brk != "target_not_signatory_500":
			return api.SetMonthlyTarget403JSONResponse{Code: "not_a_signatory", Message: pe.Message}, nil
		case (c == "monthly_target_positive" || c == "monthly_target_reason") && f.brk != "target_refusal_500":
			return api.SetMonthlyTarget422JSONResponse{Code: c, Message: pe.Message}, nil
		case c != "" && c != "monthly_target_by_signatory" && c != "monthly_target_positive" && c != "monthly_target_reason":
			return api.SetMonthlyTarget403JSONResponse(stepUpNeeded("monthly_target")), nil
		}
		return nil, err
	}
	out, err := f.refRules(ctx, society)
	if err != nil {
		return nil, err
	}
	return api.SetMonthlyTarget200JSONResponse(out), nil
}

func (f *fakeAPI) refLagosMonth(ctx context.Context) time.Time {
	var m time.Time
	f.db.QueryRow(ctx, `SELECT date_trunc('month', (auth_now() AT TIME ZONE 'Africa/Lagos')::date)::date`).Scan(&m)
	return m
}

type monthRow = struct {
	FullName      string             `json:"fullName"`
	MemberId      openapi_types.UUID `json:"memberId"`
	MemberNumber  string             `json:"memberNumber"`
	Met           bool               `json:"met"`
	PaidKobo      string             `json:"paidKobo"`
	RemindedToday bool               `json:"remindedToday"`
}

func (f *fakeAPI) GetContributionMonth(ctx context.Context, req api.GetContributionMonthRequestObject) (api.GetContributionMonthResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refOfficer(ctx, society) && f.brk != "month_any_reader" {
		return api.GetContributionMonth404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	month := f.refLagosMonth(ctx)
	if req.Params.Month != nil {
		m, err := time.Parse("2006-01", *req.Params.Month)
		if err != nil {
			return api.GetContributionMonth400JSONResponse{Code: "bad_request", Message: "month"}, nil
		}
		month = m
	}
	out := api.ContributionMonth{SocietyId: req.SocietyId, Month: month.Format("2006-01"), Members: []monthRow{}}
	var target *int64
	if err := f.db.QueryRow(ctx, `SELECT monthly_target_kobo FROM societies WHERE id = $1`, society).Scan(&target); err != nil {
		return nil, err
	}
	if target != nil {
		v := api.Magnitude(strconv.FormatInt(*target, 10))
		out.TargetKobo = &v
	}
	rows, err := f.db.Query(ctx, `
		SELECT m.id, m.full_name, m.member_number, member_month_paid(m.id, $2::date),
		       EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id
		                 AND r.on_day = (auth_now() AT TIME ZONE 'Africa/Lagos')::date)
		  FROM members m WHERE m.society_id = $1 AND m.status = 'active' ORDER BY m.full_name, m.member_number`,
		society, month.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var short, met []monthRow
	for rows.Next() {
		var r monthRow
		var paid int64
		if err := rows.Scan(&r.MemberId, &r.FullName, &r.MemberNumber, &paid, &r.RemindedToday); err != nil {
			return nil, err
		}
		r.PaidKobo = strconv.FormatInt(paid, 10)
		r.Met = paid > 0
		if target != nil && f.brk != "month_met_ignores_target" {
			r.Met = paid >= *target
		}
		if r.Met {
			met = append(met, r)
		} else {
			short = append(short, r)
		}
	}
	out.PaidCount, out.ShortCount = len(met), len(short)
	out.Members = append(append(out.Members, short...), met...)
	return api.GetContributionMonth200JSONResponse(out), rows.Err()
}

func (f *fakeAPI) SendContributionReminders(ctx context.Context, req api.SendContributionRemindersRequestObject) (api.SendContributionRemindersResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refOfficer(ctx, society) && f.brk != "reminders_any_reader" {
		return api.SendContributionReminders404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	var target *int64
	if err := f.db.QueryRow(ctx, `SELECT monthly_target_kobo FROM societies WHERE id = $1`, society).Scan(&target); err != nil {
		return nil, err
	}
	if target == nil {
		return api.SendContributionReminders422JSONResponse{Code: "contribution_reminder_needs_target", Message: "no monthly target"}, nil
	}
	month := f.refLagosMonth(ctx)
	out := api.RemindersSent{Month: month.Format("2006-01")}
	shortOnly := `AND member_month_paid(m.id, $2::date) < $3`
	if f.brk == "reminders_paid_too" {
		shortOnly = `AND $3::bigint IS NOT NULL`
	}
	notToday := `AND NOT EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = (auth_now() AT TIME ZONE 'Africa/Lagos')::date)`
	if f.brk == "reminders_twice" {
		notToday = ``
	}
	err := f.onAct(ctx, "contribution_reminder", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		if err := x.QueryRow(ctx, `SELECT count(*) FROM members m WHERE m.society_id = $1 AND m.status = 'active'
			   AND member_month_paid(m.id, $2::date) < $3
			   AND EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = (auth_now() AT TIME ZONE 'Africa/Lagos')::date)`,
			society, month.Format("2006-01-02"), *target).Scan(&out.AlreadyRemindedToday); err != nil {
			return err
		}
		tag, err := x.Exec(ctx, `INSERT INTO contribution_reminders (act_id, society_id, member_id, month, on_day, target_kobo, shortfall_kobo)
			SELECT $4, m.society_id, m.id, $2::date, $2::date, $3, $3 FROM members m
			 WHERE m.society_id = $1 AND m.status = 'active' `+shortOnly+` `+notToday,
			society, month.Format("2006-01-02"), *target, act)
		out.Reminded = int(tag.RowsAffected())
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.ConstraintName == "contribution_reminder_needs_target" {
			return api.SendContributionReminders422JSONResponse{Code: pe.ConstraintName, Message: pe.Message}, nil
		}
		return nil, err
	}
	return api.SendContributionReminders201JSONResponse(out), nil
}

func (f *fakeAPI) GetMemberTarget(ctx context.Context, req api.GetMemberTargetRequestObject) (api.GetMemberTargetResponseObject, error) {
	member := req.MemberId.String()
	var mine bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, ctx.Value(ctxUser{}).(string)).Scan(&mine)
	if !mine && f.brk != "member_target_anyones" {
		return api.GetMemberTarget404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	month := f.refLagosMonth(ctx)
	var target *int64
	var paid int64
	if err := f.db.QueryRow(ctx, `SELECT s.monthly_target_kobo, member_month_paid(m.id, $2::date)
		  FROM members m JOIN societies s ON s.id = m.society_id WHERE m.id = $1`, member, month.Format("2006-01-02")).Scan(&target, &paid); err != nil {
		return nil, err
	}
	out := api.MemberTarget{MemberId: req.MemberId, Month: month.Format("2006-01"), PaidKobo: strconv.FormatInt(paid, 10)}
	if target != nil {
		v := api.Magnitude(strconv.FormatInt(*target, 10))
		out.TargetKobo = &v
	}
	return api.GetMemberTarget200JSONResponse(out), nil
}
