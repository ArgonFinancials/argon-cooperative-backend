# Run from the repo root:  python3 test/tier1/gen0051.py .
# Generates test/tier1/0051_interface.sql (M0) and test/tier1/mutants_0051/*.sql
# from migrations/0051_staff_operator_acts.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0051_staff_operator_acts.up.sql"), encoding="utf-8").read()
down = open(os.path.join(REPO, "migrations/0051_staff_operator_acts.down.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

SUPER = "  IF NOT staff_super_admin(p_staff) THEN\n    PERFORM auth_refuse('staff_founds_super_admin'"
FKIND = "  PERFORM staff_proof_spend(p_proof, p_staff, 'society_founding');"
FNAME = "         p_guard_kobo, staff_as_operator(p_staff), staff_as_login(p_staff), p_ref, p_date, p_reason);"
FACT = "  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, v, 'founding', p_code, p_reason);\n"
MAY = "  IF NOT staff_can_read(p_staff, p_society) THEN\n    PERFORM auth_refuse('staff_acts_assigned'"
AACT = "  INSERT INTO staff_acts (staff_user, society_id, act, subject, reason) VALUES (p_staff, p_society, 'founding_officer', p_post::text || ': ' || p_name, p_reason);\n"
SMSBY = "  IF NEW.delivery = 'sms' AND NEW.issued_by_act IS NOT NULL THEN\n    PERFORM auth_refuse('enrolment_sms_by_operator'"
EXP = "  NEW.expires_at := NEW.issued_at + CASE NEW.delivery WHEN 'slip' THEN interval '30 days' ELSE enrolment_email_window() END;\n"
WQ = "  WHEN 'withdrawal_quorum' THEN PERFORM operator_set_withdrawal_quorum(p_society, p_value::int, op, lg, p_ref, p_date, p_reason);\n"
UNK = "  ELSE PERFORM auth_refuse('staff_setting_known', format('no such setting: %s', p_setting));\n"
KEPT = "CREATE TRIGGER staff_acts_kept BEFORE UPDATE OR DELETE ON staff_acts FOR EACH ROW EXECUTE FUNCTION staff_act_kept();\n"
VIEW = "    FROM staff_acts a JOIN users u ON u.id = a.staff_user;"

R = {
 "founds_any_staff": [(SUPER, SUPER.replace("IF NOT staff_super_admin(p_staff) THEN", "IF false THEN"))],
 "found_any_pin": [(FKIND, FKIND.replace("'society_founding'", "'society_setting'"))],
 "found_unattributed": [(FNAME, FNAME.replace("staff_as_operator(p_staff)", "'Argon'"))],
 "found_unrecorded": [(FACT, "")],
 "acts_unassigned": [(MAY, MAY.replace("IF NOT staff_can_read(p_staff, p_society) THEN", "IF NOT staff_active(p_staff) THEN"))],
 "appoint_unrecorded": [(AACT, "")],
 "sms_by_officer": [(SMSBY, SMSBY.replace("IF NEW.delivery = 'sms' AND NEW.issued_by_act IS NOT NULL THEN", "IF false THEN"))],
 "sms_thirty_days": [(EXP, "  NEW.expires_at := NEW.issued_at + CASE NEW.delivery WHEN 'email' THEN enrolment_email_window() ELSE interval '30 days' END;\n")],
 "setting_ignored": [(WQ, "  WHEN 'withdrawal_quorum' THEN NULL;\n")],
 "unknown_setting_ok": [(UNK, "  ELSE NULL;\n")],
 "acts_editable": [(KEPT, "")],
 "acts_unseen": [(VIEW, VIEW.replace("a.staff_user;", "a.staff_user WHERE false;"))],
 # Over-strict, for the control: every code, a slip included, for the email window.
 "c_slips_short": [(EXP, "  NEW.expires_at := NEW.issued_at + enrolment_email_window();\n")],
}
M0_OFF = ["founds_any_staff", "found_unattributed", "found_unrecorded", "acts_unassigned", "appoint_unrecorded", "sms_by_officer",
          "sms_thirty_days", "setting_ignored", "unknown_setting_ok", "acts_editable", "acts_unseen"]

def apply(t, names):
    for n in names:
        for old, new in R[n]:
            t = rep(t, old, new, n)
    return t

m0 = apply(body(src), M0_OFF)
hdr0 = ("-- 0051's INTERFACE: \"M0\" for suite 0051, GENERATED (gen0051.py) from the migration\n"
        "-- with every rule off. Applied on top of the real 0001-0050.\n")
open(os.path.join(REPO, "test/tier1/0051_interface.sql"), "w", encoding="utf-8", newline="\n").write(hdr0 + m0)

d = os.path.join(REPO, "test/tier1/mutants_0051")
os.makedirs(d, exist_ok=True)
for f in os.listdir(d):
    os.remove(os.path.join(d, f))
prefix = "-- the interface's objects removed first (the down migration's body).\n" + body(down)
for n in R:
    fname = n if n.startswith("c_") else f"m_{n}"
    open(os.path.join(d, f"{fname}.sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- DELIBERATELY WRONG ({fname}). GENERATED (gen0051.py): a full copy of 0051 with\n-- one rule broken, applied over 0051_interface.sql, whose objects are removed first.\n"
        + prefix + "\n" + apply(body(src), [n]))
print("interface and", len(R), "mutants")
