-- =============================================================================
-- ARGON — 0058: A MEMBER IS TOLD WHEN MONEY MOVES (2026-12-07)
--
-- Written against test/tier1/tier1_0058_test.go; mutation-tested with
-- test/tier1/mutants_0058. The reviewer, 2026-12-06: notifications are a list
-- in the app behind the bell, and an SMS for money only: money credited to the
-- member's savings, and a withdrawal paid.
--
--   · A NOTICE is written by the money event itself, in its own transaction:
--     a VFD inflow posted to a member's savings (vfd_inflow_postings, every
--     way: claim, own account, officers, deposit), and a transfer VFD paid
--     (vfd_transfer_outcomes 'paid'; a failure is not money that moved). No
--     caller writes one: its member and amount are the event's, never given.
--   · Once per event; never changed or removed.
--   · WHAT CAME OF SENDING IT, once, never changed: accepted (with Termii's
--     message id), refused (with its code), not_reached, unknown (never sent
--     again: a second SMS for one payment is worse than none), no_sender (the
--     worker has no SMS), too_late (a day old: money news a day late misleads
--     more than it tells). Every member has a phone (members.phone NOT NULL).
--   · THE AMOUNT PAID is what the payout posts: VFD's amount, or the
--     transfer's when VFD's 00 to the send is the payment (0039).
--   · No column holds the message or the phone number (0019's rule).
--   · notification_reads: how far each person has read the list in the app.
-- =============================================================================

BEGIN;

CREATE TABLE money_notices (
  id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  kind               TEXT NOT NULL CONSTRAINT money_notice_kind_known CHECK (kind IN ('money_in', 'money_out')),
  member_id          UUID NOT NULL REFERENCES members(id),
  amount_kobo        BIGINT NOT NULL CONSTRAINT money_notice_positive CHECK (amount_kobo > 0),
  inflow_posting_id  UUID REFERENCES vfd_inflow_postings(id),
  transfer_outcome_id UUID REFERENCES vfd_transfer_outcomes(id),
  at                 TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  CONSTRAINT money_notice_one_event CHECK ((inflow_posting_id IS NULL) <> (transfer_outcome_id IS NULL)),
  CONSTRAINT money_notice_kind_of_event CHECK ((kind = 'money_in') = (inflow_posting_id IS NOT NULL))
);
CREATE UNIQUE INDEX money_notice_inflow_once ON money_notices (inflow_posting_id) WHERE inflow_posting_id IS NOT NULL;
CREATE UNIQUE INDEX money_notice_outcome_once ON money_notices (transfer_outcome_id) WHERE transfer_outcome_id IS NOT NULL;
CREATE INDEX money_notices_member_idx ON money_notices (member_id, at);

-- ---- the rules ----
-- A notice is its event's: member and amount taken from the event, never the
-- caller's; a transfer's only when VFD paid it.
CREATE FUNCTION money_notice_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  m UUID;
  a BIGINT;
BEGIN
  IF NEW.inflow_posting_id IS NOT NULL THEN
    SELECT p.member_id, i.amount_kobo INTO m, a
      FROM vfd_inflow_postings p JOIN vfd_inflows i ON i.id = p.inflow_id
     WHERE p.id = NEW.inflow_posting_id;
  ELSIF NEW.transfer_outcome_id IS NOT NULL THEN
    SELECT h.member_id, coalesce(e.amount_kobo, t.amount_kobo) INTO m, a
      FROM vfd_transfer_outcomes o
      JOIN vfd_transfers t ON t.id = o.transfer_id
      JOIN withdrawal_holds h ON h.id = t.hold_id
      JOIN vfd_transfer_events e ON e.id = o.evidence_id
     WHERE o.id = NEW.transfer_outcome_id AND o.result = 'paid';
    IF NOT FOUND THEN
      PERFORM auth_refuse('money_notice_paid_only', 'a transfer is told of only when VFD paid it');
    END IF;
  END IF;
  IF m IS DISTINCT FROM NEW.member_id OR a IS DISTINCT FROM NEW.amount_kobo THEN
    PERFORM auth_refuse('money_notice_is_its_events', 'a notice tells the member and amount of its own event');
  END IF;
  PERFORM auth_server_time(NEW.at, 'money_notice_at_is_now');
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER money_notices_admissible BEFORE INSERT ON money_notices
  FOR EACH ROW EXECUTE FUNCTION money_notice_admissible();

-- ---- the events write them ----
CREATE FUNCTION money_notice_on_inflow() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  INSERT INTO money_notices (kind, member_id, amount_kobo, inflow_posting_id)
  SELECT 'money_in', NEW.member_id, i.amount_kobo, NEW.id FROM vfd_inflows i WHERE i.id = NEW.inflow_id;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER vfd_inflow_postings_notice AFTER INSERT ON vfd_inflow_postings
  FOR EACH ROW EXECUTE FUNCTION money_notice_on_inflow();

CREATE FUNCTION money_notice_on_payout() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NEW.result = 'paid' THEN
    INSERT INTO money_notices (kind, member_id, amount_kobo, transfer_outcome_id)
    SELECT 'money_out', h.member_id, coalesce(e.amount_kobo, t.amount_kobo), NEW.id
      FROM vfd_transfers t JOIN withdrawal_holds h ON h.id = t.hold_id
      JOIN vfd_transfer_events e ON e.id = NEW.evidence_id
     WHERE t.id = NEW.transfer_id;
  END IF;
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER vfd_transfer_outcomes_notice AFTER INSERT ON vfd_transfer_outcomes
  FOR EACH ROW EXECUTE FUNCTION money_notice_on_payout();

-- ---- what came of sending it ----
CREATE TABLE money_notice_sends (
  id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  notice_id           UUID NOT NULL REFERENCES money_notices(id),
  outcome             TEXT NOT NULL CONSTRAINT money_send_outcome_known
                        CHECK (outcome IN ('accepted', 'refused', 'not_reached', 'unknown', 'no_sender', 'too_late')),
  provider_message_id TEXT,
  provider_code       TEXT,
  at                  TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  CONSTRAINT money_send_accepted_has_message_id CHECK ((outcome = 'accepted') = (coalesce(provider_message_id, '') <> '')),
  CONSTRAINT money_send_provider_code_on_refusal CHECK (provider_code IS NULL OR outcome = 'refused')
);
CREATE UNIQUE INDEX money_notice_sent_once ON money_notice_sends (notice_id);

CREATE FUNCTION money_notice_sends_admissible() RETURNS trigger AS $$
BEGIN
  PERFORM auth_server_time(NEW.at, 'money_send_at_is_now');
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER money_notice_sends_admissible BEFORE INSERT ON money_notice_sends
  FOR EACH ROW EXECUTE FUNCTION money_notice_sends_admissible();

CREATE FUNCTION money_notices_append_only() RETURNS trigger AS $$
BEGIN
  PERFORM auth_refuse('money_notice_append_only', 'a notice, and what came of sending it, are never changed or removed');
  RETURN NULL;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER money_notices_append_only BEFORE UPDATE OR DELETE ON money_notices
  FOR EACH ROW EXECUTE FUNCTION money_notices_append_only();
CREATE TRIGGER money_notice_sends_append_only BEFORE UPDATE OR DELETE ON money_notice_sends
  FOR EACH ROW EXECUTE FUNCTION money_notices_append_only();

-- ---- how far a person has read the list ----
CREATE TABLE notification_reads (
  user_id    UUID PRIMARY KEY REFERENCES users(id),
  seen_up_to TIMESTAMPTZ NOT NULL
);

COMMIT;
