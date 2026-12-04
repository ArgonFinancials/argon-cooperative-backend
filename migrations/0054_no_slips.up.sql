-- 0054: NOTHING HANDWRITTEN (the user, 2026-12-04: "I dont want anything
-- hand written given process to the members"). An officer's enrolment code
-- goes to the member's own recorded email, or by SMS to their own recorded
-- phone, for the email window (72 hours); never on a slip. Whoever recorded
-- the phone does not text the code to it (as 0034 has it for the email).
-- The operator's shell path for founding officers is unchanged.
BEGIN;

-- Who recorded a member's phone: the actors of its latest change (a phone
-- change, or a signatory's approval and the request it approves), else the
-- officer who registered the member. Empty when nobody is on record.
CREATE FUNCTION member_phone_setters(p_member UUID) RETURNS SETOF UUID LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  WITH last AS (SELECT n.act_id FROM phone_change_notices n WHERE n.member_id = p_member ORDER BY n.at DESC LIMIT 1)
  SELECT a.actor_user_id FROM last JOIN credential_acts a ON a.id = last.act_id
  UNION
  SELECT rq.actor_user_id FROM last JOIN credential_acts a ON a.id = last.act_id JOIN credential_acts rq ON rq.id = a.request_id
  UNION
  SELECT a.actor_user_id FROM members m JOIN credential_acts a ON a.id = m.registered_by_act
   WHERE m.id = p_member AND NOT EXISTS (SELECT 1 FROM last)
$$;
REVOKE EXECUTE ON FUNCTION member_phone_setters(UUID) FROM PUBLIC;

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
  -- 0054: nothing handwritten reaches a member (the user, 2026-12-04): an
  -- officer's code goes to the member's own email, or by SMS to their own
  -- phone; never on a slip. One asked for (or left at the column's default)
  -- goes by SMS, to their own phone, for the email window. First, so every
  -- rule below sees an SMS.
  IF NEW.delivery = 'slip' AND NEW.issued_by_act IS NOT NULL THEN
    NEW.delivery := 'sms';
    NEW.expires_at := NEW.issued_at + enrolment_email_window();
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
    -- 0053: and to anyone staff onboarded from the society's sheet.
    IF NOT person_holds_post(NEW.user_id, soc) AND NOT member_onboarded(NEW.member_id) THEN
      PERFORM auth_refuse('enrolment_operator_for_officers', 'the operator issues codes to the founding officers only; everyone after gets theirs from an officer of the society');
    END IF;
  END IF;

  -- An emailed code: to the member's own recorded email, from an officer who
  -- did not set it. A slip names no address.
  IF NEW.delivery = 'email' THEN
    IF NEW.issued_by_act IS NULL AND NOT member_onboarded(NEW.member_id) THEN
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
    IF NEW.sent_to IS NULL OR btrim(NEW.sent_to) = '' THEN
      PERFORM auth_refuse('enrolment_sms_needs_phone', 'this member has no phone recorded: a code by SMS needs one');
    END IF;
    -- 0054: as with an email, whoever recorded the number does not text the
    -- code to it: another officer does.
    IF NEW.issued_by_act IS NOT NULL AND a.actor_user_id IN (SELECT member_phone_setters(NEW.member_id)) THEN
      PERFORM auth_refuse('enrolment_sms_set_by_issuer', 'the officer who recorded this member''s phone does not text their code: another officer does');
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

CREATE OR REPLACE FUNCTION enrolment_code_append_only() RETURNS trigger
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  completing BOOLEAN;
  a          credential_acts%ROWTYPE;
  first_by   UUID;
  soc        UUID;
BEGIN
  IF TG_OP = 'DELETE' THEN
    PERFORM auth_refuse('enrolment_code_append_only', 'an enrolment code''s record is never removed');
  END IF;
  IF (NEW.id, NEW.user_id, NEW.member_id, NEW.first_half_digest, NEW.issued_at, NEW.expires_at, NEW.issued_by_act,
      NEW.issued_by_operator, NEW.operator_login, NEW.operator_reason, NEW.replaces_id, NEW.delivery, NEW.sent_to)
     IS DISTINCT FROM
     (OLD.id, OLD.user_id, OLD.member_id, OLD.first_half_digest, OLD.issued_at, OLD.expires_at, OLD.issued_by_act,
      OLD.issued_by_operator, OLD.operator_login, OLD.operator_reason, OLD.replaces_id, OLD.delivery, OLD.sent_to) THEN
    PERFORM auth_refuse('enrolment_code_append_only', 'an enrolment code''s person, issuer, life and first half never change');
  END IF;

  completing := OLD.second_half_digest IS NULL AND NEW.second_half_digest IS NOT NULL;
  IF completing THEN
    -- Half two, once, on a live code waiting for it, and nothing else with it.
    IF OLD.first_half_digest IS NULL OR OLD.used_at IS NOT NULL OR OLD.voided_at IS NOT NULL OR auth_now() >= OLD.expires_at
       OR NEW.second_by_act IS NULL OR NEW.code_digest IS DISTINCT FROM OLD.code_digest
       OR NEW.wrong_tries <> OLD.wrong_tries OR NEW.used_at IS NOT NULL OR NEW.voided_at IS NOT NULL OR NEW.used_device_id IS NOT NULL THEN
      PERFORM auth_refuse('enrolment_code_append_only', 'a second half is added once, alone, to a live code waiting for it');
    END IF;
    SELECT * INTO a FROM credential_acts WHERE id = NEW.second_by_act;
    IF NOT FOUND OR a.kind <> 'enrolment_issue' OR a.target_member_id IS DISTINCT FROM NEW.member_id
       OR a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
      PERFORM auth_refuse('enrolment_code_rests_on_its_act', 'the second half rests on its issuer''s own step-up for THIS member, taken with it');
    END IF;
    SELECT society_id INTO soc FROM members WHERE id = NEW.member_id;
    IF NOT person_holds_post(a.actor_user_id, soc, true) THEN
      PERFORM auth_refuse('enrolment_half_by_signatory', 'each half of a code is issued by a current signatory of the member''s society');
    END IF;
    SELECT actor_user_id INTO first_by FROM credential_acts WHERE id = OLD.issued_by_act;
    IF a.actor_user_id = first_by THEN
      PERFORM auth_refuse('enrolment_halves_two_signatories', 'the two halves come from two different signatories');
    END IF;
    IF NEW.delivery = 'email' AND member_email_setter(NEW.member_id) = a.actor_user_id THEN
      PERFORM auth_refuse('enrolment_email_set_by_issuer', 'the officer who set this member''s email does not email their code: another officer does');
    END IF;
    -- 0054: and the officer who recorded the phone does not text a half to it.
    IF NEW.delivery = 'sms' AND a.actor_user_id IN (SELECT member_phone_setters(NEW.member_id)) THEN
      PERFORM auth_refuse('enrolment_sms_set_by_issuer', 'the officer who recorded this member''s phone does not text their code: another officer does');
    END IF;
    NEW.code_digest := enrolment_assembled(NEW.first_half_digest, NEW.second_half_digest);
    RETURN NEW;
  END IF;

  IF (NEW.code_digest, NEW.second_half_digest, NEW.second_by_act) IS DISTINCT FROM (OLD.code_digest, OLD.second_half_digest, OLD.second_by_act)
     OR OLD.used_at IS NOT NULL OR OLD.voided_at IS NOT NULL
     OR NEW.wrong_tries NOT IN (OLD.wrong_tries, OLD.wrong_tries + 1)
     OR (NEW.used_at IS NOT NULL AND NEW.voided_at IS NOT NULL)
     OR (NEW.used_device_id IS NOT NULL) <> (NEW.used_at IS NOT NULL) THEN
    PERFORM auth_refuse('enrolment_code_append_only', 'an enrolment code only moves forward: tried, used (with the device it trusted) or voided, once, while live');
  END IF;
  IF NEW.wrong_tries >= 5 AND NEW.voided_at IS NULL THEN
    NEW.voided_at := auth_now(); NEW.void_reason := 'wrong_tries';
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

COMMIT;
