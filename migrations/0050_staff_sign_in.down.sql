-- 0050 down: 0003's otp_destination and session_valid, 0034's
-- enrolment_code_admissible, copied verbatim; staff codes and sends removed
-- (test databases only: their records are otherwise never removed).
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
