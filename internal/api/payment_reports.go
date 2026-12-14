package api

// 0075 — A MEMBER OF A SOCIETY ON ITS OWN BANK REPORTS A PAYMENT WITH ITS
// RECEIPT; THE TREASURER OR SECRETARY CONFIRMS OR REJECTS IT. The database
// holds every rule; these handlers find who may read and decide, and say what
// it refused by its name.

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/auth"
)

const reportSelect = `
	SELECT r.id::text, r.society_id::text, r.member_id::text, m.full_name, r.purpose, r.loan_id::text, r.amount_kobo, r.paid_on,
	       r.reference, r.receipt_type, r.reported_at, d.decision, d.decided_at, d.reason, d.entry_id::text
	  FROM payment_reports r JOIN members m ON m.id = r.member_id
	  LEFT JOIN payment_report_decisions d ON d.report_id = r.id`

func scanReport(row pgx.Row) (PaymentReport, error) {
	var p PaymentReport
	var id, society, member, purpose string
	var loan, decision, reason, entry *string
	var amount int64
	var paid time.Time
	var decided *time.Time
	if err := row.Scan(&id, &society, &member, &p.MemberName, &purpose, &loan, &amount, &paid, &p.Reference, &p.ReceiptType,
		&p.ReportedAt, &decision, &decided, &reason, &entry); err != nil {
		return p, err
	}
	p.Id, p.SocietyId, p.MemberId = uuidOf(id), uuidOf(society), uuidOf(member)
	p.Purpose = PaymentReportPurpose(purpose)
	p.LoanId = uuidPtr(loan)
	p.AmountKobo = magnitudeOf(amount)
	p.PaidOn = openapi_types.Date{Time: paid}
	p.State = PaymentReportStatePending
	if decision != nil {
		p.State = PaymentReportState(*decision)
	}
	p.DecidedAt, p.Reason, p.EntryId = decided, reason, uuidPtr(entry)
	return p, nil
}

func (s *server) reportList(ctx context.Context, where string, args ...any) (PaymentReportList, error) {
	out := PaymentReportList{Reports: []PaymentReport{}}
	rows, err := s.db.Query(ctx, reportSelect+` WHERE `+where+` ORDER BY r.reported_at DESC, r.id LIMIT 200`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanReport(rows)
		if err != nil {
			return out, err
		}
		out.Reports = append(out.Reports, p)
	}
	return out, rows.Err()
}

