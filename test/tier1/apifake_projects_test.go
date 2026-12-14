//go:build tier1

// The REFERENCE for projects over HTTP (0066): test code, not the service.
// Breaks (ARGON_TEST_API_FAKE=<break>):
//
//	projects_any_reader          someone outside the society lists its projects
//	open_any_member              a member with no post reaches the database (403, not 404)
//	commit_refusal_500           a commitment over what the project needs is answered 500, not 422 by name
//	my_part_missing              myCommittedKobo is always 0
//	project_state_ignores_refund a refunded project still reads lapsed
//	payout_refusal_500           a payout asked for with no confirmed payee is answered 500, not 422 by name (0067)
//	paying_reads_funded          a project whose payout is asked for still reads funded (0067)
//	payee_hidden                 the project never shows its payee (0067)
package tier1

import (
	"context"
	"errors"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (f *fakeAPI) refInSociety(ctx context.Context, society string) bool {
	var ok bool
	f.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE society_id = $1 AND user_id = $2 AND status <> 'exited')
		OR person_holds_post($2, $1)`, society, ctx.Value(ctxUser{}).(string)).Scan(&ok)
	return ok
}

const refProjectSelect = `
	SELECT p.id, p.society_id, p.name, p.description, p.target_kobo, project_committed_kobo(p.id),
	       project_member_kobo(p.id, (SELECT m.id FROM members m WHERE m.society_id = p.society_id AND m.user_id = $1 LIMIT 1)),
	       (SELECT count(*) FROM (SELECT l.member_id FROM ledger_lines l JOIN ledger_entries e ON e.id = l.entry_id
	                               JOIN accounts a ON a.id = l.account_id
	                              WHERE e.project_id = p.id AND a.role = 'member_project'
	                              GROUP BY l.member_id HAVING sum(l.amount_kobo) < 0) x),
	       p.deadline, EXISTS (SELECT 1 FROM project_refunds r WHERE r.project_id = p.id), p.deadline < lagos_today(), p.opened_at,
	       project_payout_open(p.id), EXISTS (SELECT 1 FROM ledger_entries e WHERE e.project_id = p.id AND e.hold_id IS NOT NULL),
	       (SELECT r.id::text FROM approval_requests r WHERE r.project_id = p.id ORDER BY r.raised_at DESC, r.id LIMIT 1),
	       py.account_number, py.bank_code, py.payee_name, py.checked, py.found, py.vfd_name, py.recorded_at
	  FROM projects p LEFT JOIN project_payee_current py ON py.project_id = p.id`

func (f *fakeAPI) refScanProject(row pgx.Row) (api.Project, error) {
	var p api.Project
	var target, committed, mine int64
	var deadline time.Time
	var refunded, lapsed, paying, paid bool
	var request, acct, bank, payee, vfdName *string
	var checked, found *bool
	var recorded *time.Time
	if err := row.Scan(&p.Id, &p.SocietyId, &p.Name, &p.Description, &target, &committed, &mine, &p.Members,
		&deadline, &refunded, &lapsed, &p.OpenedAt, &paying, &paid, &request,
		&acct, &bank, &payee, &checked, &found, &vfdName, &recorded); err != nil {
		return p, err
	}
	if request != nil {
		id := uuid.MustParse(*request)
		p.PayoutRequestId = &id
	}
	if acct != nil && f.brk != "payee_hidden" {
		p.Payee = &api.ProjectPayee{AccountNumber: *acct, BankCode: *bank, PayeeName: *payee, Checked: *checked, Found: *found,
			VfdName: vfdName, RecordedAt: *recorded}
	}
	if f.brk == "paying_reads_funded" {
		paying = false
	}
	if f.brk == "my_part_missing" {
		mine = 0
	}
	p.TargetKobo = api.Magnitude(strconv.FormatInt(target, 10))
	p.CommittedKobo = api.Magnitude(strconv.FormatInt(committed, 10))
	p.MyCommittedKobo = api.Magnitude(strconv.FormatInt(mine, 10))
	p.Deadline = openapi_types.Date{Time: deadline}
	switch {
	case refunded && f.brk != "project_state_ignores_refund":
		p.State = api.ProjectStateRefunded
	case paid:
		p.State = api.ProjectStatePaid
	case paying:
		p.State = api.ProjectStatePaying
	case committed >= target:
		p.State = api.ProjectStateFunded
	case lapsed:
		p.State = api.ProjectStateLapsed
	default:
		p.State = api.ProjectStateOpen
	}
	return p, nil
}

func (f *fakeAPI) refProject(ctx context.Context, id string) (api.Project, error) {
	return f.refScanProject(f.db.QueryRow(ctx, refProjectSelect+` WHERE p.id = $2`, ctx.Value(ctxUser{}).(string), id))
}

func (f *fakeAPI) ListProjects(ctx context.Context, req api.ListProjectsRequestObject) (api.ListProjectsResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refInSociety(ctx, society) && f.brk != "projects_any_reader" {
		return api.ListProjects404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, refProjectSelect+` WHERE p.society_id = $2 ORDER BY p.opened_at DESC, p.id`, ctx.Value(ctxUser{}).(string), society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.ProjectList{SocietyId: req.SocietyId, Projects: []api.Project{}}
	for rows.Next() {
		p, err := f.refScanProject(rows)
		if err != nil {
			return nil, err
		}
		out.Projects = append(out.Projects, p)
	}
	return api.ListProjects200JSONResponse(out), rows.Err()
}

func (f *fakeAPI) OpenProject(ctx context.Context, req api.OpenProjectRequestObject) (api.OpenProjectResponseObject, error) {
	society := req.SocietyId.String()
	if !f.refOfficer(ctx, society) && f.brk != "open_any_member" {
		return api.OpenProject404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	target, err := strconv.ParseInt(string(req.Body.TargetKobo), 10, 64)
	if err != nil {
		return api.OpenProject400JSONResponse{Code: "bad_request", Message: "targetKobo"}, nil
	}
	desc := ""
	if req.Body.Description != nil {
		desc = *req.Body.Description
	}
	var id string
	err = f.onAct(ctx, "project_open", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		return x.QueryRow(ctx, `INSERT INTO projects (act_id, society_id, name, description, target_kobo, deadline) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			act, society, req.Body.Name, desc, target, req.Body.Deadline.Time.Format("2006-01-02")).Scan(&id)
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "project_named", "project_target_positive", "project_deadline_ahead":
			return api.OpenProject422JSONResponse{Code: c, Message: pe.Message}, nil
		case "":
			return nil, err
		}
		return api.OpenProject403JSONResponse(stepUpNeeded("project_open")), nil
	}
	p, err := f.refProject(ctx, id)
	if err != nil {
		return nil, err
	}
	return api.OpenProject201JSONResponse(p), nil
}

