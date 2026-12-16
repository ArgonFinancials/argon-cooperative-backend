BEGIN;
CREATE OR REPLACE FUNCTION staff_onboarding_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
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
DROP FUNCTION application_approve(UUID, UUID, UUID, TEXT, INT, BIGINT, TEXT);
DROP FUNCTION application_send_back(UUID, UUID, TEXT);
DROP FUNCTION application_read_by(UUID, UUID, TEXT);
DROP TABLE application_reads;
ALTER TABLE staff_onboardings DROP COLUMN application_id;
ALTER TABLE society_applications DROP COLUMN decided_xid;
ALTER TABLE society_applications DROP COLUMN decided_by;
COMMIT;
