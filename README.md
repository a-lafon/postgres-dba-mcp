<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/logo-mascot-dark.svg">
    <img alt="Postgres Steward" src="assets/logo/logo-mascot-light.svg" height="200">
  </picture>
</p>

<h1 align="center">Postgres Steward</h1>

<p align="center"><strong>The PostgreSQL MCP server you can point at production</strong></p>

<p align="center"><a href="https://glama.ai/mcp/servers/a-lafon/postgres-steward-mcp"><img alt="a-lafon/postgres-steward-mcp MCP server" src="https://glama.ai/mcp/servers/a-lafon/postgres-steward-mcp/badges/score.svg"></a></p>

<p align="center"><img alt="Three Claude Code questions during an incident on the Pagila sample database: analyze_locks finds an idle billing-api transaction that blocks an update on customer, and shows the queries with their literals erased (email = $1); asked for the row, execute_sql gets permission denied for table customer (SQLSTATE 42501) with a hint that gives the GRANT SELECT, and Claude answers that it cannot show it; explain_query with a hypothetical index shows the estimated cost of a query on rental dropping from 310.44 to 33.80" src="assets/demo.gif" width="860"></p>

Let Claude Code, Codex or any MCP client work on a production PostgreSQL database: explore the schema, run SQL, read query plans, test hypothetical indexes, find the slowest queries, see which session blocks which, and check the database's health.

