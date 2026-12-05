-- 0055: A MEMBER OPENS THEIR OWN VFD ACCOUNT, FROM THEIR OWN PHONE
-- (the reviewer, 2026-12-01 and 2026-12-04: each member has their own VFD
-- account number for paying in; tier 1 on BVN and date of birth; the BVN
-- sealed for the wallet worker, never stored whole, never logged).
--
--   · WHO ASKS: the member, on their own step-up (member_vfd_account). Nobody
--     asks for someone else: the BVN is the member's to give.
--   · WHAT IS KEPT: the BVN's last four digits, and the BVN with the date of
--     birth SEALED to the wallet worker's key (the API cannot open it). The
--     sealed copy is emptied at the outcome, whatever it was: a retry types
--     the BVN again.
--   · ONE AT A TIME: one request waiting per member, and none once the member
--     has their own account.
--   · THE OUTCOME is the wallet worker's (argon_wallet), from VFD's answer:
--     opened (with the account it recorded, the member's, in the same
--     transaction), refused, needs_consent or failed. One each, never edited.
--   · THE SAME BVN NEVER OPENS TWO ACCOUNTS: the worker records a keyed hash of
--     it with an opened outcome, unique.
--   · A MEMBER'S ACCOUNT OPENED HERE rests on their waiting request.
BEGIN;

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account'));

CREATE TABLE account_openings (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  member_id        UUID NOT NULL REFERENCES members(id),
  society_id       UUID NOT NULL REFERENCES societies(id),
  requested_by_act UUID NOT NULL REFERENCES credential_acts(id),
  bvn_last4        TEXT NOT NULL CONSTRAINT opening_bvn_last4_shape CHECK (bvn_last4 ~ '^[0-9]{4}$'),
  sealed           BYTEA CONSTRAINT opening_sealed_sized CHECK (sealed IS NULL OR octet_length(sealed) BETWEEN 48 AND 512),
  requested_at     TIMESTAMPTZ NOT NULL
);
CREATE INDEX account_openings_member ON account_openings (member_id, requested_at DESC);

CREATE TABLE account_opening_outcomes (
  opening_id     UUID PRIMARY KEY REFERENCES account_openings(id),
  result         TEXT NOT NULL CONSTRAINT opening_result_known CHECK (result IN ('opened', 'refused', 'needs_consent', 'failed')),
  vfd_code       TEXT,
  detail         TEXT,
  vfd_account_id UUID REFERENCES vfd_accounts(id),
  bvn_hash       BYTEA,
  at             TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT opening_opened_names_account CHECK ((result = 'opened') = (vfd_account_id IS NOT NULL)),
  CONSTRAINT opening_opened_keeps_hash CHECK (result <> 'opened' OR octet_length(bvn_hash) = 32)
);
CREATE UNIQUE INDEX opening_bvn_once ON account_opening_outcomes (bvn_hash) WHERE result = 'opened';

-- A request: the member's own act, in this transaction; an active member with
-- no account of their own and no request waiting; sealed, never empty.
CREATE FUNCTION account_opening_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
  m members%ROWTYPE;
BEGIN
  SELECT * INTO m FROM members WHERE id = NEW.member_id FOR UPDATE;   -- one request at a time per member
  NEW.society_id := m.society_id;
  NEW.requested_at := clock_timestamp();
  SELECT * INTO a FROM credential_acts WHERE id = NEW.requested_by_act;
  IF NOT FOUND OR a.kind <> 'member_vfd_account' OR a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('opening_act', 'a member''s VFD account is asked for on their own member_vfd_account act, taken with it');
  END IF;
  IF m.user_id IS DISTINCT FROM a.actor_user_id THEN
    PERFORM auth_refuse('opening_by_member', 'only the member asks for their own VFD account: the BVN is theirs to give');
  END IF;
  IF m.status <> 'active' THEN
    PERFORM auth_refuse('opening_member_active', 'an account is opened for an active member');
  END IF;
  IF NEW.sealed IS NULL THEN
    PERFORM auth_refuse('opening_sealed', 'the BVN and date of birth arrive sealed for the wallet worker');
  END IF;
  IF EXISTS (SELECT 1 FROM vfd_accounts WHERE member_id = NEW.member_id) THEN
    PERFORM auth_refuse('opening_has_account', 'this member already has their own VFD account');
  END IF;
  IF EXISTS (SELECT 1 FROM account_openings o WHERE o.member_id = NEW.member_id
              AND NOT EXISTS (SELECT 1 FROM account_opening_outcomes x WHERE x.opening_id = o.id)) THEN
    PERFORM auth_refuse('opening_waiting', 'this member''s account is already being opened');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER account_openings_admissible BEFORE INSERT ON account_openings FOR EACH ROW EXECUTE FUNCTION account_opening_admissible();

