BEGIN;
CREATE OR REPLACE FUNCTION member_email_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
BEGIN
  IF NEW.email IS NOT NULL THEN
    NEW.email := lower(btrim(NEW.email));
  END IF;
  IF TG_OP = 'UPDATE' AND NEW.email IS NOT DISTINCT FROM OLD.email THEN
    -- The record of who set it moves only with the email itself.
    IF (NEW.email_set_by_act, NEW.email_set_at) IS DISTINCT FROM (OLD.email_set_by_act, OLD.email_set_at) THEN
      PERFORM auth_refuse('email_act', 'who set a member''s email, and when, changes only when the email does');
    END IF;
    RETURN NEW;
  END IF;
  IF TG_OP = 'INSERT' AND NEW.email IS NULL AND NEW.email_set_by_act IS NULL THEN
    NEW.email_set_at := NULL;
    RETURN NEW;
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = NEW.email_set_by_act;
  IF NOT FOUND OR a.kind NOT IN ('member_email', 'member_register') OR a.act_xid IS DISTINCT FROM pg_current_xact_id()
     OR (TG_OP = 'UPDATE' AND NEW.email_set_by_act IS NOT DISTINCT FROM OLD.email_set_by_act) THEN
    PERFORM auth_refuse('email_act', 'a member''s email is set on the setter''s own member_email act (or the registration''s), taken with it');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
                  WHERE m.user_id = a.actor_user_id AND ap.society_id = NEW.society_id AND ap.post = 'secretary'
                    AND ap.held_from <= auth_today() AND (ap.held_until IS NULL OR ap.held_until >= auth_today())) THEN
    PERFORM auth_refuse('email_by_secretary', 'a member''s email is set by the society''s current secretary');
  END IF;
  NEW.email_set_at := auth_now();
  RETURN NEW;
END $$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION enrolment_code_admissible() RETURNS trigger
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a      credential_acts%ROWTYPE;
  soc    UUID;
  v_old  UUID;
  v_email TEXT;
