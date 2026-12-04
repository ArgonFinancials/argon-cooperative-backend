-- =============================================================================
-- ARGON — 0053: STAFF ONBOARD A SOCIETY FROM ITS SHEET; LOGIN DETAILS ARE SENT
-- (the user, 2026-12-04)
--
-- Written against test/tier1/tier1_0053_test.go; mutation-tested with
-- test/tier1/mutants_0053 before this file existed.
--
-- Argon staff who may act on a society (assigned, or a super admin) load the
-- society's own sheet: its executives and its members, in one onboarding, on
-- one PIN proof of their own (act founding_officer) and a reason. Every row
-- or none: one refused row refuses the sheet. Each person is added active,
-- with their Argon ID (0052) in the order of the sheet, so the chairman goes
-- first; an executive's post is appointed only while the society is being
-- founded, as the founding officers' always were.
--
-- THE EMAIL on the sheet is recorded with the person, in the onboarding's own
-- transaction; after that only the secretary changes it (0034).
--
-- LOGIN DETAILS ARE SENT, never handed over (no slip): staff issue each
-- person's one-time code whole, to the email the sheet gave, or by SMS to the
-- phone when it gave none. The database writes where it goes. Staff never
-- see a code. A code may be issued again later by staff (to the same recorded
-- address) or by the society's officers as before; only the secretary
-- corrects an address (0034, 0045).
--
-- THE OFFICERS ARE TOLD: after each onboarding the society's chairman and
-- secretary are sent a list of who was sent details and where (masked); what
-- came of telling them is recorded here, never edited.
-- =============================================================================

BEGIN;

ALTER TABLE staff_acts DROP CONSTRAINT staff_acts_act_check;
ALTER TABLE staff_acts ADD CONSTRAINT staff_acts_act_check CHECK (act IN ('founding', 'founding_officer', 'founding_code', 'setting', 'onboarding'));

