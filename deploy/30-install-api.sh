#!/usr/bin/env bash
# THE SERVER. Prepares the API to run as a container, from the installed
# release (/opt/argon/src): builds the image, builds the restore drill's test
# binary, writes the container's environment. Does NOT start the API:
# starting it is its own deliberate step, after the drill.
#
#   cd /opt/argon/src && sudo ARGON_ENV=/etc/argon/deploy.env bash deploy/30-install-api.sh
#
# The container's environment (/etc/argon/argon.env): the handlers connect as
# argon_app, the auth service on its own connection as argon_auth, both to the
# postgres service on Argon's network.
source "$(dirname "$0")/lib.sh"
on_server || die "30-install-api.sh is for the server (ARGON_HOST=1)"
[[ $TARGET == docker ]] || die "on the server the API runs in a container: TARGET=docker"
[[ $EUID -eq 0 ]] || die "run with sudo"
[[ $REPO_DIR == /opt/argon/src ]] || die "run from the installed release (/opt/argon/src), not from $REPO_DIR: see 05-install-release.sh"
require_env ARGON_APP_PASSWORD ARGON_AUTH_PASSWORD ARGON_CODE_KEY ARGON_CSRF_KEY ARGON_DB API_PORT
[[ $ARGON_CODE_KEY =~ ^[0-9a-f]{64,}$ ]] || die "ARGON_CODE_KEY must be at least 32 bytes of lowercase hex (openssl rand -hex 32)"
[[ $ARGON_CSRF_KEY =~ ^[0-9a-f]{64,}$ ]] || die "ARGON_CSRF_KEY must be at least 32 bytes of lowercase hex: add it on the instance with the line in deploy/README.md, 'A new key on an existing instance' (it writes a key only when none is there)"
# The sign-in code sender: said, never inherited (deploy/AUTH_SMS.md). termii
# waits on that file's go-live list; until then, refusing.
case ${ARGON_SMS:-} in
  refusing) sms_env="ARGON_SMS=refusing" ;;
  termii)
    require_env TERMII_URL TERMII_API_KEY TERMII_SENDER_ID
    [[ $TERMII_URL == https://* ]] || die "TERMII_URL must be https: the key travels in the request body"
    sms_env="ARGON_SMS=termii
TERMII_URL=${TERMII_URL}
TERMII_API_KEY=${TERMII_API_KEY}
TERMII_SENDER_ID=${TERMII_SENDER_ID}" ;;
  *) die "ARGON_SMS must be termii or refusing: add it on the instance with the line in deploy/README.md, 'A new key on an existing instance'" ;;
esac
# Once the API has a public name, the app's one https origin under the same
# domain, and nothing else (going live, 2026-10-30; nginx/check-origin.sh).
if [[ -n ${ARGON_API_DOMAIN:-} ]]; then
  bash "$DEPLOY_DIR/nginx/check-origin.sh" "${ARGON_ALLOWED_ORIGINS:-}" "$ARGON_API_DOMAIN" ||
    die "fix ARGON_ALLOWED_ORIGINS in $ARGON_ENV"
fi
command -v go >/dev/null || die "go not found: run 15-install-tools.sh"

export ARGON_RELEASE=$(cat "$REPO_DIR/RELEASE")
info "building the restore drill's test binary"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
(cd "$REPO_DIR" && GOPATH=/root/go GOCACHE=/root/.cache/go-build CGO_ENABLED=0 GOMAXPROCS=1 \
  go test -c -tags tier1 -o "$tmp/tier1.test" ./test/tier1/) || die "cannot build the tier1 test binary"
install -m 0755 "$tmp/tier1.test" /opt/argon/bin/tier1.test

info "building the API image argon-api:$ARGON_RELEASE"
dc build api || die "image build failed"

umask 077
# VFD's notifications: said, never inherited (deploy/README.md, the wallet).
case ${ARGON_VFD_WEBHOOK:-} in
  off|unsigned) hook_env="ARGON_VFD_WEBHOOK=${ARGON_VFD_WEBHOOK}" ;;
  hmac)
    require_env VFD_WEBHOOK_SECRET
    ((${#VFD_WEBHOOK_SECRET} >= 32)) || die "VFD_WEBHOOK_SECRET must be at least 32 characters"
    hook_env="ARGON_VFD_WEBHOOK=hmac
VFD_WEBHOOK_SECRET=${VFD_WEBHOOK_SECRET}" ;;
  *) die "ARGON_VFD_WEBHOOK must be hmac, unsigned or off: add ARGON_VFD_WEBHOOK=off to $ARGON_ENV (deploy/README.md, the wallet)" ;;
esac
# Officers' enrolment codes by email (0034): said, never inherited. off until
# SES is set up (the slip still works; issuing by email answers 503).
case ${ARGON_EMAIL:-} in
  off) email_env="ARGON_EMAIL=off" ;;
  ses)
    require_env EMAIL_FROM AWS_REGION
    email_env="ARGON_EMAIL=ses
EMAIL_FROM=${EMAIL_FROM}
AWS_REGION=${AWS_REGION}" ;;
  smtp) # the mail account the wallet's kind of sender uses (2026-12-03)
    require_env EMAIL_FROM MAIL_HOST MAIL_PORT MAIL_USERNAME MAIL_PASSWORD
    [[ $MAIL_PORT =~ ^[0-9]+$ && $MAIL_PORT != 465 ]] || die "MAIL_PORT must be a port number, and not 465 (TLS-first): use 587"
    email_env="ARGON_EMAIL=smtp
