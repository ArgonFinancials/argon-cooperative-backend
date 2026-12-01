-- =============================================================================
-- ARGON — 0049: ARGON'S STAFF (stage 5, piece A: the database). 2026-12-01.
--
-- Written against test/tier1/tier1_0049_test.go; mutation-tested with
-- test/tier1/mutants_0049 before this file existed. LEDGER_CONTRACT §12, the
-- reviewer's decisions of 2026-11-28 and 2026-11-30:
--
-- A STAFF ACCOUNT IS NEVER A MEMBER. A staff account holds no post, signs
--   nothing and stands in for no officer; a person who is both has two
--   accounts. A user who is staff is never given a member record, and a user
--   with one is never made staff (both ways, by the database).
--
-- STAFF ARE CREATED AND ENDED BY THE OPERATOR, NEVER IN THE APP. The builder's
--   choice (for review, §10's fifth reach): a super admin who could create
--   accounts in the app could create a second super admin on an inbox of
--   their own and satisfy "two super admins" alone; and a staff account they
--   made would read under another name. So accounts are the operator's act,
--   as founding is: named, the server login, why.
--
-- ARGON NEEDS AT LEAST TWO SUPER ADMINS (2026-11-30). Refused where it would
--   become impossible: ending a super admin that would leave fewer than two
--   says so, and what to do first.
--
-- STAFF SEE ONLY THE SOCIETIES THEY ARE ASSIGNED; a super admin sees all.
--   Assignment is explicit and recorded: by a current super admin, on their
--   own fresh PIN, with a reason, never of themselves (2026-11-30). Ended,
--   never deleted, the ending recorded the same way.
--
-- EVERY STAFF READ IS RECORDED, never what was shown: who, the society, the
--   member when there is one, the endpoint, when. Written before the read,
--   in its transaction: a read whose row cannot be written is refused (the
--   row is refused for a society the staff member cannot read). Never edited;
--   kept three years, then pruned by staff_reads_prune() and by nothing else.
--
-- OFFICERS SEE WHO IS ASSIGNED AND WHAT THEY DID: society_staff, and a daily
--   summary of reads (staff_reads_daily), counts only.
-- =============================================================================

BEGIN;

ALTER TABLE auth_proofs DROP CONSTRAINT proof_act_kind_known;
ALTER TABLE auth_proofs ADD CONSTRAINT proof_act_kind_known CHECK (act_kind IS NULL OR act_kind IN (
  'ledger_batch', 'pin_change', 'member_reset', 'phone_change', 'lock_release', 'signatory_reset_request',
  'signatory_phone_request', 'signatory_approval', 'guarantee', 'guarantee_withdrawal', 'approval_signature',
  'approval_rejection', 'contribution_record', 'withdrawal_payout', 'withdrawal_authorisation', 'withdrawal_request',
  'enrolment_issue', 'member_register', 'payment_resolution', 'member_email', 'member_status', 'member_bank_account',
  'bank_name_confirmation', 'dispute_correction', 'dispute_correction_decision', 'entry_correction', 'entry_correction_decision',
  'period_close', 'period_close_decision', 'staff_assignment', 'staff_unassignment'));

-- ---- the accounts -----------------------------------------------------------------
CREATE TABLE staff_accounts (
  user_id            UUID PRIMARY KEY REFERENCES users(id),
  email              TEXT NOT NULL,
  super_admin        BOOLEAN NOT NULL,
  created_at         TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  created_by         TEXT NOT NULL,
  created_login      TEXT NOT NULL,
  created_reason     TEXT NOT NULL,
  ended_at           TIMESTAMPTZ,
  ended_by           TEXT,
  ended_login        TEXT,
  ended_reason       TEXT,
  CONSTRAINT staff_email_shape CHECK (length(email) <= 254 AND email = lower(email) AND email ~ '^[^@\s,;<>]+@[^@\s,;<>]+\.[^@\s,;<>.]+$'),
  CONSTRAINT staff_ending_whole CHECK ((ended_at IS NULL) = (ended_by IS NULL) AND (ended_at IS NULL) = (ended_login IS NULL) AND (ended_at IS NULL) = (ended_reason IS NULL))
);
CREATE UNIQUE INDEX staff_email_once ON staff_accounts (email) WHERE ended_at IS NULL;

CREATE FUNCTION staff_active(p_user UUID) RETURNS BOOLEAN STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = p_user AND ended_at IS NULL)
$$;
CREATE FUNCTION staff_super_admin(p_user UUID) RETURNS BOOLEAN STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = p_user AND ended_at IS NULL AND super_admin)
$$;

