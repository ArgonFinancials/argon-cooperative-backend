-- 0080: A MEMBER MOVES THEIR OWN VFD ACCOUNT UP TO TIER 2 WITH THEIR NIN
-- (the user, 2026-12-18, on VFD's KYC notice: tier 1 is BVN or NIN only,
-- ₦50,000 a day; tier 2 is BVN and NIN, ₦200,000; restrictions from
-- 20 January 2027. This reverses "no NIN" of 2026-12-01 for members.)
--
--   · WHO ASKS: the member, on their own step-up (member_tier_upgrade). The
--     NIN is the member's to give; nobody asks for someone else.
--   · WHAT IS KEPT: the NIN's last four digits, and the NIN SEALED to the
--     wallet worker's key (the API cannot open it), as 0055 keeps the BVN.
--     The sealed copy is emptied at the outcome, whatever it was.
--   · ON THEIR OWN ACCOUNT: a member with their own VFD account, not yet on
--     tier 2; one request waiting at a time.
--   · THE OUTCOME is the wallet worker's (argon_wallet), from VFD's answer to
--     POST /client/update: upgraded (to tier 2), refused or failed. One each,
--     never edited.
--   · ONE NIN, ONE MEMBER: the worker records a keyed hash of the NIN with an
--     upgraded outcome, unique.
BEGIN;

ALTER TABLE credential_acts DROP CONSTRAINT credential_acts_kind_check;
ALTER TABLE credential_acts ADD CONSTRAINT credential_acts_kind_check CHECK (kind IN ('pin_change', 'member_reset',
  'phone_change', 'lock_release', 'signatory_reset_request', 'signatory_phone_request', 'signatory_approval',
  'ledger_batch', 'guarantee', 'guarantee_withdrawal', 'approval_signature', 'approval_rejection',
  'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request', 'enrolment_issue',
  'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account', 'bank_name_confirmation',
  'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request', 'rule_change_proposal',
  'member_tier_upgrade'));
ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment',
  'society_founding', 'founding_officer', 'society_setting', 'member_vfd_account', 'device_revocation',
  'loan_application', 'loan_prepayment', 'wallet_withdrawal', 'monthly_target', 'contribution_reminder', 'next_of_kin',
  'project_open', 'project_commitment', 'project_payee', 'project_payout_request', 'rule_change_proposal',
  'member_tier_upgrade'));

CREATE TABLE tier_upgrades (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  member_id        UUID NOT NULL REFERENCES members(id),
  society_id       UUID NOT NULL REFERENCES societies(id),
  vfd_account_id   UUID NOT NULL REFERENCES vfd_accounts(id),
  requested_by_act UUID NOT NULL REFERENCES credential_acts(id),
  nin_last4        TEXT NOT NULL CONSTRAINT upgrade_nin_last4_shape CHECK (nin_last4 ~ '^[0-9]{4}$'),
  sealed           BYTEA CONSTRAINT upgrade_sealed_sized CHECK (sealed IS NULL OR octet_length(sealed) BETWEEN 48 AND 512),
  requested_at     TIMESTAMPTZ NOT NULL
);
CREATE INDEX tier_upgrades_member ON tier_upgrades (member_id, requested_at DESC);

CREATE TABLE tier_upgrade_outcomes (
  upgrade_id UUID PRIMARY KEY REFERENCES tier_upgrades(id),
  result     TEXT NOT NULL CONSTRAINT upgrade_result_known CHECK (result IN ('upgraded', 'refused', 'failed')),
  tier       INT,
  vfd_code   TEXT,
  detail     TEXT,
  nin_hash   BYTEA,
  at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT upgrade_upgraded_tier CHECK ((result = 'upgraded') = (tier IS NOT NULL) AND (tier IS NULL OR tier BETWEEN 2 AND 3)),
  CONSTRAINT upgrade_upgraded_keeps_hash CHECK (result <> 'upgraded' OR (nin_hash IS NOT NULL AND octet_length(nin_hash) = 32))
);
CREATE UNIQUE INDEX upgrade_nin_once ON tier_upgrade_outcomes (nin_hash) WHERE result = 'upgraded';

-- 0055's opened outcome could be written with NO hash (octet_length(NULL) is
-- NULL, which a CHECK lets through), and a BVN with no hash is never matched
-- by "one BVN, one account". Found writing this migration's own rule.
ALTER TABLE account_opening_outcomes DROP CONSTRAINT opening_opened_keeps_hash;
ALTER TABLE account_opening_outcomes ADD CONSTRAINT opening_opened_keeps_hash
  CHECK (result <> 'opened' OR (bvn_hash IS NOT NULL AND octet_length(bvn_hash) = 32));

-- A request: the member's own act, in this transaction; an active member with
-- their own VFD account, not yet upgraded, no request waiting; sealed.
CREATE FUNCTION tier_upgrade_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
  m members%ROWTYPE;
  acct UUID;