EMAIL_FROM=${EMAIL_FROM}
MAIL_HOST=${MAIL_HOST}
MAIL_PORT=${MAIL_PORT}
MAIL_USERNAME=${MAIL_USERNAME}
MAIL_PASSWORD=${MAIL_PASSWORD}" ;;
  *) die "ARGON_EMAIL must be smtp, ses or off: add ARGON_EMAIL=off to $ARGON_ENV until a sender is set up (deploy/README.md, a new key on an existing instance)" ;;
esac
# A member opening their own VFD account from the app (0055): a key pair from
# "argon-api seal-keygen". The API holds the public half (it seals the BVN);
# the wallet worker the private half (it alone opens it). Both or neither:
# with neither, asking from the app answers "not yet".
seal_api="" seal_wallet=""
if [[ -n ${ARGON_SEAL_PUBLIC_KEY:-} || -n ${ARGON_SEAL_PRIVATE_KEY:-} ]]; then
  require_env ARGON_SEAL_PUBLIC_KEY ARGON_SEAL_PRIVATE_KEY
  [[ $ARGON_SEAL_PUBLIC_KEY =~ ^[A-Za-z0-9+/]{43}=$ && $ARGON_SEAL_PRIVATE_KEY =~ ^[A-Za-z0-9+/]{43}=$ ]]     || die "ARGON_SEAL_PUBLIC_KEY and ARGON_SEAL_PRIVATE_KEY must be the two lines argon-api seal-keygen printed"
  [[ $ARGON_SEAL_PUBLIC_KEY != "$ARGON_SEAL_PRIVATE_KEY" ]] || die "the seal keys are the same: use the two lines argon-api seal-keygen printed"
  seal_api="ARGON_SEAL_PUBLIC_KEY=${ARGON_SEAL_PUBLIC_KEY}"
  seal_wallet="ARGON_SEAL_PRIVATE_KEY=${ARGON_SEAL_PRIVATE_KEY}"
fi
cat > /etc/argon/argon.env <<EOF
DATABASE_URL=postgres://argon_app:${ARGON_APP_PASSWORD}@postgres:5432/${ARGON_DB}?sslmode=disable
AUTH_DATABASE_URL=postgres://argon_auth:${ARGON_AUTH_PASSWORD}@postgres:5432/${ARGON_DB}?sslmode=disable
AUTH_CODE_KEY=${ARGON_CODE_KEY}
ARGON_CSRF_KEY=${ARGON_CSRF_KEY}
PORT=8080
ENV=production
ARGON_ALLOWED_ORIGINS=${ARGON_ALLOWED_ORIGINS:-}
${sms_env}
${hook_env}
${email_env}
${seal_api}
EOF
# The wallet worker (stage 3): its own file, its own role (argon_wallet, the
# only one that writes what VFD said). It also tells members of their money
# by SMS (0058), on the API's own SMS settings (sms_env, above). ARGON_VFD is said, never inherited:
# off until VFD's credentials are in deploy.env, and the worker then refuses
# to start, saying so.
require_env ARGON_WALLET_PASSWORD
case ${ARGON_VFD:-} in
  off) vfd_env="ARGON_VFD=off" ;;
  vfd)
    # Through the relay on the wallet's server (deploy/vfd-proxy, 2026-11-28):
    # VFD_BASE_URL is the relay's address and VFD_PROXY_KEY signs every call;
    # THIS SERVER HOLDS NO VFD TOKEN. Direct (VFD_ACCESS_TOKEN) stays possible
    # for an address VFD whitelists. Exactly one of the two, never both.
    require_env VFD_BASE_URL
    [[ $VFD_BASE_URL == https://* ]] || die "VFD_BASE_URL must be https"
    if [[ -n ${VFD_PROXY_KEY:-} && -n ${VFD_ACCESS_TOKEN:-} ]]; then
      die "VFD_PROXY_KEY and VFD_ACCESS_TOKEN are both in $ARGON_ENV: through the relay this server holds no token; remove VFD_ACCESS_TOKEN"
    elif [[ -n ${VFD_PROXY_KEY:-} ]]; then
      [[ $VFD_PROXY_KEY =~ ^[0-9a-fA-F]{64,}$ ]] || die "VFD_PROXY_KEY must be at least 32 bytes as hex (openssl rand -hex 32)"
      vfd_env="ARGON_VFD=vfd
VFD_BASE_URL=${VFD_BASE_URL}
VFD_PROXY_KEY=${VFD_PROXY_KEY}"
    else
      require_env VFD_ACCESS_TOKEN
      vfd_env="ARGON_VFD=vfd
VFD_BASE_URL=${VFD_BASE_URL}
VFD_ACCESS_TOKEN=${VFD_ACCESS_TOKEN}"
    fi ;;
  *) die "ARGON_VFD must be vfd or off: add ARGON_VFD=off to $ARGON_ENV until VFD's credentials are there (deploy/README.md, the wallet)" ;;
esac
cat > /etc/argon/wallet.env <<EOF
WALLET_DATABASE_URL=postgres://argon_wallet:${ARGON_WALLET_PASSWORD}@postgres:5432/${ARGON_DB}?sslmode=disable
${vfd_env}
${seal_wallet}
${sms_env}
EOF
chmod 0600 /etc/argon/argon.env /etc/argon/wallet.env "$ARGON_ENV"
ok "image argon-api:$ARGON_RELEASE and /opt/argon/bin/tier1.test ready; the API is NOT started"
info "start it deliberately:  cd /opt/argon/src && sudo docker compose --env-file $ARGON_ENV -f $COMPOSE_FILE --profile api up -d api"
