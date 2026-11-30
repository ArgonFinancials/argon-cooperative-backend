# Run from the repo root:  python3 test/tier1/gen0047.py .
# Generates test/tier1/0047_interface.sql (M0) and test/tier1/mutants_0047/*.sql
# from migrations/0047_signing_power_and_raiser.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0047_signing_power_and_raiser.up.sql"), encoding="utf-8").read()
down = open(os.path.join(REPO, "migrations/0047_signing_power_and_raiser.down.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

OFF = "    IF false THEN"
NEEDS = "  SELECT p_user IS NOT NULL AND (person_holds_post(p_user, NULL, true) OR EXISTS ("
RESET = "    IF credential_needs_two(target) THEN\n      PERFORM auth_refuse('signatory_reset_needs_two'"
PHONE = "    IF credential_needs_two(target) THEN\n      PERFORM auth_refuse('signatory_phone_needs_two'"
REQ = "    IF NOT credential_needs_two(target) THEN"
RAISER = "    IF NEW.actor_user_id = rq.actor_user_id THEN"
R = {
 # 0045's rule again: the post, not the signing power.
 "reset_by_post": [(RESET, RESET.replace("credential_needs_two(target)", "person_holds_post(target, NULL, false)"))],
 "phone_by_post": [(PHONE, PHONE.replace("credential_needs_two(target)", "person_holds_post(target, soc, false)"))],
 "request_by_post": [(REQ, "    IF NOT person_holds_post(target, soc, false) THEN")],
 "secretary_stranded": [(NEEDS, NEEDS.replace(" OR EXISTS (", " OR false AND EXISTS ("))],
 "signing_ignored": [(NEEDS, NEEDS.replace("person_holds_post(p_user, NULL, true)", "false"))],
 "raiser_approves": [(RAISER, OFF)],
 # Over-strict, for the control: nobody's approval ever counts.
 "c_nobody_approves": [(RAISER, "    IF true THEN")],
}
# M0: 0047's rules off, which is 0045's behaviour: two signatories for any
# post, and the raiser approving.
M0_OFF = ["reset_by_post", "phone_by_post", "request_by_post", "raiser_approves"]

def apply(t, names):
    for n in names:
        for old, new in R[n]:
            t = rep(t, old, new, n)
    return t

m0 = apply(body(src), M0_OFF)
hdr0 = ("-- 0047's INTERFACE: \"M0\" for suite 0047, GENERATED (gen0047.py) from the migration\n"
        "-- with every rule off: two signatories for any post (0045's rule), and the\n"
        "-- raiser approving their own request. Applied on top of the real 0001-0046.\n")
open(os.path.join(REPO, "test/tier1/0047_interface.sql"), "w", encoding="utf-8", newline="\n").write(hdr0 + m0)

d = os.path.join(REPO, "test/tier1/mutants_0047")
os.makedirs(d, exist_ok=True)
for f in os.listdir(d):
    os.remove(os.path.join(d, f))
prefix = "-- the interface's objects removed first (the down migration's body).\n" + body(down)
for n in R:
    fname = n if n.startswith("c_") else f"m_{n}"
    open(os.path.join(d, f"{fname}.sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- DELIBERATELY WRONG ({fname}). GENERATED (gen0047.py): a full copy of 0047 with\n-- one rule broken, applied over 0047_interface.sql, whose objects are removed first.\n"
        + prefix + "\n" + apply(body(src), [n]))
print("interface and", len(R), "mutants")
