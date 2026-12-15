# Run from the repo root:  python3 test/tier1/gen0077.py .
# Generates test/tier1/0077_interface.sql (M0) and test/tier1/mutants_0077/*.sql
# from migrations/0077_contribution_project_rules.up.sql. M0: every refusal a no-op
# (auth_refuse -> m0_ignore). Each mutant undoes M0 and applies the real
# migration with one rule broken.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0077_contribution_project_rules.up.sql"), encoding="utf-8").read()
body = src[src.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

R = {
 "target_bound_off": [("    IF p_value <= 0 THEN\n      PERFORM auth_refuse('rule_change_target_positive'", "    IF false THEN\n      PERFORM auth_refuse('rule_change_target_positive'")],
 "due_day_bound_off": [("    IF p_value < 0 OR p_value > 28 THEN", "    IF false THEN")],
 "reminder_days_bound_off": [("    IF p_value < 0 OR p_value > 27 THEN", "    IF false THEN")],
 "payout_quorum_bound_off": [("    IF p_value <> 0 AND (p_value < 2 OR p_value > 9) THEN", "    IF false THEN")],
 "deadline_bound_off": [("    IF p_value < 0 OR p_value > 366 THEN\n      PERFORM auth_refuse('rule_change_deadline_days_sane'", "    IF false THEN\n      PERFORM auth_refuse('rule_change_deadline_days_sane'")],
 "new_rules_not_carried_out": [("    PERFORM operator_set_society_rule(c.society_id, c.setting, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);", "    NULL;")],
 "target_not_carried_out": [("  WHEN 'monthly_target' THEN PERFORM operator_set_monthly_target(c.society_id, c.new_value, op, lg, c.resolution_ref, c.resolution_date, c.reason);", "  WHEN 'monthly_target' THEN NULL;")],
 "zero_not_cleared": [("  v_new := nullif(p_value, 0);", "  v_new := p_value;")],
 "remind_any_day": [("              AND contribution_reminder_day(id, today) = today\n", "")],
 "remind_paid_too": [("         AND member_month_paid(m.id, date_trunc('month', today)::date) < s.monthly_target_kobo\n", "")],
 "remind_twice": [("              AND NOT EXISTS (SELECT 1 FROM contribution_reminder_runs r WHERE r.society_id = societies.id AND r.on_day = today)\n", "")],
 "reminder_day_before_first": [("greatest(contribution_due_day - contribution_reminder_days, 1) - 1", "(contribution_due_day - contribution_reminder_days) - 1")],
 "auto_without_run": [("    IF NOT EXISTS (SELECT 1 FROM contribution_reminder_runs WHERE society_id = NEW.society_id", "    IF false AND NOT EXISTS (SELECT 1 FROM contribution_reminder_runs WHERE society_id = NEW.society_id")],
 "auto_any_transaction": [("                      AND on_day = lagos_today() AND run_xid = pg_current_xact_id()) THEN", "                      AND on_day = lagos_today()) THEN")],
 "auto_any_society": [("SELECT 1 FROM contribution_reminder_runs WHERE society_id = NEW.society_id\n", "SELECT 1 FROM contribution_reminder_runs WHERE true\n")],
 "payout_own_count_off": [("  SELECT coalesce(project_payout_signatures_required, withdrawal_signatures_required) INTO q", "  SELECT withdrawal_signatures_required INTO q")],
 "c_rules_never_set": [("  IF p_setting NOT IN ('contribution_due_day', 'contribution_reminder_days', 'project_payout_quorum', 'project_deadline_days') THEN",
                        "  PERFORM auth_refuse('rule_change_setting_known', 'broken');\n  IF p_setting NOT IN ('contribution_due_day', 'contribution_reminder_days', 'project_payout_quorum', 'project_deadline_days') THEN")],
}

ignore = "CREATE FUNCTION m0_ignore(p_code TEXT, p_message TEXT) RETURNS void LANGUAGE sql AS $$ SELECT NULL::void $$;\n"
m0body = body.replace("BEGIN;\n", "BEGIN;\n" + ignore, 1).replace("PERFORM auth_refuse(", "PERFORM m0_ignore(")
open(os.path.join(REPO, "test/tier1/0077_interface.sql"), "w", encoding="utf-8", newline="\n").write(
    '-- 0077\'s INTERFACE: "M0" for suite 0077, GENERATED (gen0077.py): the\n-- migration with every refusal a no-op; no rule refuses.\n' + m0body)

out = os.path.join(REPO, "test/tier1/mutants_0077")
os.makedirs(out, exist_ok=True)
for f in os.listdir(out):
    os.remove(os.path.join(out, f))
undo = """BEGIN;
DROP FUNCTION contribution_remind_due(UUID);
DROP FUNCTION contribution_reminder_day(UUID, DATE);
DROP TABLE contribution_reminder_runs;
DROP FUNCTION operator_set_society_rule(UUID, TEXT, BIGINT, TEXT, TEXT, TEXT, DATE, TEXT);
ALTER TABLE societies DROP COLUMN project_deadline_days;
ALTER TABLE societies DROP COLUMN project_payout_signatures_required;
ALTER TABLE societies DROP COLUMN contribution_reminder_days;
ALTER TABLE societies DROP COLUMN contribution_due_day;
DROP FUNCTION m0_ignore(TEXT, TEXT);
"""
mbody = body.replace("BEGIN;\n", undo, 1)
for name, edits in R.items():
    t = mbody
    for old, new in edits:
        t = rep(t, old, new, name)
    fn = name if name.startswith("c_") else "m_" + name
    open(os.path.join(out, fn + ".sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- 0077 mutant {name}, GENERATED by gen0077.py. Applied over 0077_interface.sql, which it undoes first.\n" + t)
print("ok", len(R), "mutants")