func (f *fakeAPI) refProjectSociety(ctx context.Context, project string) string {
	var society string
	f.db.QueryRow(ctx, `SELECT society_id::text FROM projects WHERE id = $1`, project).Scan(&society)
	if society == "" || !f.refInSociety(ctx, society) {
		return ""
	}
	return society
}

func (f *fakeAPI) GetProject(ctx context.Context, req api.GetProjectRequestObject) (api.GetProjectResponseObject, error) {
	if f.refProjectSociety(ctx, req.ProjectId.String()) == "" {
		return api.GetProject404JSONResponse{Code: "not_found", Message: "no such project"}, nil
	}
	p, err := f.refProject(ctx, req.ProjectId.String())
	if err != nil {
		return nil, err
	}
	return api.GetProject200JSONResponse(p), nil
}

func (f *fakeAPI) CommitToProject(ctx context.Context, req api.CommitToProjectRequestObject) (api.CommitToProjectResponseObject, error) {
	project := req.ProjectId.String()
	if f.refProjectSociety(ctx, project) == "" {
		return api.CommitToProject404JSONResponse{Code: "not_found", Message: "no such project"}, nil
	}
	kobo, err := strconv.ParseInt(string(req.Body.AmountKobo), 10, 64)
	if err != nil {
		return api.CommitToProject400JSONResponse{Code: "bad_request", Message: "amountKobo"}, nil
	}
	err = f.onAct(ctx, "project_commitment", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_commit($1, $2, $3)`, project, act, kobo)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "project_commit_open", "project_commit_within_target", "project_commit_within_withdrawable",
			"project_commit_positive", "project_commit_by_member", "account_floor_unset":
			if f.brk == "commit_refusal_500" {
				return nil, err
			}
			return api.CommitToProject422JSONResponse{Code: c, Message: pe.Message}, nil
		case "":
			return nil, err
		}
		return api.CommitToProject403JSONResponse(stepUpNeeded("project_commitment")), nil
	}
	p, err := f.refProject(ctx, project)
	if err != nil {
		return nil, err
	}
	return api.CommitToProject200JSONResponse(p), nil
}

func (f *fakeAPI) SetProjectPayee(ctx context.Context, req api.SetProjectPayeeRequestObject) (api.SetProjectPayeeResponseObject, error) {
	project := req.ProjectId.String()
	if f.refProjectSociety(ctx, project) == "" {
		return api.SetProjectPayee404JSONResponse{Code: "not_found", Message: "no such project"}, nil
	}
	b := req.Body
	err := f.onAct(ctx, "project_payee", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO project_payees (act_id, project_id, account_number, bank_code, payee_name) VALUES ($1, $2, $3, $4, $5)`,
			act, project, b.AccountNumber, b.BankCode, b.PayeeName)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "project_payee_settled", "project_payee_named", "payee_account_number_shape", "payee_bank_code_shape":
			return api.SetProjectPayee422JSONResponse{Code: c, Message: pe.Message}, nil
		case "":
			return nil, err
		}
		return api.SetProjectPayee403JSONResponse(stepUpNeeded("project_payee")), nil
	}
	p, err := f.refProject(ctx, project)
	if err != nil {
		return nil, err
	}
	return api.SetProjectPayee200JSONResponse(p), nil
}

