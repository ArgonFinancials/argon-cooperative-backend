//go:build tier1

// The REFERENCE for a society's bank statements over HTTP (0076): test code, not the service.
// Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	bankstmt_any_officer_uploads  the chairman (no recording post) uploads a statement
//	bankstmt_read_by_members      a member with no post reads the society's statement
//	bankstmt_out_as_in            a line out of the bank is kept as money in
//	bankstmt_refusal_500          a match to the wrong sum is answered 500, not 422 by name
package tier1

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const refStatementSelect = `
	SELECT s.id::text, s.society_id::text, s.file_name, s.period_from, s.period_to, s.uploaded_at,
	       count(l.id)::int, count(m.id)::int,
	       coalesce(sum(greatest(l.amount_kobo, 0)), 0)::bigint, coalesce(sum(greatest(-l.amount_kobo, 0)), 0)::bigint
	  FROM bank_statements s
	  LEFT JOIN bank_statement_lines l ON l.statement_id = s.id
	  LEFT JOIN bank_statement_matches m ON m.line_id = l.id AND m.undone_at IS NULL`

const refLineSelect = `SELECT line_id::text, line_no, value_date, description, reference, amount_kobo,
	matched_entry::text, suggested_entry::text, suggested_report::text FROM bank_statement_lines_of($1)`

func refUUIDPtr(p *string) *openapi_types.UUID {
	if p == nil {
		return nil
	}
	u := uuid.MustParse(*p)
	return &u
}

func refScanStatement(row pgx.Row) (api.BankStatement, error) {
	var b api.BankStatement
	var id, society string
	var from, to time.Time
	var in, out int64
	if err := row.Scan(&id, &society, &b.FileName, &from, &to, &b.UploadedAt, &b.LineCount, &b.MatchedCount, &in, &out); err != nil {
		return b, err
	}
	b.Id, b.SocietyId = uuid.MustParse(id), uuid.MustParse(society)
	b.PeriodFrom, b.PeriodTo = openapi_types.Date{Time: from}, openapi_types.Date{Time: to}
	b.InKobo, b.OutKobo = api.Magnitude(strconv.FormatInt(in, 10)), api.Magnitude(strconv.FormatInt(out, 10))
	return b, nil
}

func refScanLine(row pgx.Row) (api.BankStatementLine, error) {
	var l api.BankStatementLine
	var id string
	var day time.Time
	var amount int64
	var matched, entry, report *string
	if err := row.Scan(&id, &l.LineNo, &day, &l.Description, &l.Reference, &amount, &matched, &entry, &report); err != nil {
		return l, err
	}
	l.Id, l.ValueDate = uuid.MustParse(id), openapi_types.Date{Time: day}
	l.Direction = api.BankStatementLineDirectionIn
	if amount < 0 {
		l.Direction, amount = api.BankStatementLineDirectionOut, -amount
	}
	l.AmountKobo = api.Magnitude(strconv.FormatInt(amount, 10))
	l.MatchedEntryId, l.SuggestedEntryId, l.SuggestedReportId = refUUIDPtr(matched), refUUIDPtr(entry), refUUIDPtr(report)
	return l, nil
}

func (f *fakeAPI) refStatement(ctx context.Context, id string) (api.BankStatement, error) {
	b, err := refScanStatement(f.db.QueryRow(ctx, refStatementSelect+` WHERE s.id = $1 GROUP BY s.id`, id))
	if err != nil {
		return b, err
	}
	rows, err := f.db.Query(ctx, refLineSelect, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	lines := []api.BankStatementLine{}
	for rows.Next() {
		l, err := refScanLine(rows)
		if err != nil {
			return b, err
		}
		lines = append(lines, l)
	}
	b.Lines = &lines
	return b, rows.Err()
}

func refRefusal(err error) (string, string, bool) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23514" && pe.ConstraintName != "" {
		return pe.ConstraintName, pe.Message, true
	}
	return "", "", false
}

