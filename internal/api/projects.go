package api

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/argon/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// Projects (0066): an officer opens a group purchase; members move their own
// savings into it on their own PIN; one past its deadline unfunded is
// refunded to savings by the wallet worker. Members and officers of the
// society read them.

// inSociety: the caller is a member of the society (not one who has left) or
// holds a post in it.
func (s *server) inSociety(ctx context.Context, society string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM members WHERE society_id = $1 AND user_id = $2 AND status <> 'exited')
		OR person_holds_post($2, $1)`, society, callerOf(ctx)).Scan(&ok)
	return ok, err
}

const projectSelect = `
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

func scanProject(row pgx.Row) (Project, error) {
	var p Project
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
		id := uuidOf(*request)
		p.PayoutRequestId = &id
	}
	if acct != nil {
		p.Payee = &ProjectPayee{AccountNumber: *acct, BankCode: *bank, PayeeName: *payee, Checked: *checked, Found: *found,
			VfdName: vfdName, RecordedAt: *recorded}
	}
	p.TargetKobo, p.CommittedKobo, p.MyCommittedKobo = magnitudeOf(target), magnitudeOf(committed), magnitudeOf(mine)
	p.Deadline = openapi_types.Date{Time: deadline}
	switch {
	case refunded:
		p.State = ProjectStateRefunded
	case paid:
		p.State = ProjectStatePaid
	case paying:
		p.State = ProjectStatePaying
	case committed >= target:
		p.State = ProjectStateFunded
	case lapsed:
		p.State = ProjectStateLapsed
	default:
		p.State = ProjectStateOpen
	}
	return p, nil
}

func (s *server) project(ctx context.Context, id string) (Project, error) {
	return scanProject(s.db.QueryRow(ctx, projectSelect+` WHERE p.id = $2`, callerOf(ctx), id))
}

