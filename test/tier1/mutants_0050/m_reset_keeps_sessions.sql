-- DELIBERATELY WRONG (m_reset_keeps_sessions). GENERATED (gen0050.py): a full copy of 0050 with
-- one rule broken, applied over 0050_interface.sql, whose objects are removed first.
-- the interface's objects removed first (the down migration's body).
BEGIN;
ALTER TABLE email_sends DISABLE TRIGGER USER;
DELETE FROM email_sends WHERE member_id IS NULL;
ALTER TABLE email_sends ENABLE TRIGGER USER;
ALTER TABLE email_sends DROP CONSTRAINT email_send_new_device_code;
ALTER TABLE email_sends DROP CONSTRAINT email_send_says_what;
ALTER TABLE email_sends ADD CONSTRAINT email_send_says_what CHECK (CASE outcome WHEN 'sent' THEN code_id IS NOT NULL ELSE btrim(coalesce(detail, '')) <> '' END);
ALTER TABLE email_sends DROP CONSTRAINT IF EXISTS email_send_one_person;
ALTER TABLE email_sends DROP CONSTRAINT email_sends_kind_check;
ALTER TABLE email_sends ADD CONSTRAINT email_sends_kind_check CHECK (kind IN ('whole', 'first_half', 'second_half'));
ALTER TABLE email_sends DROP COLUMN auth_code_id;
ALTER TABLE email_sends DROP COLUMN staff_user;
ALTER TABLE email_sends ALTER COLUMN member_id SET NOT NULL;
DROP FUNCTION operator_reset_staff_pin(UUID, TEXT, TEXT, TEXT);
DROP TABLE staff_pin_resets;
DROP FUNCTION staff_pin_reset_kept();
DROP FUNCTION operator_issue_staff_enrolment(UUID, TEXT, TEXT, TEXT, TEXT);
ALTER TABLE enrolment_codes DISABLE TRIGGER USER;
DELETE FROM enrolment_codes WHERE member_id IS NULL;
ALTER TABLE enrolment_codes ENABLE TRIGGER USER;
ALTER TABLE enrolment_codes ALTER COLUMN member_id SET NOT NULL;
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
  NEW.expires_at := NEW.issued_at + CASE NEW.delivery WHEN 'email' THEN enrolment_email_window() ELSE interval '30 days' END;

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

CREATE OR REPLACE FUNCTION otp_destination(p_user UUID) RETURNS TEXT AS $$
  SELECT CASE WHEN count(DISTINCT phone) = 1 THEN min(phone) END FROM members WHERE user_id = p_user;
$$ LANGUAGE sql STABLE;

CREATE OR REPLACE FUNCTION session_valid(p_token_digest TEXT) RETURNS BOOLEAN AS $$
  SELECT EXISTS (
    SELECT 1 FROM auth_sessions s LEFT JOIN auth_devices d ON d.id = s.device_id
     WHERE s.token_digest = p_token_digest
       AND s.ended_at IS NULL
       AND (d.id IS NULL OR d.revoked_at IS NULL)
       AND NOT (s.privileged AND NOT person_holds_post(s.user_id))           -- term ended: the session ends
       AND auth_now() < s.started_at + CASE WHEN s.privileged OR person_holds_post(s.user_id)
                                            THEN interval '8 hours' ELSE interval '30 days' END);
$$ LANGUAGE sql STABLE;

COMMIT;

BEGIN;

-- ---- where a code goes, and how long a session lasts -------------------------------------
CREATE OR REPLACE FUNCTION otp_destination(p_user UUID) RETURNS TEXT AS $$
  -- 0050: a staff account's codes go to its own email while it is current,
  -- and nowhere once it is ended. Everyone else: the one number all of the
  -- person's member records agree on (0003).
  SELECT CASE WHEN EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = p_user)
    THEN (SELECT email FROM staff_accounts WHERE user_id = p_user AND ended_at IS NULL)
    ELSE (SELECT CASE WHEN count(DISTINCT phone) = 1 THEN min(phone) END FROM members WHERE user_id = p_user) END;
$$ LANGUAGE sql STABLE;

