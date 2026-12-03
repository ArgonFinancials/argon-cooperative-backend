# Suite smtp — the SMTP email sender (2026-12-03): codes by email through the
# same kind of SMTP mail account the wallet sends with, instead of SES. Tested
# against a fake SMTP server inside the test (its own self-signed
# certificate): no network, no real account. Sourced by mutate.sh. The breaks
# are in the reference sender (emailfake_smtp_test.go), selected by
# ARGON_TEST_EMAIL_FAKE. Run with --svc.
SUITE_INCLUDE='^TestSmtp'
SUITE_EXCLUDE='^$'
SUITE_SKIP=''
SUITE_RUN='^TestSmtp'
SVC_RUN='^TestSmtp'
SVC_ENV='ARGON_TEST_EMAIL_FAKE'
SUITE_BASE='migrations/0001_init.up.sql'
SUITE_MUTDIR='mutants_smtp_none'
SUITE_GREEN_NEEDS='internal/email/smtp.go'      # the real sender
CONTROL_RE='^$'
declare -gA TARGET_OF=()
declare -gA SVC_TARGET_OF=(
  [starttls_optional]='TestSmtp02_NoTLSOfferedNothingSentThePasswordLeastOfAll'
  [auth_skipped]='TestSmtp01_ASentMessageWentUnderTLSFromTheConfiguredAddressAndCarriesItsId'
  [id_unmatched]='TestSmtp01_ASentMessageWentUnderTLSFromTheConfiguredAddressAndCarriesItsId'
  [from_is_username]='TestSmtp01_ASentMessageWentUnderTLSFromTheConfiguredAddressAndCarriesItsId'
  [to_unchecked]='TestSmtp05_AnAddressThatCouldInjectIsRefusedBeforeConnecting'
  [log_password]='TestSmtp06_ThePasswordTheCodeAndTheAddressAreNeverLogged'
  [log_recipient]='TestSmtp06_ThePasswordTheCodeAndTheAddressAreNeverLogged'
  [password_optional]='TestSmtp07_AnIncompleteConfigurationIsNoSender'
  [port_465_allowed]='TestSmtp07_AnIncompleteConfigurationIsNoSender'
  [no_timeout]='TestSmtp08_ASilentServerFailsInTimeNeverHangs'
  [rcpt_refusal_ignored]='TestSmtp04_ARefusedRecipientIsAnErrorNamingTheDomainOnly'
  [helo_from_domain]='TestSmtp01_ASentMessageWentUnderTLSFromTheConfiguredAddressAndCarriesItsId'
  [login_words_lost]='TestSmtp03_ARefusedLoginIsAnErrorAndNoMessageGoes'
  [refusal_unredacted]='TestSmtp04_ARefusedRecipientIsAnErrorNamingTheDomainOnly'
)