-- Never a member: a staff user gets no member record, and a member's user is
-- never made staff.
CREATE FUNCTION staff_account_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE remaining INT;
BEGIN
  IF TG_OP = 'DELETE' THEN
    PERFORM auth_refuse('staff_never_deleted', 'a staff account is ended, never deleted: who had access, and when, stays answerable');
  END IF;
  IF TG_OP = 'INSERT' THEN
    IF EXISTS (SELECT 1 FROM members WHERE user_id = NEW.user_id) THEN
      PERFORM auth_refuse('staff_never_a_member', 'a staff account is never a member''s: a person who is both has two accounts (2026-11-28)');
    END IF;
    NEW.created_at := auth_now();
    NEW.ended_at := NULL; NEW.ended_by := NULL; NEW.ended_login := NULL; NEW.ended_reason := NULL;
    RETURN NEW;
  END IF;
  -- UPDATE: the ending, once, and nothing else.
  IF OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL
     OR (NEW.user_id, NEW.email, NEW.super_admin, NEW.created_at, NEW.created_by, NEW.created_login, NEW.created_reason)
        IS DISTINCT FROM (OLD.user_id, OLD.email, OLD.super_admin, OLD.created_at, OLD.created_by, OLD.created_login, OLD.created_reason) THEN
    PERFORM auth_refuse('staff_account_fixed', 'a staff account changes only by being ended, once');
  END IF;
  -- Argon needs at least two super admins (2026-11-30). One ending at a time,
  -- so two endings cannot each see two.
  IF OLD.super_admin THEN
    PERFORM pg_advisory_xact_lock(hashtext('argon_staff_super_admins'));
    SELECT count(*) INTO remaining FROM staff_accounts WHERE super_admin AND ended_at IS NULL AND user_id <> OLD.user_id;
    IF remaining < 2 THEN
      PERFORM auth_refuse('staff_two_super_admins', format(
        'Argon needs at least two super admins (2026-11-30): ending this one would leave %s. Create another super admin first, then end this one', remaining));
    END IF;
  END IF;
  NEW.ended_at := auth_now();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_accounts_admissible BEFORE INSERT OR UPDATE OR DELETE ON staff_accounts
  FOR EACH ROW EXECUTE FUNCTION staff_account_admissible();

CREATE FUNCTION member_never_staff() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.user_id IS NOT NULL AND EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = NEW.user_id) THEN
    PERFORM auth_refuse('staff_never_a_member', 'a staff account is never a member''s: a person who is both has two accounts (2026-11-28)');
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER members_never_staff BEFORE INSERT OR UPDATE OF user_id ON members
  FOR EACH ROW EXECUTE FUNCTION member_never_staff();

-- The operator's acts: named, the server login, why.
CREATE FUNCTION staff_operator_said(p_operator TEXT, p_login TEXT, p_reason TEXT) RETURNS void SET search_path = public, pg_temp AS $$
BEGIN
  IF p_operator IS NULL OR btrim(p_operator) = '' THEN PERFORM auth_refuse('operator_names_themselves', 'an operator names themselves: someone with shell access is not attribution'); END IF;
  IF p_login IS NULL OR btrim(p_login) = '' THEN PERFORM auth_refuse('operator_login_recorded', 'the server login that ran this is recorded beside the operator'); END IF;
  IF p_reason IS NULL OR length(btrim(p_reason)) <= 10 THEN PERFORM auth_refuse('operator_gives_reason', 'a staff account''s creation or ending says why'); END IF;
END $$ LANGUAGE plpgsql;

