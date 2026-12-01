#!/usr/bin/env bash
# The operator creates and ends Argon's staff accounts (0049; LEDGER_CONTRACT.md
# §12, stage 5). Accounts are never made in the app: a super admin who could
# make one could make a second super admin on an inbox of their own, and
# satisfy "two super admins" alone. Tests: test/ops/staff_test.sh.
#
#   44-staff.sh create --name "Full name" --email ADDRESS [--super-admin] \
#       --operator "Your Name" --reason "why" --db NAME [--confirm]
#   44-staff.sh end --email ADDRESS --operator "Your Name" --reason "why" --db NAME [--confirm]
#   44-staff.sh list --db NAME
#
# --db is required, never defaulted (finding 69). Without --confirm it shows
# what it would do and does nothing (exit 3). The server login is recorded by
# the script; a caller cannot supply one. The database's refusal is printed as
# written: ending a super admin that would leave fewer than two is refused
# there, saying to create another first.
#
# ARGON NEEDS AT LEAST TWO SUPER ADMINS (2026-11-30). `list` says how many
# there are, and says it loudly when there are fewer.
source "$(dirname "$0")/lib.sh"
set +E

usage() { sed -n '7,10p' "$0" | sed 's/^# \{0,1\}//' >&2; }

cmd=${1-}; shift || true
[[ $cmd == create || $cmd == end || $cmd == list ]] || { usage; die "say create, end or list"; }
declare -A v=()
case $cmd in
  create) flags="name email operator reason" ;;
  end)    flags="email operator reason" ;;
  list)   flags="" ;;
esac
confirm=0 db= super=false
while (($#)); do
  case $1 in
    --confirm)     confirm=1; shift ;;
    --super-admin) [[ $cmd == create ]] || die "--super-admin is for create"; super=true; shift ;;
    --db)          db=${2-}; shift 2 ;;
    --login)       die "--login is refused: the script records the server login itself (user@host, and who ran sudo). A login the caller supplies is not a record of anything." ;;
    -h|--help)     usage; exit 1 ;;
    --*)           f=${1#--}; [[ " $flags " == *" $f "* ]] || { usage; die "unknown argument '$1'"; }
                   v[$f]=${2-}; shift 2 ;;
    *)             usage; die "unknown argument '$1'" ;;
  esac
done
blank() { [[ -z ${1//[[:space:]]/} ]]; }
for f in $flags; do blank "${v[$f]-}" && die "--$f is required"; done
[[ -n $db ]] || die "--db is required: name the database (on the server, the one in ARGON_DB). The script never chooses one itself (finding 69)."

q() { pg_as argon_migrator "$db" -q -At -v ON_ERROR_STOP=1 "$@"; }

supers() { q -c "SELECT count(*) FROM staff_accounts WHERE super_admin AND ended_at IS NULL" </dev/null; }

if [[ $cmd == list ]]; then
  q -F $'\t' -c "SELECT CASE WHEN super_admin THEN 'super admin' ELSE 'staff' END, email,
      (SELECT full_name FROM users WHERE id = user_id), to_char(created_at, 'YYYY-MM-DD'),
      coalesce('ended ' || to_char(ended_at, 'YYYY-MM-DD'), 'current')
    FROM staff_accounts ORDER BY ended_at NULLS FIRST, super_admin DESC, email" </dev/null || die "cannot read the database '$db'"
  n=$(supers) || die "cannot read the database '$db'"
  if ((n < 2)); then
    echo "  !! Argon has $n current super admin(s): it needs at least two (2026-11-30). Create another: 44-staff.sh create --super-admin ..." >&2
  else
    ok "$n current super admins (at least two are needed)"
  fi
  exit 0
fi

login="$(id -un)@$(hostname) [login, verified by id -un]"
[[ -n ${SUDO_USER:-} ]] && login+="; sudo by $SUDO_USER [claimed: SUDO_USER from the environment, not verified]"
email=$(tr '[:upper:]' '[:lower:]' <<<"${v[email]}" | tr -d '[:space:]')

if [[ $cmd == create ]]; then
  cat >&2 <<EOF

A staff account
  name             ${v[name]}
  email            $email   (the one-time code that sets their PIN goes here)
  super admin      $super   $( [[ $super == true ]] && echo "(sees every society; assigns societies to staff, never to themselves)")
  by               ${v[operator]}  [$login]
  why              ${v[reason]}
EOF
  ((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
  id=$(q -v n="${v[name]}" -v e="$email" -v s="$super" -v op="${v[operator]}" -v login="$login" -v why="${v[reason]}" -f - <<'SQL'
SELECT operator_create_staff(:'n', :'e', :'s'::boolean, :'op', :'login', :'why');
SQL
  ) || die "the database refused the account (its reason is above): nothing was made"
  ok "created staff account $id for $email$( [[ $super == true ]] && echo ", super admin")"
  n=$(supers) && ((n < 2)) && echo "  !! Argon has $n current super admin(s): it needs at least two. Create another." >&2
  exit 0
fi

# end
user=$(q -v e="$email" -f - <<'SQL'
SELECT user_id FROM staff_accounts WHERE email = :'e' AND ended_at IS NULL;
SQL
) || die "cannot read the database '$db'"
[[ -n $user ]] || die "no current staff account for $email: nothing done"
cat >&2 <<EOF

Ending a staff account (they can no longer sign in or read anything; their
record, assignments and reads are kept)
  email            $email
  by               ${v[operator]}  [$login]
  why              ${v[reason]}
EOF
((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
q -v u="$user" -v op="${v[operator]}" -v login="$login" -v why="${v[reason]}" -f - <<'SQL' >/dev/null || die "the database refused (its reason is above): the account is unchanged"
SELECT operator_end_staff(:'u', :'op', :'login', :'why');
SQL
ok "ended the staff account of $email"