BEGIN
  SELECT * INTO m FROM members WHERE id = NEW.member_id FOR UPDATE;   -- one request at a time per member
  NEW.society_id := m.society_id;
  NEW.requested_at := clock_timestamp();
  SELECT * INTO a FROM credential_acts WHERE id = NEW.requested_by_act;
  IF NOT FOUND OR a.kind <> 'member_tier_upgrade' OR a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('upgrade_act', 'a member''s tier upgrade is asked for on their own member_tier_upgrade act, taken with it');
  END IF;
  IF m.user_id IS DISTINCT FROM a.actor_user_id THEN
    PERFORM auth_refuse('upgrade_by_member', 'only the member asks for their own upgrade: the NIN is theirs to give');
  END IF;
  IF m.status <> 'active' THEN
    PERFORM auth_refuse('upgrade_member_active', 'an account is upgraded for an active member');
  END IF;
  IF NEW.sealed IS NULL THEN
    PERFORM auth_refuse('upgrade_sealed', 'the NIN arrives sealed for the wallet worker');
  END IF;
  SELECT id INTO acct FROM vfd_accounts WHERE member_id = NEW.member_id;
  IF acct IS NULL THEN
    PERFORM auth_refuse('upgrade_no_account', 'the member opens their own VFD account first');
  END IF;
  NEW.vfd_account_id := acct;
  IF EXISTS (SELECT 1 FROM tier_upgrades u JOIN tier_upgrade_outcomes x ON x.upgrade_id = u.id
              WHERE u.member_id = NEW.member_id AND x.result = 'upgraded') THEN
    PERFORM auth_refuse('upgrade_done', 'this member''s account is already on tier 2');
  END IF;
  IF EXISTS (SELECT 1 FROM tier_upgrades u WHERE u.member_id = NEW.member_id
              AND NOT EXISTS (SELECT 1 FROM tier_upgrade_outcomes x WHERE x.upgrade_id = u.id)) THEN
    PERFORM auth_refuse('upgrade_waiting', 'this member''s upgrade is already being asked for');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER tier_upgrades_admissible BEFORE INSERT ON tier_upgrades FOR EACH ROW EXECUTE FUNCTION tier_upgrade_admissible();

-- Never edited, never deleted; the one change is the sealed copy emptied, by
-- the outcome's own trigger.
CREATE FUNCTION tier_upgrade_unchanged() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND NEW.sealed IS NULL
     AND (NEW.id, NEW.member_id, NEW.society_id, NEW.vfd_account_id, NEW.requested_by_act, NEW.nin_last4, NEW.requested_at)
         IS NOT DISTINCT FROM (OLD.id, OLD.member_id, OLD.society_id, OLD.vfd_account_id, OLD.requested_by_act, OLD.nin_last4, OLD.requested_at)
     AND EXISTS (SELECT 1 FROM tier_upgrade_outcomes x WHERE x.upgrade_id = OLD.id) THEN
    RETURN NEW;
  END IF;
  PERFORM auth_refuse('upgrade_append_only', 'a request for an upgrade is never edited or deleted; its sealed copy is emptied at its outcome, and only then');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER tier_upgrades_unchanged BEFORE UPDATE OR DELETE ON tier_upgrades FOR EACH ROW EXECUTE FUNCTION tier_upgrade_unchanged();

CREATE FUNCTION tier_upgrade_outcome_stamp() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  NEW.at := clock_timestamp();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER tier_upgrade_outcomes_stamp BEFORE INSERT ON tier_upgrade_outcomes FOR EACH ROW EXECUTE FUNCTION tier_upgrade_outcome_stamp();
CREATE FUNCTION tier_upgrade_outcome_unseal() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  UPDATE tier_upgrades SET sealed = NULL WHERE id = NEW.upgrade_id AND sealed IS NOT NULL;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER tier_upgrade_outcomes_unseal AFTER INSERT ON tier_upgrade_outcomes FOR EACH ROW EXECUTE FUNCTION tier_upgrade_outcome_unseal();
CREATE TRIGGER tier_upgrade_outcomes_append_only BEFORE UPDATE OR DELETE ON tier_upgrade_outcomes FOR EACH ROW EXECUTE FUNCTION vfd_records_append_only();

-- What the member and their officers read: never the sealed copy, never the hash.
CREATE VIEW member_tier_upgrades AS
  SELECT u.id, u.member_id, u.society_id, u.nin_last4, u.requested_at,
         coalesce(x.result, 'asking') AS state, x.tier, x.vfd_code, x.detail, x.at AS decided_at
    FROM tier_upgrades u
    LEFT JOIN tier_upgrade_outcomes x ON x.upgrade_id = u.id;

COMMIT;
