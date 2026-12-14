package api

// 0071 — TWO PLANS. A society is on Argon's wallet or on its own bank; staff
// choose it at onboarding (POST /staff/societies/{id}/plan), on their PIN.

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

var nubanShape = regexp.MustCompile(`^[0-9]{10}$`)

// ownBankOf: the society's own account, when all three parts are recorded.
func ownBankOf(bank, number, name *string) *OwnBankAccount {
	if bank == nil || number == nil || name == nil {
		return nil
	}
	return &OwnBankAccount{BankName: *bank, AccountNumber: *number, AccountName: *name}
}

func (s *server) SetSocietyPlan(ctx context.Context, req SetSocietyPlanRequestObject) (SetSocietyPlanResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society := req.SocietyId.String()
	if !staff || !s.societyExists(ctx, society) {
		return SetSocietyPlan404JSONResponse(notActable), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return SetSocietyPlan400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	var bank, number, name string
	switch b.Plan {
	case Wallet:
	case OwnBank:
		if b.BankName != nil {
			bank = strings.TrimSpace(*b.BankName)
		}
		if b.AccountNumber != nil {
			number = strings.TrimSpace(*b.AccountNumber)
		}
		if b.AccountName != nil {
			name = strings.TrimSpace(*b.AccountName)
		}
		if bank == "" || name == "" || !nubanShape.MatchString(number) {
			return SetSocietyPlan400JSONResponse{Code: "bad_request", Message: "a society on its own bank names the bank, the ten-digit account number and the account's name"}, nil
		}
	default:
		return SetSocietyPlan400JSONResponse{Code: "bad_request", Message: "plan is wallet or own_bank"}, nil
	}
	var act StaffAct
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if _, err := x.Exec(ctx, `SELECT staff_set_society_plan($1, $2, $3, $4, nullif($5, ''), nullif($6, ''), nullif($7, ''), $8)`,
			callerOf(ctx), b.PinProofId.String(), society, string(b.Plan), bank, number, name, strings.TrimSpace(b.Reason)); err != nil {
			return err
		}
		acts, err := s.staffActs(ctx, x, `society_id = $1 AND staff_user = $2 AND act = 'setting' ORDER BY at DESC, act_id LIMIT 1`, society, callerOf(ctx))
		if err == nil && len(acts) == 1 {
			act = acts[0]
		} else if err == nil {
			err = errors.New("staff acts: the plan's act was not recorded")
		}
		return err
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return SetSocietyPlan403JSONResponse(stepUpProblem("society_setting")), nil
		case code == "staff_acts_assigned":
			return SetSocietyPlan404JSONResponse(notActable), nil
		case ok:
			return SetSocietyPlan422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return SetSocietyPlan200JSONResponse(act), nil
}
