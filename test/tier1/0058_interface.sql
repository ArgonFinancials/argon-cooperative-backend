-- 0058's INTERFACE: "M0" for suite 0058, GENERATED (gen0058.py): the tables,
-- their columns only, knowing no rule.
BEGIN;
CREATE TABLE money_notices (
  id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  kind                TEXT NOT NULL,
  member_id           UUID NOT NULL REFERENCES members(id),
  amount_kobo         BIGINT NOT NULL,
  inflow_posting_id   UUID REFERENCES vfd_inflow_postings(id),
  transfer_outcome_id UUID REFERENCES vfd_transfer_outcomes(id),
  at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE money_notice_sends (
  id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  notice_id           UUID NOT NULL REFERENCES money_notices(id),
  outcome             TEXT NOT NULL,
  provider_message_id TEXT,
  provider_code       TEXT,
  at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE notification_reads (
  user_id    UUID PRIMARY KEY REFERENCES users(id),
  seen_up_to TIMESTAMPTZ NOT NULL
);
COMMIT;
