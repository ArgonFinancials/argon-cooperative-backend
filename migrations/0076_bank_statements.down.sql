-- 0076 down: refused once any statement is on the record (it is evidence).
BEGIN;

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM bank_statements) THEN
    RAISE EXCEPTION 'bank statements are on the record: 0076 is not undone over them';
  END IF;
END $$;

DROP FUNCTION bank_statement_lines_of(UUID);
DROP FUNCTION bank_statement_unmatch(UUID, TEXT, UUID);
DROP FUNCTION bank_statement_match(UUID, TEXT, UUID, UUID);
DROP FUNCTION bank_movement_of(UUID);
DROP FUNCTION bank_statement_file(UUID, UUID, TEXT, TEXT, DATE, DATE, JSONB);
DROP FUNCTION bank_statement_recorder(UUID, UUID, TEXT);
DROP TABLE bank_statement_matches;
DROP TABLE bank_statement_lines;
DROP TABLE bank_statements;
DROP FUNCTION bank_statement_immutable();

COMMIT;
