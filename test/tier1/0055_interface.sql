-- 0055's INTERFACE: "M0" for suite 0055, GENERATED (gen0055.py): the act
-- kind, the tables and the view, knowing no rule.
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

CREATE FUNCTION account_opening_fill() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  NEW.society_id := (SELECT society_id FROM members WHERE id = NEW.member_id);
  NEW.requested_at := clock_timestamp();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER account_openings_fill BEFORE INSERT ON account_openings FOR EACH ROW EXECUTE FUNCTION account_opening_fill();
CREATE VIEW member_account_openings AS
  SELECT o.id, o.member_id, o.society_id, o.bvn_last4, o.requested_at,
         coalesce(x.result, 'opening') AS state, x.vfd_code, x.detail, x.at AS decided_at, v.account_number
    FROM account_openings o
    LEFT JOIN account_opening_outcomes x ON x.opening_id = o.id
    LEFT JOIN vfd_accounts v ON v.id = x.vfd_account_id;

COMMIT;
