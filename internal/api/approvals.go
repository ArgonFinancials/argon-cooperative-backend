package api

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// THE APPROVAL ENDPOINTS (PRD 8.4; 0007, 0010). Written against the approved
// acceptance tests, test/tier1/tier1_api_approvals_test.go.
//
//   - The status is DERIVED by the database (approval_status), never stored.
//   - One record, two projections. Officers (a current post in the society,
//     the auditor included) see who signed and who rejected. The request's
//     member sees progress and why, never who. On the FRAUD PATH (looks_wrong)
//     the member sees "referred" and what to do next, and nothing else: it
//     does not go back to the requester, who may be part of it.
//   - Anyone else: 404, identical to a request that does not exist.
//   - Signing and rejecting rest on the person's own PIN step-up: the act and
//     the signature are written in ONE transaction, and the database's rules
//     (0002, 0007–0010) decide. Each refusal is mapped to what the person can
//     do about it.

const referredNextStep = "Speak to your secretary."

var approvalNotFound = Problem{Code: "not_found", Message: "no such request"}

type approvalRow struct {
	id, society          string
	kind                 string
	amount               int64
	member, loan, reason *string
	project              *string
	required             int
	raised, expires      time.Time
}

func (s *server) loadApproval(ctx context.Context, id string) (approvalRow, error) {
	var r approvalRow
	err := s.db.QueryRow(ctx, `SELECT id::text, society_id::text, kind::text, amount_kobo, member_id::text, loan_id::text, reason,
		       required, raised_at, expires_at, project_id::text FROM approval_requests WHERE id = $1`, id).
		Scan(&r.id, &r.society, &r.kind, &r.amount, &r.member, &r.loan, &r.reason, &r.required, &r.raised, &r.expires, &r.project)
	return r, err
}

// projectionFor: "officer" (a current post in the request's society),
// "member" (the request's own member), or "" (neither: 404).
func (s *server) projectionFor(ctx context.Context, r approvalRow) (string, error) {
	var officer, member bool
	err := s.db.QueryRow(ctx, `SELECT person_holds_post($1, $2),
		       EXISTS (SELECT 1 FROM members WHERE id = $3 AND user_id = $1)`, callerOf(ctx), r.society, r.member).
		Scan(&officer, &member)
	switch {
	case err != nil:
		return "", err
	case officer:
		return "officer", nil
	case member:
		return "member", nil
	}
	return "", nil
}

