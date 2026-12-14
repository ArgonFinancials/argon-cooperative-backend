package api

// ARGON'S STAFF (stage 5, piece C1; 0049, 0050; LEDGER_CONTRACT §12, the
// reviewer's decisions of 2026-11-28 and 2026-11-30).
//
// Staff read what they are assigned (a super admin: every society). EVERY
// read of member data is RECORDED FIRST (staff_reads: who, the society, the
// member, the endpoint, when; never what was shown), and a read whose record
// the database refuses is refused: the record is the database's check of
// who may read. Super admins assign and end assignments, each on their own
// PIN; never themselves. Officers see who is assigned and a daily count of
// what staff read. The database keeps every rule; this file asks, answers,
// and names what refused.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

var (
	notStaff         = Problem{Code: "not_found", Message: "not a current staff account"}
	notReadable      = Problem{Code: "not_found", Message: "no such society"}
	notSuperAdmin    = Problem{Code: "not_permitted", Message: "a society is assigned by a current super admin"}
	assignNotSelf    = Problem{Code: "assign_not_self", Message: "a super admin never assigns themselves: another super admin does (2026-11-30)"}
	staffReasonShape = "a reason is 11 to 500 characters"
)

// staffOf: whether the caller is a current staff account, and a super admin.
func (s *server) staffOf(ctx context.Context) (staff, super bool, err error) {
	err = s.db.QueryRow(ctx, `SELECT count(*) > 0, coalesce(bool_or(super_admin), false) FROM staff_accounts WHERE user_id = $1 AND ended_at IS NULL`,
		callerOf(ctx)).Scan(&staff, &super)
	return
}

// recordRead: the read, recorded before anything is shown. False when the
// database refuses it (this staff account may not read the society, or the
// member is not the society's): the read is then refused.
func (s *server) recordRead(ctx context.Context, society string, member *string, endpoint string) (bool, error) {
	_, err := s.db.Exec(ctx, `INSERT INTO staff_reads (staff_user, society_id, member_id, endpoint) VALUES ($1, $2, $3, $4)`,
		callerOf(ctx), society, member, endpoint)
	switch refusedBy(err) {
	case "":
		return true, nil
	case "staff_read_not_assigned", "staff_read_member_of_society", "23503": // 23503: no such society or member
		return false, nil
	}
	return false, err
}

func staffReasonOk(r string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(r))
	return n >= 11 && n <= 500
}

// ---- the staff account itself ------------------------------------------------------

func (s *server) GetStaffMe(ctx context.Context, _ GetStaffMeRequestObject) (GetStaffMeResponseObject, error) {
	var me StaffMe
	var id string
	err := s.db.QueryRow(ctx, `SELECT s.user_id::text, u.full_name, s.email, s.super_admin FROM staff_accounts s JOIN users u ON u.id = s.user_id
		WHERE s.user_id = $1 AND s.ended_at IS NULL`, callerOf(ctx)).Scan(&id, &me.FullName, &me.Email, &me.SuperAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return GetStaffMe404JSONResponse(notStaff), nil
	}
	if err != nil {
		return nil, err
	}
	me.UserId = uuidOf(id)
	return GetStaffMe200JSONResponse(me), nil
}

