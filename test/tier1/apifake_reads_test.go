//go:build tier1

// The REFERENCE for the redesign's reads (2026-12-08): test code, not the
// service. Breaks (ARGON_TEST_API_FAKE=<break>), the first four in the
// register's and the loan book's own fakes:
//
//	reads_savings_blind                 the register shows every member's savings as 0
//	reads_tier_blind                    the register never shows an opened account's tier
//	reads_guarantees_withdrawn_counted  a loan counts a withdrawn guarantee as received
//	rules_any_reader                    a member with no post reads the society's rules
//	rules_changes_missing               the rules come without their history
//	candidates_any_reader               someone not a member of the society searches it
//	candidates_include_caller           the caller is offered as their own guarantor
//	candidates_inactive                 an exited member is offered as a guarantor
//	candidates_unbounded                more than 10 names answer one search
//	monthly_gross                       a month's amount ignores reversals
//	monthly_count_reversed              a reversed contribution is counted
package tier1

import (
	"context"
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
)

type ruleChange = struct {
	At             time.Time           `json:"at"`
	NewValue       string              `json:"newValue"`
	OldValue       *string             `json:"oldValue"`
	Reason         *string             `json:"reason"`
	ResolutionDate *openapi_types.Date `json:"resolutionDate"`
	ResolutionRef  *string             `json:"resolutionRef"`
	Setting        string              `json:"setting"`
}

type candidate = struct {
	FullName     string             `json:"fullName"`
	MemberId     openapi_types.UUID `json:"memberId"`
	MemberNumber string             `json:"memberNumber"`
}

func (f *fakeAPI) GetSocietyRules(ctx context.Context, req api.GetSocietyRulesRequestObject) (api.GetSocietyRulesResponseObject, error) {
	society := req.SocietyId.String()
	caller := ctx.Value(ctxUser{}).(string)
	var ok bool
	if err := f.db.QueryRow(ctx, `SELECT person_holds_post($1, $2) OR ($3 AND EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2))`,
		caller, society, f.brk == "rules_any_reader").Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return api.GetSocietyRules404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	out, err := f.refRules(ctx, society)
	if err != nil {
		return nil, err
	}
	return api.GetSocietyRules200JSONResponse(out), nil
}