func (s *server) approvalView(ctx context.Context, r approvalRow, projection string) (ApprovalView, error) {
	v := ApprovalView{RequestId: uuidOf(r.id), SocietyId: uuidOf(r.society), Kind: MovementKind(r.kind),
		AmountKobo: Magnitude(koboOf(r.amount)), MemberId: uuidPtr(r.member), LoanId: uuidPtr(r.loan), Reason: r.reason,
		Required: r.required, RaisedAt: r.raised, ExpiresAt: r.expires, Projection: ApprovalViewProjection(projection), ProjectId: uuidPtr(r.project)}
	var st string
	var resubmits, raisedBy *string
	if err := s.db.QueryRow(ctx, `SELECT approval_status($1)::text, (SELECT count(DISTINCT user_id) FROM signatory_approvals WHERE request_id = $1),
		  (SELECT resubmits_id::text FROM approval_requests WHERE id = $1), (SELECT raised_by_user_id::text FROM approval_requests WHERE id = $1)`,
		r.id).Scan(&st, &v.SignedCount, &resubmits, &raisedBy); err != nil {
		return v, err
	}
	v.ResubmitsId = uuidPtr(resubmits)
	if r.kind == "rule_change" {
		rc, err := s.ruleChanges(ctx, `request_id = $1`, r.id, 1)
		if err != nil {
			return v, err
		}
		if len(rc) == 1 {
			v.RuleChange = &rc[0]
		}
	}
	v.Status = ApprovalStatus(st)
	if projection == "officer" {
		// Who raised it (0016; null for a request raised before it): officers
		// only. The member is told progress, never who.
		v.RaisedBy = uuidPtr(raisedBy)
		rows, err := s.db.Query(ctx, `SELECT user_id::text, member_id::text, post_at_signing::text, signed_at
			FROM signatory_approvals WHERE request_id = $1 ORDER BY signed_at, id`, r.id)
		if err != nil {
			return v, err
		}
		sigs := []ApprovalSignature{}
		for rows.Next() {
			var sg ApprovalSignature
			var u, m, post string
			if err := rows.Scan(&u, &m, &post, &sg.SignedAt); err != nil {
				rows.Close()
				return v, err
			}
			sg.UserId, sg.MemberId, sg.Post = uuidOf(u), uuidOf(m), OfficerPost(post)
			sigs = append(sigs, sg)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return v, err
		}
		v.Signatures = &sigs
	}
	if r.kind == "withdrawal_out" {
		if err := s.requestCharges(ctx, r.id, &v); err != nil {
			return v, err
		}
		if err := s.requestPayout(ctx, r.id, &v); err != nil {
			return v, err
		}
	}
	var rj ApprovalRejection
	var reason, by, post string
	err := s.db.QueryRow(ctx, `SELECT reason, note, rejected_at, user_id::text, post_at_rejection::text
		FROM approval_rejections WHERE request_id = $1 LIMIT 1`, r.id).Scan(&reason, &rj.Note, &rj.RejectedAt, &by, &post)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	rj.Reason = RejectionReason(reason)
	fraud := reason == "looks_wrong"
	switch {
	case projection == "officer":
		u, p := uuidOf(by), OfficerPost(post)
		rj.ByUserId, rj.ByPost = &u, &p
		v.Rejection, v.Escalated = &rj, fraud
	case fraud:
		ns := referredNextStep
		v.Status, v.NextStep = "referred", &ns
	default:
		v.Rejection = &rj // why, never by whom
	}
	return v, nil
}

// requestCharges: a withdrawal request's two charges, both projections. The
// charge it was QUOTED when raised (0017's kept quote, never recomputed) and
// the charge its live hold APPLIED (null until a payout is authorised; a
// released hold applies nothing). When both exist and differ, a sentence names
// both and the date the society's charges changed. The totals, their
// comparison and that date are the database's; Go only words them (balance
// handlers piece 3, 2026-10-28).
func (s *server) requestCharges(ctx context.Context, id string, v *ApprovalView) error {
	var hf, hv, hl, hm, ht, qf, qv, ql, qm, qt *int64
	var changed bool
	var since *time.Time
	err := s.db.QueryRow(ctx, `SELECT h.f, h.v, h.l, h.m, h.t,
		       r.quoted_partner_fee_kobo, r.quoted_vat_kobo, r.quoted_statutory_levy_kobo, r.quoted_argon_margin_kobo,
		       CASE WHEN r.quoted_on IS NULL THEN NULL ELSE r.quoted_partner_fee_kobo + r.quoted_vat_kobo + r.quoted_statutory_levy_kobo + r.quoted_argon_margin_kobo END,
		       coalesce(r.quoted_on IS NOT NULL AND h.t IS NOT NULL
		                AND h.t <> r.quoted_partner_fee_kobo + r.quoted_vat_kobo + r.quoted_statutory_levy_kobo + r.quoted_argon_margin_kobo, false),
		       (SELECT max(cs.effective_from) FROM charge_schedules cs
		         WHERE cs.society_id = r.society_id AND cs.kind = 'withdrawal_out' AND cs.effective_from <= h.held_at::date)
		  FROM approval_requests r
		  LEFT JOIN LATERAL (SELECT hh.partner_fee_kobo AS f, hh.vat_kobo AS v, hh.statutory_levy_kobo AS l, hh.argon_margin_kobo AS m,
		                            hh.partner_fee_kobo + hh.vat_kobo + hh.statutory_levy_kobo + hh.argon_margin_kobo AS t, hh.held_at
		                       FROM withdrawal_holds hh
		                      WHERE hh.request_id = r.id AND NOT EXISTS (SELECT 1 FROM withdrawal_hold_releases rl WHERE rl.hold_id = hh.id)
		                      ORDER BY hh.held_at DESC LIMIT 1) h ON true
		 WHERE r.id = $1`, id).Scan(&hf, &hv, &hl, &hm, &ht, &qf, &qv, &ql, &qm, &qt, &changed, &since)
	if err != nil {
		return err
	}
	if ht != nil {
		c := chargesOf(*hf, *hv, *hl, *hm, *ht)
		v.AuthorisedCharges = &c
	}
	if qt != nil {
		c := chargesOf(*qf, *qv, *ql, *qm, *qt)
		v.QuotedCharges = &c
	}
	if changed && since != nil {
		sentence := "The charge changed between your request and its approval: you were quoted " + naira(*qt) +
			" and were charged " + naira(*ht) + ", because the society's charges changed on " + since.Format("2 January 2006") + "."
		v.ChargeChanged = &sentence
	}
	return nil
}

