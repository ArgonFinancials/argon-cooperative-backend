# Run from the repo root:  python3 test/tier1/gen0049.py .
# Generates test/tier1/0049_interface.sql (M0) and test/tier1/mutants_0049/*.sql
# from migrations/0049_staff.up.sql.
import os, sys
REPO = sys.argv[1]
src = open(os.path.join(REPO, "migrations/0049_staff.up.sql"), encoding="utf-8").read()
down = open(os.path.join(REPO, "migrations/0049_staff.down.sql"), encoding="utf-8").read()

def body(t):
    return t[t.index("BEGIN;"):]

def rep(t, old, new, name):
    if t.count(old) != 1:
        sys.exit(f"{name}: {t.count(old)} matches for {old[:80]!r}")
    return t.replace(old, new)

MEMBER_SIDE = "  IF NEW.user_id IS NOT NULL AND EXISTS (SELECT 1 FROM staff_accounts WHERE user_id = NEW.user_id) THEN"
STAFF_SIDE = "    IF EXISTS (SELECT 1 FROM members WHERE user_id = NEW.user_id) THEN"
TWO = "    IF remaining < 2 THEN"
BY_SUPER = "    IF NOT staff_super_admin(NEW.assigned_by) THEN"
SELF = "    IF NEW.staff_user = NEW.assigned_by THEN"
CURRENT = "    IF NOT staff_active(NEW.staff_user) THEN"
PROOF_OWN = "  IF NOT FOUND OR pr.method <> 'pin' OR pr.user_id <> p_actor OR pr.at < auth_now() - interval '5 minutes'"
PROOF_KIND = "     OR pr.consumed_at IS NOT NULL OR pr.act_kind IS DISTINCT FROM p_kind OR pr.mint_xid = pg_current_xact_id() THEN"
ONCE = "CREATE UNIQUE INDEX staff_assigned_once ON staff_assignments (staff_user, society_id) WHERE ended_at IS NULL;"
A_DELETE = "    PERFORM auth_refuse('staff_assignment_never_deleted', 'an assignment is ended, never deleted: who could read a society, and when, stays answerable');"
A_FIXED = "  IF OLD.ended_at IS NOT NULL OR NEW.ended_by IS NULL\n     OR (NEW.id, NEW.staff_user, NEW.society_id,"
END_SUPER = "  IF NOT staff_super_admin(NEW.ended_by) THEN"
CAN_READ = "  SELECT staff_super_admin(p_staff)\n      OR (staff_active(p_staff) AND EXISTS (SELECT 1 FROM staff_assignments\n            WHERE staff_user = p_staff AND society_id = p_society AND ended_at IS NULL))"
READ_GATE = "    IF NOT staff_can_read(NEW.staff_user, NEW.society_id) THEN"
READ_MEMBER = "    IF NEW.member_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM members WHERE id = NEW.member_id AND society_id = NEW.society_id) THEN"
KEPT = "  IF TG_OP = 'DELETE' AND current_setting('argon.staff_reads_prune', true) = 'on'\n     AND OLD.at < now() - interval '3 years' THEN"
PRUNE = "  DELETE FROM staff_reads WHERE at < now() - interval '3 years';"
VIEW_BY = "  SELECT a.society_id, a.id AS assignment_id, a.staff_user, u.full_name, a.assigned_at, a.assigned_by,"
DAILY = "         count(*) AS reads, count(DISTINCT r.member_id) AS members_read,"