func (f *fakeAPI) AskProjectPayout(ctx context.Context, req api.AskProjectPayoutRequestObject) (api.AskProjectPayoutResponseObject, error) {
	project := req.ProjectId.String()
	if f.refProjectSociety(ctx, project) == "" {
		return api.AskProjectPayout404JSONResponse{Code: "not_found", Message: "no such project"}, nil
	}
	err := f.onAct(ctx, "project_payout_request", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_request_payout($1, $2)`, project, act)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "project_payout_funded", "project_payout_once", "project_payout_needs_payee", "withdrawal_quorum_unset":
			if f.brk == "payout_refusal_500" {
				return nil, err
			}
			return api.AskProjectPayout422JSONResponse{Code: c, Message: pe.Message}, nil
		case "":
			return nil, err
		}
		return api.AskProjectPayout403JSONResponse(stepUpNeeded("project_payout_request")), nil
	}
	p, err := f.refProject(ctx, project)
	if err != nil {
		return nil, err
	}
	return api.AskProjectPayout201JSONResponse(p), nil
}

// ---- 0073: a society on its own bank records its project paid ------------------------
//
//	record_any_officer    any officer records the payment, the chairman too: no duty asked
//	record_refusal_500    the database's refusal is a 500, not a 422 by name

func (f *fakeAPI) RecordProjectPayout(ctx context.Context, req api.RecordProjectPayoutRequestObject) (api.RecordProjectPayoutResponseObject, error) {
	project := req.ProjectId.String()
	caller := ctx.Value(ctxUser{}).(string)
	society := f.refProjectSociety(ctx, project)
	if society == "" || !f.officerHere(ctx, caller, society) {
		return api.RecordProjectPayout404JSONResponse{Code: "not_found", Message: "no such project"}, nil
	}
	post := f.moneyPost(ctx, caller, society, moneyRecorders, f.brk == "record_any_officer")
	if post == "" {
		return api.RecordProjectPayout403JSONResponse(moneyNotPermittedRecord), nil
	}
	if post != "treasurer" && post != "secretary" {
		post = "treasurer"
	}
	b := req.Body
	if b == nil || b.Reference == "" {
		return api.RecordProjectPayout400JSONResponse{Code: "bad_request", Message: "a reference is required"}, nil
	}
	err := f.onAct(ctx, "withdrawal_payout", b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_record_payout($1, $2, $3, $4::date, $5)`, project, act, post, b.ValueDate.Format("2006-01-02"), b.Reference)
		return err
	})
	if err != nil {
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.ConstraintName == "" {
			return nil, err
		}
		switch c := pe.ConstraintName; c {
		case "act_needs_pin_proof", "act_proof_for_this_act", "proof_minted_elsewhere", "project_record_act_kind", "project_record_same_transaction":
			return api.RecordProjectPayout403JSONResponse(stepUpNeeded("withdrawal_payout")), nil
		default:
			if f.brk == "record_refusal_500" {
				return nil, err
			}
			return api.RecordProjectPayout422JSONResponse{Code: c, Message: pe.Message}, nil
		}
	}
	p, err := f.refProject(ctx, project)
	if err != nil {
		return nil, err
	}
	return api.RecordProjectPayout201JSONResponse(p), nil
}
