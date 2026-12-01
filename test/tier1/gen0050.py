# Run from the repo root:  python3 test/tier1/gen0050.py .
# Generates test/tier1/0050_interface.sql (M0) and test/tier1/mutants_0050/*.sql
# from migrations/0050_staff_sign_in.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0050_staff_sign_in.up.sql"), encoding="utf-8").read()
down = open(os.path.join(REPO, "migrations/0050_staff_sign_in.down.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

BY_OP = "    IF NEW.issued_by_operator IS NULL OR NEW.issued_by_act IS NOT NULL OR NEW.first_half_digest IS NOT NULL THEN\n      PERFORM auth_refuse('staff_code_by_operator'"
NO_MEMBER = "    IF NEW.member_id IS NOT NULL THEN\n      PERFORM auth_refuse('staff_code_no_member'"
CURRENT = "    IF NOT staff_active(NEW.user_id) THEN\n      PERFORM auth_refuse('staff_code_current', 'a code is issued only to a current staff account');"
SENT_TO = "    NEW.sent_to := (SELECT email FROM staff_accounts WHERE user_id = NEW.user_id);"
WINDOW = "    NEW.expires_at := NEW.issued_at + enrolment_email_window();\n    NEW.sent_to"
VOID = "    UPDATE enrolment_codes SET voided_at = auth_now(), void_reason = 'reissued'\n     WHERE user_id = NEW.user_id AND used_at IS NULL AND voided_at IS NULL\n    RETURNING id INTO v_old;\n    NEW.replaces_id := v_old;\n    RETURN NEW;"
OTP = "    THEN (SELECT email FROM staff_accounts WHERE user_id = p_user AND ended_at IS NULL)"
SV_END = "       AND (st.user_id IS NULL OR st.ended_at IS NULL)                        -- 0050: an ended staff account's sessions end with it\n"
SV_LEN = "CASE WHEN s.privileged OR person_holds_post(s.user_id) OR st.user_id IS NOT NULL\n"
RESET = "  PERFORM auth_reset_person(p_staff);\n"
RESET_REC = "  INSERT INTO staff_pin_resets (staff_user, operator, login, reason) VALUES (p_staff, p_operator, p_login, p_reason);\n"
ONE = "ALTER TABLE email_sends ADD CONSTRAINT email_send_one_person CHECK ((member_id IS NULL) <> (staff_user IS NULL));\n"
MEMBER_OTP = "    ELSE (SELECT CASE WHEN count(DISTINCT phone) = 1 THEN min(phone) END FROM members WHERE user_id = p_user) END;"

R = {
 "code_by_anyone": [(BY_OP, BY_OP.replace("IF NEW.issued_by_operator IS NULL OR NEW.issued_by_act IS NOT NULL OR NEW.first_half_digest IS NOT NULL THEN", "IF false THEN"))],
 "code_names_member": [(NO_MEMBER, NO_MEMBER.replace("IF NEW.member_id IS NOT NULL THEN", "IF false THEN"))],
 "code_any_address": [(SENT_TO, "    NULL;")],
 "code_slip_window": [(WINDOW, WINDOW.replace("enrolment_email_window()", "interval '30 days'"))],
 "ended_gets_code": [(CURRENT, CURRENT.replace("IF NOT staff_active(NEW.user_id) THEN", "IF false THEN"))],
 "reissue_keeps_old": [(VOID, "    RETURN NEW;")],
 "otp_staff_unreachable": [(OTP, "    THEN NULL")],
 "otp_ended_reachable": [(OTP, OTP.replace(" AND ended_at IS NULL", ""))],
 "ended_session_lives": [(SV_END, "")],
 "staff_session_30_days": [(SV_LEN, SV_LEN.replace(" OR st.user_id IS NOT NULL", ""))],
 "reset_keeps_sessions": [(RESET, "  DELETE FROM auth_credentials WHERE user_id = p_staff;\n")],
 "reset_unrecorded": [(RESET_REC, "")],
 "send_two_people": [(ONE, "")],
 # Over-strict, for the control: members unreachable; every session eight hours.
 "c_members_unreachable": [(MEMBER_OTP, "    ELSE NULL END;")],
 "c_every_session_short": [(SV_LEN, "CASE WHEN true\n")],
}
M0_OFF = ["code_by_anyone", "code_names_member", "code_any_address", "ended_gets_code", "reissue_keeps_old",
          "otp_staff_unreachable", "ended_session_lives", "staff_session_30_days", "reset_keeps_sessions", "send_two_people"]

def apply(t, names):
    for n in names:
        for old, new in R[n]:
            t = rep(t, old, new, n)
    return t

m0 = apply(body(src), M0_OFF)
m0 = rep(m0, RESET_REC, "", "m0_reset_unrecorded")
hdr0 = ("-- 0050's INTERFACE: \"M0\" for suite 0050, GENERATED (gen0050.py) from the migration\n"
        "-- with every rule off. Applied on top of the real 0001-0049.\n")
open(os.path.join(REPO, "test/tier1/0050_interface.sql"), "w", encoding="utf-8", newline="\n").write(hdr0 + m0)

d = os.path.join(REPO, "test/tier1/mutants_0050")
os.makedirs(d, exist_ok=True)
for f in os.listdir(d):
    os.remove(os.path.join(d, f))
prefix = "-- the interface's objects removed first (the down migration's body).\n" + body(down)
for n in R:
    fname = n if n.startswith("c_") else f"m_{n}"
    open(os.path.join(d, f"{fname}.sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- DELIBERATELY WRONG ({fname}). GENERATED (gen0050.py): a full copy of 0050 with\n-- one rule broken, applied over 0050_interface.sql, whose objects are removed first.\n"
        + prefix + "\n" + apply(body(src), [n]))
print("interface and", len(R), "mutants")
