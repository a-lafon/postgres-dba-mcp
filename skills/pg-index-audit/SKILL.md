---
name: pg-index-audit
description: Audit the indexes of a PostgreSQL database with the tools of a PostgreSQL MCP server - which ones to add for the real workload and which ones to drop (unused, duplicate, invalid, bloated) - with the evidence for each and safe DDL. Use when the user asks for an index audit, which indexes are missing, unused or redundant, or how to reduce index bloat or write overhead.
---

# Index audit

Produce two short lists, indexes to add and indexes to drop, each item with its evidence and the DDL to apply.

The tools below come from one PostgreSQL MCP server, whatever name it is registered under. If several servers provide them, ask which database to audit before the first call.

## Steps

1. **How old are the statistics?** Every usage count below starts at the last statistics reset. Read it first, with two `execute_sql` calls (the tool runs one statement per call):
   ```sql
   SELECT stats_reset FROM pg_stat_database WHERE datname = current_database();
   ```
   ```sql
   SELECT stats_reset FROM pg_stat_statements_info;  -- PostgreSQL 14 and later
   ```
   Statistics younger than a full business cycle (often a week or a month) cannot prove an index is unused: say so and lower every "drop" to "watch".
2. **Indexes to drop.** `analyze_db_health` with `health_type: index` reports invalid, duplicate, bloated and rarely used indexes.
3. **The workload.** `get_top_queries` with `sort_by: resources` lists the statements that weigh the most.
4. **Indexes to add.** `analyze_workload_indexes` proposes indexes for that workload. For a candidate on one hot query, confirm it with `explain_query` and `hypothetical_indexes`.

Steps 3 and 4 need pg_stat_statements, and step 4 needs hypopg. When one is missing, the tool says how to install it: report that line, and finish the audit with what is available.

## Before recommending a drop

Keep an index, whatever its scan count, when:

- it backs a primary key, a unique constraint or an exclusion constraint (`get_object_details` shows the constraints);
- the database has replicas: scans served by a replica are not counted on the primary, so an index can look unused here and be essential there. Ask whether read traffic goes to replicas;
- it serves a rare but critical job (month-end report, yearly batch) that the statistics window may not cover.

For two duplicate indexes, keep the one whose leading columns cover the other, and the one that backs a constraint.

An invalid index (left by a failed `CREATE INDEX CONCURRENTLY`) is dropped and rebuilt, not just dropped, unless nothing needs it.

## Before recommending an add

- Every index slows every `INSERT`, `UPDATE` and `DELETE` on its table. On a write-heavy table, recommend only indexes that serve a top query.
- Prefer one composite index serving several queries over several single-column ones.

## Answer

Two tables, "Add" and "Drop", each row with: the index, the evidence (scan count and statistics age, query and cost before and after), and the DDL with `CONCURRENTLY` (`CREATE INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY`). Then one line on what the audit could not see (replicas, statistics younger than the business cycle).

The MCP server is read-only: give the DDL for a person to run. Never try to run it through `execute_sql`.
