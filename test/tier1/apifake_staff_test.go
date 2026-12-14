//go:build tier1

// THE MUTATION VEHICLE FOR THE STAFF API (stage 5, piece C1) — test code, NOT
// the handlers. The reference for TestApiStaff*, broken one named way per run
// (ARGON_TEST_API_FAKE=<break>):
//
//	staff_me_anyone           /staff/me answers anyone
//	staff_societies_all       ordinary staff listed every society
//	staff_read_unrecorded     a read served without its record
//	staff_read_unchecked      a read served to staff who may not read it (and unrecorded)
//	staff_statement_unrecorded a statement served without its record naming the member
//	assign_refusals_500       the database's refusals of an assignment not told
//	end_twice_ok              an ended assignment "ended" again
//	society_staff_open        the officers' list of staff, to anyone
//	staff_reads_open          the officers' daily summary, to anyone
//	assignments_any_staff     the super admins' list of assignments, to any staff
//	assignments_current_only  that list without the ended assignments
//
// The statement and the member page it serves are minimal in shape: what is
// pinned here is who may read and that every read is recorded (the
// statement's figures are suite statement's).
package tier1

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/api"
)

func (f *fakeAPI) staffOf(ctx context.Context) (staff, super bool) {
	f.db.QueryRow(ctx, `SELECT count(*) > 0, coalesce(bool_or(super_admin), false) FROM staff_accounts WHERE user_id = $1 AND ended_at IS NULL`,
		ctx.Value(ctxUser{}).(string)).Scan(&staff, &super)
	return
}

// fakeRecordRead: the record first; false when the database refuses it.
func (f *fakeAPI) fakeRecordRead(ctx context.Context, society string, member *string, endpoint string) bool {
	_, err := f.db.Exec(ctx, `INSERT INTO staff_reads (staff_user, society_id, member_id, endpoint) VALUES ($1, $2, $3, $4)`,
		ctx.Value(ctxUser{}).(string), society, member, endpoint)
	return err == nil
}

