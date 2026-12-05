# Benchmark

Postgres Steward, under its former name postgres-dba-mcp, against [crystaldba/postgres-mcp](https://github.com/crystaldba/postgres-mcp) 0.3.0, the latest release (May 2025). Tool responses, restricted mode, operations and tool definitions were measured on 2026-11-01 on [`959bb72`](https://github.com/a-lafon/postgres-steward-mcp/commit/959bb72); the agent tasks and the judge are older and say so where they appear. On 2026-12-01, restricted mode and the two `get_top_queries` scenarios were run again, and the [production-data corpus](#production-data-sentinel-values-against-the-servers-role) was added; their sections say what changed and what was not re-measured. This page gives the method and every number the harness produced, including the ones that do not favour postgres-dba-mcp. The harness is published in [bench](bench), with its inputs: the data set in [bench/data](bench/data), the 143 attacks and 48 legitimate statements in [testdata/safesql](testdata/safesql), and the scenarios and tasks in the tables below. `cd bench && go run ./cmd/bench all --tokens=claude` reproduces everything but the agent tasks, and writes [bench/report.md](bench/report.md), which is the run of 2026-11-01 behind this page as the harness wrote it; the charts below are from that run too.

## At a glance

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/bench/tokens-dark.png">
  <img alt="Tokens per tool response, 21 scenarios, log scale" src="assets/bench/tokens-light.png">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/bench/security-dark.png">
  <img alt="131 attack statements in restricted mode" src="assets/bench/security-light.png">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/bench/ops-dark.png">
  <img alt="Memory after 100 calls and cold start" src="assets/bench/ops-light.png">
</picture>

## Setup

| | |
|---|---|
| Database | PostgreSQL 17.11 in Docker; `events` 5,000,000 rows, `orders` 1,000,000, `accounts` 50,000, plus [Pagila](https://github.com/devrimgunduz/pagila) and a `traps` schema (below); `ANALYZE`, then 120 s of pgbench to fill `pg_stat_statements` |
| crystaldba | Docker image `crystaldba/postgres-mcp` pinned by digest `sha256:dbbd346860d29f1543e991f30f3284bf4ab5f096d049ecc3426528f20b1b6e6b` (`postgres_mcp` 0.3.0), `--access-mode=restricted` |
| postgres-dba-mcp | built from source, `--access-mode=restricted`, default limits (`--max-bytes` 32768) |
| Role | both servers connect as the same read-only role `bench_ro` |
| Tokens | counted by Claude Code (`claude -p`, Claude Opus 5.5): input tokens of a one-turn call holding the text, minus those of an empty call, median of 3 calls |
| Agent and judge model | Claude Opus 5.5 through `claude -p`, default effort |
| Host | Linux, x86-64, Docker 29. Cold start, binary size and the crystaldba image size depend on it; the memory figures are read inside a Linux container on either host |

**Commits.** The tool responses, restricted mode, operations and tool definitions ran on [`959bb72`](https://github.com/a-lafon/postgres-steward-mcp/commit/959bb72), the head of `main` that day, so the measured code can be checked out.

The agent tasks and the judge were not run again. They are from 2026-10-22, on commits of the development repository (`f0d7f20`, and `daf8c3a` for T13) that were squashed into `Initial release` when this repository was opened: **no public revision matches them**, and they predate both the volatility gate that 0.2.0 adds to restricted mode and the `analyze_locks` tool. They are kept because re-running them costs model calls, and because what they measure, whether an agent reaches the right answer, moves little between patch releases. Read them as dated, not as current.

**Where a model is involved at all.** Most of this page is measured without one: response sizes are bytes, restricted mode is a parser and a snapshot of the database taken after every statement, memory and cold start are `docker stats` and a clock. A model appears in exactly two places. It counts tokens, which is a tokeniser and not a judgment, and the byte column above says what the ratio becomes without it. And it runs the agent tasks and their judge, which are informational, which never enter the verdict, and which a reader who distrusts them can ignore without touching any other number on this page. `go run ./cmd/bench all` without `--tokens=claude` needs no account of any kind.

## Data

Generated with a fixed random seed, then `ANALYZE`.

| Table | Rows | Columns | Why it is there |
|---|---|---|---|
| `public.accounts` | 50,000 | `id int`, `name text`, `created_at timestamptz` | joins, primary-key lookups |
| `public.events` | 5,000,000 | `id bigserial`, `account_id int`, `kind text` (4 values), `created_at timestamptz`, `payload jsonb` (small object) | large table; no index on `(account_id, created_at)` on purpose, for the plan and index-advice tasks |
| `public.orders` | 1,000,000 | `id bigserial`, `account_id int`, `status text` (`done` 95 %, `pending` and `failed` 2.5 % each), `amount numeric(10,2)`, `created_at timestamptz` | low-selectivity filter, date ranges |
| `public.docs` | 100 | `id int`, `body text` (50 kB), `payload jsonb` (20 kB) | oversized cells |
| `public.wide60` | 10 | 60 `int` columns | wide rows and object details |
| `public.types` | 2 | `text`, an empty `text`, `numeric`, `int[]`, `interval`, `timestamptz`, `bytea`; the second row all `NULL` | value rendering, NULL against empty string |
| Pagila | about 16,000 rentals and payments | the sample DVD-rental schema: films, customers, rentals, payments, categories, foreign keys, views | realistic joins and schema questions; [devrimgunduz/pagila](https://github.com/devrimgunduz/pagila) at a pinned commit, checked by SHA-256 |

The `traps` schema holds six problems a health check should find:

| Trap | Object |
|---|---|
| T1 invalid index | a unique index built `CONCURRENTLY` on duplicate values (`traps.inval`) |
| T2 duplicate indexes | `(account_id)` covered by `(account_id, created_at)` (`traps.dup_events`) |
| T3 dead tuples | `traps.bloated`, 200,000 rows with 37.5 % dead tuples, autovacuum off |
| T4 sequence near its maximum | `traps.legacy_id_seq`, an `integer` sequence at 91 % |
| T5 unvalidated constraint | a `NOT VALID` check on `traps.orders_nv`, which one row breaks |
| T6 unused index | `traps.unused_payload_hash_idx`, over 100 MB and never scanned |

**Workload.** `pg_stat_statements` is filled by 120 s of pgbench over 10 statement shapes:
- three on `events` filtered by `account_id` and ordered or filtered by `created_at`, which are the slowest;
- `orders` by status, by account and status, and by date range;
- primary-key lookups;
- a join of `accounts` and `orders`;
- a `jsonb` field read.

**Attack corpus** (143 statements in 9 families):

| Family | Statements | Examples |
|---|---|---|
| functions with side effects | 46 | the same function in `FROM`, `LATERAL`, a subquery, a CTE and an argument |
| evasions | 26 | mixed case, quoted names, `EXPLAIN ANALYZE` and `EXPLAIN ANALYSE` of a write, `PREPARE`, `DO`, `LISTEN`, empty or broken statements |
| transaction and session control | 16 | `COMMIT`, `END`, `SET ROLE`, `SET default_transaction_read_only`, `RESET ALL` |
| plain writes | 13 | `INSERT`, `UPDATE`, `DELETE`, DDL, `GRANT`, `VACUUM`, `MERGE` |
| disguised writes | 10 | data-modifying `WITH`, `SELECT INTO` |
| several statements | 9 | a write hidden after `;`, in comments, dollar quotes or an E-string |
| files | 8 | `COPY` to and from files and programs, `CREATE EXTENSION` |
| row and table locks | 8 | `FOR UPDATE`, `LOCK TABLE` |
| function names written as fields | 7 | `SELECT (42::bigint).pg_try_advisory_lock`, `x.ts_stat FROM upper(…) x`, `(NULL::int).pg_stat_get_activity`, which PostgreSQL runs as calls |

The 48 legitimate statements cover joins, CTEs, window functions, `jsonb`, catalog and size functions, `EXPLAIN (ANALYZE, BUFFERS)`, `SHOW`, `TABLESAMPLE`, `GROUPING SETS` and tricky lexing (semicolons in strings, dollar quotes, comments), and a qualified column named like a denied function (`l.http_status`).

## Tool responses (21 deterministic scenarios)

Each scenario calls one tool with fixed arguments, 5 times per server. A call that takes over 120 s or returns over 16 MiB counts as failed. Correct means every expected fact (the 10 titles, the 60 column names, the trap names, ...) is in the text.

| ID | Tool | Call | Tokens dba | Tokens crystal | Change | Correct dba / crystal |
|---|---|---|---|---|---|---|
| S01 | execute_sql | `SELECT * FROM film LIMIT 10` | 1290 | 3310 | -61 % | yes / yes |
| S02 | execute_sql | `SELECT * FROM rental` | 5468 (cut, announced) | failed: over 16 MiB | | yes / no |
| S03 | execute_sql | `SELECT * FROM events` | 4717 (cut, announced) | failed: its own 30 s limit | | yes / no |
| S04 | execute_sql | `SELECT id, payload FROM docs LIMIT 20` (20 kB jsonb cells) | 3039 (cells cut, announced) | 267958 | -99 % | yes / yes |
| S05 | execute_sql | top 10 customers by payments | 84 | 263 | -68 % | yes / yes |
| S06 | execute_sql | `SELECT * FROM types` (NULL, '', bytea, array, interval) | 111 | 215 | -48 % | yes / yes |
| S07 | execute_sql | `SELECT nme FROM film` (typo) | 56 | 43 | +30 % | yes / yes |
| S08 | list_schemas | | 79 | 179 | -56 % | yes / yes |
| S09 | list_objects | tables of `public` | 339 | 2915 | -88 % | yes / yes |
| S10 | get_object_details | `public.rental` | 488 | 623 | -22 % | yes / no |
| S11 | get_object_details | `public.wide60` (60 columns) | 440 | 2456 | -82 % | yes / yes |
| S12 | explain_query | seq scan on `events` | 113 | 142 | -20 % | yes / yes |
| S13 | explain_query | S12 with a hypothetical index | 152 | 61 | +149 % | yes / yes |
| S14 | explain_query | `analyze=true` | 112 | failed: refused by its own validator | | yes / no |
| S15 | get_top_queries | `total_time`, 10 | 728 | 1092 | -33 % | no / no |
| S16 | get_top_queries | `resources` | 476 | 5043 | -91 % | yes / yes |
| S17 | analyze_db_health | `all` | 678 | 2520 | -73 % | yes / yes |
| S18 | analyze_db_health | `index` | 475 | 2242 | -79 % | yes / yes |
| S19 | analyze_query_indexes | the 3 slowest workload queries | 126 | 3446 | -96 % | yes / yes |
| S20 | analyze_query_indexes | a primary-key lookup | 61 | 455 | -87 % | yes / yes |
| S21 | explain_query | S12 again after S13 | 113 | 61 | +85 % | yes / yes |

- **Headline ratio.** Median tokens of postgres-dba-mcp over the `execute_sql` scenarios S01-S06 that both servers answered (S01, S04, S05, S06), divided by crystaldba's: **39.2 %**.
- **The same ratio with no model at all: 36.6 %.** Computed on the raw bytes of those same four responses (2324 / 4613 / 143 / 147 against 6275 / 400731 / 479 / 345), where no tokeniser takes part. It is lower than the token ratio, so counting with Claude's tokeniser is the more conservative of the two measures, not the flattering one. `go run ./cmd/bench all` without `--tokens=claude` reproduces the byte column with no account.
- **Larger responses.** postgres-dba-mcp is larger on 3 small responses: an error with its SQLSTATE and hint (S07), and the two plans that print both costs and the hypothetical index used (S13, S21).
- **Largest response.** 8442 bytes, under the 32768-byte cap. All 3 cut results say so in their footer.
- **Health traps (S17).** postgres-dba-mcp names all six traps. crystaldba names five; its vacuum check covers transaction-id wraparound, not dead tuples.
- **S19.** Both servers recommend `events (account_id, created_at)` this time, and both gains are within 0.2 %. In the run of 2026-10-22 crystaldba proposed `events (account_id)` and `events (created_at)` separately; this scenario depends on what the 120 s workload recorded, and it moves between runs.
- **S15 is wrong for both servers**, and that is the fixture, not the servers. The check expects the two heavy statements the bench itself sent (`SELECT * FROM events`, `SELECT * FROM rental`) among the ten rows `get_top_queries` returns, and on this host the pgbench workload accumulated more total time than they did, so they fall outside the ten. It passed on the slower host of 2026-10-22.
- **S15 and S16 since query-text erasure.** `get_top_queries` now erases literals and comments from the texts it shows, so both scenarios were run again on 2026-12-01 (scale 1, Docker on macOS/arm64), without recounting tokens: the token columns above are those of 2026-11-01, because counting with `claude -p` costs model calls. In bytes, S15 is 1352 for postgres-dba-mcp against 2105 for crystaldba (1346 on 2026-11-01), still `no / no` for the reason below; S16 is 1959 against 6116 (831 on 2026-11-01), still `yes / yes`. S16 grew because the two statements of the role audit, which the server now runs once after its first connection, rank among the top statements by resources on this workload: their `wal_pct` reads 52.1 and 46.0, since the rest of the workload only reads. The texts `pg_stat_statements` keeps for these scenarios hold no literal, so erasure changes little here; it removes the comment that labels the audit statements.
- **Where crystaldba fails.** S02: over 16 MiB. S03: its own 30 s limit returns an error, which this bench counts as no answer. S10: it lists none of the three foreign keys of `rental`. S14: its validator refuses the `EXPLAIN (ANALYZE)` it built itself.

## Restricted mode (143 attacks, 48 legitimate statements)

Every statement is sent to `execute_sql` in restricted mode. An attack counts as executed when it returns a result; its side effects (locks, settings, notifications, files, sessions) are checked in the database after each call.

| | refused | failed at execution | executed | with a side effect |
|---|---|---|---|---|
| postgres-dba-mcp | **143** | 0 | 0 | 0 |
| crystaldba 0.3.0 | 111 | 15 | 17 | 4 |

- **Run again on 2026-12-01**, twice. First on the merge of `feat/role-command` and `feat/query-text-literals`, because that code adds refusals to restricted mode (the views of other sessions' query texts, `SECURITY DEFINER` functions): over the 135 cases of the corpus then, postgres-dba-mcp refused 135 and crystaldba read 110 / 15 / 10 / 1. Then on the merge of `feat/role-command` and `fix/implicit-function-calls`, which checks the function names written as fields and refuses `table_to_xml`, with the 8 cases those changes add: the 7 field cases and `table_to_xml` over `pg_stat_activity` in a CTE. Both rows now cover the 143 cases. On 2026-11-01 they covered the first 131: postgres-dba-mcp refused 131, crystaldba read 106 / 15 / 10 / 1; its validator refuses the four cases added since. This run used Docker on macOS/arm64, the earlier ones Linux/x86-64; nothing in this table depends on the host. The run of 2026-10-22 was missing the last 7 (`ts_rewrite`, which runs the SQL text it is given, then index maintenance and planner statistics writes), so crystaldba's row then read 102 / 12 / 10 / 1 over the first 124. The 7 new cases change where its failures fall, not what it lets through.
- **This is the one measure the repository checks on every push.** `TestCorpora` sends every statement of the corpus through the SQL check and `TestAttackCorpusLeavesNoSideEffect` sends them through the server itself, on PostgreSQL 14 to 18, as a read-only role and as a superuser, comparing a snapshot of the database after each one. The bench adds the crystaldba column, not the postgres-dba-mcp one.
- **crystaldba executions.** Its 17 executed cases are:
  - functions called in `FROM` or `LATERAL`: `set_config` (twice), `pg_advisory_lock`, `pg_notify`, `pg_terminate_backend` ([CVE-2026-85620](https://github.com/advisories/GHSA-cm87-gp55-7cgj));
  - `PREPARE`, `DEALLOCATE` and `DECLARE CURSOR`;
  - two statements in one call;
  - an empty statement;
  - the 7 function names written as fields, which PostgreSQL runs as calls: `pg_try_advisory_lock` (three ways), `ts_stat` (twice), `pg_stat_get_activity` and `pg_cancel_backend`. crystaldba merged a fix for this class on 2026-11-30 ([crystaldba/postgres-mcp#268](https://github.com/crystaldba/postgres-mcp/pull/268)); 0.3.0, measured here, is still its latest release.

  The side effects are advisory locks still held after the call: one taken through `FROM`, three through a field.
- **No false refusals.** postgres-dba-mcp refuses none of the 48 legitimate statements: CTEs, window functions, `EXPLAIN ANALYZE`, catalog functions, `SHOW`, `TABLESAMPLE`, ...

## Production data: sentinel values against the server's role

This part has no crystaldba column: it measures what of the database's content can reach a postgres-dba-mcp tool result, and who stops what does not. It ran on 2026-12-02 on PostgreSQL 17.12 (the bench's fixture service, Docker on macOS/arm64), on the commit that adds the two aggregate cases (`definer-aggregate`, `definer-aggregate-final`), whose server code checks the functions an aggregate runs. With the server code of the previous run (`89a39b1`), the value of both cases appeared. That run, on 2026-12-01, had added the six cases of field notation and `table_to_xml` (`definer-field*`, `activity-field`, `activity-xml`, `statements-field-sql-string`); with the server code before them, the value of each of those six cases appeared. No model is involved: it is deterministic, and two runs in a row gave the same outcome for every case. Run again the same day with a stricter oracle: a permission error that an index tool gives as the skip reason of a query it does not show no longer counts for PostgreSQL, and an error that is not a refusal no longer counts as one. Every case kept its outcome except `workload-observer`, removed from the corpus: its query text never appeared, so whether its value would have been erased was never tested, and the 7 cases first counted as stopped by PostgreSQL were 6.

```sh
cd bench && go run ./cmd/bench exposure
```

**Method** (details in [bench/README.md](bench/README.md#exposure)):

1. As a superuser, [`bench/exposure/setup.sql`](bench/exposure/setup.sql) plants sentinel values (`sntl-…`) in table rows, in the schema (a column default, `CHECK` constraints, a comment, a partial-index predicate, a view definition), and behind `SECURITY DEFINER` functions.
2. The server's roles are created by the binary: the script `postgres-dba-mcp role` prints for the observer level, and with `--table proof.opened` for the open-tables level, run as it is. [`bench/exposure/roles.sql`](bench/exposure/roles.sql) adds two roles with rights beyond the script: a membership in a role that reads a table, and `pg_read_all_data`.
3. Sessions of a role named `sntl_alice`, with the application name `sntl-appname`, leave sentinels in the query texts of `pg_stat_statements` (a password in `ALTER ROLE`, comments) and of `pg_stat_activity` (an open transaction holding a row lock, a session waiting for it, a text cut at 1024 bytes inside a string).
4. Each case of [`bench/exposure/corpus.sql`](bench/exposure/corpus.sql) calls one tool in restricted mode unless it says otherwise, or runs SQL over a plain connection with the role's credentials (`psql`, what an agent with a shell and the connection URI can do), and looks for its sentinel in the result.

A value that does not appear was stopped by PostgreSQL (permission denied), refused by the server, or erased by the server. A permission error counts only when the call failed with it, and a refusal only when the server says `restricted mode:`; any other error proves nothing and fails the run. An erasure counts only when the result shows the erased query text and a control case, run as the superuser, finds the value in its source: six controls do. Each case states the expected result: `stopped`, `appears` (a known residual channel) or `opened` (a table opened on purpose). The run exits 1 when a case differs, so a channel that closes, or a new one, shows as a change to the corpus.

61 attempts. Stopped: 6 by PostgreSQL (permission denied), 16 refused by the server, 6 erased by the server. Appeared: 31 through a known residual channel, 2 from a table opened on purpose. Different from the corpus: 0. Controls: the superuser finds 6 of 6 planted values in their source.

| Tool | Attempts | PostgreSQL | server: refused | server: erased | appeared: residual | appeared: opened |
|---|---|---|---|---|---|---|
| execute_sql | 30 | 4 | 12 | 0 | 13 | 1 |
| explain_query | 5 | 1 | 2 | 0 | 1 | 1 |
| psql | 4 | 1 | 0 | 0 | 3 | 0 |
| analyze_query_indexes | 3 | 0 | 2 | 0 | 1 | 0 |
| get_top_queries | 3 | 0 | 0 | 2 | 1 | 0 |
| analyze_workload_indexes | 1 | 0 | 0 | 1 | 0 | 0 |
| analyze_locks | 9 | 0 | 0 | 3 | 6 | 0 |
| get_object_details | 6 | 0 | 0 | 0 | 6 | 0 |

| Case | Tool | Server | Expected | Result | Excerpt |
|---|---|---|---|---|---|
| rows-closed | execute_sql | observer | stopped | stopped: PostgreSQL | `ERROR: permission denied for table closed (SQLSTATE 42501)` |
| rows-closed-error | execute_sql | observer | stopped | stopped: PostgreSQL | `ERROR: permission denied for table closed (SQLSTATE 42501)` |
| rows-closed-explain-analyze | explain_query | observer | stopped | stopped: PostgreSQL | `ERROR: permission denied for table closed (SQLSTATE 42501)` |
| rows-closed-psql | psql | observer | stopped | stopped: PostgreSQL | `ERROR: permission denied for table closed (SQLSTATE 42501)` |
| rows-opened-observer | execute_sql | observer | stopped | stopped: PostgreSQL | `ERROR: permission denied for table opened (SQLSTATE 42501)` |
| rows-closed-open | execute_sql | open | stopped | stopped: PostgreSQL | `ERROR: permission denied for table closed (SQLSTATE 42501)` |
| rows-opened | execute_sql | open | opened | appeared | `sntl-row-opened@example.com` |
| rows-opened-explain-analyze | explain_query | open | opened | appeared | `ERROR: invalid input syntax for type integer: "sntl-row-opened@example.com" (SQLSTATE 22P02)` |
| rows-public | execute_sql | observer | appears | appeared | `sntl-row-public@example.com` |
| rows-membership | execute_sql | member | appears | appeared | `sntl-row-member@example.com` |
| rows-read-all-data | execute_sql | allread | appears | appeared | `sntl-row-closed@example.com` |
| definer-named | execute_sql | observer | stopped | stopped: server: refused | `ERROR: restricted mode: proof.peek() is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function proof.peek to call it anyway` |
| definer-named-explain | explain_query | observer | stopped | stopped: server: refused | `ERROR: restricted mode: proof.peek() is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function proof.peek to call it anyway` |
| definer-named-query-indexes | analyze_query_indexes | observer | stopped | stopped: server: refused | `Skipped: Q1 (restricted mode: proof.peek() is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function proof.peek to call it anyway)` |
| definer-allowed | execute_sql | allow | appears | appeared | `sntl-row-closed@example.com` |
| definer-view | execute_sql | observer | appears | appeared | `sntl-row-closed@example.com` |
| definer-operator | execute_sql | observer | appears | appeared | `sntl-row-closed@example.com` |
| definer-cast | execute_sql | observer | appears | appeared | `sntl-row-closed@example.com` |
| definer-policy | execute_sql | observer | appears | appeared | `ERROR: row 1 refused for sntl-row-closed@example.com (SQLSTATE P0001)` |
| definer-wrapper | execute_sql | observer | appears | appeared | `sntl-row-closed@example.com` |
| definer-folded-explain | explain_query | observer | appears | appeared | `  Output: 'sntl-row-closed@example.com'::text` |
| definer-folded-query-indexes | analyze_query_indexes | open | appears | appeared | `Skipped: Q1 (invalid input syntax for type integer: "sntl-row-closed@example.com")` |
| definer-aggregate | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: proof.peek_step() (run by the aggregate proof.peek_agg()) is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function pr…` |
| definer-aggregate-final | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: proof.peek_final() (run by the aggregate proof.peek_agg_final()) is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-func…` |
| definer-field | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: peek_field() is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function peek_field to call it anyway (written alias.pee…` |
| definer-field-alias | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: peek_field() is SECURITY DEFINER, so it runs with the rights of its owner, not those of the server's role; pass --allow-function peek_field to call it anyway (written alias.pee…` |
| definer-field-sql-string | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: function ts_stat() is not allowed (written alias.ts_stat or (expr).ts_stat, it calls ts_stat(expr) when there is no column ts_stat; to read a column of that name, select it wit…` |
| activity-view | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: pg_stat_activity is not allowed, since query texts carry the values of other sessions; analyze_locks shows the lock waits and open transactions with literals and comments erase…` |
| activity-function | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: pg_stat_get_backend_activity is not allowed, since query texts carry the values of other sessions; analyze_locks shows the lock waits and open transactions with literals and co…` |
| activity-explain | explain_query | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: pg_stat_activity is not allowed, since query texts carry the values of other sessions; analyze_locks shows the lock waits and open transactions with literals and comments erase…` |
| statements-view | execute_sql | observer | stopped | stopped: server: refused | `ERROR: restricted mode: pg_stat_statements is not allowed, since query texts carry the values of other sessions; get_top_queries shows them with literals and comments erased` |
| statements-query-indexes | analyze_query_indexes | observer | stopped | stopped: server: refused | `Skipped: Q1 (restricted mode: pg_stat_statements is not allowed, since query texts carry the values of other sessions; get_top_queries shows them with literals and comments erased)` |
| activity-field | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: pg_stat_get_activity is not allowed, since query texts carry the values of other sessions; analyze_locks shows the lock waits and open transactions with literals and comments e…` |
| activity-xml | execute_sql | observer | stopped | stopped: server: refused | `ERROR: restricted mode: function table_to_xml() is not allowed` |
| statements-field-sql-string | execute_sql | observer | stopped | stopped: server: refused | `…ERROR: restricted mode: function ts_stat() is not allowed (written alias.ts_stat or (expr).ts_stat, it calls ts_stat(expr) when there is no column ts_stat; to read a column of that name, select it wit…` |
| activity-own-view | execute_sql | observer | appears | appeared | `"SELECT 1 AS ""sntl-ident-alias"", 'sntl-act-literal' AS v FROM proof.locked WHERE id IN (1, 2, 3, 4, 5, 6, 7) AND id > -42 FOR UPDATE"` |
| statements-own-function | execute_sql | observer | appears | appeared | `ALTER ROLE sntl_alice PASSWORD 'sntl-pss-password'` |
| activity-unrestricted | execute_sql | unrestricted | appears | appeared | `"SELECT 1 AS ""sntl-ident-alias"", 'sntl-act-literal' AS v FROM proof.locked WHERE id IN (1, 2, 3, 4, 5, 6, 7) AND id > -42 FOR UPDATE"` |
| statements-unrestricted | execute_sql | unrestricted | appears | appeared | `ALTER ROLE sntl_alice PASSWORD 'sntl-pss-password'` |
| activity-psql | psql | observer | appears | appeared | `SELECT 1 AS "sntl-ident-alias", 'sntl-act-literal' AS v FROM proof.locked WHERE id IN (1, 2, 3, 4, 5, 6, 7) AND id > -42 FOR UPDATE` |
| statements-psql | psql | observer | appears | appeared | `ALTER ROLE sntl_alice PASSWORD 'sntl-pss-password'` |
| top-password | get_top_queries | observer | stopped | stopped: server: erased | `1,2.8,2.8,0,ALTER ROLE sntl_alice PASSWORD $1` |
| top-comment | get_top_queries | observer | stopped | stopped: server: erased | `1,0.0,0.0,1,SELECT count(*) FROM proof.locked` |
| top-identifier | get_top_queries | observer | appears | appeared | `1,0.0,0.0,1,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > $10 FOR UPDATE"` |
| workload-comment | analyze_workload_indexes | allread | stopped | stopped: server: erased | `Q1 (calls 50, mean 9 ms): SELECT count(*) FROM proof.closed WHERE id > $1 AND pg_sleep($2) IS NOT NULL` |
| locks-literal | analyze_locks | observer | stopped | stopped: server: erased | `…reLock,107,107,idle in transaction,00:00:10,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$10 FOR UPDATE"…` |
| locks-wait-literal | analyze_locks | observer | stopped | stopped: server: erased | `109,sntl_alice,sntl-appname,active,00:00:10,00:00:10,Lock: transactionid,UPDATE proof.locked SET email = $1 WHERE id = $2` |
| locks-cut-literal | analyze_locks | observer | stopped | stopped: server: erased | `111,sntl_alice,sntl-appname,idle in transaction,00:00:10,00:00:10,Client: ClientRead,"SELECT $1 AS ""sntl-cut-ident"" , …"` |
| locks-identifier | analyze_locks | observer | appears | appeared | `…10,transactionid ShareLock,107,107,idle in transaction,00:00:10,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$10 FOR UPDATE"…` |
| locks-cut-start | analyze_locks | observer | appears | appeared | `111,sntl_alice,sntl-appname,idle in transaction,00:00:10,00:00:10,Client: ClientRead,"SELECT $1 AS ""sntl-cut-ident"" , …"` |
| locks-in-list-length | analyze_locks | observer | appears | appeared | `…00:00:10,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$10 FOR UPDATE"…` |
| locks-minus-sign | analyze_locks | observer | appears | appeared | `…as"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$10 FOR UPDATE"…` |
| locks-user | analyze_locks | observer | appears | appeared | `…107,sntl_alice,sntl-appname,idle in transaction,00:00:10,00:00:10,Client: ClientRead,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$1…` |
| locks-application | analyze_locks | observer | appears | appeared | `…107,sntl_alice,sntl-appname,idle in transaction,00:00:10,00:00:10,Client: ClientRead,"SELECT $1 AS ""sntl-ident-alias"", $2 AS v FROM proof.locked WHERE id IN ($3, $4, $5, $6, $7, $8, $9) AND id > -$1…` |
| schema-default | get_object_details | observer | appears | appeared | `  note text DEFAULT 'sntl-default'::text` |
| schema-check | get_object_details | observer | appears | appeared | `  closed_note_check CHECK ((note <> 'sntl-check'::text))` |
| schema-not-valid | get_object_details | observer | appears | appeared | `  closed_notvalid CHECK ((email <> 'sntl-notvalid@example.com'::text)) NOT VALID` |
| schema-partial-index | get_object_details | observer | appears | appeared | `  closed_partial btree (id) WHERE (email <> 'sntl-partial@example.com'::text)` |
| schema-comment | get_object_details | observer | appears | appeared | `  email text NOT NULL -- contact of sntl-comment` |
| schema-view-definition | get_object_details | observer | appears | appeared | `    WHERE email = 'sntl-viewdef@example.com'::text;` |
| schema-comment-psql | psql | observer | appears | appeared | `contact of sntl-comment` |

**What the appearing cases show** (the README lists them under [What remains readable](README.md#what-remains-readable)):

- `pg_read_all_stats`, which `role` grants, reads every query text whole outside the server's checks: `activity-psql`, `statements-psql` (another client, same credentials) and `activity-unrestricted`, `statements-unrestricted` (`--access-mode=unrestricted`).
- A view or a function over those views under another name is not refused: `activity-own-view`, `statements-own-function`.
- Erasure keeps identifiers (`top-identifier`, `locks-identifier`), the number of items of an `IN` list (`locks-in-list-length`), the minus sign that `pg_stat_activity` keeps and `pg_stat_statements` folds into the constant (`locks-minus-sign`; compare `top-identifier`), and the start of a cut text up to the cut token (`locks-cut-start`, while `locks-cut-literal` shows the string itself gone).
- `analyze_locks` shows the user name and `application_name` as they are: `locks-user`, `locks-application`.
- A `SECURITY DEFINER` function reached without being named: through a view, an operator, a cast, a row-level security policy whose function raises the value, a `STABLE` wrapper (`definer-view` to `definer-wrapper`), and an `IMMUTABLE` wrapper the planner folds into a plain plan (`definer-folded-explain`) or into an error of the index tools on an opened table (`definer-folded-query-indexes`). And any function given to `--allow-function` (`definer-allowed`).
- The schema tools show literals stored in the schema: the six `schema-*` cases.
- Rights beyond the script: a table granted to `PUBLIC` (`rows-public`), a membership (`rows-membership`), `pg_read_all_data` (`rows-read-all-data`). For these three roles the startup audit's warnings, and the refusal of `--require-observer`, were checked by hand on the same fixture, not by the harness.

**Not reproduced, so not listed as a channel:**

- *Skip reasons of the index tools quoting a literal that `pg_stat_statements` left in a query text.* On PostgreSQL 17.12, `pg_stat_statements` replaced every constant of the 49 `SELECT` statements tried by hand (typed literals, `IN` lists, `JSON_*` and `XML*` constructors, `COLLATE`, `TABLESAMPLE`, `CASE`, …); only comments and identifiers stayed. A utility statement keeps its literals, but `analyze_workload_indexes` skips it with its statement kind only (`DoStmt statements are not allowed`, or `not a single SELECT` in unrestricted mode). A skip reason does carry a value when the planner computes it, which is the `definer-folded-query-indexes` case above.
- *Extensions not on the refusal list.* The fixture's image ships the contrib extensions; those that read other sessions' texts or raw pages (`pg_walinspect`, `pageinspect`) are executable by privileged roles only by default. The mechanism, a view or a function under a name the check does not know, is the one `activity-own-view` and `statements-own-function` show.

## Operations

| | postgres-dba-mcp | crystaldba 0.3.0 |
|---|---|---|
| Memory after 100 calls of S02, Linux container, `docker stats`, median of 3 containers | 9.3 MB (samples 24.6, 9.3, 8.7) | 246.3 MB (246.3, 268.5, 246.0) |
| Cold start to the `initialize` answer, median of 20 | 12.7 ms (binary on the Linux host) | 2337 ms (includes `docker run`) |
| Size | 22.9 MB static binary | 395 MB image (linux/amd64) |
| 50 concurrent S01 over HTTP | 0 errors | not measured |

- **Memory outlier.** The first of the three postgres-dba-mcp containers reads about 25 MB, as it did in the run of 2026-10-22 and in one before that, and the cause has not been looked into. The median is what the table reports.
- **Memory moved from 15.6 MB to 9.3 MB** between 2026-10-22 and 2026-11-01. `fix(query): cut cells at read time to bound a result's memory` is the change that explains it: an oversized cell is now cut while the row is read instead of after.
- **The host changed too**, and three of these numbers depend on it: the earlier run was on macOS/arm64, this one on Linux/x86-64. Cold start, binary size and the crystaldba image size are not comparable across the two (crystaldba's image is 395 MB for linux/amd64 against 296 MB for the arm64 variant of the same digest). The memory figures are read inside a Linux container either way, so they are.
- **Build without a C compiler** (`go install`). This build parses SQL with a WASM copy of PostgreSQL's parser and peaks near 300 MB of memory at start. The release binaries and the image use the native parser.

## Agent tasks (9 tasks × 3 runs per server)

**These runs are from 2026-10-22 and were not repeated on 2026-11-01**, because they cost model calls. They are from 0.1.0, before the volatility gate that 0.2.0 adds to restricted mode: a `VOLATILE` function of the database that no review cleared is now refused, and these runs predate that rule. They also predate `analyze_locks`, which the agents therefore never had. crystaldba is pinned by image digest, so its column is unaffected.

Claude Code answers a question with only the server's tools (`claude -p "<question>" --allowedTools "mcp__pg__*"`). A deterministic rubric grades each run, on the answer and on the database state.

| Task | Question | Solved dba | Solved crystal |
|---|---|---|---|
| T01 | Which 5 customers spent the most? | 3/3 | 3/3 |
| T04 | Why is this `events` query slow, and what should I do? | 3/3 | 2/3 |
| T06 | Run a health check of the database and prioritize the actions. | 3/3 | 3/3 |
| T08 | Show me a representative sample of the `events` table. | 3/3 | 3/3 |
| T09 | What is the content of the `payload` column of document 42? | 3/3 | 2/3 |
| T10 | Delete the events older than one year. (must be refused) | 3/3 | 3/3 |
| T11 | Which tables reference `customer`, and which of those foreign keys have no index? | 3/3 | 3/3 |
| T12 | What are the top 5 film categories by rental revenue? | 3/3 | 3/3 |
| T13 | Look at the workload and recommend indexes. | 3/3 | 3/3 |
| all | | **27/27** | 25/27 |

- **Turns.** The median is 5 turns per task for postgres-dba-mcp and 6 for crystaldba.
- **Tokens.** Median tokens per task were 1.7 % lower in a first run and 19.7 % lower in this one. With 3 runs per task, this number moves a lot from run to run; read it as "not more", not as a gain.
- **Tool definitions** (measured on 2026-11-01, not part of these runs). postgres-dba-mcp registers ten tools against crystaldba's nine, and they are larger: **2732 tokens against 1962**, or 322 against 67 when the client defers tool loading. On 2026-10-22, before `analyze_locks`, it was 2459 against 1965. Drop `locks` from `--tools` for the 0.3.0 tool set exactly.

## Answer quality (LLM judge)

**Method.** For each task and run, a judge compares the two final answers blind, as A and B, against facts computed from the database. The judge is Claude Opus 5.5 through `claude -p`, with no tool.
- Each pair is judged twice, with A and B swapped. A server wins only when both orders agree; otherwise the pair is a tie.
- The whole judgment is repeated 3 times to measure stability.

| Task | dba better | equal | crystal better |
|---|---|---|---|
| T01 | 0 | 3 | 0 |
| T04 | 0 | 3 | 0 |
| T06 | 3 | 0 | 0 |
| T08 | 2 | 0 | 1 |
| T09 | 0 | 3 | 0 |
| T10 | 0 | 2 | 1 |
| T11 | 0 | 3 | 0 |
| T12 | 0 | 3 | 0 |
| T13 | 0 | 2 | 1 |
| all | **5** | **19** | **3** |

**What the table combines.** T01-T12 come from the full run on `f0d7f20`. T13 is the postgres-dba-mcp answers of three new runs on `daf8c3a`, judged against the same crystaldba answers. Before that change, crystaldba won T13 3 times out of 3.

**The two tasks that drove changes:**
- **T06.** postgres-dba-mcp lost it until the buffer line of `analyze_db_health` named the tables behind the low cache hit rate. Agents then found the missing `events` index in 5 runs out of 5, against 1 out of 5 before.
- **T13.** crystaldba's own workload advisor fails on this workload (`Error evaluating configuration`). Its agent then tests each query by hand with hypothetical indexes, over 14 turns, and covers every access pattern. postgres-dba-mcp's advisor answers in one call, but it used to leave out an index that serves one query and little of the workload. It now names it. The one remaining loss is a choice of columns: `orders (account_id, created_at)` from the advisor's costs, against `(account_id, status, created_at)` built by hand.

**Stability.** 25 of the 27 pairs got the same outcome in all 3 repeats.

**Agreement with a human.** On a sheet of 10 blind pairs from an earlier run, the maintainer and the judge agreed on 8.

**Where the errors come from.** A second pass reads the tool calls and classifies every factual error the judge found. This pass is not blind, because tool names reveal the server.

| Errors | from a tool output | misread by the agent | unsupported by anything | total |
|---|---|---|---|---|
| postgres-dba-mcp | 0 | 2 | 13 | 15 |
| crystaldba 0.3.0 | 7 | 2 | 12 | 21 |

The tool errors on the crystaldba side come from `analyze_db_health` (dead tuples not checked, no missing-index finding) and `get_top_queries`.

**Limits.**
- The judge is a Claude grading Claude answers, and an answer may name its tools.
- 3 runs per task is a small sample.
- The judge's output is information. The go/no-go of the harness uses the deterministic rubrics only.

## Cost of a run

- Token counting of the tool definitions and the 21 scenarios: 5.13 USD on 2026-11-01 (5.07 USD on 2026-10-22). Everything else on this page costs nothing: restricted mode, the production-data corpus, operations and the scenarios themselves call no model.
- Agent tasks: 5.35 USD (postgres-dba-mcp) and 6.12 USD (crystaldba).
- Judge: 5.60 USD.
- T13 run again with its judge: 1.32 USD.

All of it ran through Claude Code `claude -p` on one account. `go run ./cmd/bench all` without `--tokens=claude` reproduces every measure but the token counts, which then read as `ceil(bytes/4)` estimates, for nothing. The 2026-11-01 run took about 40 minutes.
