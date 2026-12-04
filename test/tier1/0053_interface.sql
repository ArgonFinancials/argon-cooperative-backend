-- 0053's INTERFACE: "M0" for suite 0053, GENERATED (gen0053.py): the tables,
-- columns and functions, with no rule of 0053's: anyone onboards anyone,
-- anywhere, any time, with an email on any insert; 0051's rules stand.
BEGIN;
CREATE TABLE staff_onboardings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(), society_id UUID NOT NULL REFERENCES societies(id),
  staff_user UUID NOT NULL REFERENCES staff_accounts(user_id), proof_id UUID NOT NULL REFERENCES auth_proofs(id),
  reason TEXT NOT NULL, resolution_ref TEXT, resolution_date DATE, xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
  at TIMESTAMPTZ NOT NULL DEFAULT now());
ALTER TABLE members ADD COLUMN onboarded_by UUID REFERENCES staff_onboardings(id);
ALTER TABLE members ADD COLUMN onboarded_line INT;
CREATE FUNCTION staff_onboard_person(p_onboarding UUID, p_line INT, p_name TEXT, p_phone TEXT, p_email TEXT, p_number TEXT,
    p_joined DATE, p_post officer_post, p_signatory BOOLEAN)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v_user UUID; v_member UUID; s UUID;
BEGIN
  SELECT society_id INTO s FROM staff_onboardings WHERE id = p_onboarding;
  INSERT INTO users (full_name) VALUES (coalesce(p_name, '')) RETURNING id INTO v_user;
  INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id, email, onboarded_by, onboarded_line)
    SELECT s, b.id, coalesce(p_number, 'L' || p_line || '-' || p_onboarding::text), coalesce(p_name, ''), coalesce(p_phone, ''), 'pending', 'cash', p_joined, v_user,
           nullif(lower(btrim(coalesce(p_email, ''))), ''), p_onboarding, p_line
      FROM branches b WHERE b.society_id = s AND b.code = 'HQ'
    RETURNING id INTO v_member;
  RETURN v_member;
END $$ LANGUAGE plpgsql;
CREATE FUNCTION staff_issue_login(p_staff UUID, p_member UUID, p_digest TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v UUID;
BEGIN
  INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
    SELECT m.user_id, m.id, p_digest, 'staff', 'staff', p_reason, 'slip' FROM members m WHERE m.id = p_member RETURNING id INTO v;
  RETURN v;
END $$ LANGUAGE plpgsql;
CREATE TABLE onboarding_notices (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(), onboarding_id UUID NOT NULL REFERENCES staff_onboardings(id),
  member_id UUID NOT NULL REFERENCES members(id), sent_to TEXT NOT NULL, outcome TEXT NOT NULL,
  provider_id TEXT, detail TEXT, at TIMESTAMPTZ NOT NULL DEFAULT now());
-- No rule of 0053's on the email: one arrives on any insert.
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
  IF TG_OP = 'INSERT' AND NEW.email_set_by_act IS NULL THEN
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
COMMIT;