CREATE TABLE staff_onboardings (
  id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  society_id      UUID NOT NULL REFERENCES societies(id),
  staff_user      UUID NOT NULL REFERENCES staff_accounts(user_id),
  proof_id        UUID NOT NULL REFERENCES auth_proofs(id),
  reason          TEXT NOT NULL,
  resolution_ref  TEXT,
  resolution_date DATE,
  xid             xid8 NOT NULL DEFAULT pg_current_xact_id(),
  at              TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE members ADD COLUMN onboarded_by UUID REFERENCES staff_onboardings(id);
ALTER TABLE members ADD COLUMN onboarded_line INT;

-- The onboarding is this transaction's: the people it adds are added with it.
CREATE FUNCTION staff_onboarding_now(p_onboarding UUID) RETURNS BOOLEAN STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT p_onboarding IS NOT NULL AND EXISTS (SELECT 1 FROM staff_onboardings WHERE id = p_onboarding AND xid = pg_current_xact_id())
$$;
CREATE FUNCTION member_onboarded(p_member UUID) RETURNS BOOLEAN STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT EXISTS (SELECT 1 FROM members WHERE id = p_member AND onboarded_by IS NOT NULL)
$$;

CREATE FUNCTION staff_onboarding_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP <> 'INSERT' THEN
    PERFORM auth_refuse('staff_onboarding_kept', 'an onboarding is never edited or removed');
  END IF;
  PERFORM staff_may_act(NEW.staff_user, NEW.society_id);
  IF NEW.reason IS NULL OR length(btrim(NEW.reason)) <= 10 THEN
    PERFORM auth_refuse('staff_onboarding_says_why', 'an onboarding says why');
  END IF;
  PERFORM staff_proof_spend(NEW.proof_id, NEW.staff_user, 'founding_officer');
  NEW.xid := pg_current_xact_id();
  NEW.at := auth_now();
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (NEW.staff_user, NEW.society_id, 'onboarding', NEW.id::text, NEW.reason);
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_onboardings_admissible BEFORE INSERT OR UPDATE OR DELETE ON staff_onboardings
  FOR EACH ROW EXECUTE FUNCTION staff_onboarding_admissible();

-- An onboarded person: only in their onboarding's transaction, never moved.
CREATE FUNCTION member_onboarded_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF (NEW.onboarded_by, NEW.onboarded_line) IS DISTINCT FROM (OLD.onboarded_by, OLD.onboarded_line) THEN
      PERFORM auth_refuse('member_onboarded_fixed', 'who onboarded a person, and from which line, never changes');
    END IF;
    RETURN NEW;
  END IF;
  IF NEW.onboarded_by IS NOT NULL AND NOT staff_onboarding_now(NEW.onboarded_by) THEN
    PERFORM auth_refuse('member_onboarded_now', 'a person is onboarded in their onboarding''s own transaction');
  END IF;
  IF NEW.onboarded_by IS NOT NULL AND NEW.society_id IS DISTINCT FROM (SELECT society_id FROM staff_onboardings WHERE id = NEW.onboarded_by) THEN
    PERFORM auth_refuse('member_onboarded_now', 'a person is onboarded into the onboarding''s own society');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER members_onboarded_admissible BEFORE INSERT OR UPDATE ON members
  FOR EACH ROW EXECUTE FUNCTION member_onboarded_admissible();

-- ---- one person from the sheet ----------------------------------------------------------
-- Their member number is the sheet's, or their Argon number when it gave none.
CREATE FUNCTION staff_onboard_person(p_onboarding UUID, p_line INT, p_name TEXT, p_phone TEXT, p_email TEXT, p_number TEXT,
    p_joined DATE, p_post officer_post, p_signatory BOOLEAN)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  o        staff_onboardings%ROWTYPE;
  v_user   UUID;
  v_member UUID;
  v_number TEXT := nullif(btrim(coalesce(p_number, '')), '');
  v_email  TEXT := nullif(lower(btrim(coalesce(p_email, ''))), '');
BEGIN
  SELECT * INTO o FROM staff_onboardings WHERE id = p_onboarding;
  IF NOT FOUND OR o.xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('member_onboarded_now', 'a person is onboarded in their onboarding''s own transaction');
  END IF;
  IF btrim(coalesce(p_name, '')) = '' THEN
    PERFORM auth_refuse('member_name_given', format('line %s: a person is onboarded by name', p_line));
  END IF;
  IF p_phone IS NULL OR p_phone !~ '^\+234[0-9]{10}$' THEN
    PERFORM auth_refuse('member_phone_e164', format('line %s: the phone is a Nigerian number in +234 form', p_line));
  END IF;
  IF v_email IS NOT NULL AND (length(v_email) > 254 OR v_email !~ '^[^@\s,;<>]+@[^@\s,;<>]+\.[^@\s,;<>.]+$') THEN
    PERFORM auth_refuse('member_email_shape', format('line %s: %s is not an email address', p_line, v_email));
  END IF;
  IF p_joined IS NULL OR p_joined > current_date THEN
    PERFORM auth_refuse('member_joined_not_future', format('line %s: a member joined on a day that has come', p_line));
  END IF;
  IF p_post IS NOT NULL AND (SELECT lifecycle FROM societies WHERE id = o.society_id) IS DISTINCT FROM 'prospect' THEN
    PERFORM auth_refuse('founding_officer_while_founding', format('line %s: staff appoint a society''s executives only while it is being founded; after that they are the society''s to appoint', p_line));
  END IF;
  IF p_post = 'internal_auditor' AND coalesce(p_signatory, false) THEN
    PERFORM auth_refuse('auditor_never_signs', format('line %s: the internal auditor never signs', p_line));
  END IF;
  IF v_number IS NULL THEN
    PERFORM pg_advisory_xact_lock(hashtext('argon_id:' || o.society_id::text));
    v_number := lpad((coalesce((SELECT max(argon_no) FROM members WHERE society_id = o.society_id), 0) + 1)::text, 4, '0');
  END IF;
  IF EXISTS (SELECT 1 FROM members WHERE society_id = o.society_id AND member_number = v_number) THEN
    PERFORM auth_refuse('member_number_once', format('line %s: the society already has a member numbered %s', p_line, v_number));
  END IF;

  INSERT INTO users (full_name) VALUES (btrim(p_name)) RETURNING id INTO v_user;
  INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id,
                       email, onboarded_by, onboarded_line)
    SELECT o.society_id, b.id, v_number, btrim(p_name), p_phone, 'active', 'cash', p_joined, v_user, v_email, o.id, p_line
      FROM branches b WHERE b.society_id = o.society_id AND b.code = 'HQ'
    RETURNING id INTO v_member;
  IF v_member IS NULL THEN
    PERFORM auth_refuse('member_branch_known', 'this society has no head office branch');
  END IF;
  IF p_post IS NOT NULL THEN
    INSERT INTO appointments (society_id, member_id, post, is_signatory, held_from)
      VALUES (o.society_id, v_member, p_post, coalesce(p_signatory, false), coalesce(o.resolution_date, current_date));
    INSERT INTO society_settings_log (society_id, setting, old_value, new_value, operator_name, server_login, resolution_ref, resolution_date, reason)
      VALUES (o.society_id, 'founding_officer', NULL, p_post::text || ':' || v_number, staff_as_operator(o.staff_user), staff_as_login(o.staff_user),
              coalesce(o.resolution_ref, 'onboarding ' || o.id::text), coalesce(o.resolution_date, current_date), o.reason);
  END IF;
  RETURN v_member;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_onboard_person(UUID, INT, TEXT, TEXT, TEXT, TEXT, DATE, officer_post, BOOLEAN) FROM PUBLIC;