func (f *fakeAPI) UploadBankStatement(ctx context.Context, req api.UploadBankStatementRequestObject) (api.UploadBankStatementResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	society := req.SocietyId.String()
	if !f.officerHere(ctx, caller, society) {
		return api.UploadBankStatement404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	post := f.moneyPost(ctx, caller, society, moneyRecorders, f.brk == "bankstmt_any_officer_uploads")
	if post == "" {
		return api.UploadBankStatement403JSONResponse(moneyNotPermittedRecord), nil
	}
	if post != "treasurer" && post != "secretary" {
		post = "treasurer"
	}
	b := req.Body
	if b == nil {
		return api.UploadBankStatement400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	lines := []map[string]any{}
	for _, l := range b.Lines {
		amount, err := strconv.ParseInt(string(l.AmountKobo), 10, 64)
		if err != nil || amount < 0 {
			return api.UploadBankStatement400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
		}
		if l.Direction == api.BankStatementLineNewDirectionOut && f.brk != "bankstmt_out_as_in" {
			amount = -amount
		}
		m := map[string]any{"valueDate": l.ValueDate.Format("2006-01-02"), "description": l.Description, "amountKobo": amount}
		if l.Reference != nil {
			m["reference"] = *l.Reference
		}
		lines = append(lines, m)
	}
	js, _ := json.Marshal(lines)
	var id string
	err := f.db.QueryRow(ctx, `SELECT bank_statement_file($1, $2, $3, $4, $5::date, $6::date, $7::jsonb)::text`, caller, society, post,
		b.FileName, b.PeriodFrom.Format("2006-01-02"), b.PeriodTo.Format("2006-01-02"), string(js)).Scan(&id)
	if err != nil {
		if c, m, ok := refRefusal(err); ok {
			return api.UploadBankStatement422JSONResponse{Code: c, Message: m}, nil
		}
		return nil, err
	}
	st, err := f.refStatement(ctx, id)
	if err != nil {
		return nil, err
	}
	return api.UploadBankStatement201JSONResponse(st), nil
}

func (f *fakeAPI) ListBankStatements(ctx context.Context, req api.ListBankStatementsRequestObject) (api.ListBankStatementsResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	society := req.SocietyId.String()
	if !f.officerHere(ctx, caller, society) {
		return api.ListBankStatements404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, refStatementSelect+` WHERE s.society_id = $1 GROUP BY s.id ORDER BY s.uploaded_at DESC, s.id LIMIT 100`, society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.BankStatementList{Statements: []api.BankStatement{}}
	for rows.Next() {
		b, err := refScanStatement(rows)
		if err != nil {
			return nil, err
		}
		out.Statements = append(out.Statements, b)
	}
	return api.ListBankStatements200JSONResponse(out), rows.Err()
}

func (f *fakeAPI) GetBankStatement(ctx context.Context, req api.GetBankStatementRequestObject) (api.GetBankStatementResponseObject, error) {
	caller := ctx.Value(ctxUser{}).(string)
	var society string
	f.db.QueryRow(ctx, `SELECT society_id::text FROM bank_statements WHERE id = $1`, req.StatementId.String()).Scan(&society)
	reads := society != "" && f.officerHere(ctx, caller, society)
	if society != "" && f.brk == "bankstmt_read_by_members" {
		reads = reads || f.refInSociety(ctx, society)
	}
	if !reads {
		return api.GetBankStatement404JSONResponse{Code: "not_found", Message: "no such bank statement"}, nil
	}
	st, err := f.refStatement(ctx, req.StatementId.String())
	if err != nil {
		return nil, err
	}
	return api.GetBankStatement200JSONResponse(st), nil
}

// refLineKeeper: status 404/403, or the line's statement and the caller's post.
func (f *fakeAPI) refLineKeeper(ctx context.Context, line string) (status int, statement, post string) {
	caller := ctx.Value(ctxUser{}).(string)
	var society string
	f.db.QueryRow(ctx, `SELECT s.society_id::text, s.id::text FROM bank_statement_lines l JOIN bank_statements s ON s.id = l.statement_id WHERE l.id = $1`,
		line).Scan(&society, &statement)
	if society == "" || !f.officerHere(ctx, caller, society) {
		return 404, "", ""
	}
	post = f.moneyPost(ctx, caller, society, moneyRecorders, false)
	if post == "" {
		return 403, "", ""
	}
	return 0, statement, post
}

func (f *fakeAPI) MatchBankLine(ctx context.Context, req api.MatchBankLineRequestObject) (api.MatchBankLineResponseObject, error) {
	line := req.LineId.String()
	status, statement, post := f.refLineKeeper(ctx, line)
	switch status {
	case 404:
		return api.MatchBankLine404JSONResponse{Code: "not_found", Message: "no such statement line"}, nil
	case 403:
		return api.MatchBankLine403JSONResponse(moneyNotPermittedRecord), nil
	}
	if req.Body == nil {
		return api.MatchBankLine400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	_, err := f.db.Exec(ctx, `SELECT bank_statement_match($1, $2, $3, $4)`, ctx.Value(ctxUser{}).(string), post, line, req.Body.EntryId.String())
	if err != nil {
		if c, m, ok := refRefusal(err); ok && f.brk != "bankstmt_refusal_500" {
			return api.MatchBankLine422JSONResponse{Code: c, Message: m}, nil
		}
		return nil, err
	}
	l, err := refScanLine(f.db.QueryRow(ctx, refLineSelect+` WHERE line_id = $2`, statement, line))
	if err != nil {
		return nil, err
	}
	return api.MatchBankLine201JSONResponse(l), nil
}

func (f *fakeAPI) UnmatchBankLine(ctx context.Context, req api.UnmatchBankLineRequestObject) (api.UnmatchBankLineResponseObject, error) {
	line := req.LineId.String()
	status, statement, post := f.refLineKeeper(ctx, line)
	switch status {
	case 404:
		return api.UnmatchBankLine404JSONResponse{Code: "not_found", Message: "no such statement line"}, nil
	case 403:
		return api.UnmatchBankLine403JSONResponse(moneyNotPermittedRecord), nil
	}
	if _, err := f.db.Exec(ctx, `SELECT bank_statement_unmatch($1, $2, $3)`, ctx.Value(ctxUser{}).(string), post, line); err != nil {
		if c, m, ok := refRefusal(err); ok {
			return api.UnmatchBankLine422JSONResponse{Code: c, Message: m}, nil
		}
		return nil, err
	}
	l, err := refScanLine(f.db.QueryRow(ctx, refLineSelect+` WHERE line_id = $2`, statement, line))
	if err != nil {
		return nil, err
	}
	return api.UnmatchBankLine200JSONResponse(l), nil
}
