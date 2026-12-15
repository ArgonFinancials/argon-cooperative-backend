package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// A society changes its own rules (0068, decided by the user 2026-12-11): an
// executive proposes a new value with the meeting's resolution and a reason;
// the society's signatories approve it on the approvals (kind rule_change);
// the last signature carries it out. The database keeps every rule; the API
// maps its refusals.

var ruleChangeRefusals = map[string]bool{
	"rule_change_value": true, "rule_change_quorum_at_least_two": true, "rule_change_days_sane": true,
	"rule_change_not_negative": true, "rule_change_setting_known": true, "rule_change_no_change": true,
	"rule_change_resolution": true, "rule_change_resolution_not_future": true, "rule_change_reason": true,
	"rule_change_one_at_a_time": true, "rule_change_cannot_reach_quorum": true,
	"withdrawal_cap_not_negative": true, "rule_change_product": true, "rule_change_rate_sane": true,
	"rule_change_term_sane": true, "rule_change_guarantors_sane": true, "rule_change_multiple_sane": true,
	"rule_change_membership_sane": true, "rule_change_target_positive": true, "rule_change_due_day_sane": true,
	"rule_change_reminder_days_sane": true, "rule_change_deadline_days_sane": true,
}

var ruleSettings = map[RuleSetting]bool{
	RuleSettingSignatureCount: true, RuleSettingWithdrawalQuorum: true, RuleSettingWriteOffQuorum: true,
	RuleSettingWithdrawalRequestDays: true, RuleSettingAccountFloor: true, RuleSettingGuardThreshold: true,
	RuleSettingWithdrawalCapRequest: true, RuleSettingWithdrawalCapMonth: true,
	RuleSettingLoanRateBp: true, RuleSettingLoanMaxTermMonths: true, RuleSettingLoanGuarantors: true,
	RuleSettingLoanSavingsMultiplePct: true, RuleSettingLoanMinMembershipMonths: true,
	RuleSettingMonthlyTarget: true, RuleSettingContributionDueDay: true, RuleSettingContributionReminderDays: true,
	RuleSettingProjectPayoutQuorum: true, RuleSettingProjectDeadlineDays: true,
}

func (s *server) ProposeRuleChange(ctx context.Context, req ProposeRuleChangeRequestObject) (ProposeRuleChangeResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return ProposeRuleChange404JSONResponse(notFound("society")), nil
	}
	b := req.Body
	if b == nil || strings.TrimSpace(b.ResolutionRef) == "" || len(b.ResolutionRef) > 200 ||
		strings.TrimSpace(b.Reason) == "" || len(b.Reason) > 500 || !ruleSettings[b.Setting] {
		return ProposeRuleChange400JSONResponse{Code: "bad_request", Message: "name the rule, its new value, the meeting's resolution (reference and date) and why"}, nil
	}
	var product *string
	if b.ProductId != nil {
		v := b.ProductId.String()
		product = &v
	}
	var request string
	err := s.onStepUp(ctx, string(auth.ActRuleChangeProposal), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		return x.QueryRow(ctx, `SELECT rule_change_propose($1, $2, $3, $4, $5, $6, $7, $8)::text`,
			society, act, string(b.Setting), b.Value, b.ResolutionRef, b.ResolutionDate.Time, b.Reason, product).Scan(&request)
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "rule_change_act" || c == "rule_change_same_transaction" || c == "rule_change_by_officer":
			return ProposeRuleChange403JSONResponse(stepUpProblem(string(auth.ActRuleChangeProposal))), nil
		case ruleChangeRefusals[c]:
			return ProposeRuleChange422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	rc, err := s.ruleChanges(ctx, `request_id = $1`, request, 1)
	if err != nil {
		return nil, err
	}
	if len(rc) != 1 {
		return nil, fmt.Errorf("rule change %s: %d rows", request, len(rc))
	}
	return ProposeRuleChange201JSONResponse(rc[0]), nil
}

// ruleChanges: rule_change_state rows matching where (one argument), newest first.
func (s *server) ruleChanges(ctx context.Context, where string, arg string, limit int) ([]RuleChange, error) {
	rows, err := s.db.Query(ctx, `SELECT id::text, request_id::text, reference, setting, old_value, new_value, resolution_ref,
		       resolution_date, reason, proposed_by_name, proposed_at, state, signatures, required, expires_at, product_id::text, product_name
		  FROM rule_change_state WHERE `+where+` ORDER BY proposed_at DESC, id DESC LIMIT $2`, arg, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RuleChange, 0)
	for rows.Next() {
		var c RuleChange
		var id, req, setting, state string
		var date time.Time
		var product *string
		if err := rows.Scan(&id, &req, &c.Reference, &setting, &c.OldValue, &c.NewValue, &c.ResolutionRef,
			&date, &c.Reason, &c.ProposedBy, &c.ProposedAt, &state, &c.Signatures, &c.Required, &c.ExpiresAt, &product, &c.ProductName); err != nil {
			return nil, err
		}
		c.Id, c.RequestId = uuidOf(id), uuidOf(req)
		c.Setting, c.State = RuleSetting(setting), ApprovalStatus(state)
		c.ResolutionDate = openapi_types.Date{Time: date}
		c.ProductId = uuidPtr(product)
		out = append(out, c)
	}
	return out, rows.Err()
}
