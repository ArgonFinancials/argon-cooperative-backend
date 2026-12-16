-- =============================================================================
-- ARGON — 0079: ARGON STAFF REVIEW A SOCIETY'S APPLICATION (the user,
-- 2026-12-15: "self-setup, staff approve")
--
-- Written against test/tier1/tier1_0079_test.go; mutation-tested with
-- test/tier1/mutants_0079 before this file existed.
--
-- A submitted application (0078) is read by Argon staff, every read recorded
-- as their reads of a society are (stage 5). They send it back saying what to
-- fix, and it opens again for its contact person, or a SUPER ADMIN approves
-- it, as only a super admin founds a society (2026-12-02), on one PIN proof of
-- their own for the founding. In that one transaction the approval:
--   founds the society from the application (its name, registration,
--     directorate and quorums; the application is its founding decision,
--     named as the resolution);
--   puts it on its plan (own bank: its bank account, 0071);
--   onboards every person on its list through 0053's onboarding, the
--     executives in their posts, everyone active, with their Argon IDs.
-- The API then issues each person their login details as 0053 does: sent,
-- never shown to staff.
--
-- §10: the authority the application names is created here, by staff who
-- have read its documents, and only here. The onboarding an approval makes
-- rests on the approval's own proof, in its own transaction, by the same
-- super admin; any other onboarding still spends a PIN proof of its own.
-- =============================================================================

BEGIN;

ALTER TABLE society_applications ADD COLUMN decided_by UUID REFERENCES staff_accounts(user_id);
ALTER TABLE society_applications ADD COLUMN decided_xid xid8;
ALTER TABLE staff_onboardings ADD COLUMN application_id UUID REFERENCES society_applications(id);

-- Every staff read of an application, kept as a society's are.
CREATE TABLE application_reads (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  staff_user     UUID NOT NULL REFERENCES staff_accounts(user_id),
  application_id UUID REFERENCES society_applications(id),
  what           TEXT NOT NULL,
  at             TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);
CREATE INDEX application_reads_app_idx ON application_reads (application_id, at);

-- A current staff member's read, recorded; false for anyone else.
CREATE FUNCTION application_read_by(p_staff UUID, p_app UUID, p_what TEXT) RETURNS BOOLEAN SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF p_staff IS NULL OR NOT staff_active(p_staff) THEN
    RETURN false;
  END IF;
  INSERT INTO application_reads (staff_user, application_id, what) VALUES (p_staff, p_app, coalesce(nullif(btrim(p_what), ''), 'read'));
  RETURN true;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_read_by(UUID, UUID, TEXT) FROM PUBLIC;

-- Sent back, saying what to fix: open again for its contact person.
CREATE FUNCTION application_send_back(p_staff UUID, p_app UUID, p_reason TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF p_staff IS NULL OR NOT staff_active(p_staff) THEN
    PERFORM auth_refuse('application_reviewed_by_staff', 'an application is reviewed by Argon staff');
  END IF;
  IF p_reason IS NULL OR length(btrim(p_reason)) <= 10 THEN
    PERFORM auth_refuse('application_sent_back_says_why', 'sending an application back says what to fix');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM society_applications WHERE id = p_app AND state = 'submitted') THEN
    PERFORM auth_refuse('application_not_submitted', 'only a submitted application is reviewed');
  END IF;
  UPDATE society_applications SET state = 'sent_back', sent_back_reason = btrim(p_reason), decided_by = p_staff, decided_at = auth_now()
   WHERE id = p_app;
  INSERT INTO application_reads (staff_user, application_id, what) VALUES (p_staff, p_app, 'sent back');
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_send_back(UUID, UUID, TEXT) FROM PUBLIC;

