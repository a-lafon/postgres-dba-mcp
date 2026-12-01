-- Sessions of the current database with an open transaction, oldest first, without the tool's own and without
-- parallel workers, which repeat their leader. Without pg_read_all_stats, the transaction start, state and query
-- of another role's session are NULL or masked, so whether it is in a transaction is unknown: it comes back with
-- hidden set, to be counted, not listed.
SELECT
    pid,
    usename::text AS usename,
    application_name,
    state,
    (now() - xact_start)::interval(0)::text AS tx_age,
    (now() - query_start)::interval(0)::text AS query_age,
    wait_event_type || ': ' || wait_event AS wait_event,
    query,
    coalesce(query = '<insufficient privilege>', false) AS hidden,
    current_user::text AS role
FROM pg_stat_activity
WHERE datname = current_database()
  AND pid <> pg_backend_pid()
  AND leader_pid IS NULL
  AND (xact_start IS NOT NULL OR query = '<insufficient privilege>')
ORDER BY xact_start NULLS LAST, pid
