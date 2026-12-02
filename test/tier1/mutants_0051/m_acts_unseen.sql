-- DELIBERATELY WRONG (m_acts_unseen). GENERATED (gen0051.py): a full copy of 0051 with
-- one rule broken, applied over 0051_interface.sql, whose objects are removed first.
-- the interface's objects removed first (the down migration's body).
BEGIN;
DROP VIEW society_staff_acts;
DROP FUNCTION staff_set_society_setting(UUID, UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT);
DROP FUNCTION staff_issue_founding_code(UUID, UUID, UUID, TEXT, TEXT);
DROP FUNCTION staff_appoint_founding_officer(UUID, UUID, UUID, TEXT, TEXT, TEXT, DATE, officer_post, BOOLEAN, TEXT, DATE, TEXT);
DROP FUNCTION staff_found_society(UUID, UUID, TEXT, TEXT, TEXT, TEXT, INT, INT, INT, INT, BIGINT, TEXT, DATE, TEXT);
DROP FUNCTION staff_may_act(UUID, UUID);
DROP FUNCTION staff_as_login(UUID);
DROP FUNCTION staff_as_operator(UUID);
DROP TABLE staff_acts;
DROP FUNCTION staff_act_kept();
DROP TABLE enrolment_sms_sends;
DROP FUNCTION enrolment_sms_send_kept();
ALTER TABLE enrolment_codes DISABLE TRIGGER USER;
DELETE FROM enrolment_codes WHERE delivery = 'sms';
ALTER TABLE enrolment_codes ENABLE TRIGGER USER;
ALTER TABLE enrolment_codes DROP CONSTRAINT enrolment_delivery_known;
ALTER TABLE enrolment_codes ADD CONSTRAINT enrolment_delivery_known CHECK (delivery IN ('slip', 'email'));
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

ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment'));
COMMIT;

BEGIN;

ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting'));

-- ---- a founding officer's code, by SMS --------------------------------------------------
ALTER TABLE enrolment_codes DROP CONSTRAINT enrolment_delivery_known;
ALTER TABLE enrolment_codes ADD CONSTRAINT enrolment_delivery_known CHECK (delivery IN ('slip', 'email', 'sms'));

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

