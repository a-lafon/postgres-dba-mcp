-- Cluster-wide session counts, as crystaldba/postgres-mcp does.
-- Without pg_read_all_stats, the state of another role's session is NULL and its query text is masked: such a
-- session cannot be counted as idle in transaction, so it is counted apart. Its datid stays readable, and a
-- process without a database (checkpointer, walwriter, launchers) is never in a transaction.
SELECT
    count(*) AS total,
    count(*) FILTER (WHERE state = 'idle in transaction') AS idle_in_transaction,
    count(*) FILTER (WHERE query = '<insufficient privilege>' AND datid IS NOT NULL) AS hidden,
    current_user::text AS role
FROM pg_stat_activity