func (s *server) ListStaffSocieties(ctx context.Context, _ ListStaffSocietiesRequestObject) (ListStaffSocietiesResponseObject, error) {
	staff, super, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return ListStaffSocieties404JSONResponse(notStaff), nil
	}
	rows, err := s.db.Query(ctx, `SELECT so.id::text, so.code, so.registered_name, so.id_prefix, so.plan, so.own_bank_name, so.own_bank_account_number, so.own_bank_account_name,
			(SELECT a.assigned_at FROM staff_assignments a WHERE a.staff_user = $1 AND a.society_id = so.id AND a.ended_at IS NULL)
		  FROM societies so
		 WHERE $2 OR EXISTS (SELECT 1 FROM staff_assignments a WHERE a.staff_user = $1 AND a.society_id = so.id AND a.ended_at IS NULL)
		 ORDER BY so.code`, callerOf(ctx), super)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := StaffSocietyList{Items: []StaffSociety{}}
	for rows.Next() {
		var x StaffSociety
		var id, plan string
		var bank, number, name *string
		if err := rows.Scan(&id, &x.Code, &x.RegisteredName, &x.IdPrefix, &plan, &bank, &number, &name, &x.AssignedAt); err != nil {
			return nil, err
		}
		x.Plan, x.OwnBank = SocietyPlan(plan), ownBankOf(bank, number, name)
		x.SocietyId = uuidOf(id)
		out.Items = append(out.Items, x)
	}
	return ListStaffSocieties200JSONResponse(out), rows.Err()
}

func (s *server) ListStaffAccounts(ctx context.Context, _ ListStaffAccountsRequestObject) (ListStaffAccountsResponseObject, error) {
	staff, super, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return ListStaffAccounts404JSONResponse(notStaff), nil
	}
	if !super {
		return ListStaffAccounts403JSONResponse(Problem{Code: "not_permitted", Message: "super admins only"}), nil
	}
	rows, err := s.db.Query(ctx, `SELECT s.user_id::text, u.full_name, s.email, s.super_admin, s.ended_at IS NULL
		FROM staff_accounts s JOIN users u ON u.id = s.user_id ORDER BY s.ended_at NULLS FIRST, u.full_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := StaffAccountList{Items: []StaffAccount{}}
	for rows.Next() {
		var x StaffAccount
		var id string
		if err := rows.Scan(&id, &x.FullName, &x.Email, &x.SuperAdmin, &x.Current); err != nil {
			return nil, err
		}
		x.UserId = uuidOf(id)
		out.Items = append(out.Items, x)
	}
	return ListStaffAccounts200JSONResponse(out), rows.Err()
}

// ---- reads, recorded first -------------------------------------------------------------

func (s *server) FindMembersAsStaff(ctx context.Context, req FindMembersAsStaffRequestObject) (FindMembersAsStaffResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return FindMembersAsStaff404JSONResponse(notReadable), nil
	}
	society := req.SocietyId.String()
	ok, err := s.recordRead(ctx, society, nil, "GET /staff/societies/{societyId}/members")
	if err != nil {
		return nil, err
	}
	if !ok {
		return FindMembersAsStaff404JSONResponse(notReadable), nil
	}
	page, err := s.findMembers(ctx, society, req.Params.Q, req.Params.Limit, req.Params.After)
	if err != nil {
		return nil, err
	}
	return FindMembersAsStaff200JSONResponse(page), nil
}

func (s *server) GetMemberStatementAsStaff(ctx context.Context, req GetMemberStatementAsStaffRequestObject) (GetMemberStatementAsStaffResponseObject, error) {
	none := GetMemberStatementAsStaff404JSONResponse(Problem{Code: "not_found", Message: "no such member"})
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return none, nil
	}
	society, member := req.SocietyId.String(), req.MemberId.String()
	ok, err := s.recordRead(ctx, society, &member, "GET /staff/societies/{societyId}/members/{memberId}/statement")
	if err != nil {
		return nil, err
	}
	if !ok {
		return none, nil
	}
	var number, name string
	if err := s.db.QueryRow(ctx, `SELECT member_number, full_name FROM members WHERE id = $1 AND society_id = $2`, member, society).Scan(&number, &name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	st, err := s.statementOf(ctx, member, number, name, society, MemberStatementProjectionOfficer, req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	return GetMemberStatementAsStaff200JSONResponse(st), nil
}

// ---- assignment ---------------------------------------------------------------------------

func (s *server) oneAssignment(ctx context.Context, id string) (StaffAssignment, error) {
	items, err := s.assignments(ctx, `society_staff.assignment_id = $1`, id)
	if err != nil {
		return StaffAssignment{}, err
	}
	if len(items) != 1 {
		return StaffAssignment{}, pgx.ErrNoRows
	}
	return items[0], nil
}

func (s *server) assignments(ctx context.Context, where string, arg string) ([]StaffAssignment, error) {
	rows, err := s.db.Query(ctx, `SELECT assignment_id::text, society_id::text, staff_user::text, full_name, assigned_at,
			assigned_by::text, assigned_by_name, reason, ended_at, ended_by::text, end_reason
		FROM society_staff WHERE `+where+` ORDER BY ended_at NULLS FIRST, assigned_at DESC, assignment_id`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StaffAssignment{}
	for rows.Next() {
		var x StaffAssignment
		var id, soc, user, by string
		var endedBy *string
		if err := rows.Scan(&id, &soc, &user, &x.StaffName, &x.AssignedAt, &by, &x.AssignedByName, &x.Reason, &x.EndedAt, &endedBy, &x.EndReason); err != nil {
			return nil, err
		}
		x.AssignmentId, x.SocietyId, x.StaffUserId, x.AssignedBy = uuidOf(id), uuidOf(soc), uuidOf(user), uuidOf(by)
		if endedBy != nil {
			u := uuidOf(*endedBy)
			x.EndedBy = &u
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ListStaffAssignments: super admins only, so that an assignment can be ended
// any time, not only straight after it was made (2026-12-04).
func (s *server) ListStaffAssignments(ctx context.Context, req ListStaffAssignmentsRequestObject) (ListStaffAssignmentsResponseObject, error) {
	staff, super, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return ListStaffAssignments404JSONResponse(notStaff), nil
	}
	if !super {
		return ListStaffAssignments403JSONResponse(Problem{Code: "not_permitted", Message: "super admins only"}), nil
	}
	society := req.SocietyId.String()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM societies WHERE id = $1)`, society).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return ListStaffAssignments404JSONResponse(notFound("society")), nil
	}
	items, err := s.assignments(ctx, `society_staff.society_id = $1`, society)
	if err != nil {
		return nil, err
	}
	return ListStaffAssignments200JSONResponse(StaffAssignmentList{Items: items}), nil
}

