-- 0056's INTERFACE: "M0" for suite 0056, GENERATED (gen0056.py): a posting
-- may say 'deposit', knowing no rule.
BEGIN;

ALTER TABLE vfd_inflow_postings DROP CONSTRAINT vfd_inflow_postings_how_check;
ALTER TABLE vfd_inflow_postings ADD CONSTRAINT vfd_inflow_postings_how_check CHECK (how IN ('claim', 'own_account', 'officers', 'deposit'));

COMMIT;
