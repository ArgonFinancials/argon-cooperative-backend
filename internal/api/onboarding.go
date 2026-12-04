package api

// Staff onboard a society from its sheet, and each person is sent their login
// details (0053, the user, 2026-12-04). The database adds each person, gives
// them their Argon ID, and writes where their code goes (their email, else
// their phone); this file draws the codes, sends them after the commit, and
// records what came of each send. A code is never logged, stored or answered.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/argon/backend/internal/auth"
	"github.com/argon/backend/internal/email"
)

var ngLocal = regexp.MustCompile(`^0[789][01][0-9]{8}$`)

// ngPhone: a Nigerian mobile number in +234 form, from +234…, 234… or 0…;
// anything else as given (the database refuses it, naming the line).
func ngPhone(p string) string {
	p = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(p))
	switch {
	case strings.HasPrefix(p, "+234"):
		return p
	case strings.HasPrefix(p, "234") && len(p) == 13:
		return "+" + p
	case ngLocal.MatchString(p):
		return "+234" + p[1:]
	}
	return p
}

func maskedPhone(p string) string { return "•••• " + last4Of(p) }

func maskedTo(delivery, to string) string {
	if delivery == "email" {
		return email.Masked(to)
	}
	return maskedPhone(to)
}

// loginSend: one person's details, drawn in the transaction, sent after it.
type loginSend struct {
	member, codeID, argonID, name, delivery, to, code string
}

func loginEmail(to, society, argonID, code, origin string) email.Message {
	where := "in the Argon app, under Activate"
	if origin != "" {
		where = "at " + origin + "/activate"
	}
	return email.Message{To: to,
		Subject: "Your Argon login details, " + society,
		Text: "You have been added to " + society + " on Argon.\n\n" +
			"    Your Argon ID:       " + argonID + "\n" +
			"    Your one-time code:  " + code + "\n\n" +
			"Go " + where + ", enter your Argon ID (or your phone number) and this code, and choose your own 6-digit PIN. " +
			"The code works once, within 72 hours.\n\n" +
			"After that, sign in with your Argon ID or your phone number, and your PIN.\n\n" +
			"Nobody from Argon or from your society will ever ask you for this code or your PIN.\n"}
}

func loginSMS(society, argonID, code, origin string) string {
	where := "the Argon app"
	if origin != "" {
		where = origin + "/activate"
	}
	return fmt.Sprintf("Argon: you are in %s. Argon ID: %s. One-time code: %s (once, 72 hrs). Set your 6-digit PIN at %s. Never share it.", society, argonID, code, where)
}

// sendLogin sends one person's details and records what came of it. True
// when the provider took it.
func (s *server) sendLogin(ctx context.Context, society string, p loginSend) bool {
	if p.delivery == "email" {
		pid, err := s.email.Send(ctx, loginEmail(p.to, society, p.argonID, p.code, s.appOrigin))
		if err != nil {
			if _, e := s.db.Exec(ctx, `INSERT INTO email_sends (member_id, code_id, kind, sent_to, outcome, detail) VALUES ($1, $2, 'whole', $3, 'failed', $4)`,
				p.member, p.codeID, p.to, err.Error()); e != nil {
				s.log.ErrorContext(ctx, "recording a failed login email", "code_id", p.codeID, "err", e)
			}
			s.log.WarnContext(ctx, "login details NOT emailed", "code_id", p.codeID, "to_domain", email.Masked(p.to))
			return false
		}
		if _, e := s.db.Exec(ctx, `INSERT INTO email_sends (member_id, code_id, kind, sent_to, outcome, provider_id) VALUES ($1, $2, 'whole', $3, 'sent', $4)`,
			p.member, p.codeID, p.to, pid); e != nil {
			s.log.ErrorContext(ctx, "recording a login email", "code_id", p.codeID, "err", e)
		}
		return true
	}
	outcome, msgID, provCode := string(auth.SendUnknown), "", ""
	sent, err := s.sms.Send(ctx, p.to, loginSMS(society, p.argonID, p.code, s.appOrigin))
	switch {
	case errors.Is(err, auth.ErrSMSUnavailable):
		outcome = "no_sender"
	case sent.Outcome != "":
		outcome, msgID, provCode = string(sent.Outcome), sent.MessageID, sent.ProviderCode
	}
	if outcome != string(auth.SendAccepted) {
		msgID = ""
	}
	if outcome != string(auth.SendRefused) {
		provCode = ""
	}
	if _, e := s.db.Exec(ctx, `INSERT INTO enrolment_sms_sends (code_id, sent_to, outcome, provider_message_id, provider_code) VALUES ($1, $2, $3, $4, $5)`,
		p.codeID, p.to, outcome, nilIfEmpty(msgID), nilIfEmpty(provCode)); e != nil {
		s.log.ErrorContext(ctx, "recording a login SMS", "code_id", p.codeID, "err", e)
	}
	if outcome != string(auth.SendAccepted) {
		s.log.WarnContext(ctx, "login details NOT sent by SMS", "code_id", p.codeID, "outcome", outcome)
		return false
	}
	return true
}

