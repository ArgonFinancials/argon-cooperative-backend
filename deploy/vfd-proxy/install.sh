#!/usr/bin/env bash
# INSTALLS THE VFD RELAY ON THE WALLET'S SERVER (README.md beside this file).
# Run as root, from a copy of this folder with the built binary beside it:
#
#   sudo bash install.sh --front caddy --domain vfd-relay.example.com   # install / update
#   sudo bash install.sh --set VFD_ACCESS_TOKEN                          # a secret, typed unseen
#
# --front says what already serves this server's ports 80 and 443, and so
# who holds the relay's door and certificate. It is required: a wallet server
# found running Caddy when this script assumed nginx (2026-11-30) is why.
#   caddy  the server's Caddy. This writes /etc/caddy/argon-vfd-proxy.caddy and
#          NEVER edits the wallet's Caddyfile: its owner adds one import line
#          by hand. Until that line is there the script stops and says so.
#          Then Caddy checks the whole config before reloading, and a config
#          it refuses leaves the running one untouched.
#   nginx  nginx and certbot, with a site of its own.
#
# It touches only what is the relay's: its user, /opt/argon-vfd-proxy,
# /etc/argon-vfd-proxy, its unit, its logrotate file, and its own site file
# (and, for nginx, its certificate). It reads nothing of the wallet's apps and
# changes none of them.
#
# Every step is read back after it is applied: a unit "started" is checked
# active, a site "reloaded" is checked answering, a refusal is checked refused.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
DOMAIN='' COOP_ADDR=54.85.168.60 PORT=8443 SET='' FRONT=''
die() { echo "install.sh: $*" >&2; exit 1; }
ok() { echo "  ok  $*"; }
# What is wrong with a value for NAME, printed; nothing printed and status 1
# when it is right. Never prints the value itself.
value_wrong() {  # NAME VALUE
  local k ks
  case $1 in
    VFD_BASE_URL)
      [[ $2 =~ ^https://[^[:space:]/]+(/[^[:space:]]*)?$ ]] || { echo "VFD_BASE_URL must be https://… with no spaces"; return 0; }
      [[ $2 != */ ]] || { echo "VFD_BASE_URL must not end in /"; return 0; } ;;
    VFD_ACCESS_TOKEN)
      [[ $2 =~ ^[^[:space:]\"\']+$ ]] || { echo "VFD_ACCESS_TOKEN must be the token alone: no spaces, no quotes, no 'Bearer '"; return 0; } ;;
    PROXY_KEYS)
      IFS=, read -ra ks <<<"$2"
      ((${#ks[@]} >= 1 && ${#ks[@]} <= 2)) || { echo "PROXY_KEYS is one key, or two comma-separated while rotating"; return 0; }
      for k in "${ks[@]}"; do
        [[ $k =~ ^[0-9a-f]{64,}$ && $((${#k} % 2)) == 0 ]] || { echo "PROXY_KEYS: each key is 64 or more lowercase hex characters (openssl rand -hex 32); one given is ${#k} characters$([[ $k =~ ^[0-9a-f]*$ ]] || echo ", not all hex")"; return 0; }
      done ;;
  esac
  return 1
}
# The relay answering on its own port as itself: an unsigned call refused by
# it, marked as its own, before VFD is asked.
relay_answers() {
  curl -s -o /dev/null -D - http://127.0.0.1:8095/account/enquiry | tr -d '\r' | grep -qi '^x-argon-proxy: bad_signature'
}
[[ ${1-} == --check-value ]] && { value_wrong "$2" "$3"; exit $?; }  # tests only: never writes, never needs root
while (($#)); do case $1 in
  --front) FRONT=$2; shift 2 ;;
  --domain) DOMAIN=$2; shift 2 ;;
  --coop-addr) COOP_ADDR=$2; shift 2 ;;
  --port) PORT=$2; shift 2 ;;
  --set) SET=$2; shift 2 ;;
  *) echo "unknown argument: $1" >&2; exit 2 ;;
esac; done
[[ $(id -u) == 0 ]] || die "run as root (sudo)"

ENVF=/etc/argon-vfd-proxy/proxy.env
install -d -m 0700 -o root -g root /etc/argon-vfd-proxy
if [[ ! -f $ENVF ]]; then
  install -m 0600 -o root -g root "$HERE/proxy.env.example" "$ENVF"
  ok "$ENVF created from the example; its secrets are empty"
fi

# ---- a secret, typed unseen: not echoed, not in history, not in ps ---------
if [[ -n $SET ]]; then
  [[ $SET =~ ^(VFD_ACCESS_TOKEN|PROXY_KEYS|VFD_BASE_URL)$ ]] || die "--set takes VFD_ACCESS_TOKEN, PROXY_KEYS or VFD_BASE_URL"
  IFS= read -rs -p "$SET (not shown): " value; echo
  [[ -n $value && $value != *$'\n'* ]] || die "empty; nothing changed"
  # The shape of each value, before it is written: a mangled paste is refused
  # here, not found later as a relay that refuses every call (2026-12-01: a
  # 20-character key was written once, on the cooperative's side).
  why=$(value_wrong "$SET" "$value") && { unset value; die "$why; nothing changed"; }
  tmp=$(mktemp /etc/argon-vfd-proxy/.proxy.env.XXXXXX)
  chmod 0600 "$tmp"
  grep -v "^$SET=" "$ENVF" > "$tmp" || true
  printf '%s=%s\n' "$SET" "$value" >> "$tmp"
  unset value
  mv "$tmp" "$ENVF"
  ok "$SET set in $ENVF (0600 root)"
  # The relay reads its file only when it starts. A new key written without a
  # restart left it checking the old one, refusing every call as
  # bad_signature with no sign it was stale (2026-12-01). So a running relay
  # is restarted here, and read back: active, and answering as itself.
  if systemctl is-active --quiet argon-vfd-proxy; then
    systemctl restart argon-vfd-proxy
    sleep 2
    systemctl is-active --quiet argon-vfd-proxy || die "argon-vfd-proxy did not stay up after the restart: journalctl -u argon-vfd-proxy -n 30"
    relay_answers || die "argon-vfd-proxy restarted but is not answering on 127.0.0.1:8095 as itself"
    ok "argon-vfd-proxy restarted: it now uses the new $SET"
  else
    ok "argon-vfd-proxy is not running: the new $SET takes effect when it is installed or started"
  fi
  exit 0
fi

[[ $FRONT == caddy || $FRONT == nginx ]] || die "--front caddy or --front nginx is required: whichever already serves this server's ports 80 and 443 (sudo ss -ltnp | grep -E ':(80|443)\\b')"
[[ $DOMAIN =~ ^[A-Za-z0-9.-]+$ ]] || die "--domain is required: the relay's own DNS name, pointing at this server"
[[ $COOP_ADDR =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ && $PORT =~ ^[0-9]+$ ]] || die "--coop-addr is one IPv4 address and --port a number"
# Present is enough: it is installed with mode 0755 below. scp does not keep
# the execute bit, and a check on -x sent the installer looking for a file
# that was plainly there (2026-12-01).
[[ -f $HERE/vfd-proxy ]] || die "no vfd-proxy file beside install.sh in $HERE (build it: GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o deploy/vfd-proxy/vfd-proxy ./cmd/vfd-proxy)"
if [[ $FRONT == nginx ]]; then
  command -v nginx >/dev/null || die "nginx is not installed"
  command -v certbot >/dev/null || die "certbot is not installed (apt-get install certbot)"
else
  command -v caddy >/dev/null || die "caddy is not installed"
  [[ -f /etc/caddy/Caddyfile ]] || die "no /etc/caddy/Caddyfile: this script supports a Caddy run as the packaged service"
  [[ -f $HERE/argon-vfd-proxy.caddy.in ]] || die "no argon-vfd-proxy.caddy.in beside install.sh"
fi
for v in VFD_BASE_URL VFD_ACCESS_TOKEN PROXY_KEYS; do
  grep -Eq "^$v=.+" "$ENVF" || die "$v is empty in $ENVF: set it first with: bash install.sh --set $v"
done

# ---- the user and the binary ------------------------------------------------
id argon-vfd-proxy >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin argon-vfd-proxy
install -d -m 0755 -o root -g root /opt/argon-vfd-proxy
install -m 0755 -o root -g root "$HERE/vfd-proxy" /opt/argon-vfd-proxy/vfd-proxy
install -m 0644 -o root -g root "$HERE/argon-vfd-proxy.service" /etc/systemd/system/argon-vfd-proxy.service
install -m 0644 -o root -g root "$HERE/argon-vfd-proxy.logrotate" /etc/logrotate.d/argon-vfd-proxy
systemctl daemon-reload
systemctl enable argon-vfd-proxy >/dev/null 2>&1
systemctl restart argon-vfd-proxy
sleep 2
systemctl is-active --quiet argon-vfd-proxy || die "argon-vfd-proxy did not stay up: journalctl -u argon-vfd-proxy -n 30"
# Up means answering, and answering as the relay: an unsigned call is refused
# by it, marked as its own, before VFD is asked.
relay_answers || die "the relay is not answering on 127.0.0.1:8095 as itself"
ok "argon-vfd-proxy active, refusing an unsigned call as its own"

# Applied means confirmed: this server is not the cooperative, so the door
# must refuse it, on a certificate that verifies for the name. Caddy gets its
# certificate in the background after a reload, so it is given time.
door_refuses_here() {  # tries
  local code='' i
  for ((i = 0; i < $1; i++)); do
    code=$(curl -s -o /dev/null -w '%{http_code}' --resolve "$DOMAIN:$PORT:127.0.0.1" "https://$DOMAIN:$PORT/account/enquiry" || true)
    [[ $code == 403 ]] && return 0
    sleep 3
  done
  die "https://$DOMAIN:$PORT from this server answered ${code:-nothing}; want 403 (only $COOP_ADDR is let in, and the certificate must verify)"
}

# ---- caddy ----------------------------------------------------------------------
if [[ $FRONT == caddy ]]; then
  SNIP=/etc/caddy/argon-vfd-proxy.caddy
  IMPORT="import $SNIP"
  sed -e "s/@RELAY_DOMAIN@/$DOMAIN/g" -e "s/@RELAY_PORT@/$PORT/g" -e "s/@COOP_ADDR@/$COOP_ADDR/g" \
    "$HERE/argon-vfd-proxy.caddy.in" > "$SNIP.new"
  chmod 0644 "$SNIP.new"
  mv "$SNIP.new" "$SNIP"
  ok "$SNIP written (the relay's own file)"
  # The wallet's Caddyfile is its owner's. Never edited here: say what to add.
  if ! grep -qxF "$IMPORT" /etc/caddy/Caddyfile; then
    echo
    echo "NEXT, BY HAND: the wallet's Caddyfile does not import the relay's site yet."
    echo "Add this one line at the END of /etc/caddy/Caddyfile, on its own line:"
    echo
    echo "    $IMPORT"
    echo
    echo "Then run this script again with the same arguments. Caddy has not been touched."
    exit 0
  fi
  caddy adapt --config /etc/caddy/Caddyfile --adapter caddyfile --validate >/dev/null \
    || die "Caddy refuses the config with the relay's site in it (above). Caddy was NOT reloaded; the wallet runs on as it was. Remove the import line to go back."
  ok "Caddy accepts the whole config"
  # Through Caddy's admin port, as the unit's ExecReload does, but not through
  # systemd: on the wallet server (2026-12-01) `systemctl reload caddy` failed
  # with 226/NAMESPACE, because the running Caddy's private /tmp had been
  # removed, and every reload by anyone fails the same way until Caddy is
  # restarted. The running Caddy loads the new config or refuses it and keeps
  # the old one; nothing restarts, no connection drops.
  caddy reload --config /etc/caddy/Caddyfile --adapter caddyfile \
    || die "Caddy refused the reload (above) and keeps the config it had; the wallet runs on as it was. Remove the import line to go back."
  systemctl is-active --quiet caddy || die "caddy is not active after the reload: journalctl -u caddy -n 30"
  ok "Caddy reloaded through its admin port, and active"
  if ! systemctl reload caddy 2>/dev/null; then
    echo "  NOTE  systemctl reload caddy fails on this server (journalctl -u caddy -n 5: 226/NAMESPACE means Caddy's private /tmp is gone)."
    echo "        Not the relay's doing, and not needed here. Restart Caddy once, at a quiet time, so reloads work for everyone again."
  fi
  door_refuses_here 40
  ok "Caddy serves $DOMAIN:$PORT with a valid certificate and refuses every address but $COOP_ADDR"
  echo
  echo "Installed. Still to do outside this server: the security group opens TCP $PORT to $COOP_ADDR/32 only."
  echo "Then, from the cooperative's server: deploy/README.md, \"The VFD relay\", step 4 (the first signed call)."
  exit 0
fi

# ---- nginx and the certificate ------------------------------------------------
render() { sed -e "s/@RELAY_DOMAIN@/$DOMAIN/g" -e "s/@RELAY_PORT@/$PORT/g" -e "s/@COOP_ADDR@/$COOP_ADDR/g" "$HERE/argon-vfd-proxy.conf.in"; }
SITE=/etc/nginx/sites-available/argon-vfd-proxy
install -d -m 0755 /var/www/argon-vfd-proxy-acme
if [[ ! -f /etc/letsencrypt/live/$DOMAIN/fullchain.pem ]]; then
  # First, port 80 alone, for Let's Encrypt's check.
  render | awk '/^server \{/{n++} n<=1' > "$SITE"
  ln -sf "$SITE" /etc/nginx/sites-enabled/argon-vfd-proxy
  nginx -t -q && systemctl reload nginx
  certbot certonly --webroot -w /var/www/argon-vfd-proxy-acme -d "$DOMAIN" --cert-name "$DOMAIN" \
    --non-interactive --agree-tos --register-unsafely-without-email --keep-until-expiring
fi
[[ -f /etc/letsencrypt/live/$DOMAIN/fullchain.pem ]] || die "no certificate for $DOMAIN"
render > "$SITE"
ln -sf "$SITE" /etc/nginx/sites-enabled/argon-vfd-proxy
nginx -t -q || die "nginx -t failed; the site is written but nginx was not reloaded"
systemctl reload nginx
door_refuses_here 3
ok "nginx serves $DOMAIN:$PORT with a valid certificate and refuses every address but $COOP_ADDR"
echo
echo "Installed. Still to do outside this server: the security group opens TCP $PORT to $COOP_ADDR/32 only."
echo "Then, from the cooperative's server: deploy/README.md, \"The VFD relay\", step 4 (the first signed call)."
