-- =============================================================================
-- 0065 — A MEMBER NAMES THEIR OWN NEXT OF KIN
--
-- Decided by the user, 2026-12-09: build next of kin, the person who inherits a
-- member's savings. The register (0031) already records one, whole or absent,
-- when the secretary registers the member; this lets the member change it.
--
-- LEDGER_CONTRACT §10, checked before building:
--   · the NEXT OF KIN is who the society pays a dead member's savings to. The
--     person named BENEFITS, so nobody but the member names them: not an
--     officer, not staff, not the next of kin. The member does it on their own
--     PIN (a next_of_kin act), written in the change's transaction;
--   · it stands in for no other control: it moves no money and opens no
--     account. Paying an estate stays the society's decision, outside this;
--   · every change is kept, never edited, with who and when, so a dispute over
--     who was named, and when, has its answer.
--
-- Tests: test/tier1/tier1_0065_test.go (suite 0065).
-- =============================================================================
BEGIN;

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin'));

-- One row per change, on the member's own next_of_kin act.
CREATE TABLE next_of_kin_changes (
  act_id       UUID PRIMARY KEY REFERENCES credential_acts(id),
  member_id    UUID NOT NULL REFERENCES members(id),
  full_name    TEXT NOT NULL,
  phone        TEXT NOT NULL,
  relationship TEXT NOT NULL,
  at           TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);
CREATE INDEX next_of_kin_changes_member ON next_of_kin_changes (member_id, at);

CREATE FUNCTION next_of_kin_change_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'next_of_kin' THEN
    PERFORM auth_refuse('next_of_kin_act', format('a next of kin is named on a next_of_kin act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('next_of_kin_same_transaction', 'the act and the change are one event: the act is written in the change''s transaction');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND user_id = a.actor_user_id) THEN
    PERFORM auth_refuse('next_of_kin_by_member', 'only the member names their own next of kin');
  END IF;
  IF EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND status = 'exited') THEN
    PERFORM auth_refuse('next_of_kin_member_here', 'a member who has left the society names nobody through it');
  END IF;
  NEW.full_name := btrim(coalesce(NEW.full_name, ''));
  NEW.relationship := btrim(coalesce(NEW.relationship, ''));
  IF NEW.full_name = '' OR length(NEW.full_name) > 200 OR NEW.relationship = '' OR length(NEW.relationship) > 60
     OR coalesce(NEW.phone, '') !~ '^\+234[0-9]{10}$' THEN
    PERFORM auth_refuse('next_of_kin_whole', 'a next of kin is a name, a phone in +234 form and a relationship');
  END IF;
  NEW.at := auth_now();
  UPDATE members SET next_of_kin_name = NEW.full_name, next_of_kin_phone = NEW.phone, next_of_kin_relationship = NEW.relationship
   WHERE id = NEW.member_id;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER next_of_kin_changes_admissible BEFORE INSERT ON next_of_kin_changes
  FOR EACH ROW EXECUTE FUNCTION next_of_kin_change_admissible();

CREATE FUNCTION next_of_kin_immutable() RETURNS TRIGGER AS $$
BEGIN
  RAISE EXCEPTION 'a % row is never altered or removed: % refused', TG_TABLE_NAME, TG_OP
    USING ERRCODE = 'check_violation', CONSTRAINT = 'next_of_kin_records_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER next_of_kin_changes_immutable BEFORE UPDATE OR DELETE ON next_of_kin_changes
  FOR EACH ROW EXECUTE FUNCTION next_of_kin_immutable();

COMMIT;
