---
name: pg-slow-query
description: Find why one PostgreSQL query is slow and propose the smallest fix (rewrite, ANALYZE, or one index) with its estimated cost before and after, using the tools of a PostgreSQL MCP server. Use when the user says a query is slow, asks to optimize or speed up a SELECT, pastes an EXPLAIN plan, or asks whether an index would help a query.
---

# Slow query

Explain why one query is slow and propose the smallest change that fixes it, proven by the planner's estimated cost.

The tools below come from one PostgreSQL MCP server, whatever name it is registered under (`execute_sql`, `explain_query`, `get_object_details`, `analyze_query_indexes`, `get_top_queries`). If several servers provide them, ask which database the query runs on before the first call.

## Steps

1. **Get the exact query.** If the user gives only a description, find the statement with `get_top_queries` (`sort_by: mean_time`) or ask for it. Keep the `$1` parameters: `explain_query` plans them generically.
2. **Read the tables.** `get_object_details` on each table of the query: row estimate, size, existing indexes, constraints. Note any index that already covers the filter or join columns.
3. **Read the plan.** `explain_query` with `analyze: false`. Look, in this order, for:
   - a Seq Scan on a large table that returns few rows;
   - estimated rows far from reality (off by 10× or more): stale statistics or correlated columns, not a missing index;
   - a Nested Loop whose inner side runs many times;
   - a Sort or Hash on many rows (risk of spilling to disk);
   - a filter that wraps the column in a function or a cast (`lower(email)`, `created_at::date`), which no plain index can serve.
4. **Real timings only with consent.** `analyze: true` runs the query on the database. Ask first when the query is expensive or the database is production.
5. **Test an index without creating it.** `analyze_query_indexes` with the query, then `explain_query` with `hypothetical_indexes` set to the candidate, and compare the total cost with step 3. Hypothetical indexes need the hypopg extension and cannot be combined with `analyze: true`: the comparison is of estimated costs, not of timings.

## Choosing the fix

Prefer, in this order:

1. **Rewrite the query** when the plan shows the cause: a function on an indexed column, `OR` across columns, `NOT IN` on a nullable column, `OFFSET` pagination over many rows, a missing join condition.
2. **`ANALYZE <table>`** when the row estimates are far off and the table changed a lot since its last analyze (`last_analyze`, `last_autoanalyze` in `pg_stat_user_tables`).
3. **One index**, only when the hypothetical cost drops clearly and the table is not write-heavy. Every index slows every write and takes space: say so. Put equality columns first, then the range or sort column.

Do not propose an index the planner does not use in the hypothetical plan.

## Answer

- The cause, in one sentence, quoting the plan node that shows it.
- The fix: the rewritten query, the `ANALYZE` statement, or the DDL with `CONCURRENTLY` (`CREATE INDEX CONCURRENTLY ...`), which does not block writes while it builds.
- Estimated total cost before and after, and what was not measured (real timings, write overhead).

The MCP server is read-only: give the DDL for a person to run. Never try to run it through `execute_sql`.
