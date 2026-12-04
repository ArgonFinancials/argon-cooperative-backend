# Run from the repo root:  python3 test/tier1/gen0053.py .
# Generates test/tier1/0053_interface.sql (M0) and test/tier1/mutants_0053/*.sql
# from migrations/0053_staff_onboarding.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0053_staff_onboarding.up.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

MAY = "  PERFORM staff_may_act(NEW.staff_user, NEW.society_id);\n  IF NEW.reason"
SPEND = "  PERFORM staff_proof_spend(NEW.proof_id, NEW.staff_user, 'founding_officer');"
POST = "  IF p_post IS NOT NULL THEN\n    INSERT INTO appointments"
EMAIL = "v_user, v_email, o.id, p_line"
NUMBER = "    v_number := lpad((coalesce((SELECT max(argon_no) FROM members WHERE society_id = o.society_id), 0) + 1)::text, 4, '0');"
PHONE = "  IF p_phone IS NULL OR p_phone !~ '^\\+234[0-9]{10}$' THEN\n    PERFORM auth_refuse('member_phone_e164', format('line %s"
LATE_FN = "  IF NOT FOUND OR o.xid IS DISTINCT FROM pg_current_xact_id() THEN"
LATE_TRG = "  IF NEW.onboarded_by IS NOT NULL AND NOT staff_onboarding_now(NEW.onboarded_by) THEN"
FIXED = "    IF (NEW.onboarded_by, NEW.onboarded_line) IS DISTINCT FROM (OLD.onboarded_by, OLD.onboarded_line) THEN"
KEPT = "  IF TG_OP <> 'INSERT' THEN\n    PERFORM auth_refuse('staff_onboarding_kept'"
FOUNDING = "  IF p_post IS NOT NULL AND (SELECT lifecycle FROM societies WHERE id = o.society_id) IS DISTINCT FROM 'prospect' THEN"
ONLY_ONBOARDED = "  IF NOT FOUND OR m.onboarded_by IS NULL THEN"
CODE_RULE = "    IF NOT person_holds_post(NEW.user_id, soc) AND NOT member_onboarded(NEW.member_id) THEN"
WAY = "CASE WHEN m.email IS NOT NULL THEN 'email' ELSE 'sms' END"
EMAIL_RULE = "  IF TG_OP = 'INSERT' AND NEW.email_set_by_act IS NULL AND staff_onboarding_now(NEW.onboarded_by) THEN"
R = {
 "any_staff": [(MAY, "  IF NEW.reason")],
 "proof_unspent": [(SPEND, "")],
 "no_post": [(POST, "  IF false THEN\n    INSERT INTO appointments")],
 "email_dropped": [(EMAIL, "v_user, NULL, o.id, p_line")],
 "number_not_argon": [(NUMBER, "    v_number := 'L' || p_line;")],
 "phone_unchecked": [(PHONE, PHONE.replace("IF p_phone IS NULL OR p_phone !~ '^\\+234[0-9]{10}$' THEN", "IF false THEN"))],
 # Rows added to an onboarding after its transaction.
 "late_rows": [(LATE_FN, "  IF NOT FOUND THEN"), (LATE_TRG, "  IF false THEN")],
 "onboarded_mutable": [(FIXED, "    IF false THEN")],
 "onboarding_editable": [(KEPT, "  IF TG_OP = 'UPDATE' THEN\n    RETURN NEW;\n  END IF;\n  IF TG_OP = 'DELETE' THEN\n    PERFORM auth_refuse('staff_onboarding_kept'")],
 "posts_any_time": [(FOUNDING, "  IF false THEN")],
 # Staff send a code to anyone in the society.
 "code_any_member": [(ONLY_ONBOARDED, "  IF NOT FOUND THEN"), (CODE_RULE, "    IF false THEN")],
 "sms_when_email": [(WAY, "'sms'")],
 # An email recorded on any insert, sheet or none.
 "email_any_time": [(EMAIL_RULE, "  IF TG_OP = 'INSERT' AND NEW.email_set_by_act IS NULL THEN")],
 # Over-strict, for the control: officers' codes (0051's founding code) refused.
 "c_no_officer_code": [(CODE_RULE, "    IF NOT member_onboarded(NEW.member_id) THEN")],
}

