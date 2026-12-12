//go:build tier1

// The reference for a society's own rule changes (0068): an executive proposes
// on their PIN; refusals the database names are 422; the proposals show on the
// rules and the change on its approval. Breaks: rule_refusal_500,
// proposals_missing, approval_rule_hidden.
package tier1

import (
	"context"
	"errors"
	"time"

	"github.com/argon/backend/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

func (f *fakeAPI) ProposeRuleChange(ctx context.Context, req api.ProposeRuleChangeRequestObject) (api.ProposeRuleChangeResponseObject, error) {
	society := req.SocietyId.String()
	if !f.officerHere(ctx, ctx.Value(ctxUser{}).(string), society) {
		return api.ProposeRuleChange404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	b := req.Body
	var product *string
	if b.ProductId != nil && f.brk != "rule_product_dropped" {
		v := b.ProductId.String()
		product = &v
	}
	var request string
	err := f.onAct(ctx, "rule_change_proposal", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		return x.QueryRow(ctx, `SELECT rule_change_propose($1, $2, $3, $4, $5, $6, $7, $8)::text`,
			society, act, string(b.Setting), b.Value, b.ResolutionRef, b.ResolutionDate.Time, b.Reason, product).Scan(&request)
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "rule_change_act", "rule_change_same_transaction", "rule_change_by_officer":
			return api.ProposeRuleChange403JSONResponse(stepUpNeeded("rule_change_proposal")), nil
		case "":
			return nil, err
		default:
			if len(c) > 12 && c[:12] == "rule_change_" {
				if f.brk == "rule_refusal_500" {
					return nil, err
				}
				return api.ProposeRuleChange422JSONResponse{Code: c, Message: pe.Message}, nil
			}
		}
		return api.ProposeRuleChange403JSONResponse(stepUpNeeded("rule_change_proposal")), nil
	}
	rc, err := f.refRuleChanges(ctx, `request_id = $1`, request)
	if err != nil || len(rc) != 1 {
		return nil, errors.Join(err, errors.New("the proposal is not readable"))
	}
	return api.ProposeRuleChange201JSONResponse(rc[0]), nil
}

func (f *fakeAPI) refRuleChanges(ctx context.Context, where, arg string) ([]api.RuleChange, error) {
	rows, err := f.db.Query(ctx, `SELECT id::text, request_id::text, reference, setting, old_value, new_value, resolution_ref,
		       resolution_date, reason, proposed_by_name, proposed_at, state, signatures, required, expires_at, product_id::text, product_name
		  FROM rule_change_state WHERE `+where+` ORDER BY proposed_at DESC, id DESC LIMIT 20`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.RuleChange{}
	for rows.Next() {
		var c api.RuleChange
		var id, req, setting, state string
		var date time.Time
		var product *string
		if err := rows.Scan(&id, &req, &c.Reference, &setting, &c.OldValue, &c.NewValue, &c.ResolutionRef,
			&date, &c.Reason, &c.ProposedBy, &c.ProposedAt, &state, &c.Signatures, &c.Required, &c.ExpiresAt, &product, &c.ProductName); err != nil {
			return nil, err
		}
		c.Id, c.RequestId, c.Setting, c.State = uuidOf(id), uuidOf(req), api.RuleSetting(setting), api.ApprovalStatus(state)
		c.ResolutionDate = openapi_types.Date{Time: date}
		c.ProductId = uuidPtr(product)
		out = append(out, c)
	}
	return out, rows.Err()
}

// refRuleProposals: the rules' proposals list, where the schema has them.
func (f *fakeAPI) refRuleProposals(ctx context.Context, society string) ([]api.RuleChange, error) {
	var has bool
	f.db.QueryRow(ctx, `SELECT to_regclass('public.rule_change_state') IS NOT NULL`).Scan(&has)
	if !has || f.brk == "proposals_missing" {
		return []api.RuleChange{}, nil
	}
	return f.refRuleChanges(ctx, `society_id = $1`, society)
}

// refApprovalRule: the change a rule_change request carries.
func (f *fakeAPI) refApprovalRule(ctx context.Context, kind, request string) *api.RuleChange {
	if kind != "rule_change" || f.brk == "approval_rule_hidden" {
		return nil
	}
	rc, err := f.refRuleChanges(ctx, `request_id = $1`, request)
	if err != nil || len(rc) != 1 {
		return nil
	}
	return &rc[0]
}
