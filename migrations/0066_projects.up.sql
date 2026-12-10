-- =============================================================================
-- 0066 — PROJECTS: A GROUP PURCHASE MEMBERS FUND FROM THEIR SAVINGS
--
-- Decided by the user, 2026-12-09: the society's executives open a project
-- (a group purchase: a name, a target and a deadline); members put money in
-- from their savings; if the deadline passes unfunded, everyone's money goes
-- back to their savings by itself; once funded, the signatories approve
-- paying it out (that payout is a later piece: until then a funded project's
-- money stays where it is).
--
-- LEDGER_CONTRACT §10, checked before building:
--   · OPENING a project moves no money. Any current officer opens one, on
--     their own project_open act; nobody benefits from opening it;
--   · COMMITTING moves the member's OWN savings, so only that member does it,
--     on their own project_commitment act in the same transaction, and only
--     what they may withdraw (member_position: guarantees, the floor and
--     authorised payouts come first), never more than the project still
--     needs, never after its deadline. Committed money is no longer savings:
--     it sits on the member's project account (2301, member_project), so
--     nothing that reads savings (withdrawals, 0060's collections, guarantees)
--     can take it;
--   · THE REFUND names no person: the deadline passed. It is the system's
--     (project_refund_expired, run by the wallet worker), returns exactly what
--     each member committed to their savings, once per project
--     (project_refunded_once), and is named on its refund
--     (entry_names_actor_or_vfd, widened as 0060 did);
--   · it stands in for no other control: a line on a project account is only
--     ever a project's own move (member_project_line_by_project), so no batch
--     or correction can shift money into or out of one.
--
-- Tests: test/tier1/tier1_0066_test.go (suite 0066).
-- =============================================================================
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
  'project_open', 'project_commitment'));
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
  'project_open', 'project_commitment'));

-- ---- the members' project account -------------------------------------------------
ALTER TABLE accounts DROP CONSTRAINT account_role_known;
ALTER TABLE accounts ADD CONSTRAINT account_role_known CHECK (role IN (
  'member_savings', 'member_wallet', 'member_loan', 'member_project', 'bank',
  'charges_partner', 'charges_margin', 'migration_control', 'general', 'loan_loss', 'loan_recovery_income',
  'charges_vat', 'statutory_levy_payable', 'loan_interest_income'));
DO $$
DECLARE
  taken TEXT;
BEGIN
  SELECT string_agg(s.code, ', ') INTO taken FROM accounts a JOIN societies s ON s.id = a.society_id WHERE a.code = '2301';
  IF taken IS NOT NULL THEN
    RAISE EXCEPTION '0066: account 2301 is already used in %. Member project funds is 2301 in the standard chart; move that account deliberately before applying 0066.', taken;
  END IF;
END $$;
INSERT INTO standard_chart (code, name, kind, role) VALUES ('2301', 'Member project funds', 'liability', 'member_project');
INSERT INTO accounts (society_id, code, name, kind, role)
  SELECT s.id, '2301', 'Member project funds', 'liability', 'member_project' FROM societies s
   WHERE EXISTS (SELECT 1 FROM accounts a WHERE a.society_id = s.id AND a.role = 'member_savings');

-- ---- projects ---------------------------------------------------------------------
CREATE TABLE projects (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  society_id  UUID NOT NULL REFERENCES societies(id),
  act_id      UUID NOT NULL UNIQUE REFERENCES credential_acts(id),
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  target_kobo BIGINT NOT NULL,
  deadline    DATE NOT NULL,
  opened_at   TIMESTAMPTZ NOT NULL DEFAULT auth_now()
);
CREATE INDEX projects_society ON projects (society_id, deadline);

