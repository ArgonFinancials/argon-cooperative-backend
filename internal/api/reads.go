package api

import (
	"context"
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"
)

// Reads for the redesigned screens (2026-12-08): a society's rules for its
// officers, fellow members to ask as guarantors, contributions by month.

func (s *server) GetSocietyRules(ctx context.Context, req GetSocietyRulesRequestObject) (GetSocietyRulesResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return GetSocietyRules404JSONResponse(notFound("society")), nil
	}
	out, err := s.societyRules(ctx, society)
	if err != nil {
		return nil, err
	}
	return GetSocietyRules200JSONResponse(out), nil
}

// societyRules: the society's rules and their last 50 changes.
func (s *server) societyRules(ctx context.Context, society string) (SocietyRules, error) {
	out := SocietyRules{SocietyId: uuidOf(society)}
	var floor, target *int64
	var guard int64
	if err := s.db.QueryRow(ctx, `SELECT signatures_required, withdrawal_signatures_required, write_off_signatures_required,
		       withdrawal_request_days, account_floor_kobo, guard_threshold_kobo, id_prefix, monthly_target_kobo FROM societies WHERE id = $1`, society).
		Scan(&out.SignaturesRequired, &out.WithdrawalSignaturesRequired, &out.WriteOffSignaturesRequired,
			&out.WithdrawalRequestDays, &floor, &guard, &out.ArgonIdPrefix, &target); err != nil {
		return out, err
	}
	if floor != nil {
		f := magnitudeOf(*floor)
		out.AccountFloorKobo = &f
	}
	if target != nil {
		t := magnitudeOf(*target)
		out.MonthlyTargetKobo = &t
	}
	out.GuardThresholdKobo = magnitudeOf(guard)
	var capReq, capMonth *int64
	var plan string
	var bank, number, name *string
	if err := s.db.QueryRow(ctx, `SELECT withdrawal_cap_request_kobo, withdrawal_cap_month_kobo, loan_min_membership_months,
		       contribution_due_day::int, contribution_reminder_days::int, project_payout_signatures_required::int, project_deadline_days::int,
		       plan, own_bank_name, own_bank_account_number, own_bank_account_name FROM societies WHERE id = $1`, society).
		Scan(&capReq, &capMonth, &out.LoanMinMembershipMonths, &out.ContributionDueDay, &out.ContributionReminderDays,
			&out.ProjectPayoutSignaturesRequired, &out.ProjectDeadlineDays, &plan, &bank, &number, &name); err != nil {
		return out, err
	}
	out.Plan, out.OwnBank = SocietyPlan(plan), ownBankOf(bank, number, name)
	if capReq != nil {
		v := Magnitude(strconv.FormatInt(*capReq, 10))
		out.WithdrawalCapRequestKobo = &v
	}
	if capMonth != nil {
		v := Magnitude(strconv.FormatInt(*capMonth, 10))
		out.WithdrawalCapMonthKobo = &v
	}
	proposals, err := s.ruleChanges(ctx, `society_id = $1`, society, 20)
	if err != nil {
		return out, err
	}
	out.Proposals = proposals
	rows, err := s.db.Query(ctx, `SELECT setting, old_value, new_value, resolution_ref, resolution_date, reason, at
		  FROM society_settings_log WHERE society_id = $1 ORDER BY at DESC, id DESC LIMIT 50`, society)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Changes = make([]struct {
		At             time.Time           `json:"at"`
		NewValue       string              `json:"newValue"`
		OldValue       *string             `json:"oldValue"`
		Reason         *string             `json:"reason"`
		ResolutionDate *openapi_types.Date `json:"resolutionDate"`
		ResolutionRef  *string             `json:"resolutionRef"`
		Setting        string              `json:"setting"`
	}, 0)
	for rows.Next() {
		var c = struct {
			At             time.Time           `json:"at"`
			NewValue       string              `json:"newValue"`
			OldValue       *string             `json:"oldValue"`
			Reason         *string             `json:"reason"`
			ResolutionDate *openapi_types.Date `json:"resolutionDate"`
			ResolutionRef  *string             `json:"resolutionRef"`
			Setting        string              `json:"setting"`
		}{}
		var d *time.Time
		if err := rows.Scan(&c.Setting, &c.OldValue, &c.NewValue, &c.ResolutionRef, &d, &c.Reason, &c.At); err != nil {
			return out, err
		}
		if d != nil {
			c.ResolutionDate = &openapi_types.Date{Time: *d}
		}
		out.Changes = append(out.Changes, c)
	}
	return out, rows.Err()
}

