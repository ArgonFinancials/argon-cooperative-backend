-- 0060 down: no more collections. Refused while any entry names one: money
-- taken from savings is not undone by a schema change.
BEGIN;
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM loan_collections) THEN
    RAISE EXCEPTION '0060 down: % loan collections are posted; their entries would lose what posted them', (SELECT count(*) FROM loan_collections);
  END IF;
END $$;
DROP FUNCTION loan_collect_due(UUID);
DROP FUNCTION loan_repaid(UUID);
DROP INDEX loan_collection_posted_once;
ALTER TABLE ledger_entries DROP CONSTRAINT entry_names_actor_or_vfd;
ALTER TABLE ledger_entries ADD CONSTRAINT entry_names_actor_or_vfd
  CHECK ((actor_user_id IS NULL) = (vfd_outcome_id IS NOT NULL OR vfd_inflow_id IS NOT NULL));
ALTER TABLE ledger_entries DROP COLUMN loan_collection_id;
DROP TABLE loan_collections;
COMMIT;
