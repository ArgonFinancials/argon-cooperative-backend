-- =============================================================================
-- 0060 — A LOAN REPAYS ITSELF FROM SAVINGS ON ITS DUE DATES
--
-- Decided by the user, 2026-12-07: "Auto from savings on due dates": on each
-- due date the instalment is taken from the borrower's savings if their
-- savings cover it; otherwise it shows as missed (LOAN_SHAPE §5's arrears,
-- derived as ever). The member can also repay early in the app (a later piece).
--
-- loan_collect_due(society): run by the wallet worker on every tick, for
-- every society (NULL), or for one. For each
-- disbursed loan not written off, oldest instalment first, everything due on
-- or before today (Lagos) and not yet repaid is taken from savings, one
-- instalment at a time, while what the borrower may withdraw covers it
-- (member_position, the one arithmetic of 0018: savings less what their
-- guarantees hold, the floor and payouts authorised). An instalment not
-- covered stops that loan's collection: later ones are not taken past it.
-- A collection is a loan_repayment: Dr the borrower's savings, Cr their loan
-- and Cr 4101 loan interest, in the loan's ratio (0059 holds the split).
-- Its entry names no person: the borrower agreed to it in the loan, and the
-- system carries it out on the date. It names its collection instead
-- (entry_names_actor_or_vfd, widened). Every collection is recorded once,
-- with what it took.
--
-- Tests: test/tier1/tier1_0060_test.go (suite 0060).
-- =============================================================================
BEGIN;

CREATE TABLE loan_collections (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  loan_id     UUID NOT NULL REFERENCES loans(id),
  n           SMALLINT NOT NULL,
  amount_kobo BIGINT NOT NULL CONSTRAINT collection_amount_positive CHECK (amount_kobo > 0),
  at          TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  FOREIGN KEY (loan_id, n) REFERENCES loan_instalments (loan_id, n)
);
CREATE TRIGGER loan_collections_append_only BEFORE UPDATE OR DELETE ON loan_collections
  FOR EACH ROW EXECUTE FUNCTION vfd_records_append_only();

ALTER TABLE ledger_entries ADD COLUMN loan_collection_id UUID REFERENCES loan_collections(id);
ALTER TABLE ledger_entries DROP CONSTRAINT entry_names_actor_or_vfd;
ALTER TABLE ledger_entries ADD CONSTRAINT entry_names_actor_or_vfd
  CHECK ((actor_user_id IS NULL) = (vfd_outcome_id IS NOT NULL OR vfd_inflow_id IS NOT NULL OR loan_collection_id IS NOT NULL));
CREATE UNIQUE INDEX loan_collection_posted_once ON ledger_entries (loan_collection_id) WHERE loan_collection_id IS NOT NULL;

-- Everything a loan has had repaid: principal and interest, as 0059 counts them.
CREATE FUNCTION loan_repaid(p_loan UUID, OUT principal BIGINT, OUT interest BIGINT)
SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'member_loan'), 0)::bigint,
         -coalesce(sum(l.amount_kobo) FILTER (WHERE a.role = 'loan_interest_income'), 0)::bigint
    FROM ledger_lines l JOIN ledger_entries r ON r.id = l.entry_id JOIN accounts a ON a.id = l.account_id
   WHERE r.loan_id = p_loan AND r.kind::text = 'loan_repayment';
$$ LANGUAGE sql STABLE;

CREATE FUNCTION loan_collect_due(p_society UUID) RETURNS INT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  today    DATE := (auth_now() AT TIME ZONE 'Africa/Lagos')::date;
  l        loans%ROWTYPE;
  inst     RECORD;
  p        BIGINT;
  i        BIGINT;
  paid     RECORD;
  repaid   BIGINT;
  need     BIGINT;
  free     BIGINT;
  pp       BIGINT;
  c        UUID;
  e        UUID;
  sav      UUID;
  loan_ac  UUID;
  int_ac   UUID;
  taken    INT := 0;
BEGIN
  FOR l IN
    SELECT lo.* FROM loans lo
     WHERE (p_society IS NULL OR lo.society_id = p_society)
       AND EXISTS (SELECT 1 FROM ledger_entries d WHERE d.loan_id = lo.id AND d.kind = 'loan_disbursement')
       AND NOT EXISTS (SELECT 1 FROM ledger_entries w WHERE w.loan_id = lo.id AND w.kind::text = 'loan_write_off')
       AND EXISTS (SELECT 1 FROM loan_instalments s WHERE s.loan_id = lo.id AND s.due_on <= today)
     ORDER BY lo.agreed_at, lo.id
  LOOP
    SELECT id INTO sav FROM accounts WHERE society_id = l.society_id AND role = 'member_savings';
    SELECT id INTO loan_ac FROM accounts WHERE society_id = l.society_id AND role = 'member_loan';
    SELECT id INTO int_ac FROM accounts WHERE society_id = l.society_id AND role = 'loan_interest_income';
    p := l.principal_kobo;
    i := loan_interest_total(l.id);
    CONTINUE WHEN sav IS NULL OR loan_ac IS NULL OR (i > 0 AND int_ac IS NULL);
    PERFORM 1 FROM members WHERE id = l.member_id FOR UPDATE;   -- one taking at a time per member, as a payout's hold
    PERFORM 1 FROM loans WHERE id = l.id FOR UPDATE;
    SELECT * INTO paid FROM loan_repaid(l.id);
    repaid := paid.principal + paid.interest;
    FOR inst IN
      SELECT s.n, sum(s.amount_kobo + s.interest_kobo) OVER (ORDER BY s.n) AS due_so_far
        FROM loan_instalments s WHERE s.loan_id = l.id AND s.due_on <= today ORDER BY s.n
    LOOP
      CONTINUE WHEN repaid >= inst.due_so_far;
      need := inst.due_so_far - repaid;
      SELECT withdrawable_kobo INTO free FROM member_position(l.member_id);
      EXIT WHEN free IS NULL OR free < need;   -- not covered: missed, and nothing later is taken past it
      pp := floor((repaid + need)::numeric * p / (p + i))::bigint - paid.principal;
      INSERT INTO loan_collections (loan_id, n, amount_kobo) VALUES (l.id, inst.n, need) RETURNING id INTO c;
      INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, loan_collection_id)
        VALUES (l.society_id, 'loan_repayment', today, NULL, NULL, 'Argon system, on the loan''s due date', l.id, c)
        RETURNING id INTO e;
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id) VALUES (e, sav, need, l.member_id);
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id) VALUES (e, loan_ac, -pp, l.member_id);
      IF need - pp <> 0 THEN
        INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id) VALUES (e, int_ac, -(need - pp), NULL);
      END IF;
      paid.principal := paid.principal + pp;
      paid.interest := paid.interest + (need - pp);
      repaid := repaid + need;
      taken := taken + 1;
    END LOOP;
  END LOOP;
  RETURN taken;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION loan_collect_due(UUID) FROM PUBLIC;

COMMIT;