CREATE TABLE enrolment_sms_sends (
  id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  code_id             UUID NOT NULL REFERENCES enrolment_codes(id),
  sent_to             TEXT NOT NULL,
  outcome             TEXT NOT NULL CHECK (outcome IN ('accepted', 'refused', 'not_reached', 'unknown', 'no_sender')),
  provider_message_id TEXT,
  provider_code       TEXT,
  at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE FUNCTION enrolment_sms_send_kept() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM auth_refuse('enrolment_sms_send_kept', 'what came of sending a code is never edited or removed');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER enrolment_sms_sends_kept BEFORE UPDATE OR DELETE ON enrolment_sms_sends FOR EACH ROW EXECUTE FUNCTION enrolment_sms_send_kept();

-- ---- what staff did --------------------------------------------------------------------------
CREATE TABLE staff_acts (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  staff_user  UUID NOT NULL REFERENCES staff_accounts(user_id),
  society_id  UUID NOT NULL REFERENCES societies(id),
  act         TEXT NOT NULL CHECK (act IN ('founding', 'founding_officer', 'founding_code', 'setting')),
  subject     TEXT NOT NULL,
  reason      TEXT NOT NULL,
  at          TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX staff_acts_society_at ON staff_acts (society_id, at);
CREATE FUNCTION staff_act_kept() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM auth_refuse('staff_act_kept', 'what staff did is never edited or removed');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_acts_kept BEFORE UPDATE OR DELETE ON staff_acts FOR EACH ROW EXECUTE FUNCTION staff_act_kept();

-- The operator's name and login, as the staff member's.
CREATE FUNCTION staff_as_operator(p_staff UUID) RETURNS TEXT STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT u.full_name || ' (Argon staff)' FROM users u WHERE u.id = p_staff
$$;
CREATE FUNCTION staff_as_login(p_staff UUID) RETURNS TEXT IMMUTABLE LANGUAGE sql AS $$
  SELECT 'staff account ' || p_staff::text || ', in the app'
$$;

-- Staff who may act on a society: who may read it (assigned, or a super admin).
CREATE FUNCTION staff_may_act(p_staff UUID, p_society UUID) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT staff_can_read(p_staff, p_society) THEN
    PERFORM auth_refuse('staff_acts_assigned', 'staff act only on a society assigned to them (a super admin, on any)');
  END IF;
END $$ LANGUAGE plpgsql;

-- ---- founding (super admins; the backup gate is the API's) ----------------------------------
CREATE FUNCTION staff_found_society(p_staff UUID, p_proof UUID, p_code TEXT, p_name TEXT, p_reg TEXT, p_directorate TEXT,
    p_withdrawal INT, p_write_off INT, p_signatures INT, p_request_days INT, p_guard_kobo BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v UUID;
BEGIN
  IF NOT staff_super_admin(p_staff) THEN
    PERFORM auth_refuse('staff_founds_super_admin', 'a new society is founded by a super admin (2026-12-02)');
  END IF;
  PERFORM staff_proof_spend(p_proof, p_staff, 'society_founding');
  v := operator_create_society(p_code, p_name, p_reg, p_directorate, p_withdrawal, p_write_off, p_signatures, p_request_days,
         p_guard_kobo, staff_as_operator(p_staff), staff_as_login(p_staff), p_ref, p_date, p_reason);
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, v, 'founding', p_code, p_reason);
  RETURN v;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_found_society(UUID, UUID, TEXT, TEXT, TEXT, TEXT, INT, INT, INT, INT, BIGINT, TEXT, DATE, TEXT) FROM PUBLIC;

-- ---- the founding officers ----------------------------------------------------------------
CREATE FUNCTION staff_appoint_founding_officer(p_staff UUID, p_proof UUID, p_society UUID, p_name TEXT, p_phone TEXT, p_number TEXT,
    p_joined DATE, p_post officer_post, p_signatory BOOLEAN, p_ref TEXT, p_date DATE, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE m UUID;
BEGIN
  PERFORM staff_may_act(p_staff, p_society);
  PERFORM staff_proof_spend(p_proof, p_staff, 'founding_officer');
  m := operator_appoint_founding_officer(p_society, p_name, p_phone, p_number, p_joined, p_post, p_signatory,
         staff_as_operator(p_staff), staff_as_login(p_staff), p_ref, p_date, p_reason);
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'founding_officer', p_post::text || ': ' || p_name, p_reason);
  RETURN m;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_appoint_founding_officer(UUID, UUID, UUID, TEXT, TEXT, TEXT, DATE, officer_post, BOOLEAN, TEXT, DATE, TEXT) FROM PUBLIC;

-- A founding officer's code, by SMS to their own phone; never shown to staff.
-- The digest only (the API draws the code, sends it, and forgets it).
CREATE FUNCTION staff_issue_founding_code(p_staff UUID, p_proof UUID, p_member UUID, p_digest TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE soc UUID; usr UUID; v UUID;
BEGIN
  SELECT society_id, user_id INTO soc, usr FROM members WHERE id = p_member;
  IF NOT FOUND THEN
    PERFORM auth_refuse('enrolment_code_for_the_member', 'no such member');
  END IF;
  PERFORM staff_may_act(p_staff, soc);
  PERFORM staff_proof_spend(p_proof, p_staff, 'founding_officer');
  INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
    VALUES (usr, p_member, p_digest, staff_as_operator(p_staff), staff_as_login(p_staff), p_reason, 'sms') RETURNING id INTO v;
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, soc, 'founding_code', p_member::text, p_reason);
  RETURN v;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_issue_founding_code(UUID, UUID, UUID, TEXT, TEXT) FROM PUBLIC;

-- ---- governance settings, on the society's resolution ---------------------------------------
CREATE FUNCTION staff_set_society_setting(p_staff UUID, p_proof UUID, p_society UUID, p_setting TEXT, p_value BIGINT,
    p_ref TEXT, p_date DATE, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE op TEXT; lg TEXT;
BEGIN
  PERFORM staff_may_act(p_staff, p_society);
  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');
  op := staff_as_operator(p_staff); lg := staff_as_login(p_staff);
  CASE p_setting
  WHEN 'withdrawal_quorum' THEN PERFORM operator_set_withdrawal_quorum(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'write_off_quorum'  THEN PERFORM operator_set_write_off_quorum(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'signature_count'   THEN PERFORM operator_set_signature_count(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);
  WHEN 'account_floor'     THEN PERFORM operator_set_account_floor(p_society, p_value, op, lg, p_ref, p_date, p_reason);
  WHEN 'guard_threshold'   THEN PERFORM operator_set_guard_threshold(p_society, p_value, op, lg, p_ref, p_date, p_reason);
  ELSE PERFORM auth_refuse('staff_setting_known', format('no such setting: %s', p_setting));
  END CASE;
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'setting', p_setting || ' = ' || p_value::text, p_reason);
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_set_society_setting(UUID, UUID, UUID, TEXT, BIGINT, TEXT, DATE, TEXT) FROM PUBLIC;

-- ---- what officers see -----------------------------------------------------------------------
CREATE VIEW society_staff_acts AS
  SELECT a.society_id, a.id AS act_id, a.staff_user, u.full_name, a.act, a.subject, a.reason, a.at
    FROM staff_acts a JOIN users u ON u.id = a.staff_user WHERE false;

COMMIT;