func (f *fakeAPI) GetStaffMe(ctx context.Context, _ api.GetStaffMeRequestObject) (api.GetStaffMeResponseObject, error) {
	var me api.StaffMe
	var id string
	q := `SELECT s.user_id::text, u.full_name, s.email, s.super_admin FROM staff_accounts s JOIN users u ON u.id = s.user_id WHERE s.user_id = $1 AND s.ended_at IS NULL`
	if f.brk == "staff_me_anyone" {
		q = `SELECT u.id::text, u.full_name, '', false FROM users u WHERE u.id = $1`
	}
	if err := f.db.QueryRow(ctx, q, ctx.Value(ctxUser{}).(string)).Scan(&id, &me.FullName, &me.Email, &me.SuperAdmin); err != nil {
		return api.GetStaffMe404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	me.UserId = uuidOf(id)
	return api.GetStaffMe200JSONResponse(me), nil
}

func (f *fakeAPI) ListStaffSocieties(ctx context.Context, _ api.ListStaffSocietiesRequestObject) (api.ListStaffSocietiesResponseObject, error) {
	staff, super := f.staffOf(ctx)
	if !staff {
		return api.ListStaffSocieties404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	if f.brk == "staff_societies_all" {
		super = true
	}
	rows, err := f.db.Query(ctx, `SELECT so.id::text, so.code, so.registered_name, so.plan, so.own_bank_name, so.own_bank_account_number, so.own_bank_account_name,
			(SELECT a.assigned_at FROM staff_assignments a WHERE a.staff_user = $1 AND a.society_id = so.id AND a.ended_at IS NULL)
		  FROM societies so WHERE $2 OR EXISTS (SELECT 1 FROM staff_assignments a WHERE a.staff_user = $1 AND a.society_id = so.id AND a.ended_at IS NULL)`,
		ctx.Value(ctxUser{}).(string), super)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.StaffSocietyList{Items: []api.StaffSociety{}}
	for rows.Next() {
		var x api.StaffSociety
		var id, plan string
		var bank, number, name *string
		rows.Scan(&id, &x.Code, &x.RegisteredName, &plan, &bank, &number, &name, &x.AssignedAt)
		x.Plan = api.SocietyPlan(plan)
		if bank != nil && number != nil && name != nil {
			x.OwnBank = &api.OwnBankAccount{BankName: *bank, AccountNumber: *number, AccountName: *name}
		}
		if f.brk == "staff_plan_hidden" {
			x.Plan, x.OwnBank = api.Wallet, nil
		}
		x.SocietyId = uuidOf(id)
		out.Items = append(out.Items, x)
	}
	return api.ListStaffSocieties200JSONResponse(out), nil
}

func (f *fakeAPI) ListStaffAccounts(ctx context.Context, _ api.ListStaffAccountsRequestObject) (api.ListStaffAccountsResponseObject, error) {
	staff, super := f.staffOf(ctx)
	if !staff {
		return api.ListStaffAccounts404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	if !super {
		return api.ListStaffAccounts403JSONResponse{Code: "not_permitted", Message: "super admins only"}, nil
	}
	return api.ListStaffAccounts200JSONResponse{Items: []api.StaffAccount{}}, nil
}

func (f *fakeAPI) FindMembersAsStaff(ctx context.Context, req api.FindMembersAsStaffRequestObject) (api.FindMembersAsStaffResponseObject, error) {
	none := api.FindMembersAsStaff404JSONResponse{Code: "not_found", Message: "no such society"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	society := req.SocietyId.String()
	switch f.brk {
	case "staff_read_unchecked":
	case "staff_read_unrecorded":
		var ok bool
		f.db.QueryRow(ctx, `SELECT staff_can_read($1, $2)`, ctx.Value(ctxUser{}).(string), society).Scan(&ok)
		if !ok {
			return none, nil
		}
	default:
		if !f.fakeRecordRead(ctx, society, nil, "GET /staff/societies/{societyId}/members") {
			return none, nil
		}
	}
	return api.FindMembersAsStaff200JSONResponse{Items: []api.MemberSummary{}}, nil
}

func (f *fakeAPI) GetMemberStatementAsStaff(ctx context.Context, req api.GetMemberStatementAsStaffRequestObject) (api.GetMemberStatementAsStaffResponseObject, error) {
	none := api.GetMemberStatementAsStaff404JSONResponse{Code: "not_found", Message: "no such member"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	society, member := req.SocietyId.String(), req.MemberId.String()
	if f.brk == "staff_statement_unrecorded" {
		var ok bool
		f.db.QueryRow(ctx, `SELECT staff_can_read($1, $2) AND EXISTS (SELECT 1 FROM members WHERE id = $3 AND society_id = $2)`,
			ctx.Value(ctxUser{}).(string), society, member).Scan(&ok)
		if !ok {
			return none, nil
		}
	} else if !f.fakeRecordRead(ctx, society, &member, "GET /staff/societies/{societyId}/members/{memberId}/statement") {
		return none, nil
	}
	return api.GetMemberStatementAsStaff200JSONResponse(api.MemberStatement{MemberId: uuidOf(member), SocietyId: uuidOf(society),
		Projection: api.MemberStatementProjectionOfficer, Rows: []api.StatementRow{}}), nil
}

func (f *fakeAPI) fakeAssignment(ctx context.Context, id string) api.StaffAssignment {
	var x api.StaffAssignment
	var aid, soc, user, by string
	var endedBy *string
	f.db.QueryRow(ctx, `SELECT assignment_id::text, society_id::text, staff_user::text, full_name, assigned_at, assigned_by::text, assigned_by_name, reason,
			ended_at, ended_by::text, end_reason FROM society_staff WHERE assignment_id = $1`, id).
		Scan(&aid, &soc, &user, &x.StaffName, &x.AssignedAt, &by, &x.AssignedByName, &x.Reason, &x.EndedAt, &endedBy, &x.EndReason)
	x.AssignmentId, x.SocietyId, x.StaffUserId, x.AssignedBy = uuidOf(aid), uuidOf(soc), uuidOf(user), uuidOf(by)
	if endedBy != nil {
		u := uuidOf(*endedBy)
		x.EndedBy = &u
	}
	return x
}

func (f *fakeAPI) ListStaffAssignments(ctx context.Context, req api.ListStaffAssignmentsRequestObject) (api.ListStaffAssignmentsResponseObject, error) {
	staff, super := f.staffOf(ctx)
	if !staff {
		return api.ListStaffAssignments404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	if !super && f.brk != "assignments_any_staff" {
		return api.ListStaffAssignments403JSONResponse{Code: "not_permitted", Message: "super admins only"}, nil
	}
	q := `SELECT assignment_id::text FROM society_staff WHERE society_id = $1 ORDER BY ended_at NULLS FIRST, assigned_at DESC`
	if f.brk == "assignments_current_only" {
		q = `SELECT assignment_id::text FROM society_staff WHERE society_id = $1 AND ended_at IS NULL`
	}
	rows, err := f.db.Query(ctx, q, req.SocietyId.String())
	if err != nil {
		return nil, err
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	out := api.StaffAssignmentList{Items: []api.StaffAssignment{}}
	for _, id := range ids {
		out.Items = append(out.Items, f.fakeAssignment(ctx, id))
	}
	return api.ListStaffAssignments200JSONResponse(out), nil
}

func (f *fakeAPI) AssignStaff(ctx context.Context, req api.AssignStaffRequestObject) (api.AssignStaffResponseObject, error) {
	if staff, _ := f.staffOf(ctx); !staff {
		return api.AssignStaff404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.AssignStaff400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	var id string
	err := f.db.QueryRow(ctx, `INSERT INTO staff_assignments (staff_user, society_id, assigned_by, assigned_proof, reason) VALUES ($1, $2, $3, $4, $5) RETURNING id::text`,
		b.StaffUserId.String(), req.SocietyId.String(), ctx.Value(ctxUser{}).(string), b.PinProofId.String(), b.Reason).Scan(&id)
	if err != nil {
		if f.brk == "assign_refusals_500" {
			return nil, err
		}
		switch pgConstraint(err) {
		case "act_needs_pin_proof":
			return api.AssignStaff403JSONResponse{Code: "step_up_required", Message: "a fresh PIN proof for staff_assignment, your own"}, nil
		case "staff_assigned_by_super_admin":
			return api.AssignStaff403JSONResponse{Code: "not_permitted", Message: "a super admin assigns"}, nil
		case "staff_assign_not_self":
			return api.AssignStaff403JSONResponse{Code: "assign_not_self", Message: "never themselves"}, nil
		case "staff_assigned_once":
			return api.AssignStaff409JSONResponse{Code: "already_assigned", Message: "already assigned"}, nil
		case "staff_assign_current", "23503":
			return api.AssignStaff422JSONResponse{Code: "not_current", Message: "not current"}, nil
		}
		return nil, err
	}
	return api.AssignStaff201JSONResponse(f.fakeAssignment(ctx, id)), nil
}

func (f *fakeAPI) EndStaffAssignment(ctx context.Context, req api.EndStaffAssignmentRequestObject) (api.EndStaffAssignmentResponseObject, error) {
	if staff, _ := f.staffOf(ctx); !staff {
		return api.EndStaffAssignment404JSONResponse{Code: "not_found", Message: "not a current staff account"}, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.EndStaffAssignment400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	id := req.AssignmentId.String()
	var ended *time.Time
	if err := f.db.QueryRow(ctx, `SELECT ended_at FROM staff_assignments WHERE id = $1`, id).Scan(&ended); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return api.EndStaffAssignment404JSONResponse{Code: "not_found", Message: "no such assignment"}, nil
		}
		return nil, err
	}
	if ended != nil {
		if f.brk == "end_twice_ok" {
			return api.EndStaffAssignment200JSONResponse(f.fakeAssignment(ctx, id)), nil
		}
		return api.EndStaffAssignment409JSONResponse{Code: "already_ended", Message: "already ended"}, nil
	}
	_, err := f.db.Exec(ctx, `UPDATE staff_assignments SET ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = $4 WHERE id = $1 AND ended_at IS NULL`,
		id, ctx.Value(ctxUser{}).(string), b.PinProofId.String(), b.Reason)
	if err != nil {
		switch pgConstraint(err) {
		case "act_needs_pin_proof":
			return api.EndStaffAssignment403JSONResponse{Code: "step_up_required", Message: "a fresh PIN proof for staff_unassignment, your own"}, nil
		case "staff_assigned_by_super_admin":
			return api.EndStaffAssignment403JSONResponse{Code: "not_permitted", Message: "a super admin ends it"}, nil
		}
		return nil, err
	}
	return api.EndStaffAssignment200JSONResponse(f.fakeAssignment(ctx, id)), nil
}

func (f *fakeAPI) ListSocietyStaff(ctx context.Context, req api.ListSocietyStaffRequestObject) (api.ListSocietyStaffResponseObject, error) {
	society := req.SocietyId.String()
	if officer, _ := f.officerKind(ctx, ctx.Value(ctxUser{}).(string), society); !officer && f.brk != "society_staff_open" {
		return api.ListSocietyStaff404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, `SELECT assignment_id::text FROM society_staff WHERE society_id = $1`, society)
	if err != nil {
		return nil, err
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	out := api.StaffAssignmentList{Items: []api.StaffAssignment{}}
	for _, id := range ids {
		out.Items = append(out.Items, f.fakeAssignment(ctx, id))
	}
	return api.ListSocietyStaff200JSONResponse(out), nil
}

func (f *fakeAPI) ListStaffReads(ctx context.Context, req api.ListStaffReadsRequestObject) (api.ListStaffReadsResponseObject, error) {
	society := req.SocietyId.String()
	if officer, _ := f.officerKind(ctx, ctx.Value(ctxUser{}).(string), society); !officer && f.brk != "staff_reads_open" {
		return api.ListStaffReads404JSONResponse{Code: "not_found", Message: "no such society"}, nil
	}
	rows, err := f.db.Query(ctx, `SELECT day, staff_user::text, full_name, reads, members_read, endpoints FROM staff_reads_daily WHERE society_id = $1 ORDER BY day DESC`, society)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := api.StaffReadDays{Items: []api.StaffReadDay{}}
	for rows.Next() {
		var x api.StaffReadDay
		var day time.Time
		var user string
		var reads, members int64
		rows.Scan(&day, &user, &x.StaffName, &reads, &members, &x.Endpoints)
		x.Day, x.StaffUserId, x.Reads, x.MembersRead = openapi_types.Date{Time: day}, uuidOf(user), int(reads), int(members)
		out.Items = append(out.Items, x)
	}
	return api.ListStaffReads200JSONResponse(out), nil
}
