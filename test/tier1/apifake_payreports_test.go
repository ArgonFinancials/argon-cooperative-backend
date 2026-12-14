//go:build tier1

// The REFERENCE for members' payment reports over HTTP (0075): test code, not the service.
// Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	payrep_any_officer_decides  a chairman (no recording post) confirms a report
//	payrep_receipt_to_anyone    another member of the society reads a member's receipt
//	payrep_list_to_members      a member with no post lists the whole society's reports
//	payrep_refusal_500          a second decision is answered 500, not 422 by name
package tier1

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const refReportSelect = `
	SELECT r.id::text, r.society_id::text, r.member_id::text, m.full_name, r.purpose, r.loan_id::text, r.amount_kobo, r.paid_on,
	       r.reference, r.receipt_type, r.reported_at, d.decision, d.decided_at, d.reason, d.entry_id::text
	  FROM payment_reports r JOIN members m ON m.id = r.member_id
	  LEFT JOIN payment_report_decisions d ON d.report_id = r.id`

func refScanReport(row pgx.Row) (api.PaymentReport, error) {
	var p api.PaymentReport
	var id, society, member, purpose string
	var loan, decision, reason, entry *string
	var amount int64
	var paid time.Time
	var decided *time.Time
	if err := row.Scan(&id, &society, &member, &p.MemberName, &purpose, &loan, &amount, &paid, &p.Reference, &p.ReceiptType,
		&p.ReportedAt, &decision, &decided, &reason, &entry); err != nil {
		return p, err
	}
	p.Id, p.SocietyId, p.MemberId = uuid.MustParse(id), uuid.MustParse(society), uuid.MustParse(member)
	p.Purpose = api.PaymentReportPurpose(purpose)
	if loan != nil {
		l := uuid.MustParse(*loan)
		p.LoanId = &l
	}
	p.AmountKobo = api.Magnitude(strconv.FormatInt(amount, 10))
	p.PaidOn = openapi_types.Date{Time: paid}
	p.State = api.PaymentReportStatePending
	if decision != nil {
		p.State = api.PaymentReportState(*decision)
	}
	p.DecidedAt, p.Reason = decided, reason
	if entry != nil {
		e := uuid.MustParse(*entry)
		p.EntryId = &e
	}
	return p, nil
}

func (f *fakeAPI) refReports(ctx context.Context, where string, args ...any) (api.PaymentReportList, error) {
	out := api.PaymentReportList{Reports: []api.PaymentReport{}}
	rows, err := f.db.Query(ctx, refReportSelect+` WHERE `+where+` ORDER BY r.reported_at DESC, r.id LIMIT 200`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := refScanReport(rows)
		if err != nil {
			return out, err
		}
		out.Reports = append(out.Reports, p)
	}
	return out, rows.Err()
}

// refReadsMember: the caller is the member, or an officer of their society.
func (f *fakeAPI) refReadsMember(ctx context.Context, caller, member string) bool {
	var own bool
	var society string
	if f.db.QueryRow(ctx, `SELECT user_id IS NOT DISTINCT FROM $2::uuid, society_id::text FROM members WHERE id = $1`, member, caller).Scan(&own, &society) != nil {
		return false
	}
	return own || f.officerHere(ctx, caller, society)
}