-- ---- their login details ----------------------------------------------------------------
-- Their code, whole, by email to the sheet's address or by SMS to their phone:
-- the database decides which and writes where. The digest only.
CREATE FUNCTION staff_issue_login(p_staff UUID, p_member UUID, p_digest TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE m members%ROWTYPE; v UUID;
BEGIN
  SELECT * INTO m FROM members WHERE id = p_member;
  IF NOT FOUND OR m.onboarded_by IS NULL THEN
    PERFORM auth_refuse('enrolment_operator_for_officers', 'staff send login details to the people they onboarded; everyone else gets theirs from an officer of the society');
  END IF;
  PERFORM staff_may_act(p_staff, m.society_id);
  INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
    VALUES (m.user_id, p_member, p_digest, staff_as_operator(p_staff), staff_as_login(p_staff), p_reason,
            CASE WHEN m.email IS NOT NULL THEN 'email' ELSE 'sms' END)
    RETURNING id INTO v;
  RETURN v;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_issue_login(UUID, UUID, TEXT, TEXT) FROM PUBLIC;

-- ---- the officers told -------------------------------------------------------------------
CREATE TABLE onboarding_notices (
  id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  onboarding_id UUID NOT NULL REFERENCES staff_onboardings(id),
  member_id     UUID NOT NULL REFERENCES members(id),
  sent_to       TEXT NOT NULL,
  outcome       TEXT NOT NULL CHECK (outcome IN ('sent', 'failed')),
  provider_id   TEXT,
  detail        TEXT,
  at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE FUNCTION onboarding_notice_kept() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM auth_refuse('onboarding_notice_kept', 'what came of telling the officers is never edited or removed');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER onboarding_notices_kept BEFORE UPDATE OR DELETE ON onboarding_notices FOR EACH ROW EXECUTE FUNCTION onboarding_notice_kept();

-- ---- the rules that change ----------------------------------------------------------------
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
  -- 0053: a person onboarded by staff from the society's sheet arrives with
  -- the email on it, in that onboarding's own transaction; never set this
  -- way after, when only the secretary changes it.
  IF TG_OP = 'INSERT' AND NEW.email_set_by_act IS NULL AND staff_onboarding_now(NEW.onboarded_by) THEN
    NEW.email_set_at := auth_now();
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

COMMIT;