CREATE OR REPLACE FUNCTION session_valid(p_token_digest TEXT) RETURNS BOOLEAN AS $$
  SELECT EXISTS (
    SELECT 1 FROM auth_sessions s LEFT JOIN auth_devices d ON d.id = s.device_id
      LEFT JOIN staff_accounts st ON st.user_id = s.user_id
     WHERE s.token_digest = p_token_digest
       AND s.ended_at IS NULL
       AND (d.id IS NULL OR d.revoked_at IS NULL)
       AND NOT (s.privileged AND NOT person_holds_post(s.user_id))           -- term ended: the session ends
       AND (st.user_id IS NULL OR st.ended_at IS NULL)                        -- 0050: an ended staff account's sessions end with it
       AND auth_now() < s.started_at + CASE WHEN s.privileged OR person_holds_post(s.user_id) OR st.user_id IS NOT NULL
                                            THEN interval '8 hours' ELSE interval '30 days' END);
$$ LANGUAGE sql STABLE;

-- ---- the first PIN ----------------------------------------------------------------------
ALTER TABLE enrolment_codes ALTER COLUMN member_id DROP NOT NULL;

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
  NEW.expires_at := NEW.issued_at + CASE NEW.delivery WHEN 'email' THEN enrolment_email_window() ELSE interval '30 days' END;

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

CREATE FUNCTION operator_issue_staff_enrolment(p_staff UUID, p_digest TEXT, p_operator TEXT, p_login TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v_id UUID;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = p_staff) THEN
    PERFORM auth_refuse('staff_code_current', 'no staff account with that id');
  END IF;
  INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
    VALUES (p_staff, NULL, p_digest, coalesce(p_operator, ''), p_login, p_reason, 'email') RETURNING id INTO v_id;
  RETURN v_id;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION operator_issue_staff_enrolment(UUID, TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;

-- ---- a forgotten PIN ---------------------------------------------------------------------
CREATE TABLE staff_pin_resets (
  id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  staff_user UUID NOT NULL REFERENCES staff_accounts(user_id),
  operator   TEXT NOT NULL,
  login      TEXT NOT NULL,
  reason     TEXT NOT NULL,
  at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE FUNCTION staff_pin_reset_kept() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM auth_refuse('staff_pin_reset_kept', 'a staff PIN reset''s record is never edited or removed');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_pin_resets_kept BEFORE UPDATE OR DELETE ON staff_pin_resets FOR EACH ROW EXECUTE FUNCTION staff_pin_reset_kept();

CREATE FUNCTION operator_reset_staff_pin(p_staff UUID, p_operator TEXT, p_login TEXT, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM staff_operator_said(p_operator, p_login, p_reason);
  IF NOT staff_active(p_staff) THEN
    PERFORM auth_refuse('staff_code_current', 'only a current staff account''s PIN is reset');
  END IF;
  DELETE FROM auth_credentials WHERE user_id = p_staff;
  INSERT INTO staff_pin_resets (staff_user, operator, login, reason) VALUES (p_staff, p_operator, p_login, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION operator_reset_staff_pin(UUID, TEXT, TEXT, TEXT) FROM PUBLIC;

-- ---- what was emailed ---------------------------------------------------------------------
ALTER TABLE email_sends ALTER COLUMN member_id DROP NOT NULL;
ALTER TABLE email_sends ADD COLUMN staff_user UUID REFERENCES staff_accounts(user_id);
ALTER TABLE email_sends ADD COLUMN auth_code_id UUID REFERENCES auth_codes(id);
ALTER TABLE email_sends DROP CONSTRAINT email_sends_kind_check;
ALTER TABLE email_sends ADD CONSTRAINT email_sends_kind_check CHECK (kind IN ('whole', 'first_half', 'second_half', 'new_device'));
ALTER TABLE email_sends ADD CONSTRAINT email_send_one_person CHECK ((member_id IS NULL) <> (staff_user IS NULL));
ALTER TABLE email_sends DROP CONSTRAINT email_send_says_what;
ALTER TABLE email_sends ADD CONSTRAINT email_send_says_what CHECK (CASE outcome WHEN 'sent' THEN (code_id IS NOT NULL) <> (auth_code_id IS NOT NULL) ELSE btrim(coalesce(detail, '')) <> '' END);
ALTER TABLE email_sends ADD CONSTRAINT email_send_new_device_code CHECK ((auth_code_id IS NULL OR kind = 'new_device') AND (kind <> 'new_device' OR code_id IS NULL));

COMMIT;
