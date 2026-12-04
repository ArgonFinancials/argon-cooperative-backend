//go:build tier1

// THE REFERENCE for staff onboarding a society from its sheet (0053, the
// user, 2026-12-04): written apart from internal/api/onboarding.go, for the
// API tests in tier1_api_onboarding_test.go, and broken one named way per run
// (suite staff_api, --svc). It sends before it answers; the server sends
// after, and the tests read what came of it back either way.
package tier1

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/argon/backend/internal/api"
	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/email"
)

type fakeSend struct{ member, code, codeID, argon, name, delivery, to, phone string }

func fakeMasked(delivery, to string) string {
	if delivery == "email" {
		return email.Masked(to)
	}
	if len(to) < 4 {
		return "••••"
	}
	return "•••• " + to[len(to)-4:]
}

var fakeCodeKey = []byte("test-code-key-not-a-secret")

// fakeSendLogin: one person's details, and the record of what came of it.
func (f *fakeAPI) fakeSendLogin(ctx context.Context, society string, p fakeSend) bool {
	code := p.code
	if f.brk == "onboard_wrong_code" {
		code, _ = auth.DrawEnrolmentCode(fakeCodeKey)
	}
	text := fmt.Sprintf("You are in %s on Argon. Argon ID: %s. One-time code: %s. Choose your own 6-digit PIN.", society, p.argon, code)
	if p.delivery == "email" && f.brk != "onboard_sms_when_email" {
		pid, err := testMail.Send(ctx, email.Message{To: p.to, Subject: "Your Argon login details", Text: text})
		outcome, detail := "sent", ""
		if err != nil {
			outcome, detail = "failed", err.Error()
		}
		f.db.Exec(ctx, `INSERT INTO email_sends (member_id, code_id, kind, sent_to, outcome, provider_id, detail) VALUES ($1, $2, 'whole', $3, $4, NULLIF($5, ''), NULLIF($6, ''))`,
			p.member, p.codeID, p.to, outcome, pid, detail)
		return err == nil
	}
	to := p.to
	if p.delivery == "email" {
		to = p.phone
	}
	sent, _ := testNoticeSMS.Send(ctx, to, "Argon: "+text)
	outcome := string(sent.Outcome)
	if outcome == "" {
		outcome = "unknown"
	}
	if p.delivery == "sms" {
		f.db.Exec(ctx, `INSERT INTO enrolment_sms_sends (code_id, sent_to, outcome, provider_message_id) VALUES ($1, $2, $3, NULLIF($4, ''))`,
			p.codeID, to, outcome, sent.MessageID)
	}
	return outcome == "accepted"
}

