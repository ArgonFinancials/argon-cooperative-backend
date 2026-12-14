package api

// 0072 — A SOCIETY ON ITS OWN BANK RECORDS ITS LOANS' MONEY. The treasurer or
// secretary records a loan paid from the society's bank and a repayment paid
// into it, on their own PIN. The database holds every rule; these handlers
// find the society, the loan and the recorder's post, and say what it refused.

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/argon/backend/internal/auth"
)

// recorderOn: the caller's recording post in the society, and whether the
// loan is the society's. post "" with found true: an officer without the duty.
func (s *server) recorderOn(ctx context.Context, society, loan string) (post string, found bool, err error) {
	officer, err := s.officerHere(ctx, society)
	if err != nil || !officer {
		return "", false, err
	}
	var n int
	if err := s.db.QueryRow(ctx, `SELECT count(*)::int FROM loans WHERE id = $1 AND society_id = $2`, loan, society).Scan(&n); err != nil {
		return "", false, err
	}
	if n == 0 {
		return "", false, nil
	}
	post, err = s.dutyPost(ctx, society, moneyRecorders)
	return post, true, err
}

func referenceOk(r string) (string, bool) {
	r = strings.TrimSpace(r)
	return r, r != "" && len(r) <= 100
}

func (s *server) RecordLoanDisbursement(ctx context.Context, req RecordLoanDisbursementRequestObject) (RecordLoanDisbursementResponseObject, error) {
	society, loan := req.SocietyId.String(), req.LoanId.String()
	post, found, err := s.recorderOn(ctx, society, loan)
	if err != nil {
		return nil, err
	}
	if !found {
		return RecordLoanDisbursement404JSONResponse(notFound("loan")), nil
	}
	if post == "" {
		return RecordLoanDisbursement403JSONResponse(notPermittedRecord), nil
	}
	b := req.Body
	if b == nil {
		return RecordLoanDisbursement400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	ref, ok := referenceOk(b.Reference)
	if !ok {
		return RecordLoanDisbursement400JSONResponse{Code: "bad_request", Message: "name the bank's reference or the cash receipt's number (at most 100 characters)"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActWithdrawalPayout), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_record_disbursement($1, $2, $3, $4::date, $5)`, loan, act, post, b.ValueDate.Format("2006-01-02"), ref)
		return err
	})
	if err != nil {
		if stepUpRefused[refusedBy(err)] {
			return RecordLoanDisbursement403JSONResponse(stepUpProblem(string(auth.ActWithdrawalPayout))), nil
		}
		if uniqueViolation(err) { // loan_disbursed_once (0008), a unique index
			return RecordLoanDisbursement422JSONResponse{Code: "loan_disbursed_once", Message: "this loan is already recorded as paid out"}, nil
		}
		if code, msg, ok := dbRefusal(err); ok {
			return RecordLoanDisbursement422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := s.loanPosition(ctx, loan, todayInLagos())
	if err != nil {
		return nil, err
	}
	return RecordLoanDisbursement201JSONResponse(p), nil
}

// repaymentByKey: the loan a repayment recorded under this key names; "" none.
// kind is the entry's kind, so a key already naming something else is told.
func (s *server) repaymentByKey(ctx context.Context, society, key string) (loan, kind string, err error) {
	err = s.db.QueryRow(ctx, `SELECT coalesce(loan_id::text, ''), kind::text FROM ledger_entries WHERE society_id = $1 AND client_reference = $2`,
		society, key).Scan(&loan, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return loan, kind, err
}

func (s *server) RecordLoanRepayment(ctx context.Context, req RecordLoanRepaymentRequestObject) (RecordLoanRepaymentResponseObject, error) {
	society, loan := req.SocietyId.String(), req.LoanId.String()
	post, found, err := s.recorderOn(ctx, society, loan)
	if err != nil {
		return nil, err
	}
	if !found {
		return RecordLoanRepayment404JSONResponse(notFound("loan")), nil
	}
	if post == "" {
		return RecordLoanRepayment403JSONResponse(notPermittedRecord), nil
	}
	b := req.Body
	if b == nil {
		return RecordLoanRepayment400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	key := req.Params.IdempotencyKey
	replay := func() (RecordLoanRepaymentResponseObject, bool, error) {
		first, kind, err := s.repaymentByKey(ctx, society, key)
		if err != nil || first == "" && kind == "" {
			return nil, false, err
		}
		if first != loan || kind != "loan_repayment" {
			return RecordLoanRepayment409JSONResponse{Code: "key_used", Message: "this Idempotency-Key already names another record: mint a new one for a new repayment"}, true, nil
		}
		p, err := s.loanPosition(ctx, loan, todayInLagos())
		if err != nil {
			return nil, false, err
		}
		return RecordLoanRepayment200JSONResponse(p), true, nil
	}
	if r, done, err := replay(); err != nil || done {
		return r, err
	}
	amount, ok := magnitudeOk(b.AmountKobo)
	if !ok {
		return RecordLoanRepayment400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	ref, ok := referenceOk(b.Reference)
	if !ok {
		return RecordLoanRepayment400JSONResponse{Code: "bad_request", Message: "name the bank's reference or the cash receipt's number (at most 100 characters)"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActContributionRecord), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT loan_record_repayment($1, $2, $3, $4::date, $5, $6, $7)`,
			loan, act, post, b.ValueDate.Format("2006-01-02"), amount, ref, key)
		return err
	})
	if err != nil {
		code := refusedBy(err)
		if stepUpRefused[code] {
			return RecordLoanRepayment403JSONResponse(stepUpProblem(string(auth.ActContributionRecord))), nil
		}
		if code == "contribution_recorded_once" { // a retry that raced the first
			if r, done, rerr := replay(); rerr == nil && done {
				return r, nil
			}
		}
		if code, msg, ok := dbRefusal(err); ok {
			return RecordLoanRepayment422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := s.loanPosition(ctx, loan, todayInLagos())
	if err != nil {
		return nil, err
	}
	return RecordLoanRepayment201JSONResponse(p), nil
}

// 0073: a society on its own bank records its project paid to the supplier
// from its bank, after the signatories' approval.
var projectRecordRefusals = map[string]bool{
	"project_record_own_bank": true, "project_record_needs_hold": true, "project_record_not_payee_setter": true,
	"authoriser_never_records": true, "project_record_not_future": true, "project_record_reference": true,
	"project_record_by_recorder": true,
}

func (s *server) RecordProjectPayout(ctx context.Context, req RecordProjectPayoutRequestObject) (RecordProjectPayoutResponseObject, error) {
	project := req.ProjectId.String()
	society, err := s.projectSociety(ctx, project)
	if err != nil {
		return nil, err
	}
	officer := false
	if society != "" {
		if officer, err = s.officerHere(ctx, society); err != nil {
			return nil, err
		}
	}
	if !officer {
		return RecordProjectPayout404JSONResponse(notFound("project")), nil
	}
	post, err := s.dutyPost(ctx, society, moneyRecorders)
	if err != nil {
		return nil, err
	}
	if post == "" {
		return RecordProjectPayout403JSONResponse(notPermittedRecord), nil
	}
	b := req.Body
	if b == nil {
		return RecordProjectPayout400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	ref, ok := referenceOk(b.Reference)
	if !ok {
		return RecordProjectPayout400JSONResponse{Code: "bad_request", Message: "name the bank's reference for the transfer (at most 100 characters)"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActWithdrawalPayout), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_record_payout($1, $2, $3, $4::date, $5)`, project, act, post, b.ValueDate.Format("2006-01-02"), ref)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "project_record_act_kind" || c == "project_record_same_transaction":
			return RecordProjectPayout403JSONResponse(stepUpProblem(string(auth.ActWithdrawalPayout))), nil
		case projectRecordRefusals[c]:
			return RecordProjectPayout422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	p, err := s.project(ctx, project)
	if err != nil {
		return nil, err
	}
	return RecordProjectPayout201JSONResponse(p), nil
}
