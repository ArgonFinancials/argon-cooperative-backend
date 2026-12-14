# Run from the repo root:  python3 test/tier1/gen0072.py .
# Generates test/tier1/0072_interface.sql (M0) and test/tier1/mutants_0072/*.sql
# from migrations/0072_own_bank_loans.up.sql. M0: every refusal a no-op
# (auth_refuse -> m0_ignore). Each mutant undoes M0 and applies the real
# migration with one rule broken.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0072_own_bank_loans.up.sql"), encoding="utf-8").read()
body = src[src.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

R = {
 "own_bank_off": [("  IF (SELECT plan FROM societies WHERE id = l.society_id) IS DISTINCT FROM 'own_bank' THEN\n    PERFORM auth_refuse('loan_record_own_bank'",
                   "  IF false THEN\n    PERFORM auth_refuse('loan_record_own_bank'")],
 "act_kind_off": [("  IF a.id IS NULL OR a.kind::text IS DISTINCT FROM p_kind THEN", "  IF a.id IS NULL THEN")],
 "same_tx_off": [("  IF a.act_xid IS DISTINCT FROM pg_current_xact_id() THEN\n    PERFORM auth_refuse('loan_record_same_transaction'",
                  "  IF false THEN\n    PERFORM auth_refuse('loan_record_same_transaction'")],
 "post_off": [("  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (", "  IF p_post IS NULL OR false AND NOT EXISTS (")],
 "post_not_held": [("          AND a.held_from <= auth_today()", "          AND false AND a.held_from <= auth_today()"),
                   ("        WHERE m.user_id = p_actor AND a.society_id = l.society_id AND a.post::text = p_post\n",
                    "        WHERE m.user_id = p_actor AND a.society_id = l.society_id\n")],
 "borrower_off": [("  IF EXISTS (SELECT 1 FROM members WHERE id = l.member_id AND user_id = p_actor) THEN", "  IF false THEN")],
 "guarantor_off": [("  IF EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_user_id = p_actor\n",
                    "  IF false AND EXISTS (SELECT 1 FROM loan_guarantees g WHERE g.loan_id = l.id AND g.guarantor_user_id = p_actor\n")],
 "future_off": [("  IF p_date IS NULL OR p_date > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN", "  IF p_date IS NULL THEN")],
 "reference_off": [("  IF p_reference IS NULL OR btrim(p_reference) = '' OR length(p_reference) > 100 THEN", "  IF length(p_reference) > 100 THEN")],
 "positive_off": [("  IF p_amount IS NULL OR p_amount <= 0 THEN\n    PERFORM auth_refuse('loan_record_positive'", "  IF p_amount IS NULL THEN\n    PERFORM auth_refuse('loan_record_positive'")],
 "owed_off": [("  IF p_amount > loan_owed_total(l.id) THEN\n    PERFORM auth_refuse('loan_record_within_owed'", "  IF false THEN\n    PERFORM auth_refuse('loan_record_within_owed'")],
 "split_off": [("  pp := floor((paid.principal + paid.interest + p_amount)::numeric * p / (p + i))::bigint - paid.principal;\n  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id, bank_reference, client_reference)",
                "  pp := p_amount;\n  INSERT INTO ledger_entries (society_id, kind, value_date, actor_user_id, actor_post, actor_post_label, loan_id, act_id, bank_reference, client_reference)")],
 "reference_not_kept": [("            l.id, a.id, btrim(p_reference))\n", "            l.id, a.id, NULL)\n")],
 "needs_act_off": [("CREATE TRIGGER ledger_entries_own_bank_loan BEFORE INSERT ON ledger_entries\n  FOR EACH ROW EXECUTE FUNCTION own_bank_loan_needs_act();\n", "")],
 "c_prepay_refused": [("       OR (NEW.kind::text = 'loan_repayment' AND k IN ('contribution_record', 'loan_prepayment')), false) THEN",
                       "       OR (NEW.kind::text = 'loan_repayment' AND k IN ('contribution_record')), false) THEN")],
}

ignore = "CREATE FUNCTION m0_ignore(p_code TEXT, p_message TEXT) RETURNS void LANGUAGE sql AS $$ SELECT NULL::void $$;\n"
m0body = body.replace("BEGIN;\n", "BEGIN;\n" + ignore, 1).replace("PERFORM auth_refuse(", "PERFORM m0_ignore(")
open(os.path.join(REPO, "test/tier1/0072_interface.sql"), "w", encoding="utf-8", newline="\n").write(
    '-- 0072\'s INTERFACE: "M0" for suite 0072, GENERATED (gen0072.py): the\n-- migration with every refusal a no-op; no rule refuses.\n' + m0body)

out = os.path.join(REPO, "test/tier1/mutants_0072")
os.makedirs(out, exist_ok=True)
for f in os.listdir(out):
    os.remove(os.path.join(out, f))
undo = """BEGIN;
DROP TRIGGER ledger_entries_own_bank_loan ON ledger_entries;
DROP FUNCTION own_bank_loan_needs_act();
DROP FUNCTION loan_record_repayment(UUID, UUID, TEXT, DATE, BIGINT, TEXT, TEXT);
DROP FUNCTION loan_record_disbursement(UUID, UUID, TEXT, DATE, TEXT);
DROP FUNCTION loan_record_reference(TEXT);
DROP FUNCTION loan_record_date(DATE);
DROP FUNCTION loan_record_act(UUID, TEXT);
DROP FUNCTION loan_recorder_admissible(UUID, UUID, TEXT);
ALTER TABLE ledger_entries DROP COLUMN bank_reference;
DROP FUNCTION m0_ignore(TEXT, TEXT);
"""
mbody = body.replace("BEGIN;\n", undo, 1)
for name, edits in R.items():
    t = mbody
    for old, new in edits:
        t = rep(t, old, new, name)
    fn = name if name.startswith("c_") else "m_" + name
    open(os.path.join(out, fn + ".sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- 0072 mutant {name}, GENERATED by gen0072.py. Applied over 0072_interface.sql, which it undoes first.\n" + t)
print("ok", len(R), "mutants")