What the agent may do is decided in PostgreSQL, not in a prompt. The [`role`](#read-only-role) command prints the script of a role that is granted no write privilege and `SELECT` on no table. You open whole tables one by one, knowing that what the agent reads there goes to the model provider. With [one role per person](#who-did-what), PostgreSQL's log says who ran what, and one person's access ends without touching anyone else's.

A Model Context Protocol server for one PostgreSQL database, with four optional [agent skills](#skills) that turn its tools into DBA workflows.

> On GitHub, this page follows the `main` branch, which can be ahead of the latest release. Each release keeps its own README on its tag: [releases](https://github.com/a-lafon/postgres-steward-mcp/releases).

## Four risks, and what holds each

An AI agent connected to a production database brings four risks. For each, the table says what PostgreSQL holds and what the server holds.

**Only PostgreSQL guarantees.** An agent that has a shell, as Claude Code and Codex do, can read the connection URI in its MCP configuration and run `psql` with it. Whatever the server checks, refuses or erases is then out of the way. The server column is a guard rail for the normal flow of tool calls, not a barrier. The PostgreSQL column holds in both cases.

| Risk | Held by PostgreSQL: what the role cannot do | Held by the server: the normal flow only |
|---|---|---|
| 1. The agent writes | The role that [`role`](#read-only-role) creates is granted no write privilege on any object. It keeps what PostgreSQL grants `PUBLIC`: temporary tables, and `CREATE` in schema `public` on PostgreSQL 14 and on clusters upgraded from it. | [Restricted mode](#security-model), on by default: one `SELECT`-like statement, parsed with PostgreSQL's own parser, the functions it names checked, inside a read-only transaction that is rolled back. |
| 2. The agent overloads the database | [`CONNECTION LIMIT 5`](#read-only-role) on the role. Its `statement_timeout` of 30 s is a default that a session can change. | [Timeouts](#security-model) on every transaction (statement, lock, idle in transaction), a pool of at most 5 connections, and [results capped](#output-format) in rows, bytes and cell length. |
| 3. The role has too many rights | The role holds what the [script](#read-only-role) grants: `CONNECT`, `pg_read_all_stats`, `SELECT` on sequences, and the tables opened with `--table`. | The [startup audit](#read-only-role) counts the tables the role reads and warns about superuser, write privileges, powerful memberships, grants to `PUBLIC` and `SECURITY DEFINER` functions. `--require-observer` refuses to start when the role reads a table. |
| 4. Production data leaves for the model provider | The observer role is granted `SELECT` on no table; grants to `PUBLIC`, memberships and `SECURITY DEFINER` functions can still reach rows ([the list](#what-remains-readable)). `--table` opens whole tables only ([Production data](#production-data)). | Literals and comments [erased](#query-texts) from the query texts the tools show. In restricted mode, the views of other sessions' query texts and the `SECURITY DEFINER` functions a statement names are [refused](#security-model). Some values remain readable: [the list](#what-remains-readable). |

Also:

- **Bounded, announced results.** Compact CSV with an explicit footer. Every result is capped in rows, bytes and cell length, and every cut is announced.
- **A restricted mode, on by default.** Each statement is parsed with PostgreSQL's own parser (libpg_query), the functions it names are checked, and it runs inside a read-only transaction; a function reached through a view, an operator or a cast is not checked.
- **One static Go binary** that starts in milliseconds.

## Tested

The integration tests run on every pull request, on PostgreSQL 14 to 18:

- **143 attack statements**, each refused in restricted mode with no side effect, as a read-only role and as a superuser ([testdata/safesql/attacks.sql](testdata/safesql/attacks.sql));
- **61 attempts** to bring planted values into a tool result, with the roles that `role` creates: each must end as its case states, the value stopped or appearing ([Production data](#production-data)).

## How it compares with other Postgres MCP servers

Features only, no measurements, read from each project's code or documentation at its latest release on 2026-12-11. "None found" means that a search of the code and the documentation found nothing, not that the feature is proven absent.

Postgres Steward is the choice for a team without a DBA that lets an AI agent work on one production PostgreSQL database: the DBA tools (plans, hypothetical indexes, slow queries, locks, health), a role that is granted no write privilege and only the tables you open, and a name on every session.

Choose pgEdge Postgres MCP for user accounts and tokens held by the server over HTTP. Choose DBHub or MCP Toolbox to reach MySQL, SQL Server or other databases from one server. Choose Microsoft postgres-mcp (preview, closed source) if the agent must write or bulk-load CSV files. For single sign-on, data masking or approval of writes, look at an access gateway that sits in front of the database, such as Bytebase, Teleport or hoop.dev: Postgres Steward does none of the three. @modelcontextprotocol/server-postgres is deprecated, and its read-only transaction can be ended by a `COMMIT` in the SQL.

| | Postgres Steward | [crystaldba/postgres-mcp](https://github.com/crystaldba/postgres-mcp) | [pgEdge Postgres MCP](https://github.com/pgEdge/pgedge-postgres-mcp) | [DBHub](https://github.com/bytebase/dbhub) | [MCP Toolbox](https://github.com/googleapis/mcp-toolbox) (`--prebuilt postgres`) |
|---|---|---|---|---|---|
| Version | 1.0.0 | 0.3.0 | 1.2.0 | 2.2.0 | 1.20.0 |
| Status | maintained | last release 0.3.0, May 2025; commits on `main` in November 2026 | maintained | maintained | maintained |
| License | MIT | MIT | PostgreSQL | MIT | Apache-2.0 |
| Databases | PostgreSQL | PostgreSQL | PostgreSQL | PostgreSQL, MySQL, SQL Server, SQLite and others | PostgreSQL, MySQL, Spanner and others |
| **On production** | | | | | |
| Read-only by default | yes | no (`--access-mode=restricted`) | yes (`allow_writes: false`) | no (`readonly = true` per tool) | no option, relies on the role |
| Read-only check | parser (libpg_query), function check, read-only transaction | parser (pglast), function allowlist, read-only transaction | read-only transaction, and a text guard its code calls "not a security boundary" | parser (libpg-query), function deny-list, read-only transaction | none |
| Script of a least-privilege role | yes, printed by `role`: no write privilege, no table | no, advice in the README | no, a recipe in the documentation that grants `SELECT` on all tables | no, advice in the documentation | none found |
| Checks what its own role may do | yes, at startup | none found | none found | none found | none found |
| Result size cap | rows, bytes and cell length, by default | none | 100 rows by default, 1000 at most | optional `max_rows` | none |
| **Who did what** | | | | | |
| Tells people apart | a name per person in `application_name`, or one PostgreSQL role per person | no, one shared URI | user accounts and tokens in the server (HTTP), over one shared database connection | no, one shared token (HTTP) | optional SQL comment with a user id the client supplies |
| Literals erased from the query texts its tools show | yes | none found | no such tool | no such tool | no |
| **DBA tools** | | | | | |
| EXPLAIN with hypothetical indexes | yes | yes | none found | no | no |
| Index recommendations | yes | yes | no | no | no |
| Top queries (`pg_stat_statements`) | yes | yes | no | no | yes |
| Lock analysis | yes | no | no | no | yes |
| Tools by default | 10 | 9 | 7 | 2 | 29 |

## What the model receives

`SELECT * FROM types`:

```
id,txt,empty,num,arr,iv,ts,bin
1,hello,"",532.10,"{1,2}",1 day 02:00:00,2026-03-02 10:14:00+00,\xdeadbeef
2,\N,\N,\N,\N,\N,\N,\N
-- 2 rows, 2 ms
```

Values keep their PostgreSQL text form, `NULL` (`\N`) stays distinct from an empty string, and the footer says how many rows came back and whether anything was cut. crystaldba/postgres-mcp 0.3.0 returns the same rows as Python `repr`, with no size limit ([MIGRATION.md](MIGRATION.md) has the details).

## Install

One command checks the database, registers the server with Claude Code, Codex, Copilot CLI and Gemini CLI, and installs the [skills](#skills):

```sh
npx -y postgres-steward-mcp setup
```

[Setup](#setup) says what it asks and what it writes.

<details>
<summary>Install the server only: npm, Homebrew, install script, Docker, release archive or Go</summary>

With npm (Node.js 18 or later; macOS, Linux and Windows on amd64, macOS and Linux also on arm64), there is nothing to install: `npx` downloads the binary of your platform and runs it.

```sh
npx -y postgres-steward-mcp --version
```

In the quick starts below, use `npx -y postgres-steward-mcp` wherever the command is `postgres-steward-mcp`.

With Homebrew (macOS and Linux):

```sh
brew install a-lafon/tap/postgres-steward-mcp
```

With the install script (macOS and Linux, amd64 and arm64): it downloads the release archive, checks it against `checksums.txt` and puts the binary in `~/.local/bin` (`POSTGRES_STEWARD_MCP_INSTALL_DIR` to change it, `POSTGRES_STEWARD_MCP_VERSION=v1.0.0` for a given release, 1.0.0 or later):

```sh
curl -fsSL https://raw.githubusercontent.com/a-lafon/postgres-steward-mcp/main/install.sh | sh
```

With Docker (linux/amd64 and linux/arm64, non-root, no shell):

```sh
docker run -i --rm -e DATABASE_URI ghcr.io/a-lafon/postgres-steward-mcp:latest
```

`localhost` in the URI then means the container itself: on Docker Desktop use `host.docker.internal`, on Linux `--network=host` (see below).

From a release archive, Windows included: download the archive for your system from the [releases page](https://github.com/a-lafon/postgres-steward-mcp/releases) (darwin, linux and windows on amd64; darwin and linux also on arm64), check it against `checksums.txt` (SHA-256), and put the `postgres-steward-mcp` binary on your `PATH`.

With the Go toolchain (Go 1.26 or later): `go install github.com/a-lafon/postgres-steward-mcp/cmd/postgres-steward-mcp@latest`.

The Linux binaries and the image parse SQL with the native PostgreSQL parser (about 20 MB at start). The macOS and Windows binaries, and a plain `go install`, use a WASM copy of it, which peaks near 300 MB of memory at start and hands it back afterwards. With a C compiler, `CGO_ENABLED=1 go install -tags pgquery_cgo,netgo,osusergo github.com/a-lafon/postgres-steward-mcp/cmd/postgres-steward-mcp@latest` builds the native one.

Check the install with `postgres-steward-mcp --version`. When the shell does not find it, `~/.local/bin` is not on your `PATH`: add it, or register the server with the full path.

</details>

## Setup

`setup` configures the server for you, in Claude Code, Codex, GitHub Copilot CLI and Gemini CLI, and asks only for what it cannot guess:

```
$ npx -y postgres-steward-mcp setup
Database URI (postgres://user@host:5432/db): postgres://steward_observer@db.example.com:5432/app
Password:
✓ Connected to PostgreSQL 17.6 as steward_observer
✓ Role steward_observer can only read
✓ PostgreSQL will show the server's sessions as postgres-steward-mcp/alice, after the system account; add ?application_name=<name> to the URI to choose the name
Configure Claude Code and Codex? [Y/n]
Store the password in ~/.pgpass? [Y/n]
Install the 4 DBA skills? [Y/n]
✓ Password stored in ~/.pgpass (readable by you only)
✓ Claude Code: server "postgres-steward" registered (npx -y postgres-steward-mcp@1.0.0)
✓ Claude Code: skills pg-incident, pg-index-audit, pg-migration-review, pg-slow-query in ~/.claude/skills
✓ Codex: server "postgres-steward" registered (npx -y postgres-steward-mcp@1.0.0)
✓ Codex: skills pg-incident, pg-index-audit, pg-migration-review, pg-slow-query in ~/.codex/skills
✓ Done. Restart Claude Code and Codex, then ask: "which queries cost the most on this database?"
```

Running it again updates the server entry, the version and the skills. For several databases, run it once per database with its own `--name`; the skills are shared.

| Flag | |
|---|---|
| `--client` | comma list of clients to configure, `claude`, `codex`, `copilot` and `gemini` (default: every one found) |
| `--name` | name of the server entry (default `postgres-steward`) |
| `--password-stdin` | read the password from standard input |
| `--inline` | keep the password in the client configuration, in plain text, instead of the pgpass file |
| `--no-skills` | register the server only |
| `--print` | register nothing: print the server entry and where the skills are, for any other client |
| `--yes` | accept every default without asking |

Where the password is:

- By default the client configurations, and the entry that `--print` prints, hold no password: the server reads it from the [pgpass file](#credentials-outside-the-uri), readable by you only. Keep that form, above all in a file that is committed or shared, such as a project-level `.mcp.json`.
- With `--inline`, or if you decline the pgpass file, the password is in the configuration or the printed entry, in plain text, and `setup` says so. Keep that for a machine where the pgpass file cannot be used, never for a file you commit.
- A password in `PGPASSWORD` is taken like one written in the URI, and stored the same way: a client started from a desktop or an IDE does not see that variable.
- Either way, an agent that has a shell and runs as you can read the password: what it can then do is decided by the [role](#read-only-role), so give the server a role that can only read.

### Any other client

For any other client, `--print` checks the database and stores the password like a normal run, then registers nothing and prints the entry instead, in the `mcpServers` form that most clients read (VS Code names the key `servers`):

```
$ npx -y postgres-steward-mcp setup --print postgres://steward_observer@db.example.com:5432/app
Password:
✓ Connected to PostgreSQL 17.6 as steward_observer
✓ Role steward_observer can only read
✓ PostgreSQL will show the server's sessions as postgres-steward-mcp/alice, after the system account; add ?application_name=<name> to the URI to choose the name
Store the password in ~/.pgpass? [Y/n]
✓ Password stored in ~/.pgpass (readable by you only)
✓ Nothing registered. Add this entry to the MCP configuration of your client:
{
  "mcpServers": {
    "postgres-steward": {
      "command": "npx",
      "args": [
        "-y",
        "postgres-steward-mcp@1.0.0"
      ],
      "env": {
        "DATABASE_URI": "postgres://steward_observer@db.example.com:5432/app"
      }
    }
  }
}
✓ Skills: copy each directory of https://github.com/a-lafon/postgres-steward-mcp/tree/v1.0.0/skills into the skills directory of your client, if it reads Agent Skills
```

With the Cursor CLI (`cursor-agent`), for example, put the entry in `~/.cursor/mcp.json`; `cursor-agent mcp list` then shows it.

With Claude Desktop, put the entry in `claude_desktop_config.json` (`~/Library/Application Support/Claude/` on macOS, `%APPDATA%\Claude\` on Windows), then quit Claude Desktop completely and start it again. `setup` copies no skills there.

Claude on the web (claude.ai) cannot start a local server. It only reaches a remote MCP server from Anthropic's cloud, over the public internet: that means exposing this server, and through it the database, which is not a setup this README describes.

### Details

<details>
<summary>What <code>setup</code> does, step by step</summary>

In order, `setup`:

1. connects to the database and checks the role, before writing anything: a wrong password or a refused option stops it there. It warns when the role can write to a table or create objects, when it is a superuser or holds a powerful built-in role, and when `pg_stat_statements` or `hypopg` is missing (some tools and skill steps then do not work);
2. configures every client whose command is on the `PATH` (`claude`, `codex`, `copilot`, `gemini`);
3. stores the password in the [pgpass file](#credentials-outside-the-uri) (`~/.pgpass`, `%APPDATA%\postgresql\pgpass.conf` on Windows, or `PGPASSFILE`), readable by you only, and checks that the server connects without a password in its URI. The client configurations then hold the URI without the password. The line goes first in the file, since the first matching line wins; a password given as `?password=` is moved there too, and a `PGPASSFILE` set when you run `setup` is recorded in the entry, because a client started from a desktop or an IDE does not inherit it;
4. registers the server through each client's own command (`claude mcp add -s user`, `codex mcp add`, `copilot mcp add`, `gemini mcp add -s user`). Started with `npx`, it registers `npx -y postgres-steward-mcp@<this version>`, so that the server and the skills stay the same version; started from an installed binary, it registers that binary's path;
5. copies the [skills](#skills) into `~/.claude/skills`, `~/.codex/skills`, `~/.copilot/skills` and `~/.gemini/skills` (`CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `COPILOT_HOME` move the first three; `GEMINI_CLI_HOME` stands for `~` in the last). It never replaces a skill directory of the same name that it did not write.

</details>

<details>
<summary>Gemini CLI: a URI with options, and trusted folders</summary>

Gemini CLI 0.71 keeps an environment value only up to its first `=`, so `setup` registers a URI with options such as `?sslmode=require` as the last argument of the server there, instead of `DATABASE_URI`. Gemini CLI passes its own environment to the server: a `DATABASE_URI` exported in the shell that starts Gemini CLI, and different from that argument, makes the server refuse to start rather than choose one. With a password in such a URI (`--inline`), or another value with a `=`, `setup` refuses, since an argument is visible to every local user in the process list: `--print` gives the entry to add to `~/.gemini/settings.json` by hand. Gemini CLI connects to no MCP server, user-level ones included, in a folder you have not trusted.

</details>

<details>
<summary>Without a terminal</summary>

Without a terminal, `setup` asks nothing: pass the URI as an argument, and the password in it or with `--password-stdin`:

```sh
printf '%s' "$PGPASSWORD" | npx -y postgres-steward-mcp setup --yes --password-stdin postgres://steward_observer@db.example.com:5432/app
```

</details>

`setup` takes a `postgres://` URI. For a service name, or a project-level `.mcp.json`, configure the client by hand as below.

## Skills

Four agent skills, in [`skills/`](skills), each a `SKILL.md` that the client loads only when a request matches it. They chain the server's tools in the order a DBA would and add the judgment the tools do not hold:

| Skill | Use it when | What it adds |
|---|---|---|
| [`pg-slow-query`](skills/pg-slow-query/SKILL.md) | one query is slow | reads the plan, tests an index with `hypothetical_indexes` before proposing it, prefers a rewrite or `ANALYZE` to a new index |
| [`pg-index-audit`](skills/pg-index-audit/SKILL.md) | which indexes to add or drop | checks how old the statistics are, keeps indexes that back a constraint or may serve replicas |
| [`pg-incident`](skills/pg-incident/SKILL.md) | the database is slow or blocked now | finds the root of a blocking chain, not its victims; gives the `pg_cancel_backend` or `pg_terminate_backend` command for a person to run, written for one transaction: it does nothing once that transaction is over |
| [`pg-migration-review`](skills/pg-migration-review/SKILL.md) | a migration is about to run in production | the lock each statement takes, the table sizes, the open transactions it would wait behind, and the safe rewrite |

`setup` installs them. By hand, copy each directory of `skills/` into your client's skills directory (`~/.claude/skills`, `~/.codex/skills`, `~/.copilot/skills`, `~/.gemini/skills`, …). They need this server to be configured; none of them writes to the database.

## Quick start with Claude Code

[`setup`](#setup) does what follows for you.

<details>
<summary>Register the server with Claude Code by hand: command, <code>.mcp.json</code>, connection options, Docker</summary>

Register the server with the database URI in its environment:

```sh
claude mcp add pg --env DATABASE_URI=postgres://steward_observer:secret@localhost:5432/app -- postgres-steward-mcp
```

Without an install, through npm:

```sh
claude mcp add pg --env DATABASE_URI=postgres://steward_observer:secret@localhost:5432/app -- npx -y postgres-steward-mcp
```

Or put it in `.mcp.json`:

```json
{
  "mcpServers": {
    "pg": {
      "command": "postgres-steward-mcp",
      "env": { "DATABASE_URI": "${DATABASE_URI}" }
    }
  }
}
```

The URI can also be the first argument (`postgres-steward-mcp postgres://...`). When both are given they must be the same: the server refuses to start when they differ. The server starts without connecting: the first tool call opens the connection.

Connection options in the URI (`sslmode`, `sslrootcert`, `connect_timeout`, …) are honoured, and so is `search_path`, which is applied to every transaction rather than sent at connection time, because a transaction pooler refuses it there. A server setting such as `timezone` is reported as ignored for the same reason. A misspelled TLS option is refused at startup instead: left alone it would read as a server setting, and the connection would fall back to an unchecked certificate.

Through Docker, `localhost` inside the container is the container itself, and the image does not rewrite it. On Docker Desktop use `host.docker.internal` in the URI; on Linux use `--network=host` or the address of the host on the bridge network.

```json
{
  "mcpServers": {
    "pg": {
      "command": "docker",
      "args": ["run", "-i", "--rm", "-e", "DATABASE_URI", "ghcr.io/a-lafon/postgres-steward-mcp:latest"],
      "env": { "DATABASE_URI": "postgres://steward_observer:secret@host.docker.internal:5432/app" }
    }
  }
}
```

</details>

## Quick start with Codex

[`setup`](#setup) does what follows for you.

<details>
<summary>Register the server with Codex by hand: command, <code>config.toml</code>, timeout</summary>

Register the server with the database URI in its environment:

```sh
codex mcp add pg --env DATABASE_URI=postgres://steward_observer:secret@localhost:5432/app -- postgres-steward-mcp
```

Or put it in `~/.codex/config.toml`:

```toml
[mcp_servers.pg]
command = "postgres-steward-mcp"
env = { DATABASE_URI = "postgres://steward_observer:secret@localhost:5432/app" }
```

Codex stops waiting for a tool after `tool_timeout_sec` (60 s by default). If you raise `--statement-timeout` above that, raise `tool_timeout_sec` in the same entry too.

</details>

## Several databases

One process serves one database. To use several, add one server entry per database (with [`setup`](#setup), run it once per database with `--name`). Each entry gets its own tools, so you can write permission rules per server. Use a read-only role everywhere, and `--access-mode=unrestricted` only where writes are intended.

<details>
<summary>Two entries, and permission rules per entry</summary>

```json
{
  "mcpServers": {
    "pg-prod": {
      "command": "postgres-steward-mcp",
      "env": { "DATABASE_URI": "${PROD_DATABASE_URI}" }
    },
    "pg-staging": {
      "command": "postgres-steward-mcp",
      "args": ["--access-mode=unrestricted"],
      "env": { "DATABASE_URI": "${STAGING_DATABASE_URI}" }
    }
  }
}
```

In Claude Code, permission rules name the server, so the two entries above can be treated differently. For example, in `.claude/settings.json`, allow every tool of `pg-prod` and ask before each `execute_sql` on `pg-staging`:

```json
{
  "permissions": {
    "allow": ["mcp__pg-prod"],
    "ask": ["mcp__pg-staging__execute_sql"]
  }
}
```

</details>

## Credentials outside the URI

You do not have to put the password in the URI or in `.mcp.json`. The driver (pgx) reads the standard libpq sources itself; this server adds no option for them.

<details>
<summary>pgpass file, <code>PGPASSWORD</code>, service file</summary>

A URI without a password, with the password read from `~/.pgpass` (or the file named by `PGPASSFILE`) or from `PGPASSWORD`:

```sh
DATABASE_URI=postgres://steward_observer@db.example.com:5432/app
```

A `~/.pgpass` line has the form `host:port:database:user:password`, and the file must not be readable by others (`chmod 600`). `PGPASSWORD=... postgres-steward-mcp` works the same way.

A named service from `pg_service.conf` (or the file named by `PGSERVICEFILE`):

```sh
DATABASE_URI="service=prod"
```

```ini
[prod]
host=db.example.com
port=5432
dbname=app
user=steward_observer
sslmode=verify-full
```

The password never appears in the server's log: the startup line shows `user@host:port/db` only.

</details>

## Read-only role

In `restricted` mode the server refuses writes, but the PostgreSQL role decides what the server can read and write. `postgres-steward-mcp role` prints the SQL script that creates that role. It never connects and runs nothing: review the script, then run it as a superuser, connected to the database the server will use.

```sh
postgres-steward-mcp role > role.sql                                                  # observer: no table
postgres-steward-mcp role --table public.orders --table public.accounts > role.sql   # observer and two whole tables
psql -v ON_ERROR_STOP=1 -d app -f role.sql
psql -d app -c '\password steward_observer'
```

The script runs in one transaction. It:

- creates the role (`--name`, default `steward_observer`) with `LOGIN`, no password (set it with `\password`), and `CONNECTION LIMIT 5`. The server opens up to 5 connections, so the limit must be 5 times the number of server instances that share the role; a session refused by the limit gets an error that says so;
- grants `CONNECT` on the current database;
- grants `pg_read_all_stats`. Removing that line is the strict setting: PostgreSQL then hides the query texts and session details of other roles, and slow-query analysis is lost (see below);
- grants `SELECT` on the existing sequences of every schema, and on the sequences that today's table owners create later, so that the sequence check of `analyze_db_health` can read `last_value`. A sequence is a counter, not table rows. It is one separate block; without it, the check reports `! <n> sequences not checked`. Run by a role that is not a superuser, as on a managed service, a grant that role may not give (a sequence, or the future sequences of an owner, that it has no right over) is skipped with a `NOTICE` naming it, and the rest of the script still runs;
- sets `default_transaction_read_only = on` and `statement_timeout = '30s'` for the role. These are defaults a session can change, not protections;
- sets `log_statement = 'all'` for the role, so that PostgreSQL logs every statement the role runs ([Who did what](#who-did-what)). Unlike the two defaults above, a session cannot change it. It is one separate block: remove it to log nothing more. Run by a role that may not set `log_statement`, it is skipped with a `WARNING`;
- with `--table schema.table`, repeatable, grants `USAGE` on the schema and `SELECT` on the whole table. Names are taken as the catalog writes them, case included. Column grants are not generated. On a table under row-level security the grant is not enough: the role is created `NOBYPASSRLS`, so it reads only the rows a policy opens to it, and none when no policy applies to it. The script creates no policy, and the startup log still counts the table among those the role reads.

It grants no write privilege of any kind.

| Level | What the role reads | What the tools keep |
|---|---|---|
| Observer (default) | No table rows. Like every role, the catalog: names, column defaults, `CHECK` constraints, view and function definitions, comments and partial-index predicates, which can hold literal values. The statistics views, and with `pg_read_all_stats` the statement texts of `pg_stat_statements`, which can hold literal values too. | `list_schemas`, `list_objects`, `get_object_details`, `get_top_queries`, `analyze_db_health`, `analyze_locks`. `execute_sql` and `explain_query` fail on a table with SQLSTATE 42501, the index advice cannot plan a query, and the index check reports the large btree indexes as `bloat not estimated`. |
| Open tables | Every row and column of the tables named with `--table`. | Plans and index advice on those tables too. What the tools read there is sent to the model provider. |
| Read everything | Every table, with `GRANT SELECT ON ALL TABLES IN SCHEMA` or `pg_read_all_data`. Not generated by `role`. | Everything. |

When a tool hits SQLSTATE 42501 on a table, the error adds the `GRANT SELECT ON <table> TO <role>` that would open it, and says that the rows of that table would then be sent to the model provider.

<details>
<summary>What the tools report without <code>pg_read_all_stats</code></summary>

Without `pg_read_all_stats`, `analyze_locks` still reports the pids, the locks and the chains, but the waits, states, transaction ages and query texts of other roles' sessions come back as `\N` and it says so in a `-- session details hidden: grant pg_read_all_stats to <role> …` line. From PostgreSQL 15 on, a `NOINHERIT` member of `pg_read_all_stats` reads nothing either, and is reported the same way; PostgreSQL 14 grants it on membership alone. Either way the line appears only when the report really hides something. In the same case, the open transactions that `analyze_locks` lists leave out the sessions of other roles and count them in a `-- <n> sessions of other roles not listed: grant pg_read_all_stats to <role> …` line, `analyze_db_health` reports the sessions whose state it cannot read instead of counting them as not idle in transaction, and `analyze_workload_indexes` counts the statement texts it cannot read instead of trying to plan them.

</details>

After the first connection the server logs on stderr what the role reads, `role steward_observer: reads 0 of 42 tables and views`, with the first five names when it reads some. It warns when the role:

- is a superuser, bypasses row-level security, or owns tables;
- belongs to `pg_read_all_data`, to `pg_write_all_data` or to a powerful built-in role (`pg_read_server_files`, `pg_write_server_files`, `pg_execute_server_program`, `pg_signal_backend`, `pg_maintain`, `pg_checkpoint`, `pg_create_subscription`, `rds_superuser`, `azure_pg_admin`);
- can write to a user table or view: `INSERT` or `UPDATE` on the table or on one column, `DELETE` or `TRUNCATE`, held by the role, by a role it is a member of, or by one it can switch to with `SET ROLE`. The warning names the first five. A membership in a role that only reads is no warning: the tables read through it are in the count above;
- can read user tables or views through a grant to `PUBLIC`, on the table or on a column;
- can execute `SECURITY DEFINER` functions, which run with their owner's rights. PostgreSQL grants `EXECUTE` on a new function to `PUBLIC` by default.

It also warns when PostgreSQL is newer than 18, the newest version whose built-in functions the restricted-mode denylist was checked against. When the audit itself fails, it logs `WARNING: role audit failed: <error>` once, and runs again with the next tool call.

With `--require-observer`, the server connects at startup instead of at the first call, and exits with code 1 when the role is a superuser or a member of `pg_read_all_data`, when it can read at least one user table or view, or when it cannot check. A table or view counts when the role, or a role it can switch to with `SET ROLE`, has `SELECT` on it or on one of its columns, with or without `USAGE` on its schema: `pg_stats` shows the most common values of every table the role may select from. The objects of an extension count too, except those every role or `pg_monitor` may read, such as the `pg_stat_statements` view.

## Who did what

PostgreSQL verifies one thing about a session: the role it logged in with. So there are two levels.

**Declared: the application name.** Every session of the server carries the application name `postgres-steward-mcp/<name>`. The name is the system account of whoever runs the server, or the `application_name` of the URI when it has one (`PGAPPNAME` works too):

```sh
DATABASE_URI="postgres://steward_observer@db.example.com:5432/app?application_name=alice"
```

It keeps letters, digits, `.`, `_` and `-`, any other character becomes `_`, and the whole is cut at 63 bytes. There is nothing to install and `setup` asks nothing: it prints the name. PostgreSQL shows it in `pg_stat_activity`, and so does whatever reads that view: `analyze_locks`, or Performance Insights on Amazon RDS. People who share one role are told apart, and `analyze_locks` lists the open transactions of the server that another person runs.

PostgreSQL does not check this name: whoever holds the credentials of the role can declare another one, with this server or with `psql`. It says whose agent ran a statement among people who do not lie about it. In a Docker container and with the [HTTP transports](#http-transport), the system account is the one the server runs as, not a person: give the name in the URI.

**Verified: one role per person.** Create one role per person, `role --name steward_alice`, each with its own password. PostgreSQL then verifies who connects. The role is in PostgreSQL's log wherever `log_line_prefix` has `%u`, in `pg_stat_activity` and in `pg_stat_statements`, and no client can declare another. `CONNECTION LIMIT 5` then holds per person.

To take one person's access away, as a superuser. Nobody else's role, password or configuration changes:

```sql
ALTER ROLE steward_alice NOLOGIN;  -- refuses new connections
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'steward_alice';  -- ends the open sessions
```

To open the same tables to several people, grant them to a group instead of passing `--table` for each person:

```sql
CREATE ROLE steward_finance NOLOGIN;
GRANT USAGE ON SCHEMA public TO steward_finance;
GRANT SELECT ON public.orders, public.invoices TO steward_finance;
GRANT steward_finance TO steward_alice, steward_bob;
```

The line the server logs at startup counts the tables the role reads through the group with the others.

**What PostgreSQL logs.** The script of [`role`](#read-only-role) sets `log_statement = 'all'` on the role: PostgreSQL writes every statement the role runs to its own log, whether it comes from the server or from any other client. A session cannot switch that off: `log_statement` is set by a superuser or, from PostgreSQL 15 on, by a role granted `SET` on that parameter, which the script does not grant. The server starts each transaction with a statement that holds its application name, so the log says who ran what even where `log_line_prefix` has no `%a`, as with the default of Amazon RDS (`%t:%r:%u@%d:[%p]:`):

```
LOG:  statement: begin read only
LOG:  execute <unnamed>: SELECT set_config('application_name', 'postgres-steward-mcp/alice', true),
	  set_config('statement_timeout', $1, true),
	  …
LOG:  execute <unnamed>: DECLARE steward_cursor NO SCROLL CURSOR FOR SELECT * FROM public.orders WHERE status = 'late'
```

The lines of one transaction share a process id (`%p`). The server's own reads of the catalog are logged with the rest.

That log holds the statements whole, values included. It is the log of your database: nothing of it is a tool result, and nothing of it goes to the model provider. For a role created before 1.0, run `ALTER ROLE <role> SET log_statement = 'all'` as a superuser.

## Production data

Every tool result is sent to the model provider. What can reach it depends first on what the role reads, which PostgreSQL enforces, then on what the server erases or refuses in its own outputs, which holds for the normal flow of tool calls only.

The role decides. [Read-only role](#read-only-role) describes the three access levels: observer (the default of `role`: `SELECT` on no table), open tables (`--table`: every row of those tables) and read everything (not generated). PostgreSQL holds the first two, except for the rows that other objects reach on the role's behalf: [What remains readable](#what-remains-readable).

The server, in its own outputs:

- erases every literal and comment from the query texts that `get_top_queries`, `analyze_locks` and `analyze_workload_indexes` show ([Query texts](#query-texts));
- in restricted mode, refuses the views and functions that return other sessions' query texts (`pg_stat_activity`, `pg_stat_statements`, `pg_stat_get_activity()`, …) in `execute_sql`, `explain_query` and the index tools;
- in restricted mode, refuses a `SECURITY DEFINER` function that a statement names, even when the statement is only planned, and a function name written as a field, which PostgreSQL runs as a call ([Security model](#security-model)).

**The proof.** An integration test, run on every pull request on PostgreSQL 14 to 18, plants sentinel values in table rows, in the schema and in the query texts of another session, creates the server's roles with `postgres-steward-mcp role`, and tries to bring each value into a tool result: through every tool that takes SQL or shows query texts, through the schema tools, and through `psql` with the role's credentials. Each case states whether its value must appear, and the test fails when one differs. On 2026-12-05, on PostgreSQL 17, of 61 attempts: 6 were stopped by PostgreSQL (permission denied), 16 refused by the server, 6 erased by the server; in 31 the value appeared through one of the channels listed below, and in 2 it came from a table opened on purpose. The corpus is built around those channels, so these counts are not a rate. Every case: [corpus.sql](cmd/postgres-steward-mcp/testdata/exposure/corpus.sql).

### What remains readable

Each item below is a case of the proof in which the value appears.

- **Query texts, outside the server.** `pg_read_all_stats`, which `role` grants, lets the role read every query text whole: through `psql` or any other client with the same credentials, and through `execute_sql` with `--access-mode=unrestricted`. Remove that grant for the strict setting: PostgreSQL then hides the texts of other roles, and slow-query analysis is lost.
- **Query texts under another name.** A view or a function built over `pg_stat_activity` or `pg_stat_statements` is not refused. The check knows the names of PostgreSQL's views and functions, and of the `pg_stat_monitor` and `pg_qualstats` extensions, only.
- **What erasure keeps.** Identifiers, quoted aliases and function names included; the shape of a query: the number of items of an `IN` list, and a minus sign in the texts of `pg_stat_activity`; the start of a text that `track_activity_query_size` cut, up to the token where it was cut.
- **Session details.** `analyze_locks` shows the user name and the `application_name` of each session as they are.
- **`SECURITY DEFINER` functions reached without being named.** A view, an operator, a cast, a row-level security policy or a wrapper function runs one without the statement naming it, so the check passes. A wrapper declared `IMMUTABLE` is evaluated by the planner: its value appears in a plain `explain_query` plan, and in an error of the index tools on a table the role reads. A function given to `--allow-function` passes too. A domain `CHECK` constraint and a parameter default run one the same way, outside the proof. The startup audit lists the `SECURITY DEFINER` functions the role can execute; PostgreSQL grants `EXECUTE` on them to `PUBLIC` until `REVOKE EXECUTE ON FUNCTION … FROM PUBLIC`.
- **Literals stored in the schema.** The schema tools show column defaults, `CHECK` constraints (validated or not), view definitions, comments and partial-index predicates, which every role reads in the catalog. Outside the proof, `execute_sql` reads more of the catalog that can hold literals: function bodies, row-level security policies, trigger `WHEN` conditions, and the settings of roles and databases (`ALTER ROLE … SET`). This list is not exhaustive.
- **Rights beyond the script.** A table or view granted to `PUBLIC`, a membership in a role that reads a table, `pg_read_all_data`: PostgreSQL lets the role read, the startup audit counts or warns, and `--require-observer` refuses to start.
- **Tables opened on purpose.** Every row of a table opened with `--table`, error messages included (`invalid input syntax for type integer: "<value>"`).

## Sensitive columns

`role --table` opens whole tables, and `role` generates no column grant. A column grant makes `EXPLAIN` fail as soon as a statement names a hidden column. On the test fixture, with `SELECT (id, plan, created_at)` granted on a table that also has `email`, `explain_query` fails with SQLSTATE 42501 on `SELECT id, email, plan, created_at FROM accounts WHERE id = 1`, as it does on any query that filters on `email`, and `SELECT *` fails in `execute_sql`. An ORM that selects every column gets the same error on most of its workload, which then cannot be explained or given index advice.

For a table with sensitive columns, two choices.

1. **Leave the table closed.** The observer still sees its columns, indexes, sizes, locks and the statements that use it, with literals erased. Plans and index advice fail on it with a permission error.
2. **Expose a view, owned by a role that can read the table, with only the columns the agent may see, and open the view.**

   ```sql
   -- run as the owner of app.accounts
   CREATE VIEW app.accounts_public AS SELECT id, plan, created_at FROM app.accounts;
   ```

   ```sh
   postgres-steward-mcp role --table app.accounts_public > role.sql
   ```

   What that implies, checked on the test fixture:

   - The role reads every row of the view, with the rights of the view's owner, and those rows go to the model provider. Leave `security_invoker` off (PostgreSQL 15 and later): with it, PostgreSQL checks the table's rights of the caller, and the view returns SQLSTATE 42501.
   - Statements on the table itself still fail with SQLSTATE 42501, in `execute_sql`, `explain_query` and the index tools. The workload of the application is written against the table, so the agent must rewrite a query against the view to read its plan. That plan scans the table, and `hypothetical_indexes` on the table work in it.
   - `analyze_query_indexes` does not look through the view: on a query over the view it finds no column to index.
   - The role now reads a view: the startup log counts it, and `--require-observer` refuses to start.
   - A column added to the table later stays out of the view: PostgreSQL expands the view's column list when the view is created.
   - The schema tools show the view's definition, literals included.

## Flags

Flags can come before or after the database URI, as `--name=value` or `--name value`.

<details>
<summary>Every flag and environment variable</summary>

| Flag | Default | Meaning |
|---|---|---|
| `--access-mode` | `restricted` | `restricted` (read-only, with the SQL checks) or `unrestricted` (`execute_sql` can modify the database) |
| `--transport` | `stdio` | `stdio`, `streamable-http`, or `sse` (deprecated) |
| `--tools` | `all` | Comma list of tool groups: `schema`, `query`, `explain`, `stats`, `health`, `index`, `locks`, or `all` |
| `--max-rows` | `100` | Default row limit of a result (at least 1, at most `--max-rows-limit`) |
| `--max-rows-limit` | `1000` | Highest `max_rows` a client may ask for |
| `--max-bytes` | `32768` | Size cap of one tool result in bytes (at least 1024) |
| `--max-cell` | `200` | Default longest cell in characters before it is shortened (at least 16, at most `--max-cell-limit`) |
| `--max-cell-limit` | `10000` | Highest `max_cell` a client may ask for |
| `--statement-timeout` | `30s` | Server-side timeout of every statement (a Go duration, above 0) |
| `--allow-function` | none | Function name or pattern to allow in restricted mode; repeatable, `schema.name` and `*` wildcards accepted |
| `--deny-function` | none | Function name or pattern to refuse in restricted mode; repeatable, same syntax |
| `--require-observer` | `false` | Connect at startup and refuse to start when the role can read a user table or view ([Read-only role](#read-only-role)) |
| `--host` | `127.0.0.1` | HTTP transports: address to bind |
| `--port` | `8000` | HTTP transports: port to listen on |
| `--allow-remote` | `false` | HTTP transports: allow binding a non-loopback address |
| `--allowed-hosts` | none | HTTP transports: extra `Host` values to accept (`host` or `host:port`, comma list) |
| `--allowed-origins` | none | HTTP transports: extra `Origin` values to accept (`scheme://host[:port]`, comma list) |
| `--sse-host` | none | Alias of `--host` (crystaldba compatibility) |
| `--sse-port` | none | Alias of `--port` (crystaldba compatibility) |
| `--version` | | Print `postgres-steward-mcp <version>` and exit |

Environment: `DATABASE_URI` (the connection string), plus the libpq variables the driver reads (`PGPASSWORD`, `PGPASSFILE`, `PGSERVICEFILE`, `PGSSLMODE`, and so on).

</details>

## Tools

Tools belong to a group, which `--tools` can switch off.

- `list_schemas` (schema): list the schemas with their owner, type and table count. A first line `-- 2 schemas not readable by <role>: a, b` names the listed schemas the role has no USAGE on.
- `list_objects` (schema): list the tables, views, sequences or extensions of a schema. Table row counts are planner estimates and start with `~`. A first line `-- 1 table not readable by <role>: t` names the listed tables or views the role cannot SELECT from (up to 5 names, then `…`).
- `get_object_details` (schema): show a table, view, sequence or extension in a compact form (columns, keys, indexes, constraints, triggers).
- `execute_sql` (query): run one SQL statement, read-only in restricted mode, with a bounded result.
- `explain_query` (explain): summarize the plan of a query, optionally with `analyze` (SELECT only), `verbose` text, or hypothetical indexes.
- `get_top_queries` (stats): rank the statements of the current database from `pg_stat_statements` by resources, total time or mean time. The query text is shown with its literals and comments erased (see [Query texts](#query-texts)). Without `pg_read_all_stats`, the query text of other roles is masked by PostgreSQL and the output says so.
- `analyze_db_health` (health): check indexes, connections, vacuum and dead rows, sequences, replication, cache hit rates and constraints, and report the problems only.
- `analyze_query_indexes` (index): recommend indexes for up to 10 given queries.
- `analyze_workload_indexes` (index): recommend indexes for the frequent slow statements of `pg_stat_statements`. The workload query lines are shown with their literals and comments erased.
- `analyze_locks` (locks): report the lock waits in progress of the current database, one row per blocked session and direct blocker, with the root of each chain, the lock and the durations. `waiting` is the age of the blocked statement, an upper bound on the wait, because PostgreSQL records no start time for a lock wait. It only reads; it never cancels or terminates a session. With nothing waiting it answers `-- no lock wait in progress`. A second table follows, under `-- open transactions, oldest first`: every session of the current database with an open transaction except the server's own (its role under its own application name; the server that another person runs under the same role is listed, see [Who did what](#who-did-what)), with its pid, user, application, state, transaction start (`tx_start`), transaction and query ages, wait event and query. A pid and its `tx_start` name one transaction: a command that carries both, as the `pg-incident` [skill](#skills) writes it, does nothing once that transaction is over. Query texts in both tables have their literals and comments erased. Without `pg_read_all_stats` it still reports the pids and the locks, but the durations, states and query texts of other roles' sessions come back as `\N`, and their open transactions are counted, not listed.

Hypothetical indexes and the index tools need the `hypopg` extension; `get_top_queries` and `analyze_workload_indexes` need `pg_stat_statements` (also listed in `shared_preload_libraries`).

## Output format

Tools return plain text, never structured JSON.

<details>
<summary>Tables, NULL, cut cells, footers, errors, with an example</summary>

- Tables are CSV with a header row. A field is quoted when it contains a comma or a double quote, has a leading or trailing space, or is empty.
- `NULL` is written `\N`. Newlines, carriage returns and tabs inside a value are written `\n`, `\r` and `\t`, so every record is one line.
- A cell longer than `--max-cell` characters is cut and ends with `…[+<n> chars]`; this includes `bytea` values (hex text). `execute_sql` accepts `max_cell` (default `--max-cell`, at most `--max-cell-limit`) and, when a cell is shortened, adds a footer line such as `-- 1 cell shortened (txt); pass max_cell (up to 10000) to read more`.
- A row larger than 64 MiB is refused with an error instead of being read: the driver holds a row whole before cutting its cells. Select a shorter expression, such as `left(col, 10000)`.
- A `tsvector` value is summarized as `[tsvector: <n> lexemes]` (`[tsvector: 1 lexeme]` for one). Select `col::text` to read its content.
- A pgvector `vector` or `halfvec` value is summarized as `[vector: <n> dims]`. Select `col::text` to read its content.
- Every table ends with a footer starting with `--` (`list_schemas` and `list_objects` may also start with one `--` note line, before the header): `-- 12 rows, 38 ms`, `-- 100 rows, truncated (more than 100), 38 ms`, or `-- 57 rows, truncated (32768-byte limit), 38 ms`. Truncated results add a line suggesting to refine the query. Statements with no rows end with their command tag (`-- UPDATE 3, 3 ms`).
- `explain_query` ends with a footer `-- plan, <duration>`, the wall time of the whole call.
- A result never exceeds `--max-bytes`, and rows never exceed `max_rows` (default `--max-rows`).
- Errors come back as a tool error (`isError: true`) whose text starts with `ERROR: `, followed by `(SQLSTATE <code>)`, `DETAIL:`, `HINT:` and `POSITION:` lines when Postgres provides them. A statement timeout, which Postgres reports without the limit, gets a `HINT:` naming `--statement-timeout` and how to bound the query. A permission error on a table (SQLSTATE 42501) gets a `HINT:` with the `GRANT SELECT` that would open it and says that its rows would then be sent to the model provider; a role at its `CONNECTION LIMIT` (SQLSTATE 53300) gets one saying the limit must be 5 times the number of server instances sharing the role.

Example:

```
id,name,created_at
1,account-1,2026-03-02 10:14:00+00
2,account-2,2026-03-02 10:14:00+00
-- 2 rows, 4 ms
```

</details>

## Query texts

`get_top_queries`, `analyze_locks` and `analyze_workload_indexes` show the text of queries that other sessions ran, read from `pg_stat_statements` and `pg_stat_activity`. `pg_stat_statements` replaces most constants by `$n` itself, but keeps the literals of utility statements (`ALTER ROLE … PASSWORD '…'`, `COPY (SELECT …) TO …`) and every comment; `pg_stat_activity` shows the text as the client sent it. Before showing a text, these tools pass it through PostgreSQL's own lexer (libpg_query): every constant (string in any quoting, number, bit string) is replaced by a `$n` placeholder numbered after the parameters the text already has, every comment is removed, and whitespace runs become one space. A plain string with a backslash before a quote (`'O\'Brien'`) reads differently when the session that ran it had `standard_conforming_strings` off, so the text is cut before that string and ends with `…`.

```
ALTER ROLE app PASSWORD 'hunter2'                             ->  ALTER ROLE app PASSWORD $1
SELECT * FROM users WHERE email = 'a@b.c' /* user=42 */       ->  SELECT * FROM users WHERE email = $1
SELECT * FROM users WHERE email = 'alice@exa   (cut)          ->  SELECT * FROM users WHERE email = …
```

- A text that `track_activity_query_size` cut inside a string, a quoted identifier, a dollar quote or a comment is kept up to the start of that token, followed by `…`.
- A text PostgreSQL masks as `<insufficient privilege>` is handled as before: counted, never planned.
- Quoted identifiers are kept: they name objects.

In restricted mode, `execute_sql`, `explain_query` and the index tools refuse the views that return these texts whole (see the security model below). This is what the server does to its own outputs. What a role can read is what PostgreSQL enforces: a role with `pg_read_all_stats` reads these texts whole through any other client, and through `execute_sql` in unrestricted mode. The schema tools are unchanged and show the literals stored in the schema: column defaults, `CHECK` constraints, view definitions, comments and partial-index predicates.

## Security model

Layers, from the outside in:

1. **The database role.** It decides what can be read. Use the read-only role above.
2. **A read-only transaction.** Every tool except `execute_sql` in unrestricted mode runs inside `BEGIN TRANSACTION READ ONLY`, which is always rolled back. Postgres itself refuses writes.
3. **The statement check (restricted mode).** `execute_sql` accepts exactly one statement of the kind `SELECT` (including `VALUES`, `TABLE` and `WITH ... SELECT`), `EXPLAIN` of one of those, or `SHOW`. It refuses `SELECT ... INTO`, row locking (`FOR UPDATE`), data-modifying `WITH`, transaction control, `SET`, `COPY` and everything else, and it says why. Statements travel to Postgres over the extended query protocol, which carries one statement per message, so a second statement cannot ride along on a call the check let through. It also refuses the relations and functions that return the query texts of other sessions, wherever they stand in the statement: `pg_stat_activity`, `pg_stat_statements`, `pg_stat_monitor*`, `pg_qualstats*`, `pg_stat_get_activity()` and `pg_stat_get_backend_activity()`. A statement that reads no query text from them, such as a count of sessions by state, is refused too. The refusal names the tools that answer what those relations are read for: `analyze_locks` for the lock waits and open transactions and `get_top_queries` for the statements, both with literals erased, and `analyze_db_health` for the count of sessions. `explain_query` and the index tools apply the same check to the SQL they are given. A refusal that `--access-mode=unrestricted` would have run names that flag, except for a function of the denylist below or one of those views: that mode is what denies them.
4. **A function denylist, on the names the statement writes.** The check reads every function name written in the statement: a call in the select list, in `FROM`, in a subquery, in a CTE or in an argument, and a name written as a field. SQL/JSON syntax such as `json_value(...)` or `json_array(...)` counts as a call of the function of that name, which PostgreSQL 16 and older run when a user created one. PostgreSQL reads `(expr).f` and `alias.f` as `f(expr)` when there is no field `f`, so such a name is looked up in `pg_proc` and refused when it reaches a function callable with one argument that this list or the gate below refuses; a real column of that name is refused with it, and reads without a table qualifier. This closes the bypass of crystaldba/postgres-mcp 0.3.0, which does not check function names in `FROM`, so a "read-only" call can run functions such as `pg_read_file` or `pg_advisory_lock` ([CVE-2026-85620](https://github.com/advisories/GHSA-cm87-gp55-7cgj)). A function the statement does not name, because an operator, a cast or a view reaches it, is not checked (see the limits below). The built-in list covers large objects (`lo_*`), `set_config`, advisory locks, `pg_notify`, backend cancel and terminate, server file reads (`pg_read_file`, `pg_ls_*`), replication slot and WAL control, statistics resets, index maintenance (`brin_summarize_*`, `gin_clean_pending_list`), planner statistics writes (`pg_restore_*_stats`, `pg_clear_*_stats`), `pg_upgrade` and `initdb` helpers, `dblink*`, `query_to_xml*`, `ts_rewrite`, `table_to_xml*`, `schema_to_xml*` and `database_to_xml*` (they read a relation named by a value, `pg_stat_activity` included), the SQL-string functions of `tablefunc` and `xml2` (`crosstab*`, `connectby`, `xpath_table`), and the file or HTTP functions of risky extensions. Every volatile function of `pg_catalog` in PostgreSQL 14 to 18 is either on this list or reviewed as safe, and a test fails on any new one.
5. **A gate on every other function (restricted mode).** A call that no rule above settles is resolved against `pg_proc`, in the transaction that is about to run or plan the statement, and refused when it reaches a function that PostgreSQL does not ship and that is either `SECURITY DEFINER`, or `VOLATILE` and cleared by no review.
   - A `SECURITY DEFINER` function runs with the rights of its owner, so it can return rows the server's role cannot read. It is refused whatever its volatility, in `execute_sql`, `explain_query` and the index tools, and even when the statement is only planned: the planner evaluates `STABLE` and `IMMUTABLE` calls with constant arguments, and the plan or an error message then carries their value. Pass `--allow-function` to call one.
   - A read-only transaction refuses SQL writes, but not what an extension does in C, in another session, or outside the database. So a `VOLATILE` function is refused when the statement runs it (a plain `EXPLAIN` does not). `IMMUTABLE` and `STABLE` functions pass, which keeps PostGIS, pgvector and your own read-only functions usable. A function left `VOLATILE`, the default of `CREATE FUNCTION`, is refused with a message naming it: declare it `STABLE` if it only reads, or pass `--allow-function`.
   - An aggregate that PostgreSQL does not ship is checked through the functions it runs as well: its transition and final functions, the combine, serial and deserial functions of a parallel plan, and the moving-aggregate ones of a window frame. The aggregate is refused when one of them is `SECURITY DEFINER`, or `VOLATILE` and cleared by no review, or when one is a built-in function that is not `IMMUTABLE`, which the name rules above never see behind the aggregate. The message names the function and the aggregate; pass `--allow-function` with the aggregate's name to call it once reviewed.
   - Resolution follows the search path, and since the overload the server picks depends on argument types the catalog query cannot know, a name is refused as soon as one function it can reach is refused: redefining a built-in name in a schema on the search path makes calls to that name refused, not allowed. Only a statement that calls a function no rule settled, or that writes a name as a field (`t.col`, `(expr).f`), pays for the lookup.
6. **Server-side limits.** Every transaction sets `statement_timeout` (`--statement-timeout`), `lock_timeout` (10 s) and `idle_in_transaction_session_timeout` (60 s). A pool of at most 5 connections is cleaned (`DISCARD ALL`, `hypopg_reset()`) when a connection returns to it, so session state does not leak from one call to the next.
7. **Bounded output.** Rows, bytes and cell length are capped (see Output format). A `SELECT` sent to `execute_sql` is read through a server-side cursor fetched `max_rows + 1` rows at a time, so Postgres computes no more rows than that and the statement is never rewritten to carry a `LIMIT`. The other tools bound their own queries.

`--allow-function` and `--deny-function` adjust both the denylist and the gate: a user deny pattern wins over a user allow pattern, which wins over the built-in list, which wins over the gate. An allowed pattern that re-enables a built-in denial is announced on stderr at startup.

What restricted mode does not protect against:

- **Reads.** Any table or column the role can read is readable. Use the role (see [Production data](#production-data) and [Sensitive columns](#sensitive-columns)).
- **Functions you vouch for.** The gate refuses a `VOLATILE` or `SECURITY DEFINER` function it does not know, but a function you declare `STABLE` is trusted on your word, and one you pass to `--allow-function` is trusted whatever it is, `SECURITY DEFINER` included. Mark `STABLE` only what reads.
- **Functions reached without being named.** A view's body, a row-level security policy, an operator, a cast, a domain `CHECK` constraint and a parameter default all run functions that the statement never names, so no check sees them, `SECURITY DEFINER` ones included; the same holds for a function that calls another, and for a `STABLE` function that calls a volatile one, since PostgreSQL refuses a direct write there but not an indirect side effect. Each case needs someone to have created that object in the database. PostgreSQL grants `EXECUTE` on a new function to `PUBLIC`, so the role can run these functions until `REVOKE EXECUTE ON FUNCTION … FROM PUBLIC` takes that right away.
- **Expensive queries.** A heavy but legal `SELECT` runs until `--statement-timeout`.
- **Unrestricted mode.** `--access-mode=unrestricted` lets `execute_sql` run any single statement with the role's rights and commits it. Truncation bounds what you read, not what runs: a statement that names a function is run to its end, so the database sees all of it and not only the rows you were shown. A statement whose function calls are hidden behind a view, an operator, a cast or a field (`alias.f`) stops at the rows that were fetched. The statement runs inside a transaction, so commands that refuse one (`VACUUM`, `CREATE INDEX CONCURRENTLY`, `REINDEX CONCURRENTLY`, `ALTER SYSTEM`, `CREATE DATABASE`) fail with "cannot run inside a transaction block", as they did in crystaldba/postgres-mcp 0.3.0. The server warns on stderr at startup.
- **The HTTP transports have no authentication** (see below).

## HTTP transport

`--transport=streamable-http` serves MCP on `http://<host>:<port>/mcp`. `--transport=sse` serves the deprecated SSE endpoint on `/sse` for crystaldba clients. By default the server binds `127.0.0.1:8000`.

```sh
postgres-steward-mcp --transport=streamable-http --port=8000 postgres://steward_observer@localhost:5432/app
```

There is no authentication. The server therefore:

- binds loopback only. A non-loopback `--host` is refused unless `--allow-remote` is given, and then a warning is logged;
- refuses a request whose `Host` header is not `localhost`, `127.0.0.1` or `[::1]` with the listening port, the bind host, or an `--allowed-hosts` entry (403);
- refuses a request whose `Origin` header is not `http://localhost:<port>`, `http://127.0.0.1:<port>`, `http://[::1]:<port>` or an `--allowed-origins` entry (403). Requests without `Origin` (native clients) pass;
- caps request bodies at 1 MiB.

<details>
<summary>In Docker</summary>

In Docker, the server must listen on all interfaces of the container, which needs `--host=0.0.0.0 --allow-remote`. Publish the port on the host loopback only, since anyone who can reach the port can use the database with this role:

```sh
docker run --rm -p 127.0.0.1:8000:8000 \
  -e DATABASE_URI=postgres://steward_observer:secret@host.docker.internal:5432/app \
  ghcr.io/a-lafon/postgres-steward-mcp:latest \
  --transport=streamable-http --host=0.0.0.0 --allow-remote --port=8000
```

On Linux, replace `host.docker.internal` by the address of the host on the bridge network, or run with `--network=host`. The `Host` header the client sends contains the host port, so the published host port must equal `--port` (`-p 8000:8000`). With a different mapping, such as `-p 9000:8000`, add `--allowed-hosts=localhost:9000`.

</details>

## Coming from crystaldba/postgres-mcp 0.3.0

The nine tools of [crystaldba/postgres-mcp](https://github.com/crystaldba/postgres-mcp) 0.3.0 keep their names and parameters, and `analyze_locks` is a tenth. Switching is one line of client configuration. [MIGRATION.md](MIGRATION.md) lists every difference you can observe.

## Coming from postgres-dba-mcp 0.4.x

postgres-dba-mcp 0.4.x is Postgres Steward under its former name. The tools, their parameters and the flags keep their names; [MIGRATION.md](MIGRATION.md#coming-from-postgres-dba-mcp-04x) lists what you install, type or match on that changes.

## Security policy and contributing

- Reporting a vulnerability: [SECURITY.md](SECURITY.md).
- Working on the code: [CONTRIBUTING.md](CONTRIBUTING.md).
- Maintained by one person on a best-effort basis; issues and pull requests are welcome.

## License

MIT, see [LICENSE](LICENSE). Some SQL is adapted from crystaldba/postgres-mcp (MIT, Crystal Corp.), part of it from PgHero (MIT, Andrew Kane); both licenses are reproduced in [NOTICE](NOTICE).
