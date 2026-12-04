-- 0052's INTERFACE: "M0" for suite 0052, GENERATED (gen0052.py): the columns,
-- nullable, with no rule: no prefix, no number, anything changes.
BEGIN;
ALTER TABLE societies ADD COLUMN id_prefix TEXT;
ALTER TABLE members ADD COLUMN argon_no INT;
ALTER TABLE members ADD COLUMN argon_id TEXT;
COMMIT;
