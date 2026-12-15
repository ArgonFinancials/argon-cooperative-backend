-- =============================================================================
-- ARGON — 0078: A SOCIETY APPLIES TO JOIN ARGON BY ITSELF (the user,
-- 2026-12-15: "allow coop to be able to fully onboard themselves")
--
-- Written against test/tier1/tier1_0078_test.go; mutation-tested with
-- test/tier1/mutants_0078 before this file existed.
--
-- A co-operative finds Argon on its public page and starts at once: its
-- contact person proves their email and their phone (a code to each), and
-- the society's APPLICATION opens. Over the days that follow they fill it in
-- on a short session of its own (a code each visit, no PIN): the society's
-- registration, its plan, its bank on the own-bank plan, its quorums, its
-- executives and members, and three documents (registration certificate, CAC
-- documents, bye-laws). Then they submit it for Argon's review (0079).
--
-- §10, BEFORE IT WAS BUILT: an application is DATA, and holds no authority.
-- Nobody in it is a member, an officer or a signatory; nothing in it can sign,
-- authorise or attest, and its session reaches no other endpoint. The people
-- it names become a society's officers and members only when Argon staff
-- approve it against its documents (0079), through the founding and
-- onboarding that already exist, each sent their own login details. A
-- stranger who names three "executives" on phones they hold has written a
-- form, not appointed a quorum.
--
-- A CODE is sent, never shown: the API draws it, sends it and keeps only its
-- digest here. Five wrong tries spend it; fifteen minutes end it. Codes are
-- rationed per email, per phone and per address, so the page cannot be used
-- to send texts to strangers.
-- =============================================================================

BEGIN;

CREATE TABLE society_applications (
  id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  state               TEXT NOT NULL DEFAULT 'draft'
                        CONSTRAINT application_state_known CHECK (state IN ('draft', 'submitted', 'sent_back', 'approved', 'withdrawn')),
  contact_name        TEXT NOT NULL,
  contact_email       TEXT NOT NULL,
  contact_phone       TEXT NOT NULL,
  society_name        TEXT NOT NULL,
  registration_number TEXT,
  state_directorate   TEXT,
  plan                TEXT CONSTRAINT application_plan_known CHECK (plan IN ('wallet', 'own_bank')),
  bank_name           TEXT,
  account_number      TEXT,
  account_name        TEXT,
  withdrawal_quorum   SMALLINT NOT NULL DEFAULT 2,
  write_off_quorum    SMALLINT NOT NULL DEFAULT 2,
  signatures_required SMALLINT NOT NULL DEFAULT 2,
  created_at          TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  submitted_at        TIMESTAMPTZ,
  decided_at          TIMESTAMPTZ,
  sent_back_reason    TEXT,
  society_id          UUID REFERENCES societies(id)
);
-- One open application per email and per phone: a second start signs in instead.
CREATE UNIQUE INDEX application_one_open_email ON society_applications (contact_email) WHERE state IN ('draft', 'submitted', 'sent_back');
CREATE UNIQUE INDEX application_one_open_phone ON society_applications (contact_phone) WHERE state IN ('draft', 'submitted', 'sent_back');

CREATE TABLE application_codes (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  purpose        TEXT NOT NULL CONSTRAINT application_code_purpose CHECK (purpose IN ('start', 'sign_in')),
  email          TEXT NOT NULL,
  phone          TEXT NOT NULL,
  -- start: one code to the email, another to the phone, both proven.
  -- sign_in: one code, sent both ways; email_digest holds it.
  email_digest   TEXT NOT NULL CONSTRAINT application_code_email_digest CHECK (email_digest ~ '^[0-9a-f]{64}$'),
  phone_digest   TEXT CONSTRAINT application_code_phone_digest CHECK (phone_digest ~ '^[0-9a-f]{64}$'),
  application_id UUID REFERENCES society_applications(id),
  from_ip        TEXT NOT NULL,
  issued_at      TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  expires_at     TIMESTAMPTZ NOT NULL DEFAULT auth_now() + interval '15 minutes',
  wrong_tries    SMALLINT NOT NULL DEFAULT 0,
  used_at        TIMESTAMPTZ
);
CREATE INDEX application_codes_email_idx ON application_codes (email, issued_at);
CREATE INDEX application_codes_phone_idx ON application_codes (phone, issued_at);
CREATE INDEX application_codes_ip_idx ON application_codes (from_ip, issued_at);

