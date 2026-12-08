package api

import (
	"context"
	"strconv"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// The monthly contribution target (0064): a signatory changes it on their own
// PIN with a reason; officers see who is short this month and remind them in
// the app; a member sees their own paid against it.

func (s *server) SetMonthlyTarget(ctx context.Context, req SetMonthlyTargetRequestObject) (SetMonthlyTargetResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return SetMonthlyTarget404JSONResponse(notFound("society")), nil
	}
	b := req.Body
	if b == nil {
		return SetMonthlyTarget400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	kobo, err := strconv.ParseInt(string(b.TargetKobo), 10, 64)
	if err != nil {
		return SetMonthlyTarget400JSONResponse{Code: "bad_request", Message: "targetKobo is a whole number of kobo"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActMonthlyTarget), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO monthly_target_changes (act_id, society_id, new_kobo, reason) VALUES ($1, $2, $3, $4)`, act, society, kobo, b.Reason)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "monthly_target_act" || c == "monthly_target_same_transaction":
			return SetMonthlyTarget403JSONResponse(stepUpProblem(string(auth.ActMonthlyTarget))), nil
		case c == "monthly_target_by_signatory":
			return SetMonthlyTarget403JSONResponse(Problem{Code: "not_a_signatory", Message: dbMessage(err)}), nil
		case c == "monthly_target_positive" || c == "monthly_target_reason":
			return SetMonthlyTarget422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	out, err := s.societyRules(ctx, society)
	if err != nil {
		return nil, err
	}
	return SetMonthlyTarget200JSONResponse(out), nil
}

// lagosMonth: the first day of this month in Lagos, from the database's clock.
func (s *server) lagosMonth(ctx context.Context) (time.Time, error) {
	var m time.Time
	err := s.db.QueryRow(ctx, `SELECT date_trunc('month', lagos_today())::date`).Scan(&m)
	return m, err
}

func (s *server) GetContributionMonth(ctx context.Context, req GetContributionMonthRequestObject) (GetContributionMonthResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return GetContributionMonth404JSONResponse(notFound("society")), nil
	}
	month, err := s.lagosMonth(ctx)
	if err != nil {
		return nil, err
	}
	if req.Params.Month != nil {
		m, err := time.Parse("2006-01", *req.Params.Month)
		if err != nil {
			return GetContributionMonth400JSONResponse{Code: "bad_request", Message: "month is YYYY-MM"}, nil
		}
		month = m
	}
	out := ContributionMonth{SocietyId: req.SocietyId, Month: month.Format("2006-01")}
	var target *int64
	if err := s.db.QueryRow(ctx, `SELECT monthly_target_kobo FROM societies WHERE id = $1`, society).Scan(&target); err != nil {
		return nil, err
	}
	if target != nil {
		t := magnitudeOf(*target)
		out.TargetKobo = &t
	}
	rows, err := s.db.Query(ctx, `
		SELECT m.id, m.full_name, m.member_number, p.paid,
		       CASE WHEN $3::bigint IS NULL THEN p.paid > 0 ELSE p.paid >= $3 END,
		       EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = lagos_today())
		  FROM members m, LATERAL (SELECT member_month_paid(m.id, $2::date) AS paid) p
		 WHERE m.society_id = $1 AND m.status = 'active'
		 ORDER BY 5, m.full_name, m.member_number`, society, month.Format("2006-01-02"), target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row = struct {
		FullName      string             `json:"fullName"`
		MemberId      openapi_types.UUID `json:"memberId"`
		MemberNumber  string             `json:"memberNumber"`
		Met           bool               `json:"met"`
		PaidKobo      string             `json:"paidKobo"`
		RemindedToday bool               `json:"remindedToday"`
	}
	out.Members = []row{}
	for rows.Next() {
		var r row
		var paid int64
		if err := rows.Scan(&r.MemberId, &r.FullName, &r.MemberNumber, &paid, &r.Met, &r.RemindedToday); err != nil {
			return nil, err
		}
		r.PaidKobo = strconv.FormatInt(paid, 10)
		if r.Met {
			out.PaidCount++
		} else {
			out.ShortCount++
		}
		out.Members = append(out.Members, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return GetContributionMonth200JSONResponse(out), nil
}

func (s *server) SendContributionReminders(ctx context.Context, req SendContributionRemindersRequestObject) (SendContributionRemindersResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return SendContributionReminders404JSONResponse(notFound("society")), nil
	}
	if req.Body == nil {
		return SendContributionReminders400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	var target *int64
	if err := s.db.QueryRow(ctx, `SELECT monthly_target_kobo FROM societies WHERE id = $1`, society).Scan(&target); err != nil {
		return nil, err
	}
	if target == nil {
		return SendContributionReminders422JSONResponse{Code: "contribution_reminder_needs_target",
			Message: "the society has no monthly target: there is nothing to be short of"}, nil
	}
	month, err := s.lagosMonth(ctx)
	if err != nil {
		return nil, err
	}
	out := RemindersSent{Month: month.Format("2006-01")}
	err = s.onStepUp(ctx, string(auth.ActContributionReminder), req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		if err := x.QueryRow(ctx, `SELECT count(*) FROM members m
			 WHERE m.society_id = $1 AND m.status = 'active' AND member_month_paid(m.id, $2::date) < $3
			   AND EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = lagos_today())`,
			society, month.Format("2006-01-02"), *target).Scan(&out.AlreadyRemindedToday); err != nil {
			return err
		}
		tag, err := x.Exec(ctx, `INSERT INTO contribution_reminders (act_id, society_id, member_id, month, on_day, target_kobo, shortfall_kobo)
			SELECT $4, m.society_id, m.id, $2::date, lagos_today(), $3, $3 FROM members m
			 WHERE m.society_id = $1 AND m.status = 'active' AND member_month_paid(m.id, $2::date) < $3
			   AND NOT EXISTS (SELECT 1 FROM contribution_reminders r WHERE r.member_id = m.id AND r.on_day = lagos_today())`,
			society, month.Format("2006-01-02"), *target, act)
		out.Reminded = int(tag.RowsAffected())
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "contribution_reminder_act" || c == "contribution_reminder_same_transaction" || c == "contribution_reminder_by_officer":
			return SendContributionReminders403JSONResponse(stepUpProblem(string(auth.ActContributionReminder))), nil
		case c == "contribution_reminder_needs_target":
			return SendContributionReminders422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	return SendContributionReminders201JSONResponse(out), nil
}

func (s *server) GetMemberTarget(ctx context.Context, req GetMemberTargetRequestObject) (GetMemberTargetResponseObject, error) {
	member := req.MemberId.String()
	mine, err := s.ownsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !mine {
		return GetMemberTarget404JSONResponse(notFound("member")), nil
	}
	var month time.Time
	var target *int64
	var paid int64
	if err := s.db.QueryRow(ctx, `SELECT date_trunc('month', lagos_today())::date, s.monthly_target_kobo,
		       member_month_paid(m.id, date_trunc('month', lagos_today())::date)
		  FROM members m JOIN societies s ON s.id = m.society_id WHERE m.id = $1`, member).Scan(&month, &target, &paid); err != nil {
		return nil, err
	}
	out := MemberTarget{MemberId: req.MemberId, Month: month.Format("2006-01"), PaidKobo: strconv.FormatInt(paid, 10)}
	if target != nil {
		t := magnitudeOf(*target)
		out.TargetKobo = &t
	}
	return GetMemberTarget200JSONResponse(out), nil
}
