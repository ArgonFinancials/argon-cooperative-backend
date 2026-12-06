-- =============================================================================
-- ARGON — 0057: A PERSON REVOKES ONE OF THEIR OWN DEVICES (2026-12-05)
--
-- Written against test/tier1/tier1_0057_test.go; mutation-tested with
-- test/tier1/mutants_0057. The reviewer's build order of 2026-12-04 ("change
-- own PIN and devices").
--
--   · WHO: the person themselves, on their own step-up (device_revocation),
--     from their own live session. Nobody revokes anyone else's device here
--     (an officer's reset, 0003/0045, is the way for another's).
--   · WHICH: one of their own devices, not yet revoked, and NOT the one this
--     session is on (signing out is for that).
--   · WHAT IT DOES, as the act's effect: the device is revoked (final, 0003)
--     and every live session on it ends, ended by this session.
--   · A device is named on this act and no other.
-- =============================================================================

BEGIN;

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation'));


ALTER TABLE credential_acts ADD COLUMN target_device_id UUID REFERENCES auth_devices(id);

-- ---- the rules ----
CREATE FUNCTION device_revocation_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  d  auth_devices%ROWTYPE;
  se auth_sessions%ROWTYPE;
BEGIN
  IF NEW.kind <> 'device_revocation' THEN
    IF NEW.target_device_id IS NOT NULL THEN
      PERFORM auth_refuse('device_only_on_revocation', 'a device is named only on its revocation');
    END IF;
    RETURN NEW;
  END IF;
  SELECT * INTO d FROM auth_devices WHERE id = NEW.target_device_id FOR UPDATE;
  IF NOT FOUND THEN
    PERFORM auth_refuse('device_revocation_names_device', 'a revocation names the device');
  END IF;
  IF d.user_id IS DISTINCT FROM NEW.actor_user_id THEN
    PERFORM auth_refuse('device_is_theirs', 'a person revokes only their own devices');
  END IF;
  IF d.revoked_at IS NOT NULL THEN
    PERFORM auth_refuse('device_revoked_already', 'this device is already revoked');
  END IF;
  SELECT * INTO se FROM auth_sessions WHERE id = NEW.actor_session_id;
  IF NOT FOUND OR se.user_id IS DISTINCT FROM NEW.actor_user_id OR se.ended_at IS NOT NULL THEN
    PERFORM auth_refuse('device_revocation_from_own_session', 'a device is revoked from the person''s own live session');
  END IF;
  IF se.device_id = d.id THEN
    PERFORM auth_refuse('device_not_this_one', 'this is the device you are using: sign out instead');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER credential_acts_device_revocation BEFORE INSERT ON credential_acts
  FOR EACH ROW EXECUTE FUNCTION device_revocation_admissible();

-- ---- the effect ----
CREATE FUNCTION device_revocation_effect() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.kind = 'device_revocation' THEN
    UPDATE auth_devices SET revoked_at = auth_now() WHERE id = NEW.target_device_id;
    UPDATE auth_sessions SET ended_at = auth_now(), ended_by_session = NEW.actor_session_id
     WHERE device_id = NEW.target_device_id AND ended_at IS NULL;
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER credential_acts_device_revocation_effect AFTER INSERT ON credential_acts
  FOR EACH ROW EXECUTE FUNCTION device_revocation_effect();

COMMIT;