func (s *server) ListProjects(ctx context.Context, req ListProjectsRequestObject) (ListProjectsResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.inSociety(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return ListProjects404JSONResponse(notFound("society")), nil
	}
	rows, err := s.db.Query(ctx, projectSelect+` WHERE p.society_id = $2 ORDER BY p.opened_at DESC, p.id`, callerOf(ctx), society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := ProjectList{SocietyId: req.SocietyId, Projects: []Project{}}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out.Projects = append(out.Projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ListProjects200JSONResponse(out), nil
}

func (s *server) OpenProject(ctx context.Context, req OpenProjectRequestObject) (OpenProjectResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return OpenProject404JSONResponse(notFound("society")), nil
	}
	b := req.Body
	if b == nil {
		return OpenProject400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	target, err := strconv.ParseInt(string(b.TargetKobo), 10, 64)
	if err != nil {
		return OpenProject400JSONResponse{Code: "bad_request", Message: "targetKobo is a whole number of kobo"}, nil
	}
	desc := ""
	if b.Description != nil {
		desc = *b.Description
	}
	var id string
	err = s.onStepUp(ctx, string(auth.ActProjectOpen), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		return x.QueryRow(ctx, `INSERT INTO projects (act_id, society_id, name, description, target_kobo, deadline) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
			act, society, b.Name, desc, target, b.Deadline.Time.Format("2006-01-02")).Scan(&id)
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "project_open_act" || c == "project_open_same_transaction" || c == "project_open_by_officer":
			return OpenProject403JSONResponse(stepUpProblem(string(auth.ActProjectOpen))), nil
		case c == "project_named" || c == "project_target_positive" || c == "project_deadline_ahead":
			return OpenProject422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	p, err := s.project(ctx, id)
	if err != nil {
		return nil, err
	}
	return OpenProject201JSONResponse(p), nil
}

// projectSociety: the society of a project the caller may see, or "".
func (s *server) projectSociety(ctx context.Context, project string) (string, error) {
	var society string
	err := s.db.QueryRow(ctx, `SELECT society_id::text FROM projects WHERE id = $1`, project).Scan(&society)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if ok, err := s.inSociety(ctx, society); err != nil || !ok {
		return "", err
	}
	return society, nil
}

func (s *server) GetProject(ctx context.Context, req GetProjectRequestObject) (GetProjectResponseObject, error) {
	society, err := s.projectSociety(ctx, req.ProjectId.String())
	if err != nil {
		return nil, err
	}
	if society == "" {
		return GetProject404JSONResponse(notFound("project")), nil
	}
	p, err := s.project(ctx, req.ProjectId.String())
	if err != nil {
		return nil, err
	}
	return GetProject200JSONResponse(p), nil
}

var projectCommitRefusals = map[string]bool{
	"project_commit_open": true, "project_commit_within_target": true, "project_commit_within_withdrawable": true,
	"project_commit_positive": true, "project_commit_by_member": true, "account_floor_unset": true,
}

func (s *server) CommitToProject(ctx context.Context, req CommitToProjectRequestObject) (CommitToProjectResponseObject, error) {
	project := req.ProjectId.String()
	society, err := s.projectSociety(ctx, project)
	if err != nil {
		return nil, err
	}
	if society == "" {
		return CommitToProject404JSONResponse(notFound("project")), nil
	}
	b := req.Body
	if b == nil {
		return CommitToProject400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	kobo, err := strconv.ParseInt(string(b.AmountKobo), 10, 64)
	if err != nil {
		return CommitToProject400JSONResponse{Code: "bad_request", Message: "amountKobo is a whole number of kobo"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActProjectCommitment), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_commit($1, $2, $3)`, project, act, kobo)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "project_commit_act" || c == "project_commit_same_transaction":
			return CommitToProject403JSONResponse(stepUpProblem(string(auth.ActProjectCommitment))), nil
		case projectCommitRefusals[c]:
			return CommitToProject422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	p, err := s.project(ctx, project)
	if err != nil {
		return nil, err
	}
	return CommitToProject200JSONResponse(p), nil
}

func (s *server) SetProjectPayee(ctx context.Context, req SetProjectPayeeRequestObject) (SetProjectPayeeResponseObject, error) {
	project := req.ProjectId.String()
	society, err := s.projectSociety(ctx, project)
	if err != nil {
		return nil, err
	}
	if society == "" {
		return SetProjectPayee404JSONResponse(notFound("project")), nil
	}
	b := req.Body
	if b == nil {
		return SetProjectPayee400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActProjectPayee), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO project_payees (act_id, project_id, account_number, bank_code, payee_name) VALUES ($1, $2, $3, $4, $5)`,
			act, project, b.AccountNumber, b.BankCode, b.PayeeName)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "project_payee_act" || c == "project_payee_same_transaction" || c == "project_payee_by_officer":
			return SetProjectPayee403JSONResponse(stepUpProblem(string(auth.ActProjectPayee))), nil
		case projectPayeeRefusals[c]:
			return SetProjectPayee422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	p, err := s.project(ctx, project)
	if err != nil {
		return nil, err
	}
	return SetProjectPayee200JSONResponse(p), nil
}

func (s *server) AskProjectPayout(ctx context.Context, req AskProjectPayoutRequestObject) (AskProjectPayoutResponseObject, error) {
	project := req.ProjectId.String()
	society, err := s.projectSociety(ctx, project)
	if err != nil {
		return nil, err
	}
	if society == "" {
		return AskProjectPayout404JSONResponse(notFound("project")), nil
	}
	b := req.Body
	if b == nil {
		return AskProjectPayout400JSONResponse{Code: "bad_request", Message: "a body is required"}, nil
	}
	err = s.onStepUp(ctx, string(auth.ActProjectPayoutRequest), b.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `SELECT project_request_payout($1, $2)`, project, act)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c] || c == "project_payout_act" || c == "project_payout_same_transaction" || c == "project_payout_by_officer":
			return AskProjectPayout403JSONResponse(stepUpProblem(string(auth.ActProjectPayoutRequest))), nil
		case projectPayoutRefusals[c]:
			return AskProjectPayout422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	p, err := s.project(ctx, project)
	if err != nil {
		return nil, err
	}
	return AskProjectPayout201JSONResponse(p), nil
}

// 0067: an officer names a funded project's supplier account (VFD confirms
// its name), then asks the signatories to pay it. A member who is no officer
// is refused by the database (403); the signatures go on the approvals.
var projectPayeeRefusals = map[string]bool{
	"project_payee_settled": true, "project_payee_named": true, "payee_account_number_shape": true, "payee_bank_code_shape": true,
}

var projectPayoutRefusals = map[string]bool{
	"project_payout_funded": true, "project_payout_once": true, "project_payout_needs_payee": true, "withdrawal_quorum_unset": true,
}
