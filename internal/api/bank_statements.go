package api

// 0076 — A SOCIETY ON ITS OWN BANK UPLOADS ITS BANK STATEMENT AND MATCHES ITS
// LINES TO ITS BOOKS. The database holds every rule and suggests what explains
// each line; these handlers find who may read and keep it, and say what it
// refused by its name.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

const statementSelect = `
	SELECT s.id::text, s.society_id::text, s.file_name, s.period_from, s.period_to, s.uploaded_at,
	       count(l.id)::int, count(m.id)::int,
	       coalesce(sum(greatest(l.amount_kobo, 0)), 0)::bigint, coalesce(sum(greatest(-l.amount_kobo, 0)), 0)::bigint
	  FROM bank_statements s
	  LEFT JOIN bank_statement_lines l ON l.statement_id = s.id
	  LEFT JOIN bank_statement_matches m ON m.line_id = l.id AND m.undone_at IS NULL`

func scanStatement(row pgx.Row) (BankStatement, error) {
	var b BankStatement
	var id, society string
	var from, to time.Time
	var in, out int64
	if err := row.Scan(&id, &society, &b.FileName, &from, &to, &b.UploadedAt, &b.LineCount, &b.MatchedCount, &in, &out); err != nil {
		return b, err
	}
	b.Id, b.SocietyId = uuidOf(id), uuidOf(society)
	b.PeriodFrom, b.PeriodTo = openapi_types.Date{Time: from}, openapi_types.Date{Time: to}
	b.InKobo, b.OutKobo = magnitudeOf(in), magnitudeOf(out)
	return b, nil
}

const lineSelect = `SELECT line_id::text, line_no, value_date, description, reference, amount_kobo,
	matched_entry::text, suggested_entry::text, suggested_report::text FROM bank_statement_lines_of($1)`

func scanLine(row pgx.Row) (BankStatementLine, error) {
	var l BankStatementLine
	var id string
	var day time.Time
	var amount int64
	var matched, entry, report *string
	if err := row.Scan(&id, &l.LineNo, &day, &l.Description, &l.Reference, &amount, &matched, &entry, &report); err != nil {
		return l, err
	}
	l.Id, l.ValueDate = uuidOf(id), openapi_types.Date{Time: day}
	l.Direction = BankStatementLineDirectionIn
	if amount < 0 {
		l.Direction, amount = BankStatementLineDirectionOut, -amount
	}
	l.AmountKobo = magnitudeOf(amount)
	l.MatchedEntryId, l.SuggestedEntryId, l.SuggestedReportId = uuidPtr(matched), uuidPtr(entry), uuidPtr(report)
	return l, nil
}