CREATE TABLE application_sessions (
  token_digest   TEXT PRIMARY KEY CONSTRAINT application_session_digest CHECK (token_digest ~ '^[0-9a-f]{64}$'),
  application_id UUID NOT NULL REFERENCES society_applications(id),
  issued_at      TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  expires_at     TIMESTAMPTZ NOT NULL DEFAULT auth_now() + interval '12 hours',
  ended_at       TIMESTAMPTZ
);

CREATE TABLE application_people (
  application_id UUID NOT NULL REFERENCES society_applications(id),
  line           INT NOT NULL,
  full_name      TEXT NOT NULL,
  phone          TEXT NOT NULL,
  email          TEXT,
  member_number  TEXT NOT NULL,
  joined_on      DATE,
  post           officer_post,
  is_signatory   BOOLEAN NOT NULL DEFAULT false,
  PRIMARY KEY (application_id, line)
);

CREATE TABLE application_documents (
  application_id UUID NOT NULL REFERENCES society_applications(id),
  kind           TEXT NOT NULL CONSTRAINT application_document_kind CHECK (kind IN ('registration_certificate', 'cac', 'bye_laws')),
  file_name      TEXT NOT NULL,
  content_type   TEXT NOT NULL CONSTRAINT application_document_type CHECK (content_type IN ('application/pdf', 'image/jpeg', 'image/png')),
  data           BYTEA NOT NULL CONSTRAINT application_document_size CHECK (octet_length(data) BETWEEN 1 AND 716800),
  uploaded_at    TIMESTAMPTZ NOT NULL DEFAULT auth_now(),
  PRIMARY KEY (application_id, kind)
);

CREATE FUNCTION application_email_ok(p TEXT) RETURNS BOOLEAN IMMUTABLE LANGUAGE sql AS $$
  SELECT p IS NOT NULL AND length(p) <= 254 AND p ~ '^[^@\s,;<>]+@[^@\s,;<>]+\.[^@\s,;<>.]+$'
$$;

-- ---- codes ------------------------------------------------------------------
-- The API draws the code(s), calls this, then sends them. Rationed: five an
-- hour to an email, five to a phone, twenty from one address. A sign-in to
-- no open application still answers with a code id (which never verifies),
-- so the page does not say who has applied.
CREATE FUNCTION application_code_issue(p_purpose TEXT, p_email TEXT, p_phone TEXT, p_email_digest TEXT, p_phone_digest TEXT, p_ip TEXT)
  RETURNS UUID SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v_email TEXT := lower(btrim(coalesce(p_email, '')));
  v_app   UUID;
  v       UUID;
