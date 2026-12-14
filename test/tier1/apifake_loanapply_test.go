//go:build tier1

// The reference for a member's loan from application to repayment (0061),
// with its breaks (ARGON_TEST_API_FAKE):
//
//	products_anyones          the products listed to someone with no record or post in the society
//	apply_due_today           the schedule starts today, not a month after
//	apply_refusal_500         the database's refusal of an application not shown by name
//	asks_everyones            the guarantee requests list every member's, not the caller's
//	guarantee_unasked_found   a member not asked reaches the database (422), not 404
//	guarantee_twice           a second guarantee by the same member not answered 409
//	disburse_anyones          a member other than the borrower raises the disbursement request
//	disburse_twice            a second disbursement request raised while one is open
//	repay_anyones             a member other than the borrower reaches the database (422), not 404
//	repay_refusal_500         the database's refusal of a repayment not shown by name
package tier1

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/argon/backend/internal/api"
)

func refDBRefusal(err error) (string, string, bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName != "" {
		return pe.ConstraintName, pe.Message, true
	}
	return "", "", false
}

func refToday() time.Time {
	y, m, d := time.Now().In(time.FixedZone("WAT", 3600)).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (f *fakeAPI) onAct(ctx context.Context, kind, proof string, write func(pgx.Tx, string) error) error {
	return pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		var act string
		if err := x.QueryRow(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ($1, $2, $3) RETURNING id`,
			kind, ctx.Value(ctxUser{}).(string), proof).Scan(&act); err != nil {
			return err
		}
		return write(x, act)
	})
}

func stepUpNeeded(act string) api.Problem {
	return api.Problem{Code: "step_up_required", Message: "a PIN step-up for " + act + " is required"}
}

func (f *fakeAPI) ListLoanProducts(ctx context.Context, req api.ListLoanProductsRequestObject) (api.ListLoanProductsResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	var in bool
	if err := f.db.QueryRow(ctx, `SELECT person_holds_post($1, $2) OR EXISTS (SELECT 1 FROM members WHERE user_id = $1 AND society_id = $2)`,
		caller, req.SocietyId).Scan(&in); err != nil {
		return nil, err
	}
	if !in && f.brk != "products_anyones" {
		return api.ListLoanProducts404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, `SELECT id, code, name, max_term_months, guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment
		FROM loan_products WHERE society_id = $1 ORDER BY code`, req.SocietyId)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.LoanProduct, error) {
		var p api.LoanProduct
		err := r.Scan(&p.Id, &p.Code, &p.Name, &p.MaxTermMonths, &p.GuarantorsRequired, &p.SavingsMultiplePct, &p.InterestRateBp, &p.AllowsPrepayment)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []api.LoanProduct{}
	}
	return api.ListLoanProducts200JSONResponse{Products: out}, nil
}

func (f *fakeAPI) ApplyForLoan(ctx context.Context, req api.ApplyForLoanRequestObject) (api.ApplyForLoanResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	b := req.Body
	if b == nil {
		return api.ApplyForLoan400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	principal, ok := new(big.Int).SetString(string(b.PrincipalKobo), 10)
	if !ok || principal.Sign() <= 0 || b.TermMonths < 1 || b.Purpose == "" {
		return api.ApplyForLoan400JSONResponse{Code: "bad_request", Message: "a principal above zero, a term and a purpose"}, nil
	}
	var member string
	err := f.db.QueryRow(ctx, `SELECT id::text FROM members WHERE user_id = $1 AND society_id = $2`, caller, req.SocietyId).Scan(&member)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ApplyForLoan404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	if err != nil {
		return nil, err
	}
	var rate int64
	err = f.db.QueryRow(ctx, `SELECT interest_rate_bp FROM loan_products WHERE id = $1 AND society_id = $2`, b.ProductId, req.SocietyId).Scan(&rate)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ApplyForLoan404JSONResponse{Code: "not_found", Message: "no such product"}, nil
	}
	if err != nil {
		return nil, err
	}
	// The schedule: monthly from a month after today; equal principal parts;
	// interest so far = floor(principal so far x I / P).
	P := principal.Int64()
	I := new(big.Int).Div(new(big.Int).Mul(principal, big.NewInt(rate)), big.NewInt(10000))
	from := refToday()
	first := 1
	if f.brk == "apply_due_today" {
		first = 0
	}
	var loan string
	err = f.onAct(ctx, "loan_application", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		if err := x.QueryRow(ctx, `INSERT INTO loans (society_id, member_id, product_id, principal_kobo, term_months, purpose,
			guarantors_required, savings_multiple_pct, interest_rate_bp, allows_prepayment, act_id)
			SELECT $1, $2, p.id, $4, $5, $6, p.guarantors_required, p.savings_multiple_pct, p.interest_rate_bp, p.allows_prepayment, $7
			  FROM loan_products p WHERE p.id = $3 RETURNING id::text`,
			req.SocietyId, member, b.ProductId, P, b.TermMonths, b.Purpose, act).Scan(&loan); err != nil {
			return err
		}
		each := P / int64(b.TermMonths)
		var soFar, interestSoFar int64
		for k := 0; k < b.TermMonths; k++ {
			part := each
			if k == b.TermMonths-1 {
				part = P - each*int64(b.TermMonths-1)
			}
			soFar += part
			cum := new(big.Int).Div(new(big.Int).Mul(big.NewInt(soFar), I), principal).Int64()
			if _, err := x.Exec(ctx, `INSERT INTO loan_instalments (loan_id, n, due_on, amount_kobo, interest_kobo) VALUES ($1, $2, $3, $4, $5)`,
				loan, k+1, from.AddDate(0, k+first, 0), part, cum-interestSoFar); err != nil {
				return err
			}
			interestSoFar = cum
		}
		for _, g := range b.GuarantorMemberIds {
			if _, err := x.Exec(ctx, `INSERT INTO loan_guarantor_asks (loan_id, member_id) VALUES ($1, $2)`, loan, g); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c := pgConstraint(err)
		if lockStepUpRefused[c] {
			return api.ApplyForLoan403JSONResponse(stepUpNeeded("loan_application")), nil
		}
		if code, msg, ok := refDBRefusal(err); ok && f.brk != "apply_refusal_500" {
			return api.ApplyForLoan422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := f.loanPosition(ctx, loan, refToday())
	if err != nil {
		return nil, err
	}
	return api.ApplyForLoan201JSONResponse(p), nil
}

func (f *fakeAPI) ListOwnGuaranteeRequests(ctx context.Context, _ api.ListOwnGuaranteeRequestsRequestObject) (api.ListOwnGuaranteeRequestsResponseObject, error) {
	who := `me.user_id = $1`
	if f.brk == "asks_everyones" {
		who = `$1::uuid IS NOT NULL`
	}
	rows, err := f.db.Query(ctx, `SELECT l.id, l.society_id, coalesce(u.full_name, bm.full_name), p.name, l.principal_kobo::text, l.term_months, l.purpose, k.at,
		       EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_member_id = me.id
		                  AND NOT EXISTS (SELECT 1 FROM loan_guarantee_withdrawals w WHERE w.guarantee_id = g.id))
		  FROM members me JOIN loan_guarantor_asks k ON k.member_id = me.id
		  JOIN loans l ON l.id = k.loan_id JOIN loan_products p ON p.id = l.product_id
		  JOIN members bm ON bm.id = l.member_id LEFT JOIN users u ON u.id = bm.user_id
		 WHERE `+who+` ORDER BY k.at DESC, l.id`, ctx.Value(ctxUser{}).(string))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.GuaranteeRequest, error) {
		var g api.GuaranteeRequest
		err := r.Scan(&g.LoanId, &g.SocietyId, &g.BorrowerName, &g.ProductName, &g.PrincipalKobo, &g.TermMonths, &g.Purpose, &g.AskedAt, &g.Guaranteed)
		return g, err
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []api.GuaranteeRequest{}
	}
	return api.ListOwnGuaranteeRequests200JSONResponse{Requests: out}, nil
}

func (f *fakeAPI) GuaranteeLoan(ctx context.Context, req api.GuaranteeLoanRequestObject) (api.GuaranteeLoanResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	if req.Body == nil {
		return api.GuaranteeLoan400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	asked := `JOIN loan_guarantor_asks k ON k.member_id = me.id AND k.loan_id = l.id`
	if f.brk == "guarantee_unasked_found" {
		asked = ``
	}
	var member string
	var already bool
	err := f.db.QueryRow(ctx, `SELECT me.id::text, EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_member_id = me.id
		                  AND NOT EXISTS (SELECT 1 FROM loan_guarantee_withdrawals w WHERE w.guarantee_id = g.id))
		  FROM loans l JOIN members me ON me.society_id = l.society_id `+asked+` WHERE l.id = $1 AND me.user_id = $2`,
		req.LoanId, caller).Scan(&member, &already)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.GuaranteeLoan404JSONResponse{Code: "not_found", Message: "no such loan"}, nil
	}
	if err != nil {
		return nil, err
	}
	if already && f.brk != "guarantee_twice" {
		return api.GuaranteeLoan409JSONResponse{Code: "guaranteed_already", Message: "you have guaranteed this loan"}, nil
	}
	err = f.onAct(ctx, "guarantee", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO loan_guarantees (loan_id, guarantor_member_id, guarantor_user_id, act_id) VALUES ($1, $2, $3, $4)`,
			req.LoanId, member, caller, act)
		return err
	})
	if err != nil {
		if lockStepUpRefused[pgConstraint(err)] {
			return api.GuaranteeLoan403JSONResponse(stepUpNeeded("guarantee")), nil
		}
		if code, msg, ok := refDBRefusal(err); ok {
			return api.GuaranteeLoan422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	return api.GuaranteeLoan204Response{}, nil
}

func (f *fakeAPI) refBorrowersLoan(ctx context.Context, loan string, anyone bool) (society, member string, err error) {
	who := `m.user_id = $2`
	if anyone {
		who = `$2::uuid IS NOT NULL`
	}
	err = f.db.QueryRow(ctx, `SELECT l.society_id::text, l.member_id::text FROM loans l JOIN members m ON m.id = l.member_id
		WHERE l.id = $1 AND `+who, loan, ctx.Value(ctxUser{}).(string)).Scan(&society, &member)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return society, member, err
}

func (f *fakeAPI) RequestLoanDisbursement(ctx context.Context, req api.RequestLoanDisbursementRequestObject) (api.RequestLoanDisbursementResponseObject, error) {
	loan := req.LoanId.String()
	society, member, err := f.refBorrowersLoan(ctx, loan, f.brk == "disburse_anyones")
	if err != nil {
		return nil, err
	}
	if society == "" {
		return api.RequestLoanDisbursement404JSONResponse{Code: "not_found", Message: "no such loan"}, nil
	}
	var open bool
	var quorum *int
	if err := f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM approval_requests WHERE loan_id = $1 AND kind = 'loan_disbursement'
		  AND approval_status(id) IN ('awaiting', 'approved')), (SELECT CASE WHEN withdrawal_request_days IS NULL THEN NULL ELSE withdrawal_signatures_required END FROM societies WHERE id = $2)`,
		loan, society).Scan(&open, &quorum); err != nil {
		return nil, err
	}
	if open && f.brk != "disburse_twice" {
		return api.RequestLoanDisbursement409JSONResponse{Code: "requested_already", Message: "already with the signatories"}, nil
	}
	if quorum == nil {
		return api.RequestLoanDisbursement422JSONResponse{Code: "not_configured", Message: "no withdrawal quorum"}, nil
	}
	_, err = f.db.Exec(ctx, `INSERT INTO approval_requests (society_id, reference, member_id, kind, amount_kobo, required, expires_at, loan_id, raised_by_user_id)
		SELECT $1, 'LOAN-' || $3::text || '-' || (SELECT count(*) + 1 FROM approval_requests WHERE loan_id = $3::uuid), $2, 'loan_disbursement', l.principal_kobo, $4,
		       now() + make_interval(days => (SELECT withdrawal_request_days FROM societies WHERE id = $1)), l.id, $5
		  FROM loans l WHERE l.id = $3::uuid`, society, member, loan, *quorum, ctx.Value(ctxUser{}).(string))
	if err != nil {
		if code, msg, ok := refDBRefusal(err); ok {
			return api.RequestLoanDisbursement422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := f.loanPosition(ctx, loan, refToday())
	if err != nil {
		return nil, err
	}
	return api.RequestLoanDisbursement201JSONResponse(p), nil
}

func (f *fakeAPI) RepayLoanFromSavings(ctx context.Context, req api.RepayLoanFromSavingsRequestObject) (api.RepayLoanFromSavingsResponseObject, error) {
	if req.Body == nil {
		return api.RepayLoanFromSavings400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	amount, ok := new(big.Int).SetString(string(req.Body.AmountKobo), 10)
	if !ok || amount.Sign() < 0 {
		return api.RepayLoanFromSavings400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	loan := req.LoanId.String()
	society, _, err := f.refBorrowersLoan(ctx, loan, f.brk == "repay_anyones")
	if err != nil {
		return nil, err
	}
	if society == "" {
		return api.RepayLoanFromSavings404JSONResponse{Code: "not_found", Message: "no such loan"}, nil
	}
	err = f.onAct(ctx, "loan_prepayment", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_prepay($1, $2, $3)`, loan, act, amount.Int64())
		return err
	})
	if err != nil {
		if lockStepUpRefused[pgConstraint(err)] {
			return api.RepayLoanFromSavings403JSONResponse(stepUpNeeded("loan_prepayment")), nil
		}
		if code, msg, ok := refDBRefusal(err); ok && f.brk != "repay_refusal_500" {
			return api.RepayLoanFromSavings422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := f.loanPosition(ctx, loan, refToday())
	if err != nil {
		return nil, err
	}
	return api.RepayLoanFromSavings201JSONResponse(p), nil
}

// ---- 0072: a society on its own bank records its loans' money ------------------------
//
//	own_loan_any_officer_records   any officer records, the chairman too: no duty asked
//	own_loan_retry_records_twice   the Idempotency-Key is not looked up: a retry is recorded again
//	own_loan_refusal_500           the database's refusal is a 500, not a 422 by name

func (f *fakeAPI) ownLoanRecorder(ctx context.Context, society, loan string) (post string, found bool) {
	caller := ctx.Value(ctxUser{}).(string)
	if !f.officerHere(ctx, caller, society) {
		return "", false
	}
	var n int
	f.db.QueryRow(ctx, `SELECT count(*)::int FROM loans WHERE id = $1 AND society_id = $2`, loan, society).Scan(&n)
	if n == 0 {
		return "", false
	}
	return f.moneyPost(ctx, caller, society, moneyRecorders, f.brk == "own_loan_any_officer_records"), true
}

func (f *fakeAPI) RecordLoanDisbursement(ctx context.Context, req api.RecordLoanDisbursementRequestObject) (api.RecordLoanDisbursementResponseObject, error) {
	society, loan := req.SocietyId.String(), req.LoanId.String()
	post, found := f.ownLoanRecorder(ctx, society, loan)
	if !found {
		return api.RecordLoanDisbursement404JSONResponse{Code: "not_found", Message: "no such loan"}, nil
	}
	if post == "" {
		return api.RecordLoanDisbursement403JSONResponse(moneyNotPermittedRecord), nil
	}
	b := req.Body
	if b == nil || strings.TrimSpace(b.Reference) == "" {
		return api.RecordLoanDisbursement400JSONResponse{Code: "bad_request", Message: "a reference is required"}, nil
	}
	if post != "treasurer" && post != "secretary" { // the break's chairman: the database asks the post
		post = "treasurer"
	}
	err := f.onAct(ctx, "withdrawal_payout", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_record_disbursement($1, $2, $3, $4::date, $5)`, loan, act, post, b.ValueDate.Format("2006-01-02"), strings.TrimSpace(b.Reference))
		return err
	})
	if err != nil {
		if lockStepUpRefused[pgConstraint(err)] {
			return api.RecordLoanDisbursement403JSONResponse(stepUpNeeded("withdrawal_payout")), nil
		}
		if pgConstraint(err) == "loan_disbursed_once" || strings.Contains(err.Error(), "loan_disbursed_once") {
			return api.RecordLoanDisbursement422JSONResponse{Code: "loan_disbursed_once", Message: "already recorded as paid out"}, nil
		}
		if code, msg, ok := refDBRefusal(err); ok && f.brk != "own_loan_refusal_500" {
			return api.RecordLoanDisbursement422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := f.loanPosition(ctx, loan, refToday())
	if err != nil {
		return nil, err
	}
	return api.RecordLoanDisbursement201JSONResponse(p), nil
}

func (f *fakeAPI) RecordLoanRepayment(ctx context.Context, req api.RecordLoanRepaymentRequestObject) (api.RecordLoanRepaymentResponseObject, error) {
	society, loan := req.SocietyId.String(), req.LoanId.String()
	post, found := f.ownLoanRecorder(ctx, society, loan)
	if !found {
		return api.RecordLoanRepayment404JSONResponse{Code: "not_found", Message: "no such loan"}, nil
	}
	if post == "" {
		return api.RecordLoanRepayment403JSONResponse(moneyNotPermittedRecord), nil
	}
	b := req.Body
	if b == nil || strings.TrimSpace(b.Reference) == "" {
		return api.RecordLoanRepayment400JSONResponse{Code: "bad_request", Message: "a reference is required"}, nil
	}
	key := req.Params.IdempotencyKey
	if f.brk == "own_loan_retry_records_twice" {
		key += "-" + digest()[:8]
	}
	var seen string
	f.db.QueryRow(ctx, `SELECT coalesce(loan_id::text, '-') FROM ledger_entries WHERE society_id = $1 AND client_reference = $2`, society, key).Scan(&seen)
	if seen != "" {
		if seen != loan {
			return api.RecordLoanRepayment409JSONResponse{Code: "key_used", Message: "this key names another record"}, nil
		}
		p, err := f.loanPosition(ctx, loan, refToday())
		if err != nil {
			return nil, err
		}
		return api.RecordLoanRepayment200JSONResponse(p), nil
	}
	amount, ok := magnitude(b.AmountKobo)
	if !ok {
		return api.RecordLoanRepayment400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	if post != "treasurer" && post != "secretary" {
		post = "treasurer"
	}
	err := f.onAct(ctx, "contribution_record", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_record_repayment($1, $2, $3, $4::date, $5, $6, $7)`,
			loan, act, post, b.ValueDate.Format("2006-01-02"), amount, strings.TrimSpace(b.Reference), key)
		return err
	})
	if err != nil {
		if lockStepUpRefused[pgConstraint(err)] {
			return api.RecordLoanRepayment403JSONResponse(stepUpNeeded("contribution_record")), nil
		}
		if code, msg, ok := refDBRefusal(err); ok && f.brk != "own_loan_refusal_500" {
			return api.RecordLoanRepayment422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := f.loanPosition(ctx, loan, refToday())
	if err != nil {
		return nil, err
	}
	return api.RecordLoanRepayment201JSONResponse(p), nil
}