// statement: one statement with its lines.
func (s *server) statement(ctx context.Context, id string) (BankStatement, error) {
	b, err := scanStatement(s.db.QueryRow(ctx, statementSelect+` WHERE s.id = $1 GROUP BY s.id`, id))
	if err != nil {
		return b, err
	}
	rows, err := s.db.Query(ctx, lineSelect, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	lines := []BankStatementLine{}
	for rows.Next() {
		l, err := scanLine(rows)
		if err != nil {
			return b, err
		}
		lines = append(lines, l)
	}
	b.Lines = &lines
	return b, rows.Err()
}

func (s *server) UploadBankStatement(ctx context.Context, req UploadBankStatementRequestObject) (UploadBankStatementResponseObject, error) {
	society := req.SocietyId.String()
	officer, err := s.officerHere(ctx, society)
	if err != nil {
		return nil, err
	}
	if !officer {
		return UploadBankStatement404JSONResponse(notFound("society")), nil
	}
	post, err := s.dutyPost(ctx, society, moneyRecorders)
	if err != nil {
		return nil, err
	}
	if post == "" {
		return UploadBankStatement403JSONResponse(notPermittedRecord), nil
	}
	b := req.Body
	if b == nil {
		return UploadBankStatement400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	type dbLine struct {
		ValueDate   string  `json:"valueDate"`
		Description string  `json:"description"`
		Reference   *string `json:"reference,omitempty"`
		AmountKobo  int64   `json:"amountKobo"`
	}
	lines := make([]dbLine, 0, len(b.Lines))
	for _, l := range b.Lines {
		amount, ok := magnitudeOk(l.AmountKobo)
		if !ok {
			return UploadBankStatement400JSONResponse{Code: "bad_request", Message: "amountKobo is a non-negative kobo string"}, nil
		}
		if l.Direction == BankStatementLineNewDirectionOut {
			amount = -amount
		}
		lines = append(lines, dbLine{ValueDate: l.ValueDate.Format("2006-01-02"), Description: l.Description, Reference: l.Reference, AmountKobo: amount})
	}
	js, err := json.Marshal(lines)
	if err != nil {
		return nil, err
	}
	var id string
	err = s.db.QueryRow(ctx, `SELECT bank_statement_file($1, $2, $3, $4, $5::date, $6::date, $7::jsonb)::text`, callerOf(ctx), society, post,
		strings.TrimSpace(b.FileName), b.PeriodFrom.Format("2006-01-02"), b.PeriodTo.Format("2006-01-02"), string(js)).Scan(&id)
	if err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			return UploadBankStatement422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	st, err := s.statement(ctx, id)
	if err != nil {
		return nil, err
	}
	return UploadBankStatement201JSONResponse(st), nil
}

func (s *server) ListBankStatements(ctx context.Context, req ListBankStatementsRequestObject) (ListBankStatementsResponseObject, error) {
	society := req.SocietyId.String()
	officer, err := s.officerHere(ctx, society)
	if err != nil {
		return nil, err
	}
	if !officer {
		return ListBankStatements404JSONResponse(notFound("society")), nil
	}
	rows, err := s.db.Query(ctx, statementSelect+` WHERE s.society_id = $1 GROUP BY s.id ORDER BY s.uploaded_at DESC, s.id LIMIT 100`, society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := BankStatementList{Statements: []BankStatement{}}
	for rows.Next() {
		b, err := scanStatement(rows)
		if err != nil {
			return nil, err
		}
		out.Statements = append(out.Statements, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ListBankStatements200JSONResponse(out), nil
}

// statementSociety: the society a statement (or, by line, its statement) is
// the caller's officer's in; "" when there is none or the caller is no officer.
func (s *server) statementSociety(ctx context.Context, sql, id string) (society, statement string, err error) {
	err = s.db.QueryRow(ctx, sql, id).Scan(&society, &statement)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	officer, err := s.officerHere(ctx, society)
	if err != nil || !officer {
		return "", "", err
	}
	return society, statement, nil
}

const (
	societyOfStatement = `SELECT society_id::text, id::text FROM bank_statements WHERE id = $1`
	societyOfLine      = `SELECT s.society_id::text, s.id::text FROM bank_statement_lines l JOIN bank_statements s ON s.id = l.statement_id WHERE l.id = $1`
)

func (s *server) GetBankStatement(ctx context.Context, req GetBankStatementRequestObject) (GetBankStatementResponseObject, error) {
	society, id, err := s.statementSociety(ctx, societyOfStatement, req.StatementId.String())
	if err != nil {
		return nil, err
	}
	if society == "" {
		return GetBankStatement404JSONResponse(notFound("bank statement")), nil
	}
	st, err := s.statement(ctx, id)
	if err != nil {
		return nil, err
	}
	return GetBankStatement200JSONResponse(st), nil
}

// lineKeeper: the line's statement and the caller's recording post; found
// false when no such line is the caller's officer's to see.
func (s *server) lineKeeper(ctx context.Context, line string) (statement, post string, found bool, err error) {
	society, statement, err := s.statementSociety(ctx, societyOfLine, line)
	if err != nil || society == "" {
		return "", "", false, err
	}
	post, err = s.dutyPost(ctx, society, moneyRecorders)
	return statement, post, true, err
}

func (s *server) lineNow(ctx context.Context, statement, line string) (BankStatementLine, error) {
	return scanLine(s.db.QueryRow(ctx, lineSelect+` WHERE line_id = $2`, statement, line))
}

func (s *server) MatchBankLine(ctx context.Context, req MatchBankLineRequestObject) (MatchBankLineResponseObject, error) {
	line := req.LineId.String()
	statement, post, found, err := s.lineKeeper(ctx, line)
	if err != nil {
		return nil, err
	}
	if !found {
		return MatchBankLine404JSONResponse(notFound("statement line")), nil
	}
	if post == "" {
		return MatchBankLine403JSONResponse(notPermittedRecord), nil
	}
	if req.Body == nil {
		return MatchBankLine400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	_, err = s.db.Exec(ctx, `SELECT bank_statement_match($1, $2, $3, $4)`, callerOf(ctx), post, line, req.Body.EntryId.String())
	if err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			return MatchBankLine422JSONResponse{Code: code, Message: msg}, nil
		}
		if uniqueViolation(err) {
			return MatchBankLine422JSONResponse{Code: "bank_match_line_once", Message: "this line or this entry is already matched"}, nil
		}
		return nil, err
	}
	l, err := s.lineNow(ctx, statement, line)
	if err != nil {
		return nil, err
	}
	return MatchBankLine201JSONResponse(l), nil
}

func (s *server) UnmatchBankLine(ctx context.Context, req UnmatchBankLineRequestObject) (UnmatchBankLineResponseObject, error) {
	line := req.LineId.String()
	statement, post, found, err := s.lineKeeper(ctx, line)
	if err != nil {
		return nil, err
	}
	if !found {
		return UnmatchBankLine404JSONResponse(notFound("statement line")), nil
	}
	if post == "" {
		return UnmatchBankLine403JSONResponse(notPermittedRecord), nil
	}
	if _, err := s.db.Exec(ctx, `SELECT bank_statement_unmatch($1, $2, $3)`, callerOf(ctx), post, line); err != nil {
		if code, msg, ok := dbRefusal(err); ok {
			return UnmatchBankLine422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	l, err := s.lineNow(ctx, statement, line)
	if err != nil {
		return nil, err
	}
	return UnmatchBankLine200JSONResponse(l), nil
}