func (s *server) AssignStaff(ctx context.Context, req AssignStaffRequestObject) (AssignStaffResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return AssignStaff404JSONResponse(notStaff), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return AssignStaff400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM societies WHERE id = $1)`, req.SocietyId.String()).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return AssignStaff404JSONResponse(notFound("society")), nil
	}
	var id string
	err = s.db.QueryRow(ctx, `INSERT INTO staff_assignments (staff_user, society_id, assigned_by, assigned_proof, reason)
		VALUES ($1, $2, $3, $4, $5) RETURNING id::text`, b.StaffUserId.String(), req.SocietyId.String(), callerOf(ctx), b.PinProofId.String(), strings.TrimSpace(b.Reason)).Scan(&id)
	if err != nil {
		switch refusedBy(err) {
		case "act_needs_pin_proof":
			return AssignStaff403JSONResponse(stepUpProblem("staff_assignment")), nil
		case "staff_assigned_by_super_admin":
			return AssignStaff403JSONResponse(notSuperAdmin), nil
		case "staff_assign_not_self":
			return AssignStaff403JSONResponse(assignNotSelf), nil
		case "staff_assigned_once":
			return AssignStaff409JSONResponse{Code: "already_assigned", Message: "this staff account is already assigned this society"}, nil
		case "staff_assign_current", "23503":
			return AssignStaff422JSONResponse{Code: "not_current", Message: "only a current staff account is assigned a society"}, nil
		case "staff_assignment_says_why":
			return AssignStaff400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
		}
		return nil, err
	}
	out, err := s.oneAssignment(ctx, id)
	if err != nil {
		return nil, err
	}
	return AssignStaff201JSONResponse(out), nil
}

func (s *server) EndStaffAssignment(ctx context.Context, req EndStaffAssignmentRequestObject) (EndStaffAssignmentResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return EndStaffAssignment404JSONResponse(notStaff), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return EndStaffAssignment400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	id := req.AssignmentId.String()
	var ended *time.Time
	if err := s.db.QueryRow(ctx, `SELECT ended_at FROM staff_assignments WHERE id = $1`, id).Scan(&ended); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return EndStaffAssignment404JSONResponse(notFound("assignment")), nil
		}
		return nil, err
	}
	if ended != nil {
		return EndStaffAssignment409JSONResponse{Code: "already_ended", Message: "this assignment has already ended"}, nil
	}
	tag, err := s.db.Exec(ctx, `UPDATE staff_assignments SET ended_at = now(), ended_by = $2, ended_proof = $3, end_reason = $4
		WHERE id = $1 AND ended_at IS NULL`, id, callerOf(ctx), b.PinProofId.String(), strings.TrimSpace(b.Reason))
	if err != nil {
		switch refusedBy(err) {
		case "act_needs_pin_proof":
			return EndStaffAssignment403JSONResponse(stepUpProblem("staff_unassignment")), nil
		case "staff_assigned_by_super_admin":
			return EndStaffAssignment403JSONResponse(Problem{Code: "not_permitted", Message: "an assignment is ended by a current super admin"}), nil
		case "staff_assignment_says_why":
			return EndStaffAssignment400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
		}
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return EndStaffAssignment409JSONResponse{Code: "already_ended", Message: "this assignment has already ended"}, nil
	}
	out, err := s.oneAssignment(ctx, id)
	if err != nil {
		return nil, err
	}
	return EndStaffAssignment200JSONResponse(out), nil
}

// ---- what officers see --------------------------------------------------------------------

func (s *server) ListSocietyStaff(ctx context.Context, req ListSocietyStaffRequestObject) (ListSocietyStaffResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return ListSocietyStaff404JSONResponse(notFound("society")), nil
	}
	items, err := s.assignments(ctx, `society_staff.society_id = $1`, society)
	if err != nil {
		return nil, err
	}
	return ListSocietyStaff200JSONResponse(StaffAssignmentList{Items: items}), nil
}

func (s *server) ListStaffReads(ctx context.Context, req ListStaffReadsRequestObject) (ListStaffReadsResponseObject, error) {
	society := req.SocietyId.String()
	if ok, err := s.officerHere(ctx, society); err != nil || !ok {
		if err != nil {
			return nil, err
		}
		return ListStaffReads404JSONResponse(notFound("society")), nil
	}
	var from, to *string
	if req.Params.From != nil {
		f := req.Params.From.Time.Format("2006-01-02")
		from = &f
	}
	if req.Params.To != nil {
		t := req.Params.To.Time.Format("2006-01-02")
		to = &t
	}
	rows, err := s.db.Query(ctx, `SELECT day, staff_user::text, full_name, reads, members_read, endpoints FROM staff_reads_daily
		WHERE society_id = $1
		  AND day >= coalesce($2::date, (now() AT TIME ZONE 'Africa/Lagos')::date - 30)
		  AND day <= coalesce($3::date, (now() AT TIME ZONE 'Africa/Lagos')::date)
		ORDER BY day DESC, full_name, staff_user`, society, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := StaffReadDays{Items: []StaffReadDay{}}
	for rows.Next() {
		var x StaffReadDay
		var day time.Time
		var user string
		var reads, members int64
		if err := rows.Scan(&day, &user, &x.StaffName, &reads, &members, &x.Endpoints); err != nil {
			return nil, err
		}
		x.Day, x.StaffUserId, x.Reads, x.MembersRead = openapi_types.Date{Time: day}, uuidOf(user), int(reads), int(members)
		out.Items = append(out.Items, x)
	}
	return ListStaffReads200JSONResponse(out), rows.Err()
}
