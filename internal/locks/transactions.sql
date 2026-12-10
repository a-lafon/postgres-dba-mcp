-- Sessions of the current database with an open transaction, oldest first, without the server's own and without
-- parallel workers, which repeat their leader. The server's own are the sessions of its role under its
-- application_name: the other connections of its pool, and those of another server that the same person runs
-- under the role. The server that another person runs under the role has another application_name and is listed.
-- One that blocks another session is still reported, by the lock waits. Without pg_read_all_stats, the transaction
-- start, state and query of another role's session are NULL or masked, so whether it is in a transaction is
-- unknown: it comes back with hidden set, to be counted, not listed.
SELECT
    pid,
    usename::text AS usename,
    application_name,
    state,
    -- With the pid it names one transaction: a command that carries both does nothing once that transaction is
    -- over, even if the pid was given to another session since. The session time zone is UTC, so the text reads
    -- back as the same instant under any setting.
    xact_start::text AS tx_start,
    (now() - xact_start)::interval(0)::text AS tx_age,
    (now() - query_start)::interval(0)::text AS query_age,
    wait_event_type || ': ' || wait_event AS wait_event,
    query,
    coalesce(query = '<insufficient privilege>', false) AS hidden,
    current_user::text AS role
FROM pg_stat_activity
WHERE datname = current_database()
  AND pid <> pg_backend_pid()
  AND (usename IS DISTINCT FROM current_user OR application_name IS DISTINCT FROM current_setting('application_name'))
  AND leader_pid IS NULL
  AND (xact_start IS NOT NULL OR query = '<insufficient privilege>')
ORDER BY xact_start NULLS LAST, pid