m0 = """-- 0053's INTERFACE: "M0" for suite 0053, GENERATED (gen0053.py): the tables,
-- columns and functions, with no rule of 0053's: anyone onboards anyone,
-- anywhere, any time, with an email on any insert; 0051's rules stand.
BEGIN;
CREATE TABLE staff_onboardings (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(), society_id UUID NOT NULL REFERENCES societies(id),
  staff_user UUID NOT NULL REFERENCES staff_accounts(user_id), proof_id UUID NOT NULL REFERENCES auth_proofs(id),
  reason TEXT NOT NULL, resolution_ref TEXT, resolution_date DATE, xid xid8 NOT NULL DEFAULT pg_current_xact_id(),
  at TIMESTAMPTZ NOT NULL DEFAULT now());
ALTER TABLE members ADD COLUMN onboarded_by UUID REFERENCES staff_onboardings(id);
ALTER TABLE members ADD COLUMN onboarded_line INT;
CREATE FUNCTION staff_onboard_person(p_onboarding UUID, p_line INT, p_name TEXT, p_phone TEXT, p_email TEXT, p_number TEXT,
    p_joined DATE, p_post officer_post, p_signatory BOOLEAN)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v_user UUID; v_member UUID; s UUID;
BEGIN
  SELECT society_id INTO s FROM staff_onboardings WHERE id = p_onboarding;
  INSERT INTO users (full_name) VALUES (coalesce(p_name, '')) RETURNING id INTO v_user;
  INSERT INTO members (society_id, branch_id, member_number, full_name, phone, status, collection_channel, joined_on, user_id, email, onboarded_by, onboarded_line)
    SELECT s, b.id, coalesce(p_number, 'L' || p_line || '-' || p_onboarding::text), coalesce(p_name, ''), coalesce(p_phone, ''), 'pending', 'cash', p_joined, v_user,
           nullif(lower(btrim(coalesce(p_email, ''))), ''), p_onboarding, p_line
      FROM branches b WHERE b.society_id = s AND b.code = 'HQ'
    RETURNING id INTO v_member;
  RETURN v_member;
END $$ LANGUAGE plpgsql;
CREATE FUNCTION staff_issue_login(p_staff UUID, p_member UUID, p_digest TEXT, p_reason TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE v UUID;
BEGIN
  INSERT INTO enrolment_codes (user_id, member_id, code_digest, issued_by_operator, operator_login, operator_reason, delivery)
    SELECT m.user_id, m.id, p_digest, 'staff', 'staff', p_reason, 'slip' FROM members m WHERE m.id = p_member RETURNING id INTO v;
  RETURN v;
END $$ LANGUAGE plpgsql;
CREATE TABLE onboarding_notices (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(), onboarding_id UUID NOT NULL REFERENCES staff_onboardings(id),
  member_id UUID NOT NULL REFERENCES members(id), sent_to TEXT NOT NULL, outcome TEXT NOT NULL,
  provider_id TEXT, detail TEXT, at TIMESTAMPTZ NOT NULL DEFAULT now());
"""
_e0 = src.index("CREATE OR REPLACE FUNCTION member_email_admissible()")
_e1 = src.index("END $$ LANGUAGE plpgsql;", _e0) + len("END $$ LANGUAGE plpgsql;")
m0 += "-- No rule of 0053's on the email: one arrives on any insert.\n" + rep(src[_e0:_e1], EMAIL_RULE,
    "  IF TG_OP = 'INSERT' AND NEW.email_set_by_act IS NULL THEN", "m0") + "\nCOMMIT;\n"
open(os.path.join(REPO, "test/tier1/0053_interface.sql"), "w", encoding="utf-8", newline="\n").write(m0)

DROP = """-- the interface's objects removed first
DROP TABLE onboarding_notices;
DROP FUNCTION staff_issue_login(UUID, UUID, TEXT, TEXT);
DROP FUNCTION staff_onboard_person(UUID, INT, TEXT, TEXT, TEXT, TEXT, DATE, officer_post, BOOLEAN);
ALTER TABLE members DROP COLUMN onboarded_line;
ALTER TABLE members DROP COLUMN onboarded_by;
DROP TABLE staff_onboardings;
"""
out = os.path.join(REPO, "test/tier1/mutants_0053")
os.makedirs(out, exist_ok=True)
for f in os.listdir(out):
    os.remove(os.path.join(out, f))
for name, edits in R.items():
    t = body(src).replace("BEGIN;\n", "BEGIN;\n" + DROP, 1)
    for old, new in edits:
        t = rep(t, old, new, name)
    fn = name if name.startswith("c_") else "m_" + name
    open(os.path.join(out, fn + ".sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- 0053 mutant {name}, GENERATED by gen0053.py. Applied over 0053_interface.sql, its objects removed first.\n" + t)
print("ok", len(R), "mutants")
