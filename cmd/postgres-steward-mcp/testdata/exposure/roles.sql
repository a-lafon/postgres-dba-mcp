-- Exposure proof, step 3: what the role scripts leave to the DBA. Run as a superuser after the scripts that
-- `postgres-steward-mcp role` printed for proof_observer, proof_open, proof_member and proof_allread.

-- The scripts set no password; the runner connects with this one.
ALTER ROLE proof_observer PASSWORD 'proof';
ALTER ROLE proof_open PASSWORD 'proof';
ALTER ROLE proof_member PASSWORD 'proof';
ALTER ROLE proof_allread PASSWORD 'proof';

-- Rights that reach further than the script: a membership in a role that reads a table, and pg_read_all_data.
CREATE ROLE proof_reader NOLOGIN;
GRANT SELECT ON proof.member_rows TO proof_reader;
GRANT proof_reader TO proof_member;
GRANT pg_read_all_data TO proof_allread;