func (s *server) FindGuarantorCandidates(ctx context.Context, req FindGuarantorCandidatesRequestObject) (FindGuarantorCandidatesResponseObject, error) {
	society := req.SocietyId.String()
	var member bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2 AND status = 'active')`,
		callerOf(ctx), society).Scan(&member); err != nil {
		return nil, err
	}
	if !member {
		return FindGuarantorCandidates404JSONResponse(notFound("society")), nil
	}
	q := strings.TrimSpace(req.Params.Q)
	if len([]rune(q)) < 3 {
		return FindGuarantorCandidates400JSONResponse{Code: "bad_request", Message: "type at least 3 letters of a name, or a member number"}, nil
	}
	rows, err := s.db.Query(ctx, `SELECT id, full_name, member_number FROM members
		 WHERE society_id = $1 AND status = 'active' AND user_id IS DISTINCT FROM $2
		   AND (lower(member_number) = lower($3) OR full_name ILIKE '%' || replace(replace(replace($3, '\', '\\'), '%', '\%'), '_', '\_') || '%')
		 ORDER BY full_name, member_number LIMIT 10`, society, callerOf(ctx), q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := GuarantorCandidates{}
	out.Candidates = make([]struct {
		FullName     string             `json:"fullName"`
		MemberId     openapi_types.UUID `json:"memberId"`
		MemberNumber string             `json:"memberNumber"`
	}, 0)
	for rows.Next() {
		var c struct {
			FullName     string             `json:"fullName"`
			MemberId     openapi_types.UUID `json:"memberId"`
			MemberNumber string             `json:"memberNumber"`
		}
		if err := rows.Scan(&c.MemberId, &c.FullName, &c.MemberNumber); err != nil {
			return nil, err
		}
		out.Candidates = append(out.Candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return FindGuarantorCandidates200JSONResponse(out), nil
}

// contributionTotals: contributions to members' savings by value date in
// [from, to], net of reversals; count, those posted and not reversed.
const contributionTotals = `
	SELECT coalesce(-sum(l.amount_kobo), 0)::bigint,
	       count(DISTINCT e.id) FILTER (WHERE e.reverses_id IS NULL AND l.amount_kobo < 0
	                                   AND NOT EXISTS (SELECT 1 FROM ledger_entries r WHERE r.reverses_id = e.id))::int
	  FROM ledger_entries e
	  JOIN ledger_lines l ON l.entry_id = e.id
	  JOIN accounts a ON a.id = l.account_id AND a.role = 'member_savings'
	 WHERE e.society_id = $1 AND e.kind = 'contribution_in' AND e.value_date BETWEEN $2::date AND $3::date`

func (s *server) GetMonthlyContributions(ctx context.Context, req GetMonthlyContributionsRequestObject) (GetMonthlyContributionsResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.mayReadBooks(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return GetMonthlyContributions404JSONResponse(notFound("society")), nil
	}
	n := 6
	if req.Params.Months != nil {
		n = *req.Params.Months
	}
	var today time.Time
	if err := s.db.QueryRow(ctx, `SELECT (auth_now() AT TIME ZONE 'Africa/Lagos')::date`).Scan(&today); err != nil {
		return nil, err
	}
	total := func(from, to time.Time, period string) (ContributionTotal, error) {
		var amount int64
		t := ContributionTotal{Period: period}
		err := s.db.QueryRow(ctx, contributionTotals, society, from.Format("2006-01-02"), to.Format("2006-01-02")).Scan(&amount, &t.Count)
		t.AmountKobo = strconv.FormatInt(amount, 10)
		return t, err
	}
	out := MonthlyContributions{SocietyId: req.SocietyId, Months: []ContributionTotal{}}
	first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := n - 1; i >= 0; i-- {
		start := first.AddDate(0, -i, 0)
		t, err := total(start, start.AddDate(0, 1, -1), start.Format("2006-01"))
		if err != nil {
			return nil, err
		}
		out.Months = append(out.Months, t)
	}
	t, err := total(today, today, today.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	out.Today = t
	return GetMonthlyContributions200JSONResponse(out), nil
}

// GetMemberStanding: where the society's members stand on signing in, for its
// officers. Signed in: a login code of theirs used. Details sent: a code of
// theirs delivered (an email sent, or an SMS the provider accepted), none
// used. Not reached: the rest. Members who have exited are not counted.
func (s *server) GetMemberStanding(ctx context.Context, req GetMemberStandingRequestObject) (GetMemberStandingResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return GetMemberStanding404JSONResponse(notFound("society")), nil
	}
	out := MemberStanding{SocietyId: req.SocietyId}
	err := s.db.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE st = 'signed_in'),
		       count(*) FILTER (WHERE st = 'sent'),
		       count(*) FILTER (WHERE st = 'not_reached')
		  FROM (SELECT CASE
		    WHEN EXISTS (SELECT 1 FROM enrolment_codes c WHERE c.member_id = m.id AND c.used_at IS NOT NULL) THEN 'signed_in'
		    WHEN EXISTS (SELECT 1 FROM enrolment_codes c JOIN email_sends e ON e.code_id = c.id
		                  WHERE c.member_id = m.id AND e.outcome = 'sent')
		      OR EXISTS (SELECT 1 FROM enrolment_codes c JOIN enrolment_sms_sends x ON x.code_id = c.id
		                  WHERE c.member_id = m.id AND x.outcome = 'accepted') THEN 'sent'
		    ELSE 'not_reached' END AS st
		  FROM members m WHERE m.society_id = $1 AND m.status <> 'exited') s`, society).
		Scan(&out.Members, &out.SignedIn, &out.DetailsSent, &out.NotReached)
	if err != nil {
		return nil, err
	}
	return GetMemberStanding200JSONResponse(out), nil
}