// tellOfficers: the society's current chairman and secretary, told who was
// sent details and where (masked), by email, else by SMS; recorded.
func (s *server) tellOfficers(ctx context.Context, onboarding, societyID, society string, sends []loginSend, sentOK []bool) {
	rows, err := s.db.Query(ctx, `SELECT DISTINCT m.id::text, m.full_name, coalesce(m.email, ''), m.phone FROM appointments a JOIN members m ON m.id = a.member_id
		WHERE a.society_id = $1 AND a.post IN ('chairman', 'secretary') AND a.held_from <= current_date AND (a.held_until IS NULL OR a.held_until >= current_date)`, societyID)
	if err != nil {
		s.log.ErrorContext(ctx, "finding the officers to tell of an onboarding", "onboarding", onboarding, "err", err)
		return
	}
	type officer struct{ member, name, email, phone string }
	officers, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (officer, error) {
		var o officer
		return o, r.Scan(&o.member, &o.name, &o.email, &o.phone)
	})
	if err != nil {
		s.log.ErrorContext(ctx, "reading the officers to tell of an onboarding", "onboarding", onboarding, "err", err)
		return
	}
	var list strings.Builder
	failed := 0
	for i, p := range sends {
		state := "sent"
		if !sentOK[i] {
			state, failed = "NOT SENT", failed+1
		}
		fmt.Fprintf(&list, "  %-12s %-30s %-5s %-28s %s\n", p.argonID, p.name, p.delivery, maskedTo(p.delivery, p.to), state)
	}
	for _, o := range officers {
		to, outcome, pid, detail := o.email, "sent", "", ""
		if o.email != "" && s.email != nil {
			id, err := s.email.Send(ctx, email.Message{To: o.email,
				Subject: fmt.Sprintf("Argon: %d people of %s were sent their login details", len(sends), society),
				Text: fmt.Sprintf("Dear %s,\n\nArgon staff added these people to %s on Argon and sent each their Argon ID and a one-time code:\n\n%s\n"+
					"If an email address or phone number above is wrong, the society's secretary corrects it in the app and sends a new code. "+
					"If you do not recognise someone, tell Argon at once.\n", o.name, society, list.String())})
			if err != nil {
				outcome, detail = "failed", err.Error()
			}
			pid = id
		} else {
			to = o.phone
			sent, err := s.sms.Send(ctx, o.phone, fmt.Sprintf("Argon: %d people of %s were sent their login details by Argon staff (%d not sent). See the list in the Argon app; tell Argon if anyone is wrong.",
				len(sends), society, failed))
			if err != nil || sent.Outcome != auth.SendAccepted {
				outcome, detail = "failed", fmt.Sprintf("sms: %v %s", err, sent.Outcome)
			}
			pid = sent.MessageID
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO onboarding_notices (onboarding_id, member_id, sent_to, outcome, provider_id, detail) VALUES ($1, $2, $3, $4, $5, $6)`,
			onboarding, o.member, to, outcome, nilIfEmpty(pid), nilIfEmpty(detail)); err != nil {
			s.log.ErrorContext(ctx, "recording the officers' notice", "onboarding", onboarding, "err", err)
		}
	}
}

func (s *server) OnboardSociety(ctx context.Context, req OnboardSocietyRequestObject) (OnboardSocietyResponseObject, error) {
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society := req.SocietyId.String()
	if !staff || !s.societyExists(ctx, society) {
		return OnboardSociety404JSONResponse(notActable), nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return OnboardSociety400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	if len(b.People) == 0 || len(b.People) > 2000 {
		return OnboardSociety400JSONResponse{Code: "bad_request", Message: "a sheet has 1 to 2000 people"}, nil
	}
	// Every sender the sheet needs, before anything is added.
	needEmail, needSMS := false, false
	for _, p := range b.People {
		if p.Email != nil && strings.TrimSpace(*p.Email) != "" {
			needEmail = true
		} else {
			needSMS = true
		}
	}
	if s.auth == nil || (needEmail && s.email == nil) {
		return OnboardSociety503JSONResponse(Problem{Code: "email_unavailable", Message: "This server cannot send email yet, and the sheet gives email addresses. Nothing was added."}), nil
	}
	if needSMS && s.sms == nil {
		return OnboardSociety503JSONResponse(Problem{Code: "sms_unavailable", Message: "This server cannot send SMS yet, and some people on the sheet have no email. Nothing was added."}), nil
	}
	var societyName string
	if err := s.db.QueryRow(ctx, `SELECT registered_name FROM societies WHERE id = $1`, society).Scan(&societyName); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(b.Reason)
	var resDate any
	if b.ResolutionDate != nil {
		resDate = b.ResolutionDate.Time.Format("2006-01-02")
	}
	today := time.Now().Format("2006-01-02")
	out := OnboardSociety202JSONResponse{SocietyId: req.SocietyId, People: []OnboardedPerson{}, OfficersTold: []OnboardingNotice{}}
	var sends []loginSend
	var onboarding string
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason, resolution_ref, resolution_date)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text, at`, society, callerOf(ctx), b.PinProofId.String(), reason,
			nilIfEmpty(strings.TrimSpace(deref(b.ResolutionRef))), resDate).Scan(&onboarding, &out.At); err != nil {
			return err
		}
		for i, p := range b.People {
			joined := today
			if p.JoinedOn != nil {
				joined = p.JoinedOn.Time.Format("2006-01-02")
			}
			var post any
			if p.Post != nil {
				post = string(*p.Post)
			}
			signs := p.Signatory != nil && *p.Signatory
			var m string
			if err := x.QueryRow(ctx, `SELECT staff_onboard_person($1, $2, $3, $4, $5, $6, $7::date, $8::officer_post, $9)::text`,
				onboarding, i+1, p.FullName, ngPhone(p.Phone), nilIfEmpty(strings.TrimSpace(deref(p.Email))), nilIfEmpty(strings.TrimSpace(deref(p.MemberNumber))),
				joined, post, signs).Scan(&m); err != nil {
				return err
			}
			text, digest := s.auth.NewEnrolmentCode()
			ls := loginSend{member: m, code: text}
			if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, callerOf(ctx), m, digest, reason).Scan(&ls.codeID); err != nil {
				return err
			}
			if err := x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to FROM members m JOIN enrolment_codes c ON c.id = $2 WHERE m.id = $1`,
				m, ls.codeID).Scan(&ls.argonID, &ls.name, &ls.delivery, &ls.to); err != nil {
				return err
			}
			sends = append(sends, ls)
			op := OnboardedPerson{Line: i + 1, MemberId: uuidOf(m), ArgonId: ls.argonID, FullName: ls.name,
				Delivery: OnboardedPersonDelivery(ls.delivery), SentTo: maskedTo(ls.delivery, ls.to), Status: OnboardedPersonStatusSending}
			if p.Post != nil {
				ps := string(*p.Post)
				op.Post = &ps
			}
			out.People = append(out.People, op)
		}
		return nil
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "act_needs_pin_proof":
			return OnboardSociety403JSONResponse(stepUpProblem("founding_officer")), nil
		case code == "staff_acts_assigned":
			return OnboardSociety404JSONResponse(notActable), nil
		case ok:
			return OnboardSociety422JSONResponse{Code: code, Message: msg}, nil
		}
		if uniqueViolation(err) {
			return OnboardSociety422JSONResponse{Code: "member_number_once", Message: "two people on the sheet, or one on the sheet and one already in the society, have the same member number"}, nil
		}
		return nil, err
	}
	out.OnboardingId = uuidOf(onboarding)
	// Sent after the answer: a sheet of hundreds takes minutes. What came of
	// each send is recorded, and read back with getOnboarding.
	go func(ctx context.Context) {
		ok := make([]bool, len(sends))
		for i := range sends {
			ok[i] = s.sendLogin(ctx, societyName, sends[i])
			sends[i].code = ""
		}
		s.tellOfficers(ctx, onboarding, society, societyName, sends, ok)
	}(context.WithoutCancel(ctx))
	return out, nil
}

func (s *server) GetOnboarding(ctx context.Context, req GetOnboardingRequestObject) (GetOnboardingResponseObject, error) {
	none := GetOnboarding404JSONResponse(Problem{Code: "not_found", Message: "no such onboarding of that society, or not one you may read"})
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	society, onboarding := req.SocietyId.String(), req.OnboardingId.String()
	if !staff {
		return none, nil
	}
	// Names and masked addresses of the society's people: a staff read, recorded
	// first, refused when this account may not read the society.
	may, err := s.recordRead(ctx, society, nil, "GET /staff/societies/{societyId}/onboardings/{onboardingId}")
	if err != nil {
		return nil, err
	}
	out := GetOnboarding200JSONResponse{OnboardingId: req.OnboardingId, SocietyId: req.SocietyId, People: []OnboardedPerson{}, OfficersTold: []OnboardingNotice{}}
	if !may {
		return none, nil
	}
	if err := s.db.QueryRow(ctx, `SELECT at FROM staff_onboardings WHERE id = $1 AND society_id = $2`, onboarding, society).Scan(&out.At); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT m.onboarded_line, m.id::text, m.argon_id, m.full_name,
			(SELECT a.post::text FROM appointments a WHERE a.member_id = m.id ORDER BY a.held_from DESC LIMIT 1),
			c.delivery, coalesce(c.sent_to, ''),
			CASE WHEN c.delivery = 'email' THEN
			       CASE WHEN EXISTS (SELECT 1 FROM email_sends e WHERE e.code_id = c.id AND e.outcome = 'sent') THEN 'sent'
			            WHEN EXISTS (SELECT 1 FROM email_sends e WHERE e.code_id = c.id) THEN 'failed' ELSE 'sending' END
			     ELSE
			       CASE WHEN EXISTS (SELECT 1 FROM enrolment_sms_sends e WHERE e.code_id = c.id AND e.outcome = 'accepted') THEN 'sent'
			            WHEN EXISTS (SELECT 1 FROM enrolment_sms_sends e WHERE e.code_id = c.id) THEN 'failed' ELSE 'sending' END
			END
		FROM members m
		JOIN LATERAL (SELECT c.id, c.delivery, c.sent_to FROM enrolment_codes c WHERE c.member_id = m.id ORDER BY c.issued_at DESC LIMIT 1) c ON true
		WHERE m.onboarded_by = $1 ORDER BY m.onboarded_line`, onboarding)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p OnboardedPerson
		var m, delivery, to, status string
		if err := rows.Scan(&p.Line, &m, &p.ArgonId, &p.FullName, &p.Post, &delivery, &to, &status); err != nil {
			rows.Close()
			return nil, err
		}
		p.MemberId, p.Delivery, p.SentTo, p.Status = uuidOf(m), OnboardedPersonDelivery(delivery), maskedTo(delivery, to), OnboardedPersonStatus(status)
		out.People = append(out.People, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	nrows, err := s.db.Query(ctx, `SELECT m.full_name, n.sent_to, n.outcome FROM onboarding_notices n JOIN members m ON m.id = n.member_id
		WHERE n.onboarding_id = $1 ORDER BY n.at`, onboarding)
	if err != nil {
		return nil, err
	}
	defer nrows.Close()
	for nrows.Next() {
		var n OnboardingNotice
		var to, outcome string
		if err := nrows.Scan(&n.Name, &to, &outcome); err != nil {
			return nil, err
		}
		d := "sms"
		if strings.Contains(to, "@") {
			d = "email"
		}
		n.SentTo, n.Status = maskedTo(d, to), OnboardingNoticeStatus(outcome)
		out.OfficersTold = append(out.OfficersTold, n)
	}
	return out, nrows.Err()
}

