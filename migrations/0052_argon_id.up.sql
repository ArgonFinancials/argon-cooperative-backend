-- =============================================================================
-- ARGON — 0052: THE ARGON ID (the user, 2026-12-04)
--
-- Written against test/tier1/tier1_0052_test.go; mutation-tested with
-- test/tier1/mutants_0052 before this file existed.
--
-- Every person in a society has an Argon ID, unique across Argon: "AG", the
-- society's prefix, a dash, and their number in that society, e.g.
-- AGTAF-0001 in the TAFAWA Society. It is sent with their login details and
-- signs them in (with their PIN), as their phone number does.
--
-- THE PREFIX is the society's, fixed once set: "AG" and the first three
-- letters of its name (a leading "The" skipped), unless staff chose one
-- (AG and 3 to 6 letters). A derived prefix already another society's gets
-- the next free number after it (AGTAF2, AGTAF3, ...); a chosen one already
-- taken is refused, so staff choose again.
--
-- THE NUMBER is the order the person was added in that society, from 1:
-- staff add the chairman first, so the chairman is 0001. Four digits at
-- least, more past 9999. Assigned by the database on every insert, whatever
-- was asked, and never changed. The societies and members already here are
-- numbered once, below: the current officers first (chairman, treasurer,
-- secretary, internal auditor, ...), then everyone else in the order they
-- joined.
-- =============================================================================

BEGIN;

ALTER TABLE societies ADD COLUMN id_prefix TEXT;
ALTER TABLE members ADD COLUMN argon_no INT;
ALTER TABLE members ADD COLUMN argon_id TEXT;

-- "AG" and the first three letters of the name, a leading "The" skipped;
-- padded with X for a name with fewer letters.
CREATE FUNCTION argon_prefix_base(p_name TEXT) RETURNS TEXT IMMUTABLE LANGUAGE sql AS $$
  SELECT 'AG' || rpad(left(regexp_replace(regexp_replace(upper(coalesce(p_name, '')), '^\s*THE\s+', ''), '[^A-Z]', '', 'g'), 3), 3, 'X')
$$;

-- The prefix a society gets from its name: the base, or the next free
-- number after it. Called with the prefix lock held.
CREATE FUNCTION argon_prefix_next(p_name TEXT) RETURNS TEXT STABLE SECURITY DEFINER SET search_path = public, pg_temp LANGUAGE plpgsql AS $$
DECLARE
  base TEXT := argon_prefix_base(p_name);
  n INT;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM societies WHERE id_prefix = base) THEN
    RETURN base;
  END IF;
  SELECT coalesce(max(substr(id_prefix, length(base) + 1)::int), 1) + 1 INTO n
    FROM societies WHERE id_prefix ~ ('^' || base || '[0-9]+$');
  RETURN base || n;
END $$;

CREATE FUNCTION argon_id_of(p_prefix TEXT, p_no INT) RETURNS TEXT IMMUTABLE LANGUAGE sql AS $$
  SELECT p_prefix || '-' || lpad(p_no::text, greatest(4, length(p_no::text)), '0')
$$;

-- ---- the ones already here, numbered once --------------------------------------------
DO $$
DECLARE s RECORD;
BEGIN
  PERFORM pg_advisory_xact_lock(hashtext('argon_id_prefix'));
  FOR s IN SELECT id, registered_name FROM societies ORDER BY created_at, id LOOP
    UPDATE societies SET id_prefix = argon_prefix_next(s.registered_name) WHERE id = s.id;
  END LOOP;
END $$;

WITH o AS (
  SELECT m.id, row_number() OVER (PARTITION BY m.society_id ORDER BY
           (SELECT min(ap.post) FROM appointments ap
             WHERE ap.member_id = m.id AND (ap.held_until IS NULL OR ap.held_until >= current_date)) NULLS LAST,
           m.joined_on, m.created_at, m.member_number, m.id) AS n
    FROM members m)
UPDATE members m SET argon_no = o.n, argon_id = argon_id_of(s.id_prefix, o.n::int)
  FROM o, societies s WHERE o.id = m.id AND s.id = m.society_id;

ALTER TABLE societies ALTER COLUMN id_prefix SET NOT NULL;
ALTER TABLE societies ADD CONSTRAINT society_id_prefix_unique UNIQUE (id_prefix);
ALTER TABLE societies ADD CONSTRAINT society_id_prefix_shape CHECK (id_prefix ~ '^AG[A-Z]{3,6}[0-9]*$');
ALTER TABLE members ALTER COLUMN argon_no SET NOT NULL;
ALTER TABLE members ALTER COLUMN argon_id SET NOT NULL;
ALTER TABLE members ADD CONSTRAINT member_argon_id_unique UNIQUE (argon_id);
ALTER TABLE members ADD CONSTRAINT member_argon_no_once UNIQUE (society_id, argon_no);

-- ---- a society's prefix ---------------------------------------------------------------
CREATE FUNCTION society_id_prefix_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF NEW.id_prefix IS DISTINCT FROM OLD.id_prefix THEN
      PERFORM auth_refuse('id_prefix_fixed', 'a society''s ID prefix never changes: every Argon ID in it begins with it');
    END IF;
    RETURN NEW;
  END IF;
  PERFORM pg_advisory_xact_lock(hashtext('argon_id_prefix'));
  IF NEW.id_prefix IS NULL THEN
    NEW.id_prefix := argon_prefix_next(NEW.registered_name);
    RETURN NEW;
  END IF;
  NEW.id_prefix := upper(btrim(NEW.id_prefix));
  IF NEW.id_prefix !~ '^AG[A-Z]{3,6}$' THEN
    PERFORM auth_refuse('id_prefix_shape', 'a chosen ID prefix is AG and 3 to 6 letters, e.g. AGTAF');
  END IF;
  IF EXISTS (SELECT 1 FROM societies WHERE id_prefix = NEW.id_prefix) THEN
    PERFORM auth_refuse('id_prefix_taken', format('%s is already another society''s ID prefix: choose another', NEW.id_prefix));
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER society_id_prefix_admissible BEFORE INSERT OR UPDATE ON societies
  FOR EACH ROW EXECUTE FUNCTION society_id_prefix_admissible();

-- ---- a person's Argon ID --------------------------------------------------------------
CREATE FUNCTION member_argon_id_admissible() RETURNS trigger SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE p TEXT;
BEGIN
  IF TG_OP = 'UPDATE' THEN
    IF (NEW.argon_no, NEW.argon_id, NEW.society_id) IS DISTINCT FROM (OLD.argon_no, OLD.argon_id, OLD.society_id) THEN
      PERFORM auth_refuse('argon_id_fixed', 'an Argon ID never changes: it was sent to its holder and signs them in');
    END IF;
    RETURN NEW;
  END IF;
  -- One number at a time per society: the next is the count so far, plus one.
  PERFORM pg_advisory_xact_lock(hashtext('argon_id:' || NEW.society_id::text));
  SELECT id_prefix INTO p FROM societies WHERE id = NEW.society_id;
  NEW.argon_no := coalesce((SELECT max(argon_no) FROM members WHERE society_id = NEW.society_id), 0) + 1;
  NEW.argon_id := argon_id_of(p, NEW.argon_no);
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER members_argon_id_admissible BEFORE INSERT OR UPDATE ON members
  FOR EACH ROW EXECUTE FUNCTION member_argon_id_admissible();

COMMIT;