CREATE FUNCTION project_admissible() RETURNS TRIGGER
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a credential_acts%ROWTYPE;
BEGIN
  SELECT * INTO a FROM credential_acts WHERE id = NEW.act_id;
  IF a.kind IS DISTINCT FROM 'project_open' THEN
    PERFORM auth_refuse('project_open_act', format('a project is opened on a project_open act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_open_same_transaction', 'the act and the project are one event: the act is written in its transaction');
  END IF;
  IF NOT person_holds_post(a.actor_user_id, NEW.society_id) THEN
    PERFORM auth_refuse('project_open_by_officer', 'only a current officer of the society opens a project');
  END IF;
  NEW.name := btrim(coalesce(NEW.name, ''));
  NEW.description := btrim(coalesce(NEW.description, ''));
  IF NEW.name = '' OR length(NEW.name) > 120 OR length(NEW.description) > 2000 THEN
    PERFORM auth_refuse('project_named', 'a project has a name (up to 120 characters) and a description of up to 2,000');
  END IF;
  IF NEW.target_kobo IS NULL OR NEW.target_kobo <= 0 THEN
    PERFORM auth_refuse('project_target_positive', 'a project''s target is an amount above nothing');
  END IF;
  IF NEW.deadline IS NULL OR NEW.deadline <= lagos_today() OR NEW.deadline > lagos_today() + 366 THEN
    PERFORM auth_refuse('project_deadline_ahead', 'a project''s deadline is after today and within a year');
  END IF;
  NEW.opened_at := auth_now();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER projects_admissible BEFORE INSERT ON projects FOR EACH ROW EXECUTE FUNCTION project_admissible();

CREATE FUNCTION project_immutable() RETURNS TRIGGER AS $$
BEGIN
  RAISE EXCEPTION 'a % row is never altered or removed: % refused', TG_TABLE_NAME, TG_OP
    USING ERRCODE = 'check_violation', CONSTRAINT = 'project_records_immutable';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER projects_immutable BEFORE UPDATE OR DELETE ON projects FOR EACH ROW EXECUTE FUNCTION project_immutable();

-- A refund: once per project, the system's, when the deadline passed unfunded.
CREATE TABLE project_refunds (
  id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id    UUID NOT NULL REFERENCES projects(id),
  members       INT NOT NULL,
  refunded_kobo BIGINT NOT NULL,
  at            TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  CONSTRAINT project_refunded_once UNIQUE (project_id)
);
CREATE TRIGGER project_refunds_immutable BEFORE UPDATE OR DELETE ON project_refunds FOR EACH ROW EXECUTE FUNCTION project_immutable();

-- ---- the ledger names its project ----------------------------------------------------
ALTER TABLE ledger_entries ADD COLUMN project_id UUID REFERENCES projects(id);
ALTER TABLE ledger_entries ADD COLUMN project_refund_id UUID REFERENCES project_refunds(id);
ALTER TABLE ledger_entries ADD CONSTRAINT project_funding_names_project CHECK ((kind = 'project_funding') = (project_id IS NOT NULL));
ALTER TABLE ledger_entries DROP CONSTRAINT entry_names_actor_or_vfd;
ALTER TABLE ledger_entries ADD CONSTRAINT entry_names_actor_or_vfd
  CHECK ((actor_user_id IS NULL) = (vfd_outcome_id IS NOT NULL OR vfd_inflow_id IS NOT NULL OR loan_collection_id IS NOT NULL
                                    OR project_refund_id IS NOT NULL));
CREATE INDEX ledger_entries_project ON ledger_entries (project_id) WHERE project_id IS NOT NULL;

CREATE OR REPLACE FUNCTION ledger_line_role_admissible() RETURNS trigger AS $$
DECLARE
  r TEXT := (SELECT role FROM accounts WHERE id = NEW.account_id);
BEGIN
  IF r IS NULL THEN
    RETURN NEW;
  END IF;
  IF r IN ('member_savings', 'member_wallet', 'member_loan', 'member_project') AND NEW.member_id IS NULL THEN
    RAISE EXCEPTION 'a line on a % account names the member it belongs to', r
      USING ERRCODE = 'check_violation', CONSTRAINT = 'member_line_names_member';
  END IF;
  IF NEW.member_id IS NOT NULL AND r NOT IN ('member_savings', 'member_wallet', 'member_loan', 'member_project') THEN
    RAISE EXCEPTION 'a line naming a member belongs on a member account, not a % account', r
      USING ERRCODE = 'check_violation', CONSTRAINT = 'member_line_on_member_account';
  END IF;
  IF r = 'member_project' AND (SELECT kind FROM ledger_entries WHERE id = NEW.entry_id) IS DISTINCT FROM 'project_funding' THEN
    RAISE EXCEPTION 'a project account moves only by a project''s own entry'
      USING ERRCODE = 'check_violation', CONSTRAINT = 'member_project_line_by_project';
  END IF;
  IF (coalesce(NEW.charge_role, '') = 'partner_charge') <> (r = 'charges_partner')
     OR (coalesce(NEW.charge_role, '') = 'argon_margin') <> (r = 'charges_margin')
     OR (coalesce(NEW.charge_role, '') = 'statutory_levy') <> (r = 'statutory_levy_payable')
     OR (coalesce(NEW.charge_role, '') = 'vat') <> (r = 'charges_vat') THEN
    RAISE EXCEPTION 'charge role % does not belong on a % account (D-03)', coalesce(NEW.charge_role, 'none'), r
      USING ERRCODE = 'check_violation', CONSTRAINT = 'charge_role_matches_account';
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;

-- What a member has in a project, and what a project holds: credits less debits.
CREATE FUNCTION project_member_kobo(p_project UUID, p_member UUID) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT (-coalesce(sum(l.amount_kobo), 0))::bigint
    FROM ledger_lines l JOIN ledger_entries e ON e.id = l.entry_id JOIN accounts a ON a.id = l.account_id
   WHERE e.project_id = p_project AND l.member_id = p_member AND a.role = 'member_project'
$$ LANGUAGE sql;
CREATE FUNCTION project_committed_kobo(p_project UUID) RETURNS BIGINT
STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT (-coalesce(sum(l.amount_kobo), 0))::bigint
    FROM ledger_lines l JOIN ledger_entries e ON e.id = l.entry_id JOIN accounts a ON a.id = l.account_id
   WHERE e.project_id = p_project AND a.role = 'member_project'
$$ LANGUAGE sql;

-- ---- a member commits savings --------------------------------------------------------
CREATE FUNCTION project_commit(p_project UUID, p_act UUID, p_amount BIGINT) RETURNS UUID
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr   projects%ROWTYPE;
  a    credential_acts%ROWTYPE;
  m    UUID;
  pos  RECORD;
  v_left BIGINT;
  e    UUID;
BEGIN
  SELECT * INTO pr FROM projects WHERE id = p_project FOR UPDATE;   -- one commitment at a time per project
  IF pr.id IS NULL THEN
    PERFORM auth_refuse('project_known', 'no such project');
  END IF;
  SELECT * INTO a FROM credential_acts WHERE id = p_act;
  IF a.kind IS DISTINCT FROM 'project_commitment' THEN
    PERFORM auth_refuse('project_commit_act', format('savings are committed on a project_commitment act, not %s', a.kind));
  END IF;
  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN
    PERFORM auth_refuse('project_commit_same_transaction', 'the act and the commitment are one event: the act is written in its transaction');
  END IF;
  SELECT id INTO m FROM members WHERE society_id = pr.society_id AND user_id = a.actor_user_id AND status = 'active';
  IF m IS NULL THEN
    PERFORM auth_refuse('project_commit_by_member', 'an active member of the society commits their own savings');
  END IF;
  IF p_amount IS NULL OR p_amount <= 0 THEN
    PERFORM auth_refuse('project_commit_positive', 'a commitment of nothing is not made');
  END IF;
  IF pr.deadline < lagos_today() OR EXISTS (SELECT 1 FROM project_refunds WHERE project_id = pr.id) THEN
    PERFORM auth_refuse('project_commit_open', 'this project''s deadline has passed');
  END IF;
  v_left := pr.target_kobo - project_committed_kobo(pr.id);
  IF p_amount > v_left THEN
    PERFORM auth_refuse('project_commit_within_target', format('the project needs %s kobo more; %s is more than that', greatest(v_left, 0), p_amount));
  END IF;
  PERFORM 1 FROM members WHERE id = m FOR UPDATE;                 -- one taking at a time per member, as 0060
  SELECT * INTO pos FROM member_position(m);
  IF pos.withdrawable_kobo IS NULL THEN
    PERFORM auth_refuse('account_floor_unset', 'this society has not set its account floor');
  END IF;
  IF p_amount > pos.withdrawable_kobo THEN
    PERFORM auth_refuse('project_commit_within_withdrawable', format('%s kobo against %s they may withdraw: savings %s, held for guarantees %s, floor %s, already authorised %s',
                        p_amount, pos.withdrawable_kobo, pos.savings_kobo, pos.held_kobo, pos.floor_kobo, pos.open_holds_kobo));
  END IF;
  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, project_id, act_id)
    VALUES (pr.society_id, 'project_funding', lagos_today(), a.actor_user_id, NULL, 'Member, committing savings to a project', pr.id, a.id)
    RETURNING id INTO e;
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, p_amount, m FROM accounts WHERE society_id = pr.society_id AND role = 'member_savings';
  INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
    SELECT e, id, -p_amount, m FROM accounts WHERE society_id = pr.society_id AND role = 'member_project';
  RETURN e;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_commit(UUID, UUID, BIGINT) FROM PUBLIC;