func (f *fakeAPI) refRules(ctx context.Context, society string) (api.SocietyRules, error) {
	out := api.SocietyRules{SocietyId: uuidOf(society), Changes: []ruleChange{}}
	var floor, target *int64
	var guard int64
	if err := f.db.QueryRow(ctx, `SELECT signatures_required, withdrawal_signatures_required, write_off_signatures_required,
		       withdrawal_request_days, account_floor_kobo, guard_threshold_kobo, id_prefix, monthly_target_kobo FROM societies WHERE id = $1`, society).
		Scan(&out.SignaturesRequired, &out.WithdrawalSignaturesRequired, &out.WriteOffSignaturesRequired,
			&out.WithdrawalRequestDays, &floor, &guard, &out.ArgonIdPrefix, &target); err != nil {
		return out, err
	}
	if target != nil {
		v := api.Magnitude(strconv.FormatInt(*target, 10))
		out.MonthlyTargetKobo = &v
	}
	if floor != nil {
		v := api.Magnitude(strconv.FormatInt(*floor, 10))
		out.AccountFloorKobo = &v
	}
	out.GuardThresholdKobo = api.Magnitude(strconv.FormatInt(guard, 10))
	var capReq, capMonth *int64
	var plan string
	var bank, number, name *string
	if err := f.db.QueryRow(ctx, `SELECT withdrawal_cap_request_kobo, withdrawal_cap_month_kobo, loan_min_membership_months,
		       contribution_due_day::int, contribution_reminder_days::int, project_payout_signatures_required::int, project_deadline_days::int,
		plan, own_bank_name, own_bank_account_number, own_bank_account_name FROM societies WHERE id = $1`, society).
		Scan(&capReq, &capMonth, &out.LoanMinMembershipMonths, &out.ContributionDueDay, &out.ContributionReminderDays,
			&out.ProjectPayoutSignaturesRequired, &out.ProjectDeadlineDays, &plan, &bank, &number, &name); err != nil {
		return out, err
	}
	out.Plan = api.SocietyPlan(plan)
	if bank != nil && number != nil && name != nil && f.brk != "rules_bank_hidden" {
		out.OwnBank = &api.OwnBankAccount{BankName: *bank, AccountNumber: *number, AccountName: *name}
	}
	if f.brk == "contribution_rules_hidden" {
		out.ContributionDueDay, out.ContributionReminderDays, out.ProjectPayoutSignaturesRequired, out.ProjectDeadlineDays = nil, nil, nil, nil
	}
	if f.brk == "membership_hidden" {
		out.LoanMinMembershipMonths = 0
	}
	if capReq != nil && f.brk != "caps_hidden" {
		v := api.Magnitude(strconv.FormatInt(*capReq, 10))
		out.WithdrawalCapRequestKobo = &v
	}
	if capMonth != nil {
		v := api.Magnitude(strconv.FormatInt(*capMonth, 10))
		out.WithdrawalCapMonthKobo = &v
	}
	proposals, err := f.refRuleProposals(ctx, society)
	if err != nil {
		return out, err
	}
	out.Proposals = proposals
	if f.brk == "rules_changes_missing" {
		return out, nil
	}
	rows, err := f.db.Query(ctx, `SELECT setting, old_value, new_value, resolution_ref, resolution_date, reason, at
		  FROM society_settings_log WHERE society_id = $1 ORDER BY at DESC, id DESC LIMIT 50`, society)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var c ruleChange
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

func (f *fakeAPI) FindGuarantorCandidates(ctx context.Context, req api.FindGuarantorCandidatesRequestObject) (api.FindGuarantorCandidatesResponseObject, error) {
	society := req.SocietyId.String()
	caller := ctx.Value(ctxUser{}).(string)
	var member bool
	if err := f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2 AND status = 'active')`,
		caller, society).Scan(&member); err != nil {
		return nil, err
	}
	if !member && f.brk != "candidates_any_reader" {
		return api.FindGuarantorCandidates404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	q := strings.TrimSpace(req.Params.Q)
	if len([]rune(q)) < 3 {
		return api.FindGuarantorCandidates400JSONResponse{Code: "bad_request", Message: "type at least 3 letters"}, nil
	}
	limit := 10
	if f.brk == "candidates_unbounded" {
		limit = 1000
	}
	rows, err := f.db.Query(ctx, `SELECT id, full_name, member_number FROM members
		 WHERE society_id = $1 AND (status = 'active' OR $5) AND (user_id IS DISTINCT FROM $2 OR $4)
		   AND (lower(member_number) = lower($3) OR strpos(lower(full_name), lower($3)) > 0)
		 ORDER BY full_name, member_number LIMIT $6`, society, caller, q,
		f.brk == "candidates_include_caller", f.brk == "candidates_inactive", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.GuarantorCandidates{Candidates: []candidate{}}
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.MemberId, &c.FullName, &c.MemberNumber); err != nil {
			return nil, err
		}
		out.Candidates = append(out.Candidates, c)
	}
	return api.FindGuarantorCandidates200JSONResponse(out), rows.Err()
}

func (f *fakeAPI) GetMonthlyContributions(ctx context.Context, req api.GetMonthlyContributionsRequestObject) (api.GetMonthlyContributionsResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := f.frMayRead(ctx, society); err != nil || !ok {
		return api.GetMonthlyContributions404JSONResponse{Code: "not_found", Message: "no such society"}, err
	}
	n := 6
	if req.Params.Months != nil {
		n = *req.Params.Months
	}
	var today time.Time
	if err := f.db.QueryRow(ctx, `SELECT (auth_now() AT TIME ZONE 'Africa/Lagos')::date`).Scan(&today); err != nil {
		return nil, err
	}
	total := func(from, to time.Time, period string) (api.ContributionTotal, error) {
		var amount int64
		t := api.ContributionTotal{Period: period}
		err := f.db.QueryRow(ctx, `
			SELECT coalesce(-sum(l.amount_kobo) FILTER (WHERE NOT $4 OR e.reverses_id IS NULL), 0)::bigint,
			       count(DISTINCT e.id) FILTER (WHERE e.reverses_id IS NULL AND l.amount_kobo < 0
			           AND ($5 OR NOT EXISTS (SELECT 1 FROM ledger_entries r WHERE r.reverses_id = e.id)))::int
			  FROM ledger_entries e
			  JOIN ledger_lines l ON l.entry_id = e.id
			  JOIN accounts a ON a.id = l.account_id AND a.role = 'member_savings'
			 WHERE e.society_id = $1 AND e.kind = 'contribution_in' AND e.value_date BETWEEN $2::date AND $3::date`,
			society, from.Format("2006-01-02"), to.Format("2006-01-02"), f.brk == "monthly_gross", f.brk == "monthly_count_reversed").Scan(&amount, &t.Count)
		t.AmountKobo = strconv.FormatInt(amount, 10)
		return t, err
	}
	out := api.MonthlyContributions{SocietyId: req.SocietyId, Months: []api.ContributionTotal{}}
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
	return api.GetMonthlyContributions200JSONResponse(out), nil
}

// GetMemberStanding, the reference. Breaks:
//
//	standing_any_reader          a member with no post reads it
//	standing_issued_signed_in    a code issued counts as signed in, used or not
//	standing_failed_sent         a failed send counts as details sent
//	standing_exited_counted      members who exited are counted
func (f *fakeAPI) GetMemberStanding(ctx context.Context, req api.GetMemberStandingRequestObject) (api.GetMemberStandingResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refOfficer(ctx, society) && f.brk != "standing_any_reader" {
		return api.GetMemberStanding404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	used := `c.used_at IS NOT NULL`
	if f.brk == "standing_issued_signed_in" {
		used = `true`
	}
	email, sms := `e.outcome = 'sent'`, `x.outcome = 'accepted'`
	if f.brk == "standing_failed_sent" {
		email, sms = `true`, `true`
	}
	exited := `m.status <> 'exited'`
	if f.brk == "standing_exited_counted" {
		exited = `true`
	}
	rows, err := f.db.Query(ctx, `SELECT
		EXISTS (SELECT 1 FROM enrolment_codes c WHERE c.member_id = m.id AND `+used+`),
		EXISTS (SELECT 1 FROM enrolment_codes c JOIN email_sends e ON e.code_id = c.id WHERE c.member_id = m.id AND `+email+`),
		EXISTS (SELECT 1 FROM enrolment_codes c JOIN enrolment_sms_sends x ON x.code_id = c.id WHERE c.member_id = m.id AND `+sms+`)
		FROM members m WHERE m.society_id = $1 AND `+exited, society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.MemberStanding{SocietyId: req.SocietyId}
	for rows.Next() {
		var in, mailed, texted bool
		if err := rows.Scan(&in, &mailed, &texted); err != nil {
			return nil, err
		}
		out.Members++
		switch {
		case in:
			out.SignedIn++
		case mailed || texted:
			out.DetailsSent++
		default:
			out.NotReached++
		}
	}
	return api.GetMemberStanding200JSONResponse(out), rows.Err()
}