// requestPayout: what became of the payment, both projections (2026-11-21,
// the frontend's finding). The request's newest hold; paid when a payout
// names it, released when a release does; null before any hold.
func (s *server) requestPayout(ctx context.Context, id string, v *ApprovalView) error {
	var p RequestPayout
	var hold string
	var bySignature bool
	err := s.db.QueryRow(ctx, `SELECT h.id::text, coalesce(a.kind = 'approval_signature', false),
		  EXISTS (SELECT 1 FROM vfd_transfers t WHERE t.hold_id = h.id), h.held_at,
		  (SELECT min(e.posted_at) FROM ledger_entries e WHERE e.hold_id = h.id), rl.at, rl.reason
		  FROM withdrawal_holds h LEFT JOIN withdrawal_hold_releases rl ON rl.hold_id = h.id
		  LEFT JOIN credential_acts a ON a.id = h.act_id
		 WHERE h.request_id = $1 ORDER BY h.held_at DESC, h.id DESC LIMIT 1`, id).Scan(&hold, &bySignature, &p.AtVfd, &p.HeldAt, &p.PaidAt, &p.ReleasedAt, &p.ReleaseReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case p.PaidAt != nil:
		p.State = RequestPayoutStatePaid
	case p.ReleasedAt != nil:
		p.State = RequestPayoutStateReleased
	default:
		p.State = RequestPayoutStateOpen
	}
	// Who placed it, and whether it is with VFD (2026-11-25, the frontend):
	// a person may record or release a hold only while nothing was sent.
	p.HoldId, p.PlacedBy = uuidOf(hold), RequestPayoutPlacedByOfficer
	if bySignature {
		p.PlacedBy = RequestPayoutPlacedBySystem
	}
	v.Payout = &p
	return nil
}

func refusedBy(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		if pe.ConstraintName != "" {
			return pe.ConstraintName
		}
		return pe.Code
	}
	return ""
}

// bankRefusals: the hold's refusals over a member's bank details (0040), each
// in the database's sentence, which the member reads.
var bankRefusals = map[string]string{"payout_needs_bank_account": "needs_bank_account", "payout_bank_not_checked": "bank_not_checked",
	"payout_bank_not_found": "bank_not_found", "payout_bank_name_unconfirmed": "bank_name_unconfirmed"}

// The person's step-up did not hold: no proof, someone else's, spent, stale,
// for another act, or minted in this transaction.
var stepUpRefused = map[string]bool{"act_needs_pin_proof": true, "act_proof_for_this_act": true, "proof_minted_elsewhere": true,
	"signature_needs_step_up": true, "signature_act_is_signers": true, "signature_act_kind": true,
	"rejection_needs_step_up": true, "rejection_act_is_rejecters": true, "rejection_act_kind": true}

// onStepUp: in ONE transaction, the caller's act of `kind` spending `proof`,
// then `write` with the act's id.
func (s *server) onStepUp(ctx context.Context, kind, proof string, write func(pgx.Tx, string) error) error {
	x, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer x.Rollback(ctx)
	var act string
	if err := x.QueryRow(ctx, `INSERT INTO credential_acts (kind, actor_user_id, proof_id) VALUES ($1, $2, $3) RETURNING id`,
		kind, callerOf(ctx), proof).Scan(&act); err != nil {
		return err
	}
	if err := write(x, act); err != nil {
		return err
	}
	return x.Commit(ctx)
}