BEGIN
  IF NOT application_email_ok(v_email) THEN
    PERFORM auth_refuse('application_email_shape', 'that is not an email address');
  END IF;
  IF p_phone IS NULL OR p_phone !~ '^\+234[0-9]{10}$' THEN
    PERFORM auth_refuse('application_phone_e164', 'the phone is a Nigerian number in +234 form');
  END IF;
  IF btrim(coalesce(p_ip, '')) = '' THEN
    PERFORM auth_refuse('application_code_from', 'a code records the address that asked for it');
  END IF;
  IF (SELECT count(*) FROM application_codes WHERE email = v_email AND issued_at > auth_now() - interval '1 hour') >= 5
     OR (SELECT count(*) FROM application_codes WHERE phone = p_phone AND issued_at > auth_now() - interval '1 hour') >= 5
     OR (SELECT count(*) FROM application_codes WHERE from_ip = p_ip AND issued_at > auth_now() - interval '1 hour') >= 20 THEN
    PERFORM auth_refuse('application_code_rationed', 'too many codes asked for: wait an hour and try again');
  END IF;
  IF p_purpose = 'start' THEN
    IF p_phone_digest IS NULL THEN
      PERFORM auth_refuse('application_start_two_codes', 'starting proves the email and the phone: a code for each');
    END IF;
    IF EXISTS (SELECT 1 FROM society_applications WHERE state IN ('draft', 'submitted', 'sent_back')
                AND (contact_email = v_email OR contact_phone = p_phone)) THEN
      PERFORM auth_refuse('application_already_open', 'an application is already open for this email or phone: sign in to it instead');
    END IF;
  ELSIF p_purpose = 'sign_in' THEN
    SELECT id INTO v_app FROM society_applications
     WHERE state IN ('draft', 'submitted', 'sent_back', 'approved') AND contact_email = v_email AND contact_phone = p_phone
     ORDER BY created_at DESC LIMIT 1;
    p_phone_digest := NULL;
  ELSE
    PERFORM auth_refuse('application_code_purpose', 'a code starts an application or signs in to one');
  END IF;
  INSERT INTO application_codes (purpose, email, phone, email_digest, phone_digest, application_id, from_ip)
    VALUES (p_purpose, v_email, p_phone, p_email_digest, p_phone_digest, v_app, p_ip)
    RETURNING id INTO v;
  RETURN v;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_code_issue(TEXT, TEXT, TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;

-- A code checked: 'ok' (spent now), 'wrong' (a try counted, kept), or
-- 'spent' (used, expired, or five wrong). Never a refusal, so a wrong try is
-- counted: a refusal would roll the count back.
CREATE FUNCTION application_code_check(p_code UUID, p_purpose TEXT, p_email_digest TEXT, p_phone_digest TEXT)
  RETURNS TEXT SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE c application_codes%ROWTYPE;
BEGIN
  SELECT * INTO c FROM application_codes WHERE id = p_code AND purpose = p_purpose FOR UPDATE;
  IF NOT FOUND OR c.used_at IS NOT NULL OR c.expires_at <= auth_now() OR c.wrong_tries >= 5 THEN
    RETURN 'spent';
  END IF;
  IF c.email_digest IS DISTINCT FROM p_email_digest
     OR (c.purpose = 'start' AND c.phone_digest IS DISTINCT FROM p_phone_digest)
     OR (c.purpose = 'sign_in' AND c.application_id IS NULL) THEN
    UPDATE application_codes SET wrong_tries = wrong_tries + 1 WHERE id = p_code;
    RETURN 'wrong';
  END IF;
  UPDATE application_codes SET used_at = auth_now() WHERE id = p_code;
  RETURN 'ok';
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_code_check(UUID, TEXT, TEXT, TEXT) FROM PUBLIC;

-- ---- starting, signing in, the session --------------------------------------
CREATE FUNCTION application_start(p_code UUID, p_email_digest TEXT, p_phone_digest TEXT, p_contact_name TEXT, p_society_name TEXT, p_session_digest TEXT)
  RETURNS TABLE (outcome TEXT, application_id UUID) SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  c   application_codes%ROWTYPE;
  v   TEXT;
  app UUID;
BEGIN
  IF btrim(coalesce(p_contact_name, '')) = '' OR btrim(coalesce(p_society_name, '')) = '' THEN
    PERFORM auth_refuse('application_names', 'an application names its contact person and its society');
  END IF;
  v := application_code_check(p_code, 'start', p_email_digest, p_phone_digest);
  IF v <> 'ok' THEN
    RETURN QUERY SELECT v, NULL::uuid;
    RETURN;
  END IF;
  SELECT * INTO c FROM application_codes WHERE id = p_code;
  INSERT INTO society_applications (contact_name, contact_email, contact_phone, society_name)
    VALUES (btrim(p_contact_name), c.email, c.phone, btrim(p_society_name))
    RETURNING id INTO app;
  INSERT INTO application_sessions (token_digest, application_id) VALUES (p_session_digest, app);
  RETURN QUERY SELECT 'ok'::text, app;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_start(UUID, TEXT, TEXT, TEXT, TEXT, TEXT) FROM PUBLIC;

CREATE FUNCTION application_sign_in(p_code UUID, p_digest TEXT, p_session_digest TEXT)
  RETURNS TABLE (outcome TEXT, application_id UUID) SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  v   TEXT;
  app UUID;
BEGIN
  v := application_code_check(p_code, 'sign_in', p_digest, NULL);
  IF v <> 'ok' THEN
    RETURN QUERY SELECT v, NULL::uuid;
    RETURN;
  END IF;
  SELECT c.application_id INTO app FROM application_codes c WHERE c.id = p_code;
  INSERT INTO application_sessions (token_digest, application_id) VALUES (p_session_digest, app);
  RETURN QUERY SELECT 'ok'::text, app;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_sign_in(UUID, TEXT, TEXT) FROM PUBLIC;

-- The application a live session holds; NULL otherwise.
CREATE FUNCTION application_of_session(p_token_digest TEXT) RETURNS UUID STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  SELECT s.application_id FROM application_sessions s
   WHERE s.token_digest = p_token_digest AND s.ended_at IS NULL AND s.expires_at > auth_now()
$$;
REVOKE EXECUTE ON FUNCTION application_of_session(TEXT) FROM PUBLIC;

CREATE FUNCTION application_end_session(p_token_digest TEXT) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE sql AS $$
  UPDATE application_sessions SET ended_at = auth_now() WHERE token_digest = p_token_digest AND ended_at IS NULL
$$;
REVOKE EXECUTE ON FUNCTION application_end_session(TEXT) FROM PUBLIC;

-- ---- filling it in ----------------------------------------------------------
CREATE FUNCTION application_editable(p_app UUID) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM society_applications WHERE id = p_app AND state IN ('draft', 'sent_back')) THEN
    PERFORM auth_refuse('application_not_editable', 'this application is with Argon for review, or decided: it is not changed now');
  END IF;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_editable(UUID) FROM PUBLIC;