func (s *server) ResendLoginDetails(ctx context.Context, req ResendLoginDetailsRequestObject) (ResendLoginDetailsResponseObject, error) {
	none := ResendLoginDetails404JSONResponse(Problem{Code: "not_found", Message: "no such person, or not one you may act on"})
	staff, _, err := s.staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		return none, nil
	}
	b := req.Body
	if b == nil || !staffReasonOk(b.Reason) {
		return ResendLoginDetails400JSONResponse{Code: "bad_request", Message: staffReasonShape}, nil
	}
	member := req.MemberId.String()
	var societyName string
	var hasEmail bool
	if err := s.db.QueryRow(ctx, `SELECT s.registered_name, m.email IS NOT NULL FROM members m JOIN societies s ON s.id = m.society_id WHERE m.id = $1`,
		member).Scan(&societyName, &hasEmail); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return none, nil
		}
		return nil, err
	}
	if s.auth == nil || (hasEmail && s.email == nil) {
		return ResendLoginDetails503JSONResponse(Problem{Code: "email_unavailable", Message: "This server cannot send email yet. Nothing was sent."}), nil
	}
	if !hasEmail && s.sms == nil {
		return ResendLoginDetails503JSONResponse(Problem{Code: "sms_unavailable", Message: "This server cannot send SMS yet. Nothing was sent."}), nil
	}
	text, digest := s.auth.NewEnrolmentCode()
	ls := loginSend{member: member, code: text}
	err = pgx.BeginFunc(ctx, s.db, func(x pgx.Tx) error {
		if err := x.QueryRow(ctx, `SELECT staff_issue_login($1, $2, $3, $4)::text`, callerOf(ctx), member, digest, strings.TrimSpace(b.Reason)).Scan(&ls.codeID); err != nil {
			return err
		}
		return x.QueryRow(ctx, `SELECT m.argon_id, m.full_name, c.delivery, c.sent_to FROM members m JOIN enrolment_codes c ON c.id = $2 WHERE m.id = $1`,
			member, ls.codeID).Scan(&ls.argonID, &ls.name, &ls.delivery, &ls.to)
	})
	if err != nil {
		switch code, msg, ok := dbRefusal(err); {
		case code == "staff_acts_assigned":
			return none, nil
		case ok:
			return ResendLoginDetails422JSONResponse{Code: code, Message: msg}, nil
		}
		return nil, err
	}
	status := LoginDetailsSentStatusFailed
	if s.sendLogin(context.WithoutCancel(ctx), societyName, ls) {
		status = LoginDetailsSentStatusSent
	}
	return ResendLoginDetails201JSONResponse{MemberId: req.MemberId, ArgonId: ls.argonID, Delivery: LoginDetailsSentDelivery(ls.delivery),
		SentTo: maskedTo(ls.delivery, ls.to), Status: status}, nil
}

var _ = openapi_types.Date{}