CREATE FUNCTION operator_create_staff(p_full_name TEXT, p_email TEXT, p_super_admin BOOLEAN, p_operator TEXT, p_login TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE u UUID;
BEGIN
  PERFORM staff_operator_said(p_operator, p_login, p_reason);
  IF p_full_name IS NULL OR btrim(p_full_name) = '' THEN PERFORM auth_refuse('staff_named', 'a staff account names the person'); END IF;
  INSERT INTO users (full_name) VALUES (btrim(p_full_name)) RETURNING id INTO u;
  INSERT INTO staff_accounts (user_id, email, super_admin, created_by, created_login, created_reason)
    VALUES (u, lower(btrim(coalesce(p_email, ''))), coalesce(p_super_admin, false), p_operator, p_login, p_reason);
  RETURN u;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION operator_create_staff(TEXT, TEXT, BOOLEAN, TEXT, TEXT, TEXT) FROM PUBLIC;

CREATE FUNCTION operator_end_staff(p_user UUID, p_operator TEXT, p_login TEXT, p_reason TEXT)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE s staff_accounts%ROWTYPE;
BEGIN
  PERFORM staff_operator_said(p_operator, p_login, p_reason);
  SELECT * INTO s FROM staff_accounts WHERE user_id = p_user FOR UPDATE;
  IF NOT FOUND OR s.ended_at IS NOT NULL THEN
    PERFORM auth_refuse('staff_account_fixed', 'no current staff account to end');
  END IF;
  UPDATE staff_accounts SET ended_at = auth_now(), ended_by = p_operator, ended_login = p_login, ended_reason = p_reason WHERE user_id = p_user;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION operator_end_staff(UUID, TEXT, TEXT, TEXT) FROM PUBLIC;

-- ---- a staff act's PIN proof ----------------------------------------------------------
-- The actor's own PIN, entered in the last five minutes for THIS act, minted in
-- another transaction, unused: the rules every credential act keeps (0003, 0005).
CREATE FUNCTION staff_proof_spend(p_proof UUID, p_actor UUID, p_kind TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE pr auth_proofs%ROWTYPE;
BEGIN
  SELECT * INTO pr FROM auth_proofs WHERE id = p_proof FOR UPDATE;
  IF NOT FOUND OR pr.method <> 'pin' OR pr.user_id <> p_actor OR pr.at < auth_now() - interval '5 minutes'
     OR pr.consumed_at IS NOT NULL OR pr.act_kind IS DISTINCT FROM p_kind OR pr.mint_xid = pg_current_xact_id() THEN
    PERFORM auth_refuse('act_needs_pin_proof', 'a staff act needs the actor''s own PIN, entered for it in the last five minutes and not already used');
  END IF;
  UPDATE auth_proofs SET consumed_at = auth_now() WHERE id = pr.id;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_proof_spend(UUID, UUID, TEXT) FROM PUBLIC;

-- ---- assignments ------------------------------------------------------------------------
CREATE TABLE staff_assignments (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  staff_user     UUID NOT NULL REFERENCES staff_accounts(user_id),
  society_id     UUID NOT NULL REFERENCES societies(id),
  assigned_by    UUID NOT NULL REFERENCES staff_accounts(user_id),
  assigned_proof UUID NOT NULL REFERENCES auth_proofs(id),
  assigned_at    TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  reason         TEXT NOT NULL,
  ended_at       TIMESTAMPTZ,
  ended_by       UUID REFERENCES staff_accounts(user_id),
  ended_proof    UUID REFERENCES auth_proofs(id),
  end_reason     TEXT,
  CONSTRAINT staff_assignment_ending_whole CHECK ((ended_at IS NULL) = (ended_by IS NULL) AND (ended_at IS NULL) = (ended_proof IS NULL) AND (ended_at IS NULL) = (end_reason IS NULL))
);
CREATE UNIQUE INDEX staff_assigned_once ON staff_assignments (staff_user, society_id) WHERE ended_at IS NULL;

CREATE FUNCTION staff_assignment_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    PERFORM auth_refuse('staff_assignment_never_deleted', 'an assignment is ended, never deleted: who could read a society, and when, stays answerable');
  END IF;
  IF TG_OP = 'INSERT' THEN
    IF NOT staff_super_admin(NEW.assigned_by) THEN
      PERFORM auth_refuse('staff_assigned_by_super_admin', 'a society is assigned to staff by a current super admin');
    END IF;
    IF NEW.staff_user = NEW.assigned_by THEN
      PERFORM auth_refuse('staff_assign_not_self', 'a super admin never assigns themselves: another super admin does (2026-11-30)');
    END IF;
    IF NOT staff_active(NEW.staff_user) THEN
      PERFORM auth_refuse('staff_assign_current', 'only a current staff account is assigned a society');
    END IF;
    IF NEW.reason IS NULL OR length(btrim(NEW.reason)) <= 10 THEN
      PERFORM auth_refuse('staff_assignment_says_why', 'an assignment says why');
    END IF;
    PERFORM staff_proof_spend(NEW.assigned_proof, NEW.assigned_by, 'staff_assignment');
    NEW.assigned_at := auth_now();
    NEW.ended_at := NULL; NEW.ended_by := NULL; NEW.ended_proof := NULL; NEW.end_reason := NULL;
    RETURN NEW;
  END IF;
  -- UPDATE: the ending, once, and nothing else.
  IF OLD.ended_at IS NOT NULL OR NEW.ended_by IS NULL
     OR (NEW.id, NEW.staff_user, NEW.society_id, NEW.assigned_by, NEW.assigned_proof, NEW.assigned_at, NEW.reason)
        IS DISTINCT FROM (OLD.id, OLD.staff_user, OLD.society_id, OLD.assigned_by, OLD.assigned_proof, OLD.assigned_at, OLD.reason) THEN
    PERFORM auth_refuse('staff_assignment_fixed', 'an assignment changes only by being ended, once');
  END IF;
  IF NOT staff_super_admin(NEW.ended_by) THEN
    PERFORM auth_refuse('staff_assigned_by_super_admin', 'an assignment is ended by a current super admin');
  END IF;
  IF NEW.end_reason IS NULL OR length(btrim(NEW.end_reason)) <= 10 THEN
    PERFORM auth_refuse('staff_assignment_says_why', 'ending an assignment says why');
  END IF;
  PERFORM staff_proof_spend(NEW.ended_proof, NEW.ended_by, 'staff_unassignment');
  NEW.ended_at := auth_now();
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_assignments_admissible BEFORE INSERT OR UPDATE OR DELETE ON staff_assignments
  FOR EACH ROW EXECUTE FUNCTION staff_assignment_admissible();

-- Who may read a society: a current super admin, or current staff with an
-- open assignment to it.
CREATE FUNCTION staff_can_read(p_staff UUID, p_society UUID) RETURNS BOOLEAN STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT staff_super_admin(p_staff)
      OR (staff_active(p_staff) AND EXISTS (SELECT 1 FROM staff_assignments
            WHERE staff_user = p_staff AND society_id = p_society AND ended_at IS NULL))
$$;

-- ---- the record of reads ------------------------------------------------------------------
CREATE TABLE staff_reads (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  staff_user  UUID NOT NULL REFERENCES staff_accounts(user_id),
  society_id  UUID NOT NULL REFERENCES societies(id),
  member_id   UUID REFERENCES members(id),
  endpoint    TEXT NOT NULL,
  at          TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  CONSTRAINT staff_read_endpoint_shape CHECK (endpoint ~ '^GET /[^\s]*$' AND length(endpoint) <= 300)
);
CREATE INDEX staff_reads_society_at ON staff_reads (society_id, at);

CREATE FUNCTION staff_read_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NOT staff_can_read(NEW.staff_user, NEW.society_id) THEN
      PERFORM auth_refuse('staff_read_not_assigned', 'this staff member may not read this society: it is not assigned to them');
    END IF;
    IF NEW.member_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND society_id = NEW.society_id) THEN
      PERFORM auth_refuse('staff_read_member_of_society', 'a read names a member of the society read');
    END IF;
    NEW.at := auth_now();
    RETURN NEW;
  END IF;
  -- Never edited. Deleted only by staff_reads_prune(), and only past three years.
  IF TG_OP = 'DELETE' AND current_setting('argon.staff_reads_prune', true) = 'on'
     AND OLD.at < now() - interval '3 years' THEN
    RETURN OLD;
  END IF;
  PERFORM auth_refuse('staff_reads_kept', 'a staff read is kept, unchanged, for three years (2026-11-30), then pruned by staff_reads_prune()');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER staff_reads_admissible BEFORE INSERT OR UPDATE OR DELETE ON staff_reads
  FOR EACH ROW EXECUTE FUNCTION staff_read_admissible();

CREATE FUNCTION staff_reads_prune() RETURNS BIGINT SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE n BIGINT;
BEGIN
  PERFORM set_config('argon.staff_reads_prune', 'on', true);
  DELETE FROM staff_reads WHERE at < now() - interval '3 years';
  GET DIAGNOSTICS n = ROW_COUNT;
  PERFORM set_config('argon.staff_reads_prune', 'off', true);
  RETURN n;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION staff_reads_prune() FROM PUBLIC;

-- ---- what officers see ----------------------------------------------------------------------
-- Who is assigned to the society, by whom, when; ended assignments too.
CREATE VIEW society_staff AS
  SELECT a.society_id, a.id AS assignment_id, a.staff_user, u.full_name, a.assigned_at, a.assigned_by,
         (SELECT full_name FROM users WHERE id = a.assigned_by) AS assigned_by_name, a.reason,
         a.ended_at, a.ended_by, a.end_reason
    FROM staff_assignments a JOIN users u ON u.id = a.staff_user;

-- What staff read, by day (Lagos), counts only: never what was shown.
CREATE VIEW staff_reads_daily AS
  SELECT r.society_id, (r.at AT TIME ZONE 'Africa/Lagos')::date AS day, r.staff_user, u.full_name,
         count(*) AS reads, count(DISTINCT r.member_id) AS members_read,
         array_agg(DISTINCT r.endpoint ORDER BY r.endpoint) AS endpoints
    FROM staff_reads r JOIN users u ON u.id = r.staff_user
   GROUP BY r.society_id, (r.at AT TIME ZONE 'Africa/Lagos')::date, r.staff_user, u.full_name;

COMMIT;