func (f *fakeAPI) OnboardSociety(ctx context.Context, req api.OnboardSocietyRequestObject) (api.OnboardSocietyResponseObject, error) {
	none := api.OnboardSociety404JSONResponse{Code: "not_found", Message: "no such society"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 || len(b.People) == 0 {
		return api.OnboardSociety400JSONResponse{Code: "bad_request", Message: "a reason and at least one person"}, nil
	}
	needEmail := false
	for _, p := range b.People {
		if strings.TrimSpace(deref(p.Email)) != "" {
			needEmail = true
		}
	}
	if needEmail && f.noEmail && f.brk != "onboard_no_sender_check" {
		return api.OnboardSociety503JSONResponse{Code: "email_unavailable", Message: "no email sender; nothing added"}, nil
	}
	society := req.SocietyId.String()
	var name string
	if err := f.db.QueryRow(ctx, `SELECT registered_name FROM societies WHERE id = $1`, society).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	caller := ctx.Value(ctxUser{}).(string)
	out := api.OnboardSociety202JSONResponse{SocietyId: req.SocietyId, People: []api.OnboardedPerson{}, OfficersTold: []api.OnboardingNotice{}}
	var sends []fakeSend
	var onb string
	err := pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		var rd any
		if b.ResolutionDate != nil {
			rd = b.ResolutionDate.Time.Format("2006-01-02")
		}
		if err := x.QueryRow(ctx, `INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason, resolution_ref, resolution_date)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6) RETURNING id::text, at`, society, caller, b.PinProofId.String(), b.Reason, deref(b.ResolutionRef), rd).Scan(&onb, &out.At); err != nil {
			return err
		}
		for i, p := range b.People {
			row := func(x pgx.Tx) error {
				joined := time.Now().Format("2006-01-02")
				if p.JoinedOn != nil {
					joined = p.JoinedOn.Time.Format("2006-01-02")
				}
				var post any
				if p.Post != nil {
					post = string(*p.Post)
				}
				var m string
				if err := x.QueryRow(ctx, `SELECT staff_onboard_person($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), $7::date, $8::officer_post, $9)::text`,
					onb, i+1, p.FullName, normalPhone(p.Phone), strings.TrimSpace(deref(p.Email)), strings.TrimSpace(deref(p.MemberNumber)), joined, post,
					p.Signatory != nil && *p.Signatory).Scan(&m); err != nil {
					return err
				}
				text, digest := auth.DrawEnrolmentCode(fakeCodeKey)
				s := fakeSend{member: m, code: text}
				if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, caller, m, digest, b.Reason).Scan(&s.codeID); err != nil {
					return err
				}
				if err := x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to, m.phone FROM enrolment_codes c JOIN members m ON m.id = c.member_id WHERE c.id = $1`,
					s.codeID).Scan(&s.argon, &s.name, &s.delivery, &s.to, &s.phone); err != nil {
					return err
				}
				sends = append(sends, s)
				op := api.OnboardedPerson{Line: i + 1, MemberId: uuidOf(m), ArgonId: s.argon, FullName: s.name, Delivery: api.OnboardedPersonDelivery(s.delivery),
					SentTo: fakeMasked(s.delivery, s.to), Status: api.OnboardedPersonStatusSending}
				if f.brk == "onboard_code_in_response" {
					op.SentTo = text
				}
				out.People = append(out.People, op)
				return nil
			}
			if f.brk != "onboard_partial_sheet" {
				if err := row(x); err != nil {
					return err
				}
				continue
			}
			sp, err := x.Begin(ctx)
			if err != nil {
				return err
			}
			if row(sp) != nil {
				sp.Rollback(ctx)
				continue
			}
			if err := sp.Commit(ctx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		code, msg, ok := fakeRefusal(err)
		var pe *pgconn.PgError
		switch {
		case code == "act_needs_pin_proof":
			return api.OnboardSociety403JSONResponse(stepUpProblem("founding_officer")), nil
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.OnboardSociety422JSONResponse{Code: code, Message: msg}, nil
		case errors.As(err, &pe) && pe.Code == "23505":
			return api.OnboardSociety422JSONResponse{Code: "member_number_once", Message: "a member number twice"}, nil
		}
		return nil, err
	}
	out.OnboardingId = uuidOf(onb)
	ok := make([]bool, len(sends))
	for i := range sends {
		ok[i] = f.fakeSendLogin(ctx, name, sends[i])
	}
	if f.brk != "onboard_officers_untold" {
		var list strings.Builder
		for i, s := range sends {
			fmt.Fprintf(&list, "%s %s %s %s %v\n", s.argon, s.name, s.delivery, fakeMasked(s.delivery, s.to), ok[i])
			if f.brk == "onboard_officers_see_codes" {
				list.WriteString(s.code + "\n")
			}
		}
		rows, err := f.db.Query(ctx, `SELECT m.id::text, m.full_name, coalesce(m.email, ''), m.phone FROM appointments a JOIN members m ON m.id = a.member_id
			WHERE a.society_id = $1 AND a.post IN ('chairman', 'secretary') AND a.held_from <= current_date AND (a.held_until IS NULL OR a.held_until >= current_date)`, society)
		if err != nil {
			return nil, err
		}
		type off struct{ id, name, email, phone string }
		offs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (off, error) {
			var o off
			return o, r.Scan(&o.id, &o.name, &o.email, &o.phone)
		})
		if err != nil {
			return nil, err
		}
		for _, o := range offs {
			to, outcome := o.email, "sent"
			if o.email != "" {
				if _, err := testMail.Send(ctx, email.Message{To: o.email, Subject: "Argon: people of " + name + " were sent their login details", Text: list.String()}); err != nil {
					outcome = "failed"
				}
			} else {
				to = o.phone
				if s, _ := testNoticeSMS.Send(ctx, o.phone, fmt.Sprintf("Argon: %d people of %s were sent their login details.", len(sends), name)); s.Outcome != auth.SendAccepted {
					outcome = "failed"
				}
			}
			f.db.Exec(ctx, `INSERT INTO onboarding_notices (onboarding_id, member_id, sent_to, outcome) VALUES ($1, $2, $3, $4)`, onb, o.id, to, outcome)
		}
	}
	return out, nil
}

func (f *fakeAPI) GetOnboarding(ctx context.Context, req api.GetOnboardingRequestObject) (api.GetOnboardingResponseObject, error) {
	none := api.GetOnboarding404JSONResponse{Code: "not_found", Message: "no such onboarding"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	society, onb := req.SocietyId.String(), req.OnboardingId.String()
	if f.brk != "onboard_get_any_staff" {
		if _, err := f.db.Exec(ctx, `INSERT INTO staff_reads (staff_user, society_id, endpoint) VALUES ($1, $2, 'GET /staff/societies/{societyId}/onboardings/{onboardingId}')`,
			ctx.Value(ctxUser{}).(string), society); err != nil {
			return none, nil
		}
	}
	out := api.GetOnboarding200JSONResponse{OnboardingId: req.OnboardingId, SocietyId: req.SocietyId, People: []api.OnboardedPerson{}, OfficersTold: []api.OnboardingNotice{}}
	if err := f.db.QueryRow(ctx, `SELECT at FROM staff_onboardings WHERE id = $1 AND society_id = $2`, onb, society).Scan(&out.At); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	rows, err := f.db.Query(ctx, `SELECT m.onboarded_line, m.id::text, m.argon_id, m.full_name, c.id::text, c.delivery, c.sent_to
		FROM members m JOIN LATERAL (SELECT id, delivery, sent_to FROM enrolment_codes WHERE member_id = m.id ORDER BY issued_at DESC LIMIT 1) c ON true
		WHERE m.onboarded_by = $1 ORDER BY m.onboarded_line`, onb)
	if err != nil {
		return nil, err
	}
	type person struct {
		p                       api.OnboardedPerson
		m, code, delivery, to string
	}
	ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (person, error) {
		var x person
		return x, r.Scan(&x.p.Line, &x.m, &x.p.ArgonId, &x.p.FullName, &x.code, &x.delivery, &x.to)
	})
	if err != nil {
		return nil, err
	}
	for _, x := range ps {
		var outcomes []string
		q := `SELECT outcome FROM email_sends WHERE code_id = $1`
		if x.delivery == "sms" {
			q = `SELECT outcome FROM enrolment_sms_sends WHERE code_id = $1`
		}
		r, err := f.db.Query(ctx, q, x.code)
		if err != nil {
			return nil, err
		}
		outcomes, _ = pgx.CollectRows(r, pgx.RowTo[string])
		status := api.OnboardedPersonStatusSending
		for _, o := range outcomes {
			if o == "sent" || o == "accepted" {
				status = api.OnboardedPersonStatusSent
				break
			}
			status = api.OnboardedPersonStatusFailed
		}
		x.p.MemberId, x.p.Delivery, x.p.SentTo, x.p.Status = uuidOf(x.m), api.OnboardedPersonDelivery(x.delivery), fakeMasked(x.delivery, x.to), status
		out.People = append(out.People, x.p)
	}
	nr, err := f.db.Query(ctx, `SELECT m.full_name, n.sent_to, n.outcome FROM onboarding_notices n JOIN members m ON m.id = n.member_id WHERE n.onboarding_id = $1`, onb)
	if err != nil {
		return nil, err
	}
	defer nr.Close()
	for nr.Next() {
		var n api.OnboardingNotice
		var to, outcome string
		if err := nr.Scan(&n.Name, &to, &outcome); err != nil {
			return nil, err
		}
		d := "sms"
		if strings.Contains(to, "@") {
			d = "email"
		}
		n.SentTo, n.Status = fakeMasked(d, to), api.OnboardingNoticeStatus(outcome)
		out.OfficersTold = append(out.OfficersTold, n)
	}
	return out, nr.Err()
}

func (f *fakeAPI) ResendLoginDetails(ctx context.Context, req api.ResendLoginDetailsRequestObject) (api.ResendLoginDetailsResponseObject, error) {
	none := api.ResendLoginDetails404JSONResponse{Code: "not_found", Message: "no such person"}
	if staff, _ := f.staffOf(ctx); !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || len(strings.TrimSpace(b.Reason)) < 11 {
		return api.ResendLoginDetails400JSONResponse{Code: "bad_request", Message: "a reason"}, nil
	}
	member := req.MemberId.String()
	var name string
	if err := f.db.QueryRow(ctx, `SELECT s.registered_name FROM members m JOIN societies s ON s.id = m.society_id WHERE m.id = $1`, member).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	text, digest := auth.DrawEnrolmentCode(fakeCodeKey)
	s := fakeSend{member: member, code: text}
	err := pgx.BeginFunc(ctx, f.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, ctx.Value(ctxUser{}).(string), member, digest, b.Reason).Scan(&s.codeID); err != nil {
			return err
		}
		return x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to, m.phone FROM enrolment_codes c JOIN members m ON m.id = c.member_id WHERE c.id = $1`,
			s.codeID).Scan(&s.argon, &s.name, &s.delivery, &s.to, &s.phone)
	})
	if err != nil {
		code, msg, ok := fakeRefusal(err)
		switch {
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return api.ResendLoginDetails422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	status := api.LoginDetailsSentStatusFailed
	if f.fakeSendLogin(ctx, name, s) {
		status = api.LoginDetailsSentStatusSent
	}
	shown := fakeMasked(s.delivery, s.to)
	if f.brk == "resend_code_in_response" {
		shown = text
	}
	return api.ResendLoginDetails201JSONResponse{MemberId: req.MemberId, ArgonId: s.argon, Delivery: api.LoginDetailsSentDelivery(s.delivery), SentTo: shown, Status: status}, nil
}