-- The society's details. Absent keys are left as they are; the contact's
-- email and phone are the application's login and are not changed here.
CREATE FUNCTION application_update(p_app UUID, p jsonb) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE a society_applications%ROWTYPE;
BEGIN
  PERFORM application_editable(p_app);
  SELECT * INTO a FROM society_applications WHERE id = p_app FOR UPDATE;
  IF p ? 'societyName'        THEN a.society_name        := btrim(p->>'societyName'); END IF;
  IF p ? 'registrationNumber' THEN a.registration_number := nullif(btrim(p->>'registrationNumber'), ''); END IF;
  IF p ? 'stateDirectorate'   THEN a.state_directorate   := nullif(btrim(p->>'stateDirectorate'), ''); END IF;
  IF p ? 'plan'               THEN a.plan                := p->>'plan'; END IF;
  IF p ? 'bankName'           THEN a.bank_name           := nullif(btrim(p->>'bankName'), ''); END IF;
  IF p ? 'accountNumber'      THEN a.account_number      := nullif(btrim(p->>'accountNumber'), ''); END IF;
  IF p ? 'accountName'        THEN a.account_name        := nullif(btrim(p->>'accountName'), ''); END IF;
  IF p ? 'withdrawalQuorum'   THEN a.withdrawal_quorum   := (p->>'withdrawalQuorum')::smallint; END IF;
  IF p ? 'writeOffQuorum'     THEN a.write_off_quorum    := (p->>'writeOffQuorum')::smallint; END IF;
  IF p ? 'signaturesRequired' THEN a.signatures_required := (p->>'signaturesRequired')::smallint; END IF;

  IF coalesce(a.society_name, '') = '' THEN
    PERFORM auth_refuse('application_names', 'an application names its society');
  END IF;
  IF a.plan IS NOT NULL AND a.plan NOT IN ('wallet', 'own_bank') THEN
    PERFORM auth_refuse('application_plan_known', 'a society is on Argon''s wallet or on its own bank');
  END IF;
  IF a.account_number IS NOT NULL AND a.account_number !~ '^[0-9]{10}$' THEN
    PERFORM auth_refuse('application_account_number', 'an account number is ten digits');
  END IF;
  IF a.withdrawal_quorum NOT BETWEEN 2 AND 9 THEN
    PERFORM auth_refuse('withdrawal_quorum_at_least_two', 'a withdrawal needs 2 to 9 signatures: one is no quorum');
  END IF;
  IF a.write_off_quorum NOT BETWEEN 2 AND 9 THEN
    PERFORM auth_refuse('write_off_quorum_at_least_two', 'a write-off needs 2 to 9 signatures');
  END IF;
  IF a.signatures_required NOT BETWEEN 2 AND 9 THEN
    PERFORM auth_refuse('signatures_required_at_least_two', 'a request needs 2 to 9 signatures');
  END IF;
  UPDATE society_applications SET society_name = a.society_name, registration_number = a.registration_number,
         state_directorate = a.state_directorate, plan = a.plan, bank_name = a.bank_name,
         account_number = a.account_number, account_name = a.account_name, withdrawal_quorum = a.withdrawal_quorum,
         write_off_quorum = a.write_off_quorum, signatures_required = a.signatures_required
   WHERE id = p_app;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_update(UUID, jsonb) FROM PUBLIC;