// readsMember: the caller is the member, or holds a post in their society.
func (s *server) readsMember(ctx context.Context, member string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members m WHERE m.id = $1 AND (m.user_id = $2 OR person_holds_post($2, m.society_id)))`,
		member, callerOf(ctx)).Scan(&ok)
	return ok, err
}

func (s *server) ReportPayment(ctx context.Context, req ReportPaymentRequestObject) (ReportPaymentResponseObject, error) {
	member := req.MemberId.String()
	var own bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, callerOf(ctx)).Scan(&own); err != nil {
		return nil, err
	}
	if !own {
		return ReportPayment404JSONResponse(notFound("member")), nil
	}
	b := req.Body
	if b == nil {
		return ReportPayment400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	amount, ok := magnitudeOk(b.AmountKobo)
	if !ok {
		return ReportPayment400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	receipt, err := base64.StdEncoding.DecodeString(b.Receipt.DataBase64)
	if err != nil {
		return ReportPayment400JSONResponse{Code: "bad_request", Message: "the receipt is not base64"}, nil
	}
	var loan *string
	if b.LoanId != nil {
		l := b.LoanId.String()
		loan = &l
	}
	var id string
	err = s.db.QueryRow(ctx, `SELECT payment_report_file($1, $2, $3, $4::uuid, $5, $6::date, $7, $8, $9)::text`,
		callerOf(ctx), member, string(b.Purpose), loan, amount, b.PaidOn.Format("2006-01-02"), strings.TrimSpace(b.Reference),
		receipt, string(b.Receipt.ContentType)).Scan(&id)
	if err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			if code == "payment_report_own" {
				return ReportPayment404JSONResponse(notFound("member")), nil
			}
			return ReportPayment422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	p, err := scanReport(s.db.QueryRow(ctx, reportSelect+` WHERE r.id = $1`, id))
	if err != nil {
		return nil, err
	}
	return ReportPayment201JSONResponse(p), nil
}

func (s *server) ListMemberPaymentReports(ctx context.Context, req ListMemberPaymentReportsRequestObject) (ListMemberPaymentReportsResponseObject, error) {
	member := req.MemberId.String()
	ok, err := s.readsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !ok {
		return ListMemberPaymentReports404JSONResponse(notFound("member")), nil
	}
	out, err := s.reportList(ctx, `r.member_id = $1`, member)
	if err != nil {
		return nil, err
	}
	return ListMemberPaymentReports200JSONResponse(out), nil
}

func (s *server) ListSocietyPaymentReports(ctx context.Context, req ListSocietyPaymentReportsRequestObject) (ListSocietyPaymentReportsResponseObject, error) {
	society := req.SocietyId.String()
	ok, err := s.officerHere(ctx, society)
	if err != nil {
		return nil, err
	}
	if !ok {
		return ListSocietyPaymentReports404JSONResponse(notFound("society")), nil
	}
	state := ""
	if req.Params.State != nil {
		state = string(*req.Params.State)
	}
	out, err := s.reportList(ctx, `r.society_id = $1 AND ($2 = '' OR coalesce(d.decision, 'pending') = $2)`, society, state)
	if err != nil {
		return nil, err
	}
	return ListSocietyPaymentReports200JSONResponse(out), nil
}

func (s *server) GetPaymentReceipt(ctx context.Context, req GetPaymentReceiptRequestObject) (GetPaymentReceiptResponseObject, error) {
	var member, kind string
	var data []byte
	err := s.db.QueryRow(ctx, `SELECT member_id::text, receipt_type, receipt FROM payment_reports WHERE id = $1`, req.ReportId.String()).Scan(&member, &kind, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return GetPaymentReceipt404JSONResponse(notFound("payment report")), nil
	}
	if err != nil {
		return nil, err
	}
	ok, err := s.readsMember(ctx, member)
	if err != nil {
		return nil, err
	}
	if !ok {
		return GetPaymentReceipt404JSONResponse(notFound("payment report")), nil
	}
	return GetPaymentReceipt200JSONResponse{ContentType: PaymentReceiptContentType(kind), DataBase64: base64.StdEncoding.EncodeToString(data)}, nil
}

// reportDecider: the report's society, and the caller's recording post in it.
// found false: no such report, or the caller is no officer of its society.
func (s *server) reportDecider(ctx context.Context, report string) (post string, found bool, err error) {
	var society string
	err = s.db.QueryRow(ctx, `SELECT society_id::text FROM payment_reports WHERE id = $1`, report).Scan(&society)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	officer, err := s.officerHere(ctx, society)
	if err != nil || !officer {
		return "", false, err
	}
	post, err = s.dutyPost(ctx, society, moneyRecorders)
	return post, true, err
}

var reportDecisionRefusals = map[string]bool{
	"payment_report_not_reporters": true, "payment_report_once": true, "payment_report_says_why": true,
	"payment_report_by_recorder": true, "loan_record_not_guarantors": true, "loan_record_not_borrowers": true,
	"loan_record_within_owed": true, "loan_written_off": true, "contribution_not_recorded_by_beneficiary": true,
}

// decideReport: confirm (reason nil) or reject, on the caller's own PIN.
func (s *server) decideReport(ctx context.Context, report, post, proof string, reason *string) (refusal *Problem, stepUp bool, err error) {
	err = s.onStepUp(ctx, string(auth.ActContributionRecord), proof, func(x pgx.Tx, act string) error {
		if reason == nil {
			_, err := x.Exec(ctx, `SELECT payment_report_confirm($1, $2, $3)`, report, act, post)
			return err
		}
		_, err := x.Exec(ctx, `SELECT payment_report_reject($1, $2, $3, $4)`, report, act, post, strings.TrimSpace(*reason))
		return err
	})
	if err == nil {
		return nil, false, nil
	}
	c := refusedBy(err)
	if stepUpRefused[c] || c == "payment_report_act" {
		return nil, true, nil
	}
	if reportDecisionRefusals[c] {
		return &Problem{Code: c, Message: dbMessage(err)}, false, nil
	}
	return nil, false, err
}

func (s *server) ConfirmPaymentReport(ctx context.Context, req ConfirmPaymentReportRequestObject) (ConfirmPaymentReportResponseObject, error) {
	report := req.ReportId.String()
	post, found, err := s.reportDecider(ctx, report)
	if err != nil {
		return nil, err
	}
	if !found {
		return ConfirmPaymentReport404JSONResponse(notFound("payment report")), nil
	}
	if post == "" {
		return ConfirmPaymentReport403JSONResponse(notPermittedRecord), nil
	}
	if req.Body == nil {
		return ConfirmPaymentReport400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	refusal, stepUp, err := s.decideReport(ctx, report, post, req.Body.PinProofId.String(), nil)
	switch {
	case err != nil:
		return nil, err
	case stepUp:
		return ConfirmPaymentReport403JSONResponse(stepUpProblem(string(auth.ActContributionRecord))), nil
	case refusal != nil:
		return ConfirmPaymentReport422JSONResponse(*refusal), nil
	}
	p, err := scanReport(s.db.QueryRow(ctx, reportSelect+` WHERE r.id = $1`, report))
	if err != nil {
		return nil, err
	}
	return ConfirmPaymentReport201JSONResponse(p), nil
}

func (s *server) RejectPaymentReport(ctx context.Context, req RejectPaymentReportRequestObject) (RejectPaymentReportResponseObject, error) {
	report := req.ReportId.String()
	post, found, err := s.reportDecider(ctx, report)
	if err != nil {
		return nil, err
	}
	if !found {
		return RejectPaymentReport404JSONResponse(notFound("payment report")), nil
	}
	if post == "" {
		return RejectPaymentReport403JSONResponse(notPermittedRecord), nil
	}
	b := req.Body
	if b == nil {
		return RejectPaymentReport400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	refusal, stepUp, err := s.decideReport(ctx, report, post, b.PinProofId.String(), &b.Reason)
	switch {
	case err != nil:
		return nil, err
	case stepUp:
		return RejectPaymentReport403JSONResponse(stepUpProblem(string(auth.ActContributionRecord))), nil
	case refusal != nil:
		return RejectPaymentReport422JSONResponse(*refusal), nil
	}
	p, err := scanReport(s.db.QueryRow(ctx, reportSelect+` WHERE r.id = $1`, report))
	if err != nil {
		return nil, err
	}
	return RejectPaymentReport201JSONResponse(p), nil
}
