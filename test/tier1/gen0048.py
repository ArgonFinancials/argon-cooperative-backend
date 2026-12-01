# Run from the repo root:  python3 test/tier1/gen0048.py .
# Generates test/tier1/0048_interface.sql (M0) and test/tier1/mutants_0048/*.sql
# from migrations/0048_payout_waits_for_society_account.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0048_payout_waits_for_society_account.up.sql"), encoding="utf-8").read()
down = open(os.path.join(REPO, "migrations/0048_payout_waits_for_society_account.down.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

GATE = "  IF NOT society_on_vfd(h.society_id) THEN\n    PERFORM auth_refuse('vfd_transfer_society_account'"
WHY = "         CASE WHEN NOT EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL)\n              THEN format("
NOW = "          OR NOT EXISTS (SELECT 1 FROM vfd_accounts va WHERE va.society_id = h.society_id AND va.member_id IS NULL))\n"
R = {
 "no_gate": [(GATE, GATE.replace("IF NOT society_on_vfd(h.society_id) THEN", "IF false THEN"))],
 # Any VFD account in the society, a member's included, taken as the society's.
 "member_account_counts": [(GATE, GATE.replace("IF NOT society_on_vfd(h.society_id) THEN",
                            "IF NOT EXISTS (SELECT 1 FROM vfd_accounts WHERE society_id = h.society_id) THEN"))],
 # Told only after ten minutes, as 0039 did.
 "view_late": [(NOW, "          OR false)\n")],
 # Told, but not why.
 "view_mute": [(WHY, WHY.replace("CASE WHEN NOT EXISTS", "CASE WHEN false AND NOT EXISTS"))],
 # Over-strict, for the control: no transfer ever; every hold an exception at once.
 "c_gate_always": [(GATE, GATE.replace("IF NOT society_on_vfd(h.society_id) THEN", "IF true THEN"))],
 "c_view_always": [(NOW, "          OR true)\n")],
}
# M0: 0048's rules off, which is 0040's and 0039's behaviour.
M0_OFF = ["no_gate", "view_late", "view_mute"]

def apply(t, names):
    for n in names:
        for old, new in R[n]:
            t = rep(t, old, new, n)
    return t

m0 = apply(body(src), M0_OFF)
hdr0 = ("-- 0048's INTERFACE: \"M0\" for suite 0048, GENERATED (gen0048.py) from the migration\n"
        "-- with every rule off: a transfer for any society (0040's rule), and a waiting\n"
        "-- hold told after ten minutes, without why (0039's). Applied on top of the real 0001-0047.\n")
open(os.path.join(REPO, "test/tier1/0048_interface.sql"), "w", encoding="utf-8", newline="\n").write(hdr0 + m0)

d = os.path.join(REPO, "test/tier1/mutants_0048")
os.makedirs(d, exist_ok=True)
for f in os.listdir(d):
    os.remove(os.path.join(d, f))
prefix = "-- the interface's objects removed first (the down migration's body).\n" + body(down)
for n in R:
    fname = n if n.startswith("c_") else f"m_{n}"
    open(os.path.join(d, f"{fname}.sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- DELIBERATELY WRONG ({fname}). GENERATED (gen0048.py): a full copy of 0048 with\n-- one rule broken, applied over 0048_interface.sql, whose objects are removed first.\n"
        + prefix + "\n" + apply(body(src), [n]))
print("interface and", len(R), "mutants")