-- The executives and members, the whole list each time: every line or none.
CREATE FUNCTION application_set_people(p_app UUID, p jsonb) RETURNS INT SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  r      jsonb;
  n      INT := 0;
  v_post officer_post;
  v_mail TEXT;
BEGIN
  PERFORM application_editable(p_app);
  IF jsonb_typeof(p) IS DISTINCT FROM 'array' OR jsonb_array_length(p) > 5000 THEN
    PERFORM auth_refuse('application_people_list', 'the people are a list of at most 5000');
  END IF;
  DELETE FROM application_people WHERE application_id = p_app;
  FOR r IN SELECT value FROM jsonb_array_elements(p) LOOP
    n := n + 1;
    IF btrim(coalesce(r->>'fullName', '')) = '' OR btrim(coalesce(r->>'memberNumber', '')) = '' THEN
      PERFORM auth_refuse('application_person_named', format('line %s: a person has a name and a member number', n));
    END IF;
    IF coalesce(r->>'phone', '') !~ '^\+234[0-9]{10}$' THEN
      PERFORM auth_refuse('member_phone_e164', format('line %s: the phone is a Nigerian number in +234 form', n));
    END IF;
    v_mail := nullif(lower(btrim(coalesce(r->>'email', ''))), '');
    IF v_mail IS NOT NULL AND NOT application_email_ok(v_mail) THEN
      PERFORM auth_refuse('member_email_shape', format('line %s: %s is not an email address', n, v_mail));
    END IF;
    v_post := nullif(r->>'post', '')::officer_post;
    IF coalesce((r->>'signatory')::boolean, false) AND (v_post IS NULL OR v_post = 'internal_auditor') THEN
      PERFORM auth_refuse('application_signatory_holds_post', format('line %s: a signatory holds a signing post (not the internal auditor)', n));
    END IF;
    IF EXISTS (SELECT 1 FROM application_people WHERE application_id = p_app AND member_number = btrim(r->>'memberNumber')) THEN
      PERFORM auth_refuse('application_member_number_once', format('line %s: member number %s is on the list twice', n, btrim(r->>'memberNumber')));
    END IF;
    IF EXISTS (SELECT 1 FROM application_people WHERE application_id = p_app AND phone = r->>'phone') THEN
      PERFORM auth_refuse('application_phone_once', format('line %s: %s is on the list twice', n, r->>'phone'));
    END IF;
    IF v_post IS NOT NULL AND EXISTS (SELECT 1 FROM application_people WHERE application_id = p_app AND post = v_post) THEN
      PERFORM auth_refuse('application_post_once', format('line %s: the society has one %s', n, v_post));
    END IF;
    INSERT INTO application_people (application_id, line, full_name, phone, email, member_number, joined_on, post, is_signatory)
      VALUES (p_app, n, btrim(r->>'fullName'), r->>'phone', v_mail, btrim(r->>'memberNumber'),
              nullif(r->>'joinedOn', '')::date, v_post, coalesce((r->>'signatory')::boolean, false));
  END LOOP;
  RETURN n;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_set_people(UUID, jsonb) FROM PUBLIC;