-- Never edited, never deleted; the one change is the sealed copy emptied, by
-- the outcome's own trigger.
CREATE FUNCTION account_opening_unchanged() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND NEW.sealed IS NULL
     AND (NEW.id, NEW.member_id, NEW.society_id, NEW.requested_by_act, NEW.bvn_last4, NEW.requested_at)
         IS NOT DISTINCT FROM (OLD.id, OLD.member_id, OLD.society_id, OLD.requested_by_act, OLD.bvn_last4, OLD.requested_at)
     AND EXISTS (SELECT 1 FROM account_opening_outcomes x WHERE x.opening_id = OLD.id) THEN
    RETURN NEW;
  END IF;
  PERFORM auth_refuse('opening_append_only', 'a request for an account is never edited or deleted; its sealed copy is emptied at its outcome, and only then');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER account_openings_unchanged BEFORE UPDATE OR DELETE ON account_openings FOR EACH ROW EXECUTE FUNCTION account_opening_unchanged();

-- An outcome: opened names the member's own account, recorded with it; the
-- sealed copy is emptied whatever the result.
CREATE FUNCTION account_opening_outcome_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  o account_openings%ROWTYPE;
BEGIN
  SELECT * INTO o FROM account_openings WHERE id = NEW.opening_id;
  IF NEW.result = 'opened' AND NOT EXISTS (SELECT 1 FROM vfd_accounts v WHERE v.id = NEW.vfd_account_id
                                             AND v.member_id = o.member_id AND v.how = 'opened_here') THEN
    PERFORM auth_refuse('opening_names_members_account', 'an opened outcome names the account opened here for this member');
  END IF;
  NEW.at := clock_timestamp();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER account_opening_outcomes_admissible BEFORE INSERT ON account_opening_outcomes FOR EACH ROW EXECUTE FUNCTION account_opening_outcome_admissible();
CREATE FUNCTION account_opening_outcome_unseal() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE account_openings SET sealed = NULL WHERE id = NEW.opening_id AND sealed IS NOT NULL;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER account_opening_outcomes_unseal AFTER INSERT ON account_opening_outcomes FOR EACH ROW EXECUTE FUNCTION account_opening_outcome_unseal();
CREATE TRIGGER account_opening_outcomes_append_only BEFORE UPDATE OR DELETE ON account_opening_outcomes FOR EACH ROW EXECUTE FUNCTION vfd_records_append_only();

-- A member's account opened here rests on their waiting request.
CREATE OR REPLACE FUNCTION vfd_account_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.member_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND society_id = NEW.society_id) THEN
    PERFORM auth_refuse('vfd_account_members_society', 'a member''s VFD account is recorded under their own society');
  END IF;
  -- 0055: opened here for a member only on their own request, still waiting.
  IF NEW.member_id IS NOT NULL AND NEW.how = 'opened_here'
     AND NOT EXISTS (SELECT 1 FROM account_openings o WHERE o.member_id = NEW.member_id
                      AND NOT EXISTS (SELECT 1 FROM account_opening_outcomes x WHERE x.opening_id = o.id)) THEN
    PERFORM auth_refuse('vfd_account_on_request', 'a member''s own VFD account is opened on their own request, still waiting');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- What the member and their officers read: never the sealed copy, never the hash.
CREATE VIEW member_account_openings AS
  SELECT o.id, o.member_id, o.society_id, o.bvn_last4, o.requested_at,
         coalesce(x.result, 'opening') AS state, x.vfd_code, x.detail, x.at AS decided_at, v.account_number
    FROM account_openings o
    LEFT JOIN account_opening_outcomes x ON x.opening_id = o.id
    LEFT JOIN vfd_accounts v ON v.id = x.vfd_account_id;

COMMIT;