func (f *fakeAPI) ReportPayment(ctx context.Context, req api.ReportPaymentRequestObject) (api.ReportPaymentResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	member := req.MemberId.String()
	var own bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE id = $1 AND user_id = $2)`, member, caller).Scan(&own)
	if !own {
		return api.ReportPayment404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	b := req.Body
	if b == nil {
		return api.ReportPayment400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	amount, err := strconv.ParseInt(string(b.AmountKobo), 10, 64)
	if err != nil || amount < 0 {
		return api.ReportPayment400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
	}
	receipt, err := base64.StdEncoding.DecodeString(b.Receipt.DataBase64)
	if err != nil {
		return api.ReportPayment400JSONResponse{Code: "bad_request", Message: "the receipt is not base64"}, nil
	}
	var loan *string
	if b.LoanId != nil {
		l := b.LoanId.String()
		loan = &l
	}
	var id string
	err = f.db.QueryRow(ctx, `SELECT payment_report_file($1, $2, $3, $4::uuid, $5, $6::date, $7, $8, $9)::text`,
		caller, member, string(b.Purpose), loan, amount, b.PaidOn.Format("2006-01-02"), b.Reference, receipt, string(b.Receipt.ContentType)).Scan(&id)
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.ConstraintName != "" {
			return api.ReportPayment422JSONResponse{Code: pe.ConstraintName, Message: pe.Message}, nil
		}
		return nil, err
	}
	p, err := refScanReport(f.db.QueryRow(ctx, refReportSelect+` WHERE r.id = $1`, id))
	if err != nil {
		return nil, err
	}
	return api.ReportPayment201JSONResponse(p), nil
}

func (f *fakeAPI) ListMemberPaymentReports(ctx context.Context, req api.ListMemberPaymentReportsRequestObject) (api.ListMemberPaymentReportsResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	member := req.MemberId.String()
	if !f.refReadsMember(ctx, caller, member) {
		return api.ListMemberPaymentReports404JSONResponse{Code: "not_found", Message: "no such member"}, nil
	}
	out, err := f.refReports(ctx, `r.member_id = $1`, member)
	if err != nil {
		return nil, err
	}
	return api.ListMemberPaymentReports200JSONResponse(out), nil
}

func (f *fakeAPI) ListSocietyPaymentReports(ctx context.Context, req api.ListSocietyPaymentReportsRequestObject) (api.ListSocietyPaymentReportsResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	society := req.SocietyId.String()
	reads := f.officerHere(ctx, caller, society)
	if f.brk == "payrep_list_to_members" {
		reads = reads || f.refInSociety(ctx, society)
	}
	if !reads {
		return api.ListSocietyPaymentReports404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	state := ""
	if req.Params.State != nil {
		state = string(*req.Params.State)
	}
	out, err := f.refReports(ctx, `r.society_id = $1 AND ($2 = '' OR coalesce(d.decision, 'pending') = $2)`, society, state)
	if err != nil {
		return nil, err
	}
	return api.ListSocietyPaymentReports200JSONResponse(out), nil
}

func (f *fakeAPI) GetPaymentReceipt(ctx context.Context, req api.GetPaymentReceiptRequestObject) (api.GetPaymentReceiptResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	var member, society, kind string
	var data []byte
	err := f.db.QueryRow(ctx, `SELECT member_id::text, society_id::text, receipt_type, receipt FROM payment_reports WHERE id = $1`,
		req.ReportId.String()).Scan(&member, &society, &kind, &data)
	reads := err == nil && f.refReadsMember(ctx, caller, member)
	if err == nil && f.brk == "payrep_receipt_to_anyone" {
		reads = reads || f.refInSociety(ctx, society)
	}
	if !reads {
		return api.GetPaymentReceipt404JSONResponse{Code: "not_found", Message: "no such payment report"}, nil
	}
	return api.GetPaymentReceipt200JSONResponse{ContentType: api.PaymentReceiptContentType(kind), DataBase64: base64.StdEncoding.EncodeToString(data)}, nil
}

// refDecide: confirm (reason nil) or reject; a nil response means it was done.
func (f *fakeAPI) refDecide(ctx context.Context, report, proof string, reason *string) (status int, p api.Problem, err error) {
	caller := ctx.Value(ctxUser{}).(string)
	var society string
	f.db.QueryRow(ctx, `SELECT society_id::text FROM payment_reports WHERE id = $1`, report).Scan(&society)
	if society == "" || !f.officerHere(ctx, caller, society) {
		return 404, api.Problem{Code: "not_found", Message: "no such payment report"}, nil
	}
	post := f.moneyPost(ctx, caller, society, moneyRecorders, f.brk == "payrep_any_officer_decides")
	if post == "" {
		return 403, moneyNotPermittedRecord, nil
	}
	if post != "treasurer" && post != "secretary" {
		post = "treasurer"
	}
	err = f.onAct(ctx, "contribution_record", proof, func(x pgx.Tx, act string) error {
		if reason == nil {
			_, err := x.Exec(ctx, `SELECT payment_report_confirm($1, $2, $3)`, report, act, post)
			return err
		}
		_, err := x.Exec(ctx, `SELECT payment_report_reject($1, $2, $3, $4)`, report, act, post, *reason)
		return err
	})
	if err == nil {
		return 0, p, nil
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.ConstraintName == "" {
		return 0, p, err
	}
	switch c := pe.ConstraintName; c {
	case "act_needs_pin_proof", "act_proof_for_this_act", "proof_minted_elsewhere", "payment_report_act":
		return 403, stepUpNeeded("contribution_record"), nil
	default:
		if f.brk == "payrep_refusal_500" {
			return 0, p, err
		}
		return 422, api.Problem{Code: c, Message: pe.Message}, nil
	}
}

func (f *fakeAPI) ConfirmPaymentReport(ctx context.Context, req api.ConfirmPaymentReportRequestObject) (api.ConfirmPaymentReportResponseObject, error) {
	if req.Body == nil {
		return api.ConfirmPaymentReport400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	status, p, err := f.refDecide(ctx, req.ReportId.String(), req.Body.PinProofId.String(), nil)
	switch {
	case err != nil:
		return nil, err
	case status == 404:
		return api.ConfirmPaymentReport404JSONResponse(p), nil
	case status == 403:
		return api.ConfirmPaymentReport403JSONResponse(p), nil
	case status == 422:
		return api.ConfirmPaymentReport422JSONResponse(p), nil
	}
	r, err := refScanReport(f.db.QueryRow(ctx, refReportSelect+` WHERE r.id = $1`, req.ReportId.String()))
	if err != nil {
		return nil, err
	}
	return api.ConfirmPaymentReport201JSONResponse(r), nil
}

func (f *fakeAPI) RejectPaymentReport(ctx context.Context, req api.RejectPaymentReportRequestObject) (api.RejectPaymentReportResponseObject, error) {
	if req.Body == nil {
		return api.RejectPaymentReport400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	status, p, err := f.refDecide(ctx, req.ReportId.String(), req.Body.PinProofId.String(), &req.Body.Reason)
	switch {
	case err != nil:
		return nil, err
	case status == 404:
		return api.RejectPaymentReport404JSONResponse(p), nil
	case status == 403:
		return api.RejectPaymentReport403JSONResponse(p), nil
	case status == 422:
		return api.RejectPaymentReport422JSONResponse(p), nil
	}
	r, err := refScanReport(f.db.QueryRow(ctx, refReportSelect+` WHERE r.id = $1`, req.ReportId.String()))
	if err != nil {
		return nil, err
	}
	return api.RejectPaymentReport201JSONResponse(r), nil
}
