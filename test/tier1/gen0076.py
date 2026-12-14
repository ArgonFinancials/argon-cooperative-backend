# Run from the repo root:  python3 test/tier1/gen0076.py .
# Generates test/tier1/0076_interface.sql (M0) and test/tier1/mutants_0076/*.sql
# from migrations/0076_bank_statements.up.sql. M0: every refusal a no-op
# (auth_refuse -> m0_ignore). Each mutant undoes M0 and applies the real
# migration with one rule broken.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0076_bank_statements.up.sql"), encoding="utf-8").read()
body = src[src.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

R = {
 "own_bank_off": [("  IF (SELECT plan FROM societies WHERE id = p_society) IS DISTINCT FROM 'own_bank' THEN", "  IF false THEN")],
 "recorder_off": [("  IF p_post IS NULL OR p_post NOT IN ('treasurer', 'secretary') OR NOT EXISTS (", "  IF p_post IS NULL OR false AND NOT EXISTS (")],
 "recorder_any_post_named": [("WHERE m.user_id = p_user AND ap.society_id = p_society AND ap.post::text = p_post\n", "WHERE m.user_id = p_user AND ap.society_id = p_society\n")],
 "file_name_off": [("  IF p_file_name IS NULL OR btrim(p_file_name) = '' OR length(p_file_name) > 200 THEN", "  IF p_file_name IS NULL THEN")],
 "period_future_off": [("p_from > p_to OR p_to > (auth_now() AT TIME ZONE 'Africa/Lagos')::date THEN", "p_from > p_to THEN")],
 "lines_count_off": [("jsonb_array_length(p_lines) = 0 OR jsonb_array_length(p_lines) > 3000 THEN", "jsonb_array_length(p_lines) = 0 THEN")],
 "lines_none_off": [("jsonb_array_length(p_lines) = 0 OR jsonb_array_length(p_lines) > 3000 THEN", "jsonb_array_length(p_lines) > 3000 THEN")],
 "line_outside_off": [("    IF d IS NULL OR d < p_from OR d > p_to OR amt IS NULL", "    IF d IS NULL OR amt IS NULL")],
 "line_text_off": [("       OR length(descr) > 300 OR length(ref) > 100 THEN", "       OR false THEN")],
 "match_amount_off": [("     OR bank_movement_of(p_entry) IS DISTINCT FROM l.amount_kobo THEN", "     OR bank_movement_of(p_entry) IS NULL THEN")],
 "match_direction_off": [("     OR bank_movement_of(p_entry) IS DISTINCT FROM l.amount_kobo THEN", "     OR abs(bank_movement_of(p_entry)) IS DISTINCT FROM abs(l.amount_kobo) THEN")],
 "match_other_society": [("  IF NOT EXISTS (SELECT 1 FROM ledger_entries WHERE id = p_entry AND society_id = st.society_id)", "  IF NOT EXISTS (SELECT 1 FROM ledger_entries WHERE id = p_entry)")],
 "unmatch_none_off": [("  IF NOT FOUND THEN\n    PERFORM auth_refuse('bank_match_none'", "  IF false THEN\n    PERFORM auth_refuse('bank_match_none'")],
 "unmatch_deletes": [("  UPDATE bank_statement_matches SET undone_by = p_user, undone_at = now() WHERE line_id = p_line AND undone_at IS NULL;",
                      "  ALTER TABLE bank_statement_matches DISABLE TRIGGER bank_statement_matches_immutable;\n  DELETE FROM bank_statement_matches WHERE line_id = p_line AND undone_at IS NULL;\n  ALTER TABLE bank_statement_matches ENABLE TRIGGER bank_statement_matches_immutable;")],
 "immutable_off": [("  RAISE EXCEPTION 'a bank statement and its matches are the record", "  RETURN coalesce(NEW, OLD);\n  RAISE EXCEPTION 'a bank statement and its matches are the record")],
 "suggest_reference_off": [("            ORDER BY (l.reference IS NOT NULL AND e.bank_reference = l.reference) DESC, abs(e.value_date - l.value_date)", "            ORDER BY abs(e.value_date - l.value_date)")],
 "suggest_window_off": [("            WHERE e.society_id = st.society_id AND abs(e.value_date - l.value_date) <= 3\n", "            WHERE e.society_id = st.society_id\n")],
 "suggest_matched_again": [("              AND NOT EXISTS (SELECT 1 FROM bank_statement_matches x WHERE x.entry_id = e.id AND x.undone_at IS NULL)\n", "")],
 "suggest_decided_report": [("              AND NOT EXISTS (SELECT 1 FROM payment_report_decisions d WHERE d.report_id = r.id)\n", "")],
 "c_never_matched": [("  INSERT INTO bank_statement_matches (line_id, entry_id, matched_by) VALUES", "  PERFORM auth_refuse('bank_match_line_once', 'broken');\n  INSERT INTO bank_statement_matches (line_id, entry_id, matched_by) VALUES")],
}

ignore = "CREATE FUNCTION m0_ignore(p_code TEXT, p_message TEXT) RETURNS void LANGUAGE sql AS $$ SELECT NULL::void $$;\n"
m0body = body.replace("BEGIN;\n", "BEGIN;\n" + ignore, 1).replace("PERFORM auth_refuse(", "PERFORM m0_ignore(")
open(os.path.join(REPO, "test/tier1/0076_interface.sql"), "w", encoding="utf-8", newline="\n").write(
    '-- 0076\'s INTERFACE: "M0" for suite 0076, GENERATED (gen0076.py): the\n-- migration with every refusal a no-op; no rule refuses.\n' + m0body)

out = os.path.join(REPO, "test/tier1/mutants_0076")
os.makedirs(out, exist_ok=True)
for f in os.listdir(out):
    os.remove(os.path.join(out, f))
undo = """BEGIN;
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
DROP FUNCTION m0_ignore(TEXT, TEXT);
"""
mbody = body.replace("BEGIN;\n", undo, 1)
for name, edits in R.items():
    t = mbody
    for old, new in edits:
        t = rep(t, old, new, name)
    fn = name if name.startswith("c_") else "m_" + name
    open(os.path.join(out, fn + ".sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- 0076 mutant {name}, GENERATED by gen0076.py. Applied over 0076_interface.sql, which it undoes first.\n" + t)
print("ok", len(R), "mutants")