BEGIN
  PERFORM auth_server_time(NEW.issued_at, 'enrolment_code_born_fresh');
  IF NEW.wrong_tries <> 0 OR NEW.used_at IS NOT NULL OR NEW.voided_at IS NOT NULL OR NEW.void_reason IS NOT NULL OR NEW.replaces_id IS NOT NULL THEN
    PERFORM auth_refuse('enrolment_code_born_fresh', 'an enrolment code is born untried, unused and live');
  END IF;
  -- Born whole, or born waiting for its second half: never both, never complete.
  IF NOT ((NEW.code_digest IS NOT NULL AND NEW.first_half_digest IS NULL)
          OR (NEW.code_digest IS NULL AND NEW.first_half_digest IS NOT NULL))
     OR NEW.second_half_digest IS NOT NULL OR NEW.second_by_act IS NOT NULL THEN
    PERFORM auth_refuse('enrolment_code_one_shape', 'a code is born whole, or with its first half alone; the second half comes from a second signatory''s own act');
  END IF;
  -- The server's, whatever was asked: 30 days for a slip, the email window for an email.
  NEW.expires_at := NEW.issued_at + CASE NEW.delivery WHEN 'slip' THEN interval '30 days' ELSE enrolment_email_window() END;
  -- 0051: a code by SMS is a founding officer's, from the operator's branch
  -- (staff in the app): never an officer's act. Checked first.
  IF NEW.delivery = 'sms' AND NEW.issued_by_act IS NOT NULL THEN
    PERFORM auth_refuse('enrolment_sms_by_operator', 'a code by SMS is a founding officer''s, from the operator''s branch (staff in the app)');
  END IF;

  -- 0050: A STAFF MEMBER'S CODE (stage 5). The operator's alone, whole, to the
  -- staff account's own email, for the email window; never a member record.
  -- Not an officer's and not a super admin's: whoever could issue a staff
  -- account's code could sign in as it (§10's fifth reach).
  IF EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = NEW.user_id) THEN
    IF NEW.member_id IS NOT NULL THEN
      PERFORM auth_refuse('staff_code_no_member', 'a staff member''s code names no member record: staff are never members');
    END IF;
    IF NOT staff_active(NEW.user_id) THEN
      PERFORM auth_refuse('staff_code_current', 'a code is issued only to a current staff account');
    END IF;
    IF NEW.issued_by_operator IS NULL OR NEW.issued_by_act IS NOT NULL OR NEW.first_half_digest IS NOT NULL THEN
      PERFORM auth_refuse('staff_code_by_operator', 'a staff member''s code is the operator''s, whole: never an officer''s or a super admin''s');
    END IF;
    IF btrim(NEW.issued_by_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
    IF btrim(coalesce(NEW.operator_login, '')) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
    IF btrim(coalesce(NEW.operator_reason, '')) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'an enrolment code from the operator says why'); END IF;
    NEW.delivery := 'email';
    NEW.expires_at := NEW.issued_at + enrolment_email_window();
    NEW.sent_to := (SELECT email FROM staff_accounts WHERE user_id = NEW.user_id);
    UPDATE enrolment_codes SET voided_at = auth_now(), void_reason = 'reissued'
     WHERE user_id = NEW.user_id AND used_at IS NULL AND voided_at IS NULL
    RETURNING id INTO v_old;
    NEW.replaces_id := v_old;
    RETURN NEW;
  END IF;

  SELECT society_id INTO soc FROM members WHERE id = NEW.member_id AND user_id = NEW.user_id;
  IF NOT FOUND THEN
    PERFORM auth_refuse('enrolment_code_for_the_member', 'an enrolment code is for the person the member record belongs to');
  END IF;

  IF (NEW.issued_by_act IS NULL) = (NEW.issued_by_operator IS NULL) THEN
    PERFORM auth_refuse('enrolment_code_has_issuer', 'an enrolment code names one issuer: an officer''s act, or the operator');
  END IF;
  IF NEW.issued_by_act IS NOT NULL THEN
    SELECT * INTO a FROM credential_acts WHERE id = NEW.issued_by_act;
    IF NOT FOUND OR a.kind <> 'enrolment_issue' OR a.target_member_id IS DISTINCT FROM NEW.member_id
       OR a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
      PERFORM auth_refuse('enrolment_code_rests_on_its_act', 'an officer''s code rests on their own step-up for THIS member, taken with it');
    END IF;
    -- §10's fifth reach: a signatory's code, from two other signatories.
    IF NEW.first_half_digest IS NULL AND person_holds_post(NEW.user_id, soc, true) THEN
      PERFORM auth_refuse('enrolment_signatory_two_halves', 'a code for someone who holds a signing post comes in two halves, from two other current signatories');
    END IF;
    IF NEW.first_half_digest IS NOT NULL AND NOT person_holds_post(a.actor_user_id, soc, true) THEN
      PERFORM auth_refuse('enrolment_half_by_signatory', 'each half of a code is issued by a current signatory of the member''s society');
    END IF;
  ELSE
    IF NEW.first_half_digest IS NOT NULL THEN
      PERFORM auth_refuse('enrolment_code_one_shape', 'the operator issues a founding officer''s code whole');
    END IF;
    IF btrim(NEW.issued_by_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
    IF btrim(coalesce(NEW.operator_login, '')) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
    IF btrim(coalesce(NEW.operator_reason, '')) = '' THEN PERFORM auth_refuse('operator_gives_reason', 'an enrolment code from the operator says why'); END IF;
    IF NOT person_holds_post(NEW.user_id, soc) THEN
      PERFORM auth_refuse('enrolment_operator_for_officers', 'the operator issues codes to the founding officers only; everyone after gets theirs from an officer of the society');
    END IF;
  END IF;

  -- An emailed code: to the member's own recorded email, from an officer who
  -- did not set it. A slip names no address.
  IF NEW.delivery = 'email' THEN
    IF NEW.issued_by_act IS NULL THEN
      PERFORM auth_refuse('enrolment_email_by_officer', 'the operator issues a founding officer''s code on a slip; codes are emailed by the society''s officers');
    END IF;
    SELECT email INTO v_email FROM members WHERE id = NEW.member_id;
    IF v_email IS NULL THEN
      PERFORM auth_refuse('enrolment_email_needs_address', 'this member has no email recorded: the secretary sets it, or the code is issued on a slip');
    END IF;
    IF member_email_setter(NEW.member_id) = a.actor_user_id THEN
      PERFORM auth_refuse('enrolment_email_set_by_issuer', 'the officer who set this member''s email does not email their code: another officer does');
    END IF;
    NEW.sent_to := v_email;
  ELSIF NEW.delivery = 'sms' THEN
    -- 0051: a founding officer's code, appointed by staff in the app, goes
    -- straight to the officer's own phone and is never shown to the staff
    -- member (2026-12-02): to the member's own phone.
    NEW.sent_to := (SELECT phone FROM members WHERE id = NEW.member_id);
    IF NEW.sent_to IS NULL THEN
      PERFORM auth_refuse('enrolment_sms_needs_phone', 'this founding officer has no phone recorded: a code by SMS needs one');
    END IF;
  ELSE
    NEW.sent_to := NULL;
  END IF;

  -- One live code (a pending one included): a new one voids it, and names it.
  UPDATE enrolment_codes SET voided_at = auth_now(), void_reason = 'reissued'
   WHERE user_id = NEW.user_id AND used_at IS NULL AND voided_at IS NULL
  RETURNING id INTO v_old;
  NEW.replaces_id := v_old;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS onboarding_notices_kept ON onboarding_notices;
DROP TABLE IF EXISTS onboarding_notices;
DROP FUNCTION IF EXISTS onboarding_notice_kept();
DROP FUNCTION IF EXISTS staff_issue_login(UUID, UUID, TEXT, TEXT);
DROP FUNCTION IF EXISTS staff_onboard_person(UUID, INT, TEXT, TEXT, TEXT, TEXT, DATE, officer_post, BOOLEAN);
DROP TRIGGER IF EXISTS members_onboarded_admissible ON members;
DROP FUNCTION IF EXISTS member_onboarded_admissible();
ALTER TABLE members DROP COLUMN IF EXISTS onboarded_line;
ALTER TABLE members DROP COLUMN IF EXISTS onboarded_by;
DROP FUNCTION IF EXISTS member_onboarded(UUID);
DROP FUNCTION IF EXISTS staff_onboarding_now(UUID);
DROP TRIGGER IF EXISTS staff_onboardings_admissible ON staff_onboardings;
DROP TABLE IF EXISTS staff_onboardings;
DROP FUNCTION IF EXISTS staff_onboarding_admissible();
COMMIT;
