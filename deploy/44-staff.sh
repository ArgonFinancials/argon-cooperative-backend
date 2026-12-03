#!/usr/bin/env bash
# The operator creates and ends Argon's staff accounts (0049; LEDGER_CONTRACT.md
# §12, stage 5). Accounts are never made in the app: a super admin who could
# make one could make a second super admin on an inbox of their own, and
# satisfy "two super admins" alone. Tests: test/ops/staff_test.sh.
#
#   44-staff.sh create --name "Full name" --email ADDRESS [--super-admin] \
#       --operator "Your Name" --reason "why" --db NAME [--confirm]
#   44-staff.sh end --email ADDRESS --operator "Your Name" --reason "why" --db NAME [--confirm]
#   44-staff.sh code --email ADDRESS [--reset] --operator "Your Name" --reason "why" --db NAME [--confirm]
#   44-staff.sh list --db NAME
#
# code (0050): the one-time code that sets their PIN, EMAILED to the account's
# own address by the API image, never shown here. Good for 72 hours, once; a
# new one voids the last. --reset first clears a forgotten PIN (the PIN, their
# sessions and devices), recorded. A code never replaces a PIN that exists.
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

usage() { sed -n '7,11p' "$0" | sed 's/^# \{0,1\}//' >&2; }

cmd=${1-}; shift || true
[[ $cmd == create || $cmd == end || $cmd == code || $cmd == list ]] || { usage; die "say create, end, code or list"; }
declare -A v=()
case $cmd in
  create) flags="name email operator reason" ;;
  end)    flags="email operator reason" ;;
  code)   flags="email operator reason" ;;
  list)   flags="" ;;
esac
confirm=0 db= super=false reset=0
while (($#)); do
  case $1 in
    --confirm)     confirm=1; shift ;;
    --super-admin) [[ $cmd == create ]] || die "--super-admin is for create"; super=true; shift ;;
    --reset)       [[ $cmd == code ]] || die "--reset is for code"; reset=1; shift ;;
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
# The database's own shape (staff_email_shape), checked before anything is
# shown: a preview must not accept what --confirm would refuse (2026-12-02).
[[ $email =~ ^[^@,\;\<\>]+@[^@,\;\<\>]+\.[^@,\;\<\>.]+$ ]] ||
  die "'${v[email]}' is not one email address (name@domain.tld): nothing done"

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

if [[ $cmd == code ]]; then
  user=$(q -v e="$email" -f - <<'SQL'
SELECT user_id FROM staff_accounts WHERE email = :'e' AND ended_at IS NULL;
SQL
  ) || die "cannot read the database '$db'"
  [[ -n $user ]] || die "no current staff account for $email: nothing done"
  has_pin=$(q -v u="$user" -f - <<'SQL'
SELECT count(*) FROM auth_credentials WHERE user_id = :'u';
SQL
  ) || die "cannot read the database '$db'"
  if [[ $has_pin != 0 ]] && ((!reset)); then
    die "$email already has a PIN. A code never replaces one: if they forgot it, run again with --reset (it clears the PIN, their sessions and devices, recorded)"
  fi
  cat >&2 <<SHOWN

A one-time code for a staff account, EMAILED to its own address (never shown)
  email            $email
  clears PIN       $( ((reset)) && echo "yes: the PIN, every session and device, first" || echo "no (they have none)")
  by               ${v[operator]}  [$login]
  why              ${v[reason]}
SHOWN
  ((confirm)) || { info "nothing done: run again with --confirm"; exit 3; }
  # Drawn by the API image; the key in its environment, never an argument.
  draw() {
    if [[ -n ${STAFF_CODEGEN:-} ]]; then AUTH_CODE_KEY="${ARGON_CODE_KEY:-}" "$STAFF_CODEGEN"
    else AUTH_CODE_KEY="${ARGON_CODE_KEY:-}" docker run --rm -e AUTH_CODE_KEY "$(api_image || echo no-running-api-container)" enrolment-code; fi
  }
  # Sent by the API image; the code on stdin, never an argument.
  mail() {
    if [[ -n ${STAFF_MAILER:-} ]]; then STAFF_EMAIL_TO="$email" "$STAFF_MAILER"
    # Names only (-e NAME): the values, the mail password among them, never on a command line.
    else STAFF_EMAIL_TO="$email" docker run -i --rm -e STAFF_EMAIL_TO -e ARGON_EMAIL -e EMAIL_FROM -e AWS_REGION \
           -e MAIL_HOST -e MAIL_PORT -e MAIL_USERNAME -e MAIL_PASSWORD \
           "$(api_image || echo no-running-api-container)" staff-code-email; fi
  }
  read -r code digest < <(draw) || true
  [[ $code =~ ^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){3}$ && $digest =~ ^[0-9a-f]{64}$ ]] ||
    die "the API image did not draw a code (is argon-api built, and ARGON_CODE_KEY set?): nothing was done"
  if ((reset)); then
    q -v u="$user" -v op="${v[operator]}" -v login="$login" -v why="${v[reason]}" -f - >/dev/null <<'SQL' || die "the database refused to clear the PIN (its reason is above): nothing was done"
SELECT operator_reset_staff_pin(:'u', :'op', :'login', :'why');
SQL
    ok "cleared $email's PIN, sessions and devices"
  fi
  cid=$(q -v u="$user" -v d="$digest" -v op="${v[operator]}" -v login="$login" -v why="${v[reason]}" -f - <<'SQL'
SELECT operator_issue_staff_enrolment(:'u', :'d', :'op', :'login', :'why');
SQL
  ) || die "the database refused the code (its reason is above): nothing was sent"
  unset digest
  rc=0; sent=$(printf '%s\n' "$code" | mail 2>"${TMPDIR:-/tmp}/staffmail.$$.err") || rc=$?
  unset code
  why_not=$(head -c 300 "${TMPDIR:-/tmp}/staffmail.$$.err" 2>/dev/null); rm -f "${TMPDIR:-/tmp}/staffmail.$$.err"
  if ((rc == 0)) && [[ -n $sent ]]; then
    q -v u="$user" -v c="$cid" -v to="$email" -v pid="$sent" -f - >/dev/null <<'SQL' || die "the code was SENT, but recording the send failed (above)"
INSERT INTO email_sends (staff_user, code_id, kind, sent_to, outcome, provider_id) VALUES (:'u', :'c', 'whole', :'to', 'sent', :'pid');
SQL
    ok "emailed $email their one-time code (good for 72 hours, once)"
    exit 0
  fi
  q -v u="$user" -v to="$email" -v why="${why_not:-the mailer gave no reason (exit $rc)}" -f - >/dev/null <<'SQL' || true
INSERT INTO email_sends (staff_user, kind, sent_to, outcome, detail) VALUES (:'u', 'whole', :'to', 'failed', :'why');
SQL
  die "the code was NOT emailed: ${why_not:-exit $rc}. It is live but nobody has it; run this again (a new code voids it)"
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
