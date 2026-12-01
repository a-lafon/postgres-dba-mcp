---
name: pg-incident
description: Diagnose a PostgreSQL database that is slow, blocked or out of connections right now, with the tools of a PostgreSQL MCP server - find the session at the root of the problem and the action for a person to take. Use when the user says production or the database is slow, stuck, hanging, timing out, locked, or has too many connections.
---

# Live incident

Find what is wrong now, name the root session, and give the action for a person to take. Work fast: state each finding as soon as it is established.

The tools below come from one PostgreSQL MCP server, whatever name it is registered under. If several servers provide them, ask which database is affected before the first call.

## Steps

1. **Lock waits.** `analyze_locks` shows who is blocked, who blocks them, through how many hops and for how long. The root of a chain is the session that blocks others and waits on nothing; its victims are not the problem.
2. **Sessions now.** With `execute_sql`:
   ```sql
   SELECT pid, usename, application_name, client_addr, state,
          now() - xact_start AS xact_age, now() - query_start AS query_age,
          wait_event_type, wait_event, left(query, 200) AS query
   FROM pg_stat_activity
   WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()
   ORDER BY xact_start NULLS LAST
   LIMIT 30;
   ```
   Look for `idle in transaction` sessions with an old `xact_age` (they hold locks and stop vacuum), long-running active queries, and many sessions waiting on the same `wait_event`.
3. **Capacity.** `analyze_db_health` with `health_type: connection,vacuum,replication`: connection use against `max_connections`, transaction ID wraparound, replication lag and inactive slots holding WAL.

Do not start with `get_top_queries`: its numbers add up since the last statistics reset and do not show what is happening now. Use it only afterwards, to explain a query found in step 1 or 2.

## Reading the evidence

- **One root blocks many sessions**: the incident is that session. Often a migration waiting for its own lock, or a transaction left open by an application.
- **Many active sessions, no lock waits, high `query_age`**: the database is overloaded; look at what those queries have in common.
- **Connections near the limit with many `idle` sessions**: a connection leak or a missing pooler, not a database problem.
- **Wraparound or replication alarms**: report them first; they can stop writes.

## Answer

- The root pid, its user and application, its query, how long its transaction has been open, and how many sessions it blocks.
- The action, for a person to take after checking what the session is doing:
  - `SELECT pg_cancel_backend(<pid>);` cancels the running query and keeps the session;
  - `SELECT pg_terminate_backend(<pid>);` ends the session and rolls back its transaction.
- What to change so it does not come back (`idle_in_transaction_session_timeout`, `lock_timeout` on migrations, a pooler).

The MCP server is read-only and must stay so: never run `pg_cancel_backend` or `pg_terminate_backend` yourself, and never try to through `execute_sql`.
