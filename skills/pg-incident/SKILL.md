---
name: pg-incident
description: Diagnose a PostgreSQL database that is slow, blocked or out of connections right now, with the tools of a PostgreSQL MCP server - find the session at the root of the problem and the action for a person to take. Use when the user says production or the database is slow, stuck, hanging, timing out, locked, or has too many connections.
---

# Live incident

Find what is wrong now, name the root session, and give the action for a person to take. Work fast: state each finding as soon as it is established.

The tools below come from one PostgreSQL MCP server, whatever name it is registered under. If several servers provide them, ask which database is affected before the first call.

## Steps

1. **Lock waits and open transactions.** `analyze_locks` shows who is blocked, who blocks them, through how many hops and for how long. The root of a chain is the session that blocks others and waits on nothing; its victims are not the problem. Below the lock waits it lists the sessions of the database that hold a transaction open, oldest first: pid, user, application, state, transaction start (`tx_start`), transaction age, query age, wait event and query, with literals erased (`$1`). Look for `idle in transaction` sessions with an old `tx_age` (they hold locks and stop vacuum), long-running active queries, and many sessions waiting on the same `wait_event`.
2. **Capacity.** `analyze_db_health` with `health_type: connection,vacuum,replication`: connection use against `max_connections`, transaction ID wraparound, replication lag and inactive slots holding WAL.

Do not start with `get_top_queries`: its numbers add up since the last statistics reset and do not show what is happening now. Use it only afterwards, to explain a query found in step 1.

## Reading the evidence

- **One root blocks many sessions**: the incident is that session. Often a migration waiting for its own lock, or a transaction left open by an application.
- **Many active sessions, no lock waits, high `query_age`**: the database is overloaded; look at what those queries have in common.
- **Connections near the limit while few sessions hold a transaction**: the rest are idle, so a connection leak or a missing pooler, not a database problem.
- **Wraparound or replication alarms**: report them first; they can stop writes.

## Answer

- The root pid, its user and application, its query, how long its transaction has been open, and how many sessions it blocks.
- The action, for a person to take after checking what the session is doing. Write the command with the pid and the `tx_start` of the root, copied as they are from the open transactions of `analyze_locks`: together they name one transaction, so the command does nothing if that transaction is over when it is pasted, or if the pid belongs to another session by then.
  - While the root is `active`, cancel its query and keep the session:
    `SELECT pg_cancel_backend(pid) FROM pg_stat_activity WHERE pid = <pid> AND xact_start = '<tx_start>' AND backend_type = 'client backend';`
  - When the root is `idle in transaction`, or still holds the lock after the cancel, end the session, which rolls back its transaction:
    `SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE pid = <pid> AND xact_start = '<tx_start>' AND backend_type = 'client backend';`
  - Say that a result of zero rows means the transaction was already over, and that `analyze_locks` must then be read again.
  - If the root is not in the open transactions, or its `tx_start` is `\N`, give no command and say what is missing: a command with the pid alone could end another session.
- What to change so it does not come back (`idle_in_transaction_session_timeout`, `lock_timeout` on migrations, a pooler).

The MCP server is read-only and must stay so: never run `pg_cancel_backend` or `pg_terminate_backend` yourself, and never try to through `execute_sql`.