-- ---- the deadline passed unfunded: everyone's money back --------------------------------
CREATE FUNCTION project_refund_expired(p_society UUID DEFAULT NULL) RETURNS INT
SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  pr  projects%ROWTYPE;
  r   UUID;
  mm  RECORD;
  e   UUID;
  n   INT := 0;
BEGIN
  FOR pr IN SELECT * FROM projects p
             WHERE p.deadline < lagos_today()
               AND (p_society IS NULL OR p.society_id = p_society)
               AND NOT EXISTS (SELECT 1 FROM project_refunds f WHERE f.project_id = p.id)
               AND project_committed_kobo(p.id) < p.target_kobo
             ORDER BY p.deadline, p.id
             FOR UPDATE SKIP LOCKED LOOP
    INSERT INTO project_refunds (project_id, members, refunded_kobo)
      SELECT pr.id, count(*) FILTER (WHERE k > 0), coalesce(sum(k) FILTER (WHERE k > 0), 0)
        FROM (SELECT project_member_kobo(pr.id, x.member_id) AS k
                FROM (SELECT DISTINCT l.member_id FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id
                       WHERE le.project_id = pr.id AND l.member_id IS NOT NULL) x) y
      RETURNING id INTO r;
    FOR mm IN SELECT x.member_id, project_member_kobo(pr.id, x.member_id) AS k
                FROM (SELECT DISTINCT l.member_id FROM ledger_lines l JOIN ledger_entries le ON le.id = l.entry_id
                       WHERE le.project_id = pr.id AND l.member_id IS NOT NULL) x
               ORDER BY x.member_id LOOP
      CONTINUE WHEN mm.k <= 0;
      INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, project_id, project_refund_id)
        VALUES (pr.society_id, 'project_funding', lagos_today(), NULL, NULL, 'Refund: the project''s deadline passed before it was funded', pr.id, r)
        RETURNING id INTO e;
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
        SELECT e, id, mm.k, mm.member_id FROM accounts WHERE society_id = pr.society_id AND role = 'member_project';
      INSERT INTO ledger_lines (entry_id, account_id, amount_kobo, member_id)
        SELECT e, id, -mm.k, mm.member_id FROM accounts WHERE society_id = pr.society_id AND role = 'member_savings';
    END LOOP;
    n := n + 1;
  END LOOP;
  RETURN n;
END $$ LANGUAGE plpgsql;
REVOKE ALL ON FUNCTION project_refund_expired(UUID) FROM PUBLIC;

COMMIT;
