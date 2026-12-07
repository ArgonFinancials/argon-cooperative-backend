-- 0060's INTERFACE: "M0" for suite 0060, GENERATED (gen0060.py): the
-- collection record, the entry's column (a collection names itself, not a
-- person) and a function that takes nothing.
BEGIN;
CREATE TABLE loan_collections (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  loan_id     UUID NOT NULL REFERENCES loans(id),
  n           SMALLINT NOT NULL,
  amount_kobo BIGINT NOT NULL,
  at          TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);
ALTER TABLE ledger_entries ADD COLUMN loan_collection_id UUID REFERENCES loan_collections(id);
ALTER TABLE ledger_entries DROP CONSTRAINT entry_names_actor_or_vfd;
ALTER TABLE ledger_entries ADD CONSTRAINT entry_names_actor_or_vfd
  CHECK ((actor_user_id IS NULL) = (vfd_outcome_id IS NOT NULL OR vfd_inflow_id IS NOT NULL OR loan_collection_id IS NOT NULL));
CREATE FUNCTION loan_collect_due(p_society UUID) RETURNS INT LANGUAGE sql AS $$ SELECT 0 $$;
COMMIT;
