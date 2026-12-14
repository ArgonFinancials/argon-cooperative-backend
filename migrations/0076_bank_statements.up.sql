-- =============================================================================
-- 0076 — A SOCIETY ON ITS OWN BANK UPLOADS ITS BANK STATEMENT AND MATCHES IT
-- TO ITS BOOKS (2026-12-14)
--
-- Decided by the user, 2026-12-12 ("Bank statement upload"): the third way a
-- society on its own bank (0071) brings its money into the records, beside
-- its executives' entries (0011, 0072, 0073) and its members' reports (0075).
--
-- The treasurer or secretary uploads the statement for a period: its lines,
-- each a day, the bank's description, its reference where it has one, and the
-- sum in (positive) or out (negative). The frontend reads the bank's CSV or
-- Excel file and sends the lines; the database keeps them as the bank said.
-- Nothing moves when a statement is uploaded: a statement is evidence.
--
-- Each line is then MATCHED to the entry in the books that records it: an
-- entry of the society that moves its bank account by exactly that sum, in
-- that direction. bank_statement_lines_of suggests, for an unmatched line, the
-- entry not yet matched (the same bank reference first, then the nearest day,
-- within three days) and, where nothing is in the books, a member's pending
-- report of that sum (0075) for the executive to confirm. A line nothing
-- explains is money the books do not yet hold: the executive records it
-- (0011's contribution, 0072's repayment) and matches it.
--
-- A line is matched once, an entry once (a unique index holds each; the
-- function names it first); a match undone stays on the record with who
-- undid it. Uploading, matching and undoing are the treasurer's or
-- secretary's (an appointment held today): they move no money, so they rest
-- on the session, not a PIN (LEDGER_CONTRACT §10: matching attests nothing new;
-- the entry it points at was attested when it was posted).
--
-- Tests: test/tier1/tier1_0076_test.go (suite 0076).
-- =============================================================================

BEGIN;