// signingRecord: the caller's member record in the society holding a current
// post, a signing one first. None: empty, and the database refuses the write.
func (s *server) signingRecord(ctx context.Context, society string) (member, post string, err error) {
	err = s.db.QueryRow(ctx, `SELECT m.id::text, a.post::text FROM members m JOIN appointments a ON a.member_id = m.id
		WHERE m.user_id = $1 AND a.society_id = $2 AND a.held_from <= current_date AND (a.held_until IS NULL OR a.held_until >= current_date)
		ORDER BY a.is_signatory DESC, a.held_from DESC LIMIT 1`, callerOf(ctx), society).Scan(&member, &post)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return member, post, err
}

// openForOfficer loads a request the caller may act on: 404 for a request
// that does not exist or one they may not read; an officer projection only.
func (s *server) openForOfficer(ctx context.Context, id string) (approvalRow, bool, error) {
	r, err := s.loadApproval(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	proj, err := s.projectionFor(ctx, r)
	return r, proj == "officer", err
}

func (s *server) GetApproval(ctx context.Context, req GetApprovalRequestObject) (GetApprovalResponseObject, error) {
	r, err := s.loadApproval(ctx, req.RequestId.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return GetApproval404JSONResponse(approvalNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	proj, err := s.projectionFor(ctx, r)
	if err != nil {
		return nil, err
	}
	if proj == "" {
		return GetApproval404JSONResponse(approvalNotFound), nil
	}
	v, err := s.approvalView(ctx, r, proj)
	if err != nil {
		return nil, err
	}
	return GetApproval200JSONResponse(v), nil
}

func (s *server) SignApproval(ctx context.Context, req SignApprovalRequestObject) (SignApprovalResponseObject, error) {
	r, ok, err := s.openForOfficer(ctx, req.RequestId.String())
	if err != nil {
		return nil, err
	}
	if !ok {
		return SignApproval404JSONResponse(approvalNotFound), nil
	}
	member, post, err := s.signingRecord(ctx, r.society)
	if err != nil {
		return nil, err
	}
	err = s.onStepUp(ctx, "approval_signature", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		if _, err := x.Exec(ctx, `INSERT INTO signatory_approvals (request_id, member_id, post_at_signing, act_id) VALUES ($1, $2, $3, $4)`,
			r.id, member, post, act); err != nil {
			return err
		}
		// THE LAST APPROVAL PAYS (§13): the signature that reaches quorum on a
		// withdrawal places its hold, in its own transaction, on its own
		// step-up. When the money no longer fits, the hold is refused and so
		// is the signature: nothing signed, the request still open.
		if r.kind != "withdrawal_out" || r.member == nil {
			return nil
		}
		var approved bool
		if err := x.QueryRow(ctx, `SELECT approval_status($1) = 'approved'`, r.id).Scan(&approved); err != nil || !approved {
			return err
		}
		_, err := x.Exec(ctx, `INSERT INTO withdrawal_holds (request_id, society_id, member_id, amount_kobo, actor_user_id, act_id)
			VALUES ($1, $2, $3, $4, $5, $6)`, r.id, r.society, *r.member, r.amount, callerOf(ctx), act)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c]:
			return SignApproval403JSONResponse(Problem{Code: "step_up_required", Message: "sign with a fresh PIN proof for approval_signature, your own"}), nil
		case c == "signatory_holds_signing_post" || c == "signatory_not_auditor" || c == "signatory_has_user":
			return SignApproval403JSONResponse(Problem{Code: "not_a_signatory", Message: "you hold no current signing post in this society"}), nil
		case c == "borrower_never_signs_own_loan" || c == "signatory_not_guarantor":
			return SignApproval403JSONResponse(Problem{Code: "conflict_of_interest", Message: "the borrower and the guarantors of a loan never sign its requests"}), nil
		case c == "raiser_never_signs": // §10, "raises" (0016)
			return SignApproval403JSONResponse(Problem{Code: "conflict_of_interest", Message: "you raised this request: nobody signs a request they raised. Another signatory signs it"}), nil
		case c == "requester_never_signs_own_withdrawal": // 0011; a refusal, never a 500 (2026-10-30)
			return SignApproval403JSONResponse(Problem{Code: "conflict_of_interest", Message: "this withdrawal is yours: nobody signs their own. Another signatory signs it"}), nil
		case c == "signature_on_decided_request": // 0021: approved, not closed
			return SignApproval409JSONResponse(Problem{Code: "request_decided", Message: "this request is already approved: it takes no more signatures"}), nil
		case c == "signature_before_expiry" || c == "signature_on_open_request":
			return SignApproval409JSONResponse(Problem{Code: "request_closed", Message: "this request has expired or been rejected"}), nil
		case c == "signatory_approvals_one_per_user":
			return SignApproval409JSONResponse(Problem{Code: "already_signed", Message: "you have already signed this request"}), nil
		case c == "withdrawal_within_withdrawable": // the last signature's hold (§13)
			why, werr := s.holdRefusal(ctx, r.id, dbMessage(err))
			if werr != nil {
				return nil, werr
			}
			return SignApproval422JSONResponse(why), nil
		case notConfigured[c]:
			return SignApproval422JSONResponse{Code: "not_configured", Message: dbMessage(err)}, nil
		case bankRefusals[c] != "": // 0040: where the money goes, at the hold
			return SignApproval422JSONResponse{Code: bankRefusals[c], Message: dbMessage(err)}, nil
		case c == "bank_setter_authorises": // 0040: whoever set the bank details
			return SignApproval403JSONResponse(Problem{Code: "conflict_of_interest", Message: dbMessage(err)}), nil
		case c == "loan_guarantors_met" || c == "loan_wallet_accounts": // 0062: the last signature pays a loan out
			return SignApproval422JSONResponse{Code: c, Message: dbMessage(err)}, nil
		}
		return nil, err
	}
	v, err := s.approvalView(ctx, r, "officer")
	if err != nil {
		return nil, err
	}
	return SignApproval201JSONResponse(v), nil
}

func (s *server) RejectApproval(ctx context.Context, req RejectApprovalRequestObject) (RejectApprovalResponseObject, error) {
	r, ok, err := s.openForOfficer(ctx, req.RequestId.String())
	if err != nil {
		return nil, err
	}
	if !ok {
		return RejectApproval404JSONResponse(approvalNotFound), nil
	}
	member, post, err := s.signingRecord(ctx, r.society)
	if err != nil {
		return nil, err
	}
	err = s.onStepUp(ctx, "approval_rejection", req.Body.PinProofId.String(), func(x pgx.Tx, act string) error {
		_, err := x.Exec(ctx, `INSERT INTO approval_rejections (request_id, member_id, user_id, post_at_rejection, reason, note, act_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`, r.id, member, callerOf(ctx), post, string(req.Body.Reason), req.Body.Note, act)
		return err
	})
	if err != nil {
		switch c := refusedBy(err); {
		case stepUpRefused[c]:
			return RejectApproval403JSONResponse(Problem{Code: "step_up_required", Message: "reject with a fresh PIN proof for approval_rejection, your own"}), nil
		case c == "rejecter_holds_signing_post" || c == "rejecter_user_is_member_user":
			return RejectApproval403JSONResponse(Problem{Code: "not_a_signatory", Message: "only a current signatory rejects"}), nil
		case c == "rejection_note_for_looks_wrong":
			return RejectApproval422JSONResponse(Problem{Code: "note_required", Message: "say what looks wrong: it goes to the committee and the auditor"}), nil
		case c == "rejection_on_open_request":
			return RejectApproval409JSONResponse(Problem{Code: "request_closed", Message: "this request is no longer open"}), nil
		case c == "rejecter_has_not_signed":
			return RejectApproval409JSONResponse(Problem{Code: "signed_cannot_reject", Message: "you signed this request; a signatory does not also reject it"}), nil
		}
		return nil, err
	}
	v, err := s.approvalView(ctx, r, "officer")
	if err != nil {
		return nil, err
	}
	return RejectApproval201JSONResponse(v), nil
}