-- Approved: the society founded, on its plan, its people onboarded. Returns the onboarding.
CREATE FUNCTION application_approve(p_staff UUID, p_proof UUID, p_app UUID, p_code TEXT, p_request_days INT, p_guard_kobo BIGINT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a   society_applications%ROWTYPE;
  soc UUID;
  onb UUID;
  p   application_people%ROWTYPE;
BEGIN
  IF p_staff IS NULL OR NOT staff_super_admin(p_staff) THEN
    PERFORM auth_refuse('staff_founds_super_admin', 'a new society is founded by a super admin (2026-12-02)');
  END IF;
  IF p_reason IS NULL OR length(btrim(p_reason)) <= 10 THEN
    PERFORM auth_refuse('staff_onboarding_says_why', 'an approval says why');
  END IF;
  SELECT * INTO a FROM society_applications WHERE id = p_app FOR UPDATE;
  IF NOT FOUND OR a.state <> 'submitted' THEN
    PERFORM auth_refuse('application_not_submitted', 'only a submitted application is approved');
  END IF;
  PERFORM staff_proof_spend(p_proof, p_staff, 'society_founding');

  soc := operator_create_society(p_code, a.society_name, a.registration_number, a.state_directorate,
           a.withdrawal_quorum, a.write_off_quorum, a.signatures_required, p_request_days, p_guard_kobo,
           staff_as_operator(p_staff), staff_as_login(p_staff), 'APPLICATION ' || a.id::text, a.submitted_at::date, btrim(p_reason));
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, soc, 'founding', p_code, btrim(p_reason));
  IF a.plan = 'own_bank' THEN
    PERFORM operator_set_society_plan(soc, 'own_bank', a.bank_name, a.account_number, a.account_name,
              staff_as_operator(p_staff), staff_as_login(p_staff), btrim(p_reason));
  END IF;

  UPDATE society_applications SET state = 'approved', society_id = soc, decided_by = p_staff, decided_at = auth_now(),
         decided_xid = pg_current_xact_id(), sent_back_reason = NULL
   WHERE id = p_app;

  INSERT INTO staff_onboardings (society_id, staff_user, proof_id, reason, resolution_ref, resolution_date, application_id)
    VALUES (soc, p_staff, p_proof, btrim(p_reason), 'APPLICATION ' || a.id::text, a.submitted_at::date, a.id)
    RETURNING id INTO onb;
  FOR p IN SELECT * FROM application_people WHERE application_id = p_app ORDER BY line LOOP
    PERFORM staff_onboard_person(onb, p.line, p.full_name, p.phone, p.email, p.member_number,
              coalesce(p.joined_on, a.submitted_at::date), p.post, p.is_signatory);
  END LOOP;
  RETURN onb;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_approve(UUID, UUID, UUID, TEXT, INT, BIGINT, TEXT) FROM PUBLIC;

-- 0053's onboarding, now also made by an approval: that one rests on the
-- approval's own proof, in the approval's own transaction, by its super admin.
CREATE OR REPLACE FUNCTION staff_onboarding_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP <> 'INSERT' THEN
    PERFORM auth_refuse('staff_onboarding_kept', 'an onboarding is never edited or removed');
  END IF;
  PERFORM staff_may_act(NEW.staff_user, NEW.society_id);
  IF NEW.reason IS NULL OR length(btrim(NEW.reason)) <= 10 THEN
    PERFORM auth_refuse('staff_onboarding_says_why', 'an onboarding says why');
  END IF;
  IF NEW.application_id IS NOT NULL THEN
    IF NOT EXISTS (SELECT 1 FROM society_applications WHERE id = NEW.application_id AND state = 'approved'
                    AND society_id = NEW.society_id AND decided_by = NEW.staff_user AND decided_xid = pg_current_xact_id()) THEN
      PERFORM auth_refuse('onboarding_by_approval_now', 'an onboarding from an application is made by its approval, in the approval''s own transaction');
    END IF;
  ELSE
    PERFORM staff_proof_spend(NEW.proof_id, NEW.staff_user, 'founding_officer');
  END IF;
  NEW.xid := pg_current_xact_id();
  NEW.at := auth_now();
  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (NEW.staff_user, NEW.society_id, 'onboarding', NEW.id::text, NEW.reason);
  RETURN NEW;
END $$ LANGUAGE plpgsql;

COMMIT;