-- A document, replacing any of its kind.
CREATE FUNCTION application_put_document(p_app UUID, p_kind TEXT, p_file_name TEXT, p_type TEXT, p_data BYTEA)
  RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  PERFORM application_editable(p_app);
  IF btrim(coalesce(p_file_name, '')) = '' OR length(p_file_name) > 200 THEN
    PERFORM auth_refuse('application_document_file_name', 'a document has a file name of at most 200 characters');
  END IF;
  INSERT INTO application_documents (application_id, kind, file_name, content_type, data)
    VALUES (p_app, p_kind, btrim(p_file_name), p_type, p_data)
  ON CONFLICT (application_id, kind) DO UPDATE
    SET file_name = EXCLUDED.file_name, content_type = EXCLUDED.content_type, data = EXCLUDED.data, uploaded_at = auth_now();
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_put_document(UUID, TEXT, TEXT, TEXT, BYTEA) FROM PUBLIC;

-- ---- submitting -------------------------------------------------------------
-- Complete, or refused naming what is missing.
CREATE FUNCTION application_submit(p_app UUID) RETURNS void SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
  a    society_applications%ROWTYPE;
  sigs INT;
BEGIN
  PERFORM application_editable(p_app);
  SELECT * INTO a FROM society_applications WHERE id = p_app FOR UPDATE;
  IF a.registration_number IS NULL OR a.state_directorate IS NULL OR a.plan IS NULL THEN
    PERFORM auth_refuse('application_details_complete', 'the society''s registration number, state directorate and plan are given');
  END IF;
  IF a.plan = 'own_bank' AND (a.bank_name IS NULL OR a.account_number IS NULL OR a.account_name IS NULL) THEN
    PERFORM auth_refuse('application_own_bank_account', 'a society on its own bank names its bank, account number and account name');
  END IF;
  IF (SELECT count(DISTINCT post) FROM application_people WHERE application_id = p_app
       AND post IN ('chairman', 'secretary', 'treasurer')) < 3 THEN
    PERFORM auth_refuse('application_executives', 'the society names its chairman, secretary and treasurer');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM application_people WHERE application_id = p_app AND phone = a.contact_phone AND post IS NOT NULL) THEN
    PERFORM auth_refuse('application_contact_is_executive', 'the person applying is one of the society''s executives, on the list with their own phone');
  END IF;
  -- §10's arithmetic (0016): a signatory's own withdrawal is signed by the others.
  SELECT count(*) INTO sigs FROM application_people WHERE application_id = p_app AND is_signatory;
  IF sigs - 1 < a.withdrawal_quorum THEN
    PERFORM auth_refuse('application_signatories_reach_quorum',
      format('%s signatories cannot approve one of their own withdrawals at a quorum of %s: name another signatory, or lower the quorum', sigs, a.withdrawal_quorum));
  END IF;
  IF (SELECT count(*) FROM application_documents WHERE application_id = p_app) < 3 THEN
    PERFORM auth_refuse('application_documents_complete', 'the registration certificate, CAC documents and bye-laws are uploaded');
  END IF;
  UPDATE society_applications SET state = 'submitted', submitted_at = auth_now(), sent_back_reason = NULL WHERE id = p_app;
END $$ LANGUAGE plpgsql;
REVOKE EXECUTE ON FUNCTION application_submit(UUID) FROM PUBLIC;

COMMIT;