CREATE TABLE bank_statements (
  id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  society_id   UUID NOT NULL REFERENCES societies(id),
  uploaded_by  UUID NOT NULL REFERENCES users(id),
  post         officer_post NOT NULL,
  file_name    TEXT NOT NULL,
  period_from  DATE NOT NULL,
  period_to    DATE NOT NULL,
  uploaded_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX bank_statements_society ON bank_statements (society_id, uploaded_at DESC);

CREATE TABLE bank_statement_lines (
  id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  statement_id UUID NOT NULL REFERENCES bank_statements(id),
  line_no      INT NOT NULL,
  value_date   DATE NOT NULL,
  description  TEXT NOT NULL,
  reference    TEXT,
  amount_kobo  BIGINT NOT NULL CONSTRAINT bank_line_not_zero CHECK (amount_kobo <> 0),
  UNIQUE (statement_id, line_no)
);

CREATE TABLE bank_statement_matches (
  id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  line_id    UUID NOT NULL REFERENCES bank_statement_lines(id),
  entry_id   UUID NOT NULL REFERENCES ledger_entries(id),
  matched_by UUID NOT NULL REFERENCES users(id),
  matched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  undone_by  UUID REFERENCES users(id),
  undone_at  TIMESTAMPTZ,
  CONSTRAINT bank_match_undone_whole CHECK ((undone_by IS NULL) = (undone_at IS NULL))
);
CREATE UNIQUE INDEX bank_match_line_active ON bank_statement_matches (line_id) WHERE undone_at IS NULL;
CREATE UNIQUE INDEX bank_match_entry_active ON bank_statement_matches (entry_id) WHERE undone_at IS NULL;

-- The statement and its lines are never changed; a match is only ever undone, once.
CREATE FUNCTION bank_statement_immutable() RETURNS trigger AS $$
BEGIN
  IF TG_TABLE_NAME = 'bank_statement_matches' AND TG_OP = 'UPDATE' THEN
    IF OLD.undone_at IS NULL
       AND (NEW.id, NEW.line_id, NEW.entry_id, NEW.matched_by, NEW.matched_at) = (OLD.id, OLD.line_id, OLD.entry_id, OLD.matched_by, OLD.matched_at) THEN
      RETURN NEW;
    END IF;
  END IF;
  RAISE EXCEPTION 'a bank statement and its matches are the record: never changed (a match is only undone)'
    USING ERRCODE = 'check_violation', CONSTRAINT = 'bank_statement_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER bank_statements_immutable BEFORE UPDATE OR DELETE ON bank_statements FOR EACH ROW EXECUTE FUNCTION bank_statement_immutable();
CREATE TRIGGER bank_statement_lines_immutable BEFORE UPDATE OR DELETE ON bank_statement_lines FOR EACH ROW EXECUTE FUNCTION bank_statement_immutable();
CREATE TRIGGER bank_statement_matches_immutable BEFORE UPDATE OR DELETE ON bank_statement_matches FOR EACH ROW EXECUTE FUNCTION bank_statement_immutable();

-- ---- who: the treasurer or secretary, in the post held today -------------------------
CREATE FUNCTION bank_statement_recorder(p_user UUID, p_society UUID, p_post TEXT) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (
       SELECT 1 FROM appointments ap JOIN members m ON m.id = ap.member_id
        WHERE m.user_id = p_user AND ap.society_id = p_society AND ap.post::text = p_post
          AND ap.held_from <= auth_today() AND (ap.held_until IS NULL OR ap.held_until >= auth_today())) THEN
    PERFORM auth_refuse('bank_statement_by_recorder', 'the society''s bank statement is kept by its treasurer or secretary, in the post they hold today');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION bank_statement_recorder(UUID, UUID, TEXT) FROM PUBLIC;

-- ---- uploading: the lines as the bank gave them ------------------------------------
-- p_lines: [{"valueDate": "2026-12-01", "description": "...", "reference": "..." | null, "amountKobo": 500000 | -20000}, ...]
CREATE FUNCTION bank_statement_file(p_user UUID, p_society UUID, p_post TEXT, p_file_name TEXT,
                                    p_from DATE, p_to DATE, p_lines JSONB) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  s UUID;
  l JSONB;
  n INT := 0;
  d DATE;
  amt BIGINT;
  descr TEXT;
  ref TEXT;
BEGIN
  IF (SELECT plan FROM societies WHERE id = p_society) IS DISTINCT FROM 'own_bank' THEN
    PERFORM auth_refuse('bank_statement_own_bank', 'this society keeps its money on Argon''s wallet: its statement is Argon''s own');
  END IF;
  PERFORM bank_statement_recorder(p_user, p_society, p_post);
  IF p_file_name IS NULL OR btrim(p_file_name) = '' OR length(p_file_name) > 200 THEN
    PERFORM auth_refuse('bank_statement_file_name', 'name the file the statement came from (at most 200 characters)');
  END IF;
  IF p_from IS NULL OR p_to IS NULL OR p_from > p_to OR p_to > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN
    PERFORM auth_refuse('bank_statement_period', 'a statement covers days that have come, its first day no later than its last');
  END IF;
  IF p_lines IS NULL OR jsonb_typeof(p_lines) <> 'array' OR jsonb_array_length(p_lines) = 0 OR jsonb_array_length(p_lines) > 3000 THEN
    PERFORM auth_refuse('bank_statement_lines', 'a statement has between 1 and 3,000 lines; upload a longer one a month at a time');
  END IF;
  INSERT INTO bank_statements (society_id, uploaded_by, post, file_name, period_from, period_to)
    VALUES (p_society, p_user, p_post::officer_post, btrim(p_file_name), p_from, p_to) RETURNING id INTO s;
  FOR l IN SELECT * FROM jsonb_array_elements(p_lines) LOOP
    n := n + 1;
    BEGIN
      d := (l->>'valueDate')::date;
      amt := (l->>'amountKobo')::bigint;
    EXCEPTION WHEN others THEN
      d := NULL;
    END;
    descr := btrim(coalesce(l->>'description', ''));
    ref := nullif(btrim(coalesce(l->>'reference', '')), '');
    IF d IS NULL OR d < p_from OR d > p_to OR amt IS NULL OR amt = 0
       OR length(descr) > 300 OR length(ref) > 100 THEN
      PERFORM auth_refuse('bank_statement_line', format('line %s: a day within the statement''s period, a sum in or out that is not nothing, '
        'a description of at most 300 characters and a reference of at most 100', n));
    END IF;
    INSERT INTO bank_statement_lines (statement_id, line_no, value_date, description, reference, amount_kobo)
      VALUES (s, n, d, descr, ref, amt);
  END LOOP;
  RETURN s;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION bank_statement_file(UUID, UUID, TEXT, TEXT, DATE, DATE, JSONB) FROM PUBLIC;

-- What an entry moves through the society's bank account.
CREATE FUNCTION bank_movement_of(p_entry UUID) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT sum(ll.amount_kobo)::bigint FROM ledger_lines ll JOIN accounts a ON a.id = ll.account_id
   WHERE ll.entry_id = p_entry AND a.role = 'bank'
$$ LANGUAGE sql;
REVOKE ALL ON FUNCTION bank_movement_of(UUID) FROM PUBLIC;

-- ---- matching a line to the entry that records it ---------------------------------
CREATE FUNCTION bank_statement_match(p_user UUID, p_post TEXT, p_line UUID, p_entry UUID) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  l bank_statement_lines%ROWTYPE;
  st bank_statements%ROWTYPE;
  m UUID;
BEGIN
  SELECT * INTO l FROM bank_statement_lines WHERE id = p_line;
  IF l.id IS NULL THEN
    PERFORM auth_refuse('bank_match_line_known', 'no such statement line');
  END IF;
  SELECT * INTO st FROM bank_statements WHERE id = l.statement_id;
  PERFORM bank_statement_recorder(p_user, st.society_id, p_post);
  IF NOT EXISTS (SELECT 1 FROM ledger_entries WHERE id = p_entry AND society_id = st.society_id)
     OR bank_movement_of(p_entry) IS DISTINCT FROM l.amount_kobo THEN
    PERFORM auth_refuse('bank_match_same_money', 'a line is matched to an entry of this society that moves its bank account by exactly that sum, in that direction');
  END IF;
  IF EXISTS (SELECT 1 FROM bank_statement_matches WHERE line_id = l.id AND undone_at IS NULL) THEN
    PERFORM auth_refuse('bank_match_line_once', 'this line is already matched; undo that match first');
  END IF;
  IF EXISTS (SELECT 1 FROM bank_statement_matches WHERE entry_id = p_entry AND undone_at IS NULL) THEN
    PERFORM auth_refuse('bank_match_entry_once', 'this entry is already matched to another statement line');
  END IF;
  INSERT INTO bank_statement_matches (line_id, entry_id, matched_by) VALUES (l.id, p_entry, p_user) RETURNING id INTO m;
  RETURN m;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION bank_statement_match(UUID, TEXT, UUID, UUID) FROM PUBLIC;

CREATE FUNCTION bank_statement_unmatch(p_user UUID, p_post TEXT, p_line UUID) RETURNS void
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  st bank_statements%ROWTYPE;
BEGIN
  SELECT s.* INTO st FROM bank_statements s JOIN bank_statement_lines l ON l.statement_id = s.id WHERE l.id = p_line;
  IF st.id IS NULL THEN
    PERFORM auth_refuse('bank_match_line_known', 'no such statement line');
  END IF;
  PERFORM bank_statement_recorder(p_user, st.society_id, p_post);
  UPDATE bank_statement_matches SET undone_by = p_user, undone_at = now() WHERE line_id = p_line AND undone_at IS NULL;
  IF NOT FOUND THEN
    PERFORM auth_refuse('bank_match_none', 'this line is not matched');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION bank_statement_unmatch(UUID, TEXT, UUID) FROM PUBLIC;

-- ---- reading: each line, its match, and what might explain it ---------------------
CREATE FUNCTION bank_statement_lines_of(p_statement UUID)
RETURNS TABLE (line_id UUID, line_no INT, value_date DATE, description TEXT, reference TEXT, amount_kobo BIGINT,
               matched_entry UUID, suggested_entry UUID, suggested_report UUID)
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT l.id, l.line_no, l.value_date, l.description, l.reference, l.amount_kobo, mt.entry_id,
         CASE WHEN mt.entry_id IS NULL THEN (
           SELECT e.id FROM ledger_entries e
            WHERE e.society_id = st.society_id AND abs(e.value_date - l.value_date) <= 3
              AND bank_movement_of(e.id) = l.amount_kobo
              AND NOT EXISTS (SELECT 1 FROM bank_statement_matches x WHERE x.entry_id = e.id AND x.undone_at IS NULL)
            ORDER BY (l.reference IS NOT NULL AND e.bank_reference = l.reference) DESC, abs(e.value_date - l.value_date), e.posted_at, e.id
            LIMIT 1) END,
         CASE WHEN mt.entry_id IS NULL AND l.amount_kobo > 0 THEN (
           SELECT r.id FROM payment_reports r
            WHERE r.society_id = st.society_id AND r.amount_kobo = l.amount_kobo AND abs(r.paid_on - l.value_date) <= 3
              AND NOT EXISTS (SELECT 1 FROM payment_report_decisions d WHERE d.report_id = r.id)
            ORDER BY (l.reference IS NOT NULL AND r.reference = l.reference) DESC, abs(r.paid_on - l.value_date), r.reported_at, r.id
            LIMIT 1) END
    FROM bank_statement_lines l
    JOIN bank_statements st ON st.id = l.statement_id
    LEFT JOIN bank_statement_matches mt ON mt.line_id = l.id AND mt.undone_at IS NULL
   WHERE l.statement_id = p_statement
   ORDER BY l.line_no
$$ LANGUAGE sql;
REVOKE ALL ON FUNCTION bank_statement_lines_of(UUID) FROM PUBLIC;

COMMIT;