R = {
 "member_side_open": [(MEMBER_SIDE, "  IF false THEN")],
 "staff_side_open": [(STAFF_SIDE, "    IF false THEN")],
 "one_super_admin_enough": [(TWO, "    IF remaining < 1 THEN")],
 "staff_assign": [(BY_SUPER, "    IF NOT staff_active(NEW.assigned_by) THEN")],
 "self_assign": [(SELF, "    IF false THEN")],
 "proof_anyones": [(PROOF_OWN, PROOF_OWN.replace(" OR pr.user_id <> p_actor", ""))],
 "proof_any_kind": [(PROOF_KIND, PROOF_KIND.replace(" OR pr.act_kind IS DISTINCT FROM p_kind", ""))],
 "proof_reused": [(PROOF_KIND, PROOF_KIND.replace("     OR pr.consumed_at IS NOT NULL OR", "     OR"))],
 "ended_staff_assigned": [(CURRENT, "    IF false THEN")],
 "assigned_twice": [(ONCE, "CREATE INDEX staff_assigned_once ON staff_assignments (staff_user, society_id) WHERE ended_at IS NULL;")],
 "assignment_deleted": [(A_DELETE, "    RETURN OLD;")],
 "assignment_moved": [(A_FIXED, A_FIXED.replace("NEW.society_id,", "OLD.society_id,"))],
 "staff_end_own": [(END_SUPER, "  IF NOT staff_active(NEW.ended_by) THEN")],
 "ended_assignment_reads": [(CAN_READ, CAN_READ.replace(" AND ended_at IS NULL))", "))"))],
 "ended_staff_reads": [(CAN_READ, CAN_READ.replace("OR (staff_active(p_staff) AND EXISTS", "OR (true AND EXISTS"))],
 "read_unrecorded_gate": [(READ_GATE, "    IF false THEN")],
 "read_other_member": [(READ_MEMBER, "    IF false THEN")],
 "reads_deleted": [(KEPT, "  IF TG_OP = 'DELETE' THEN")],
 # (The prune's own WHERE is not broken alone: the trigger's age check stops it,
 # an equivalent mutant. The trigger's is the rule, broken here.)
 "prune_switch_any_age": [(KEPT, KEPT.replace("\n     AND OLD.at < now() - interval '3 years'", ""))],
 "assigned_by_unsaid": [(VIEW_BY, VIEW_BY.replace("a.assigned_at, a.assigned_by,", "a.assigned_at, a.staff_user AS assigned_by,"))],
 "daily_miscount": [(DAILY, "         count(DISTINCT r.member_id) AS reads, count(*) AS members_read,")],
 # Over-strict, for the control: nobody reads; nobody assigns.
 "c_nobody_reads": [(READ_GATE, "    IF true THEN")],
 "c_nobody_assigns": [(SELF, "    IF true THEN")],
}
# M0: every rule off (the read gate, the endings and the views included).
M0_OFF = ["member_side_open", "staff_side_open", "one_super_admin_enough", "staff_assign", "self_assign",
          "proof_anyones", "proof_any_kind", "ended_staff_assigned", "assigned_twice", "assignment_deleted",
          "assignment_moved", "staff_end_own", "read_unrecorded_gate", "read_other_member", "reads_deleted",
          "assigned_by_unsaid", "daily_miscount"]

def apply(t, names):
    for n in names:
        for old, new in R[n]:
            t = rep(t, old, new, n)
    return t

m0 = apply(body(src), M0_OFF)
# One super admin is still "enough" under M0: the guard is off.
m0 = rep(m0, "    IF remaining < 1 THEN", "    IF false THEN", "m0_two")
# Who reads, off too: any current staff account reads any society.
m0 = rep(m0, CAN_READ, "  SELECT staff_active(p_staff)", "m0_can_read")
hdr0 = ("-- 0049's INTERFACE: \"M0\" for suite 0049, GENERATED (gen0049.py) from the migration\n"
        "-- with every rule off. Applied on top of the real 0001-0048.\n")
open(os.path.join(REPO, "test/tier1/0049_interface.sql"), "w", encoding="utf-8", newline="\n").write(hdr0 + m0)

d = os.path.join(REPO, "test/tier1/mutants_0049")
os.makedirs(d, exist_ok=True)
for f in os.listdir(d):
    os.remove(os.path.join(d, f))
prefix = "-- the interface's objects removed first (the down migration's body).\n" + body(down)
for n in R:
    fname = n if n.startswith("c_") else f"m_{n}"
    open(os.path.join(d, f"{fname}.sql"), "w", encoding="utf-8", newline="\n").write(
        f"-- DELIBERATELY WRONG ({fname}). GENERATED (gen0049.py): a full copy of 0049 with\n-- one rule broken, applied over 0049_interface.sql, whose objects are removed first.\n"
        + prefix + "\n" + apply(body(src), [n]))
print("interface and", len(R), "mutants")
