# Run from the repo root:  python3 test/tier1/gen0071.py .
# Generates test/tier1/0071_interface.sql (M0) and test/tier1/mutants_0071/*.sql
# from migrations/0071_society_plan.up.sql. M0: every refusal a no-op
# (auth_refuse -> m0_ignore). Each mutant undoes M0 and applies the real
# migration with one rule broken.
import os, re, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0071_society_plan.up.sql"), encoding="utf-8").read()
body = src[src.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

R = {
 "vfd_never": [("CREATE TRIGGER vfd_accounts_plan BEFORE INSERT ON vfd_accounts FOR EACH ROW EXECUTE FUNCTION society_plan_allows_vfd();\n", "")],
 "openings_never": [("CREATE TRIGGER account_openings_plan BEFORE INSERT ON account_openings FOR EACH ROW EXECUTE FUNCTION society_plan_allows_vfd();\n", "")],
 "accounts_not_counted": [("    IF EXISTS (SELECT 1 FROM vfd_accounts WHERE society_id = p_society)\n", "    IF false\n")],
 "openings_not_counted": [("       OR EXISTS (SELECT 1 FROM account_openings o", "       OR false AND EXISTS (SELECT 1 FROM account_openings o")],
 "bank_details_off": [("    IF p_bank IS NULL OR btrim(p_bank) = '' OR p_name IS NULL OR btrim(p_name) = '' OR p_number IS NULL THEN", "    IF p_number IS NULL THEN")],
 "number_shape_off": [("    IF p_number !~ '^[0-9]{10}$' THEN", "    IF false THEN"),
                      ("ALTER TABLE societies ADD COLUMN own_bank_account_number TEXT CONSTRAINT own_bank_account_nuban CHECK (own_bank_account_number ~ '^[0-9]{10}$');",
                       "ALTER TABLE societies ADD COLUMN own_bank_account_number TEXT;")],
 "plan_known_off": [("  IF p_plan IS NULL OR p_plan NOT IN ('wallet', 'own_bank') THEN", "  IF p_plan IS NULL THEN")],
 "wallet_keeps_details": [("    UPDATE societies SET plan = 'wallet', own_bank_name = NULL, own_bank_account_number = NULL, own_bank_account_name = NULL WHERE id = p_society;",
                           "    UPDATE societies SET plan = 'wallet' WHERE id = p_society;"),
                          ("ALTER TABLE societies ADD CONSTRAINT own_bank_details_on_own_bank CHECK (plan = 'own_bank'\n  OR (own_bank_name IS NULL AND own_bank_account_number IS NULL AND own_bank_account_name IS NULL));\n", "")],
 "staff_no_pin": [("  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');\n  PERFORM operator_set_society_plan", "  PERFORM operator_set_society_plan")],
 "staff_unassigned": [("  PERFORM staff_may_act(p_staff, p_society);\n  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');\n  PERFORM operator_set_society_plan",
                       "  PERFORM staff_proof_spend(p_proof, p_staff, 'society_setting');\n  PERFORM operator_set_society_plan")],
 "staff_no_act": [("  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'setting', 'plan = ' || p_plan, p_reason);\n", "")],
 "exception_says_vfd": [("         CASE WHEN (SELECT plan FROM societies WHERE id = h.society_id) = 'own_bank'\n              THEN format('hold %s: approved; this society keeps its money in its own bank: pay the member from it and record the payout', h.id)\n              WHEN",
                         "         CASE WHEN")],
 "c_no_vfd_anywhere": [("  IF (SELECT plan FROM societies WHERE id = soc FOR SHARE) = 'own_bank' THEN", "  IF true THEN")],
}

ignore = "CREATE FUNCTION m0_ignore(p_code TEXT, p_message TEXT) RETURNS void LANGUAGE sql AS $$ SELECT NULL::void $$;\n"
m0body = body.replace("BEGIN;\n", "BEGIN;\n" + ignore, 1).replace("PERFORM auth_refuse(", "PERFORM m0_ignore(")
open(os.path.join(REPO, "test/tier1/0071_interface.sql"), "w", encoding="utf-8", newline="\n").write(
    '-- 0071\'s INTERFACE: "M0" for suite 0071, GENERATED (gen0071.py): the\n-- migration with every refusal a no-op; no rule refuses.\n' + m0body)

v63 = open(os.path.join(REPO, "migrations/0063_wallet_out.up.sql"), encoding="utf-8").read()
i = v63.index("CREATE OR REPLACE VIEW wallet_exceptions AS")
view63 = v63[i:re.compile(r";[ \t]*\n").search(v63, i).end()]

out = os.path.join(REPO, "test/tier1/mutants_0071")
os.makedirs(out, exist_ok=True)
for f in os.listdir(out):
    os.remove(os.path.join(out, f))
undo = "BEGIN;\n" + view63 + """DROP TRIGGER vfd_accounts_plan ON vfd_accounts;
DROP TRIGGER account_openings_plan ON account_openings;
DROP FUNCTION society_plan_allows_vfd();
DROP FUNCTION staff_set_society_plan(UUID, UUID, UUID, TEXT, TEXT, TEXT, TEXT, TEXT);
DROP FUNCTION operator_set_society_plan(UUID, TEXT, TEXT, TEXT, TEXT, TEXT, TEXT, TEXT);
ALTER TABLE societies DROP CONSTRAINT own_bank_details_on_own_bank;
ALTER TABLE societies DROP COLUMN own_bank_account_name;
ALTER TABLE societies DROP COLUMN own_bank_account_number;
ALTER TABLE societies DROP COLUMN own_bank_name;
ALTER TABLE societies DROP COLUMN plan;
DROP FUNCTION m0_ignore(TEXT, TEXT);
"""
mbody = body.replace("BEGIN;\n", undo, 1)
for name, edits in R.items():
    t = mbody
    for old, new in edits:
        t = rep(t, old, new, name)
    fn = name if name.startswith("c_") else "m_" + name
    open(os.path.join(out, fn + ".sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- 0071 mutant {name}, GENERATED by gen0071.py. Applied over 0071_interface.sql, which it undoes first.\n" + t)
print("ok", len(R), "mutants")
