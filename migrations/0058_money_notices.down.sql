-- 0058 down: the notices and what came of sending them go with it.
BEGIN;
DROP TABLE notification_reads;
DROP TRIGGER money_notice_sends_append_only ON money_notice_sends;
DROP TRIGGER money_notices_append_only ON money_notices;
DROP FUNCTION money_notices_append_only();
DROP TABLE money_notice_sends;
DROP FUNCTION money_notice_sends_admissible();
DROP TRIGGER vfd_transfer_outcomes_notice ON vfd_transfer_outcomes;
DROP FUNCTION money_notice_on_payout();
DROP TRIGGER vfd_inflow_postings_notice ON vfd_inflow_postings;
DROP FUNCTION money_notice_on_inflow();
DROP TABLE money_notices;
DROP FUNCTION money_notice_admissible();
COMMIT;
