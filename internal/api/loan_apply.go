package api

// A MEMBER'S LOAN, FROM APPLICATION TO REPAYMENT (0059, 0060, 0061; the user,
// 2026-12-07). The database keeps every rule (the borrower's own acts, the
// guarantors asked, the interest's proportion, what may be withdrawn); these
// handlers write what the member asked for and show its refusals by name.

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/argon/backend/internal/auth"
)

func todayInLagos() time.Time {
	y, m, d := time.Now().In(lagos).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

type plannedInstalment struct {
	due                 time.Time
	principal, interest int64
}

// loanPlan: monthly from a month after `from`, the principal in equal parts
// (the last takes the remainder), the interest I = floor(P x bp / 10000) in
// proportion, cumulatively: interest so far = floor(principal so far x I / P)
// (0059's loan_interest_in_proportion, the same arithmetic).
func loanPlan(from time.Time, principal int64, term int, rateBp int64) []plannedInstalment {
	P := big.NewInt(principal)
	I := new(big.Int).Div(new(big.Int).Mul(P, big.NewInt(rateBp)), big.NewInt(10000))
	each := principal / int64(term)
	out := make([]plannedInstalment, term)
	var soFar, interestSoFar int64
	for k := 0; k < term; k++ {
		part := each
		if k == term-1 {
			part = principal - each*int64(term-1)
		}
		soFar += part
		cum := new(big.Int).Div(new(big.Int).Mul(big.NewInt(soFar), I), P).Int64()
		out[k] = plannedInstalment{due: from.AddDate(0, k+1, 0), principal: part, interest: cum - interestSoFar}
		interestSoFar = cum
	}
	return out
}

func (s *server) ListLoanProducts(ctx context.Context, req ListLoanProductsRequestObject) (ListLoanProductsResponseObject, error) {
	society := req.SocietyId.String()
	var in bool
	if err := s.db.QueryRow(ctx, `SELECT person_holds_post($1, $2) OR EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2)`,
		callerOf(ctx), society).Scan(&in); err != nil {
		return nil, err
	}
	if !in {
		return ListLoanProducts404JSONResponse(notFound("society")), nil
	}
	rows, err := s.db.Query(ctx, `SELECT id, code, name, max_term_months, guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment
		FROM loan_products WHERE society_id = $1 ORDER BY code`, society)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (LoanProduct, error) {
		var p LoanProduct
		var id string
		err := r.Scan(&id, &p.Code, &p.Name, &p.MaxTermMonths, &p.GuarantorsRequired, &p.SavingsMultiplePct, &p.InterestRateBp, &p.AllowsPrepayment)
		p.Id = uuidOf(id)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []LoanProduct{}
	}
	return ListLoanProducts200JSONResponse{Products: out}, nil
}

func (s *server) ApplyForLoan(ctx context.Context, req ApplyForLoanRequestObject) (ApplyForLoanResponseObject, error) {
	society := req.SocietyId.String()
	b := req.Body
	if b == nil {
		return ApplyForLoan400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	principal, ok := magnitude(string(b.PrincipalKobo))
	if !ok || principal == 0 || b.TermMonths < 1 || b.Purpose == "" {
		return ApplyForLoan400JSONResponse{Code: "bad_request", Message: "a principal above zero, a term of at least a month and a purpose"}, nil
	}
	var member string
	err := s.db.QueryRow(ctx, `SELECT id::text FROM members WHERE user_id = $1 AND society_id = $2`, callerOf(ctx), society).Scan(&member)
	if errors.Is(err, pgx.ErrNoRows) {
		return ApplyForLoan404JSONResponse(notFound("society")), nil
	}
	if err != nil {
		return nil, err
	}
	var rate int64
	err = s.db.QueryRow(ctx, `SELECT interest_rate_bp FROM loan_products WHERE id = $1 AND society_id = $2`, b.ProductId.String(), society).Scan(&rate)
	if errors.Is(err, pgx.ErrNoRows) {
		return ApplyForLoan404JSONResponse(notFound("product")), nil
	}
	if err != nil {
		return nil, err
	}
	var loan string
	err = s.onStepUp(ctx, string(auth.ActLoanApplication), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		// The terms are the product's, snapshotted (0008 loan_terms_are_products).
		if err := x.QueryRow(ctx, `INSERT INTO loans (society_id, member_id, product_id, principal_kobo, term_months, purpose,
			guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment, act_id)
			SELECT $1, $2, p.id, $4, $5, $6, p.guarantors_required, p.savings_multiple_pct, p.interest_rate_bp, p.allows_prepayment, $7
			  FROM loan_products p WHERE p.id = $3 RETURNING id::text`,
			society, member, b.ProductId.String(), principal, b.TermMonths, b.Purpose, act).Scan(&loan); err != nil {
			return err
		}
		for k, in := range loanPlan(todayInLagos(), principal, b.TermMonths, rate) {
			if _, err := x.Exec(ctx, `INSERT INTO loan_instalments (loan_id, n, due_on, amount_kobo, interest_kobo) VALUES ($1, $2, $3, $4, $5)`,
				loan, k+1, in.due, in.principal, in.interest); err != nil {
				return err
			}
		}
		for _, g := range b.GuarantorMemberIds {
			if _, err := x.Exec(ctx, `INSERT INTO loan_guarantor_asks (loan_id, member_id) VALUES ($1, $2)`, loan, g.String()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c := refusedBy(err)
		if stepUpRefused[c] {
			return ApplyForLoan403JSONResponse(stepUpProblem(string(auth.ActLoanApplication))), nil
		}
		if code, msg, ok := dbRefusal(err); ok {
			return ApplyForLoan422JSONResponse{Code: code, Message: msg}, nil
		}
		if c == "loan_guarantor_asks_pkey" {
			return ApplyForLoan400JSONResponse{Code: "bad_request", Message: "a guarantor is asked once"}, nil
		}
		if c == "23503" { // a guarantor id that is no member
			return ApplyForLoan422JSONResponse{Code: "loan_ask_of_member", Message: "a guarantor asked is another active member of the society"}, nil
		}
		return nil, err
	}
	p, err := s.loanPosition(ctx, loan, todayInLagos())
	if err != nil {
		return nil, err
	}
	return ApplyForLoan201JSONResponse(p), nil
}

func (s *server) ListOwnGuaranteeRequests(ctx context.Context, _ ListOwnGuaranteeRequestsRequestObject) (ListOwnGuaranteeRequestsResponseObject, error) {
	rows, err := s.db.Query(ctx, `SELECT l.id::text, l.society_id::text, coalesce(u.full_name, bm.full_name), p.name, l.principal_kobo, l.term_months, l.purpose, k.at,
		       EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_member_id = me.id
		                  AND NOT EXISTS (SELECT 1 FROM loan_guarantee_withdrawals w WHERE w.guarantee_id = g.id))
		  FROM members me JOIN loan_guarantor_asks k ON k.member_id = me.id
		  JOIN loans l ON l.id = k.loan_id JOIN loan_products p ON p.id = l.product_id
		  JOIN members bm ON bm.id = l.member_id LEFT JOIN users u ON u.id = bm.user_id
		 WHERE me.user_id = $1 ORDER BY k.at DESC, l.id`, callerOf(ctx))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (GuaranteeRequest, error) {
		var g GuaranteeRequest
		var loan, soc string
		var principal int64
		err := r.Scan(&loan, &soc, &g.BorrowerName, &g.ProductName, &principal, &g.TermMonths, &g.Purpose, &g.AskedAt, &g.Guaranteed)
		g.LoanId, g.SocietyId, g.PrincipalKobo = uuidOf(loan), uuidOf(soc), magnitudeOf(principal)
		return g, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []GuaranteeRequest{}
	}
	return ListOwnGuaranteeRequests200JSONResponse{Requests: out}, nil
}

func (s *server) GuaranteeLoan(ctx context.Context, req GuaranteeLoanRequestObject) (GuaranteeLoanResponseObject, error) {
	if req.Body == nil {
		return GuaranteeLoan400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	var member string
	var already bool
	err := s.db.QueryRow(ctx, `SELECT me.id::text, EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = k.loan_id AND g.guarantor_member_id = me.id
		                  AND NOT EXISTS (SELECT 1 FROM loan_guarantee_withdrawals w WHERE w.guarantee_id = g.id))
		  FROM loan_guarantor_asks k JOIN members me ON me.id = k.member_id WHERE k.loan_id = $1 AND me.user_id = $2`,
		req.LoanId.String(), callerOf(ctx)).Scan(&member, &already)
	if errors.Is(err, pgx.ErrNoRows) {
		return GuaranteeLoan404JSONResponse(notFound("loan")), nil
	}
	if err != nil {
		return nil, err
	}
	if already {
		return GuaranteeLoan409JSONResponse{Code: "guaranteed_already", Message: "you have guaranteed this loan"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActGuarantee), req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO loan_guarantees (loan_id, guarantor_member_id, guarantor_user_id, act_id) VALUES ($1, $2, $3, $4)`,
			req.LoanId.String(), member, callerOf(ctx), act)
		return err
	})
	if err != nil {
		if stepUpRefused[refusedBy(err)] {
			return GuaranteeLoan403JSONResponse(stepUpProblem(string(auth.ActGuarantee))), nil
		}
		if code, msg, ok := dbRefusal(err); ok {
			return GuaranteeLoan422JSONResponse{Code: code, Message: msg}, nil
		}
		if uniqueViolation(err) {
			return GuaranteeLoan409JSONResponse{Code: "guaranteed_already", Message: "you have guaranteed this loan"}, nil
		}
		return nil, err
	}
	return GuaranteeLoan204Response{}, nil
}

// borrowersLoan: the loan's society if the caller is its borrower.
func (s *server) borrowersLoan(ctx context.Context, loan string) (society, member string, err error) {
	err = s.db.QueryRow(ctx, `SELECT l.society_id::text, l.member_id::text FROM loans l JOIN members m ON m.id = l.member_id
		WHERE l.id = $1 AND m.user_id = $2`, loan, callerOf(ctx)).Scan(&society, &member)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return society, member, err
}

func (s *server) RequestLoanDisbursement(ctx context.Context, req RequestLoanDisbursementRequestObject) (RequestLoanDisbursementResponseObject, error) {
	loan := req.LoanId.String()
	society, member, err := s.borrowersLoan(ctx, loan)
	if err != nil {
		return nil, err
	}
	if society == "" {
		return RequestLoanDisbursement404JSONResponse(notFound("loan")), nil
	}
	var open bool
	var quorum *int
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM approval_requests WHERE loan_id = $1 AND kind = 'loan_disbursement'
		  AND approval_status(id) IN ('awaiting', 'approved')), (SELECT CASE WHEN withdrawal_request_days IS NULL THEN NULL ELSE withdrawal_signatures_required END FROM societies WHERE id = $2)`,
		loan, society).Scan(&open, &quorum); err != nil {
		return nil, err
	}
	if open {
		return RequestLoanDisbursement409JSONResponse{Code: "requested_already", Message: "this loan's disbursement request is already with the signatories"}, nil
	}
	if quorum == nil {
		return RequestLoanDisbursement422JSONResponse{Code: "not_configured", Message: "this society has not decided how many signatures a withdrawal needs"}, nil
	}
	_, err = s.db.Exec(ctx, `INSERT INTO approval_requests (society_id, reference, member_id, kind, amount_kobo, required, expires_at, loan_id, raised_by_user_id)
		SELECT $1, 'LOAN-' || $3::text || '-' || (SELECT count(*) + 1 FROM approval_requests WHERE loan_id = $3::uuid), $2, 'loan_disbursement', l.principal_kobo, $4,
		       now() + make_interval(days => (SELECT withdrawal_request_days FROM societies WHERE id = $1)), l.id, $5
		  FROM loans l WHERE l.id = $3::uuid`, society, member, loan, *quorum, callerOf(ctx))
	if err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			if notConfigured[code] {
				code = "not_configured"
			}
			return RequestLoanDisbursement422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := s.loanPosition(ctx, loan, todayInLagos())
	if err != nil {
		return nil, err
	}
	return RequestLoanDisbursement201JSONResponse(p), nil
}

func (s *server) RepayLoanFromSavings(ctx context.Context, req RepayLoanFromSavingsRequestObject) (RepayLoanFromSavingsResponseObject, error) {
	if req.Body == nil {
		return RepayLoanFromSavings400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	amount, ok := magnitude(string(req.Body.AmountKobo))
	if !ok {
		return RepayLoanFromSavings400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	loan := req.LoanId.String()
	society, _, err := s.borrowersLoan(ctx, loan)
	if err != nil {
		return nil, err
	}
	if society == "" {
		return RepayLoanFromSavings404JSONResponse(notFound("loan")), nil
	}
	err = s.onStepUp(ctx, string(auth.ActLoanPrepayment), req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_prepay($1, $2, $3)`, loan, act, amount)
		return err
	})
	if err != nil {
		if stepUpRefused[refusedBy(err)] {
			return RepayLoanFromSavings403JSONResponse(stepUpProblem(string(auth.ActLoanPrepayment))), nil
		}
		if code, msg, ok := dbRefusal(err); ok {
			return RepayLoanFromSavings422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := s.loanPosition(ctx, loan, todayInLagos())
	if err != nil {
		return nil, err
	}
	return RepayLoanFromSavings201JSONResponse(p), nil
}
