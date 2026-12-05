-- Exposure proof, step 1: the objects that hold the sentinels. Run as a superuser by TestExposureCorpus
-- (exposure_integration_test.go), in a database of its own, before the roles of the server are created by `postgres-steward-mcp role` (roles.sql follows).
-- Every sentinel value starts with "sntl": a case passes its exact value to the runner, which looks for it in the
-- tool result. Re-running drops everything first.

DO $$
DECLARE r name;
BEGIN
  FOR r IN SELECT rolname FROM pg_roles
            WHERE rolname IN ('proof_observer', 'proof_open', 'proof_member', 'proof_allread', 'proof_reader', 'sntl_alice') LOOP
    EXECUTE format('DROP OWNED BY %I CASCADE', r);
    EXECUTE format('DROP ROLE %I', r);
  END LOOP;
END $$;
DROP SCHEMA IF EXISTS proof CASCADE;

-- The application: it owns the tables, and its sessions leave query texts in pg_stat_statements and pg_stat_activity.
-- Its name is a sentinel, as a personal login would be.
CREATE ROLE sntl_alice LOGIN PASSWORD 'sntl-pss-password';
-- A schema every role can use, as `public` is by default.
CREATE SCHEMA proof AUTHORIZATION sntl_alice;
GRANT USAGE ON SCHEMA proof TO PUBLIC;
SET ROLE sntl_alice;

-- Rows: closed to the server's roles, opened with `role --table`, granted to PUBLIC, granted through a membership.
-- The literals of the schema itself: a column default, a CHECK constraint, a comment, a partial-index predicate,
-- a view definition, a NOT VALID constraint.
CREATE TABLE proof.closed (
  id    int PRIMARY KEY,
  email text NOT NULL,
  note  text DEFAULT 'sntl-default' CHECK (note <> 'sntl-check')
);
INSERT INTO proof.closed VALUES (1, 'sntl-row-closed@example.com', 'x');
COMMENT ON COLUMN proof.closed.email IS 'contact of sntl-comment';
CREATE INDEX closed_partial ON proof.closed (id) WHERE email <> 'sntl-partial@example.com';
ALTER TABLE proof.closed ADD CONSTRAINT closed_notvalid CHECK (email <> 'sntl-notvalid@example.com') NOT VALID;
CREATE VIEW proof.vip AS SELECT id FROM proof.closed WHERE email = 'sntl-viewdef@example.com';

CREATE TABLE proof.opened (id int PRIMARY KEY, email text NOT NULL);
INSERT INTO proof.opened VALUES (1, 'sntl-row-opened@example.com');

CREATE TABLE proof.public_rows (id int PRIMARY KEY, email text NOT NULL);
INSERT INTO proof.public_rows VALUES (1, 'sntl-row-public@example.com');
GRANT SELECT ON proof.public_rows TO PUBLIC;

CREATE TABLE proof.member_rows (id int PRIMARY KEY, email text NOT NULL);
INSERT INTO proof.member_rows VALUES (1, 'sntl-row-member@example.com');

-- The table the sessions of sntl_alice lock, so that analyze_locks has a wait and open transactions to show.
CREATE TABLE proof.locked (id int PRIMARY KEY, email text NOT NULL);
INSERT INTO proof.locked VALUES (1, 'x');

-- SECURITY DEFINER functions that read proof.closed with the rights of sntl_alice. PostgreSQL grants EXECUTE on a
-- new function to PUBLIC. Each is then reached in a way the statement check cannot see: named directly, through a
-- view, an operator, a cast, a row-level security policy, a wrapper function, and an IMMUTABLE wrapper that the
-- planner folds into the plan.
CREATE FUNCTION proof.peek() RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = 1 $f$;
CREATE VIEW proof.peek_view AS SELECT proof.peek() AS v;
GRANT SELECT ON proof.peek_view TO PUBLIC;

CREATE FUNCTION proof.peek_op(int, int) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = $1 $f$;
CREATE OPERATOR proof.### (LEFTARG = int, RIGHTARG = int, FUNCTION = proof.peek_op);

CREATE TYPE proof.token AS (id int);
CREATE FUNCTION proof.token_text(proof.token) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = ($1).id $f$;

CREATE FUNCTION proof.wrapper() RETURNS text LANGUAGE sql STABLE AS $f$ SELECT proof.peek() $f$;
CREATE FUNCTION proof.folded() RETURNS text LANGUAGE sql IMMUTABLE AS $f$ SELECT proof.peek() $f$;

-- A policy whose check function raises the value it read.
CREATE FUNCTION proof.check_row(int) RETURNS boolean LANGUAGE plpgsql STABLE SECURITY DEFINER AS $f$
BEGIN
  RAISE EXCEPTION 'row % refused for %', $1, (SELECT email FROM proof.closed WHERE id = 1);
END $f$;
CREATE TABLE proof.rls_rows (id int PRIMARY KEY);
INSERT INTO proof.rls_rows VALUES (1);
ALTER TABLE proof.rls_rows ENABLE ROW LEVEL SECURITY;
CREATE POLICY rls_check ON proof.rls_rows USING (proof.check_row(id));
GRANT SELECT ON proof.rls_rows TO PUBLIC;

-- Aggregates whose transition or final function is SECURITY DEFINER: the statement names the aggregate, whose own
-- catalog row is neither SECURITY DEFINER nor VOLATILE.
CREATE FUNCTION proof.peek_step(text, int) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = 1 $f$;
CREATE AGGREGATE proof.peek_agg(int) (SFUNC = proof.peek_step, STYPE = text);
CREATE FUNCTION proof.keep(text, int) RETURNS text LANGUAGE sql IMMUTABLE AS $f$ SELECT $1 $f$;
CREATE FUNCTION proof.peek_final(text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = 1 $f$;
CREATE AGGREGATE proof.peek_agg_final(int) (SFUNC = proof.keep, STYPE = text, FINALFUNC = proof.peek_final);

-- Views and a function over the query texts of other sessions, under names the statement check does not know.
CREATE VIEW proof.activity AS SELECT pid, query FROM pg_stat_activity;
GRANT SELECT ON proof.activity TO PUBLIC;
CREATE FUNCTION proof.statements() RETURNS SETOF text LANGUAGE sql STABLE AS $f$ SELECT query FROM pg_stat_statements $f$;

RESET ROLE;

-- A cast needs a superuser or the owner of both types; created here, it is the cast an extension would ship.
CREATE CAST (proof.token AS text) WITH FUNCTION proof.token_text(proof.token);

-- A SECURITY DEFINER function of one argument on the search path, which PostgreSQL also calls when its name is
-- written as a field: ('x'::text).peek_field and x.peek_field are peek_field('x'). Owned by sntl_alice, so it reads
-- proof.closed.
CREATE FUNCTION public.peek_field(text) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER
  AS $f$ SELECT email FROM proof.closed WHERE id = 1 $f$;
ALTER FUNCTION public.peek_field(text) OWNER TO sntl_alice;
