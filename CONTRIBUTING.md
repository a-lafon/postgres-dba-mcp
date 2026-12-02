# Contributing

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Where help is welcome

- Bug reports with the tool call and what it returned: the bug template asks for them. A bypass of restricted mode goes through [SECURITY.md](SECURITY.md), never a public issue.
- Documentation: a sentence of the README or MIGRATION.md that is wrong or unclear is a bug, and so is a missing setup note for an MCP client.
- A new PostgreSQL major (see below) and reviews of the function denylist.
- Feature requests that start from a problem met with a real database.

Likely declined: changing the parameters of the nine tools, which stay those of crystaldba/postgres-mcp 0.3.0 so that switching remains one line of configuration, and anything that lets restricted mode write. Open an issue before a large pull request.

## Where the truth is

`README.md` describes what the server does, and `MIGRATION.md` every difference a user of crystaldba/postgres-mcp 0.3.0 can observe. The tests are the executable reference: unit tests next to the code, integration tests against the Docker fixture. A change of behavior updates the tests and these two documents in the same pull request.

## Commands

```sh
docker compose up -d --build --wait        # test fixture: Postgres on localhost:25432, PgBouncer on 26432 (PG_MAJOR=14..18, default 17)
gofmt -l .                                 # must print nothing
golangci-lint run                          # v2, standard linters (govet = go vet) plus gosec, integration files included (.golangci.yml)
go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...   # known vulnerabilities in the code paths used
go test -race ./...                        # unit tests, no Docker
go test -race -tags integration -p 1 ./...  # integration tests against the fixture, one package at a time
docker compose down -v                     # stop the fixture
go test -parallel 4 -run '^FuzzSafeSQL$' -fuzz '^FuzzSafeSQL$' -fuzztime 40m ./internal/safesql   # see below
```

`scripts/setup-clients.sh` checks `setup` against the real Gemini CLI, Copilot CLI and Cursor CLI in Docker, without an account and without a host port; CI does not run it, since it installs their latest releases. Run it after a change to `internal/setup` or a new release of one of them.

CI runs the same commands; `go.mod` pins the Go toolchain, so a stdlib fix means bumping its `toolchain` line. Integration tests read the connection strings of the fixture from `internal/testpg`; they fail, not skip, when the fixture is down.

## Fuzzing

`internal/safesql` and `internal/format` hold fuzz targets for the code that reads text nobody here wrote: the statements `pg_stat_statements` returns, and the values the server sends back. CI does not fuzz; a plain `go test` replays their seeds, which for `FuzzSafeSQL` are both corpora of `testdata/safesql`. Run a target with `-fuzz` by hand after touching the rewrite, the policy check, the reference walkers or the renderer. `-parallel` caps the workers, which default to one per core: each `FuzzSafeSQL` worker holds its own WASM parser, so the default saturates the machine and the target runs at a few hundred executions per second either way. An input that fails is written to the package's `testdata/fuzz`; commit it, and `go test` replays it from then on.

## Benchmark

`bench/` is the harness behind `BENCHMARK.md`: a separate Go module, so its dependencies never reach the server's. CI vets and unit-tests it like the server; the levels below need Docker and are run by hand.

```sh
cd bench
go run ./cmd/bench all                   # the 21 scenarios, the attack corpus, the exposure corpus, memory and cold start, no model account
go run ./cmd/bench all --tokens=claude   # the same with exact token counts, through the claude CLI, for a few USD
```

`bench/README.md` says what each level measures and which ones need a model. Two things to know before running it:

- **A run writes to `bench/results/<run-id>/`, which `.gitignore` covers on purpose.** Those files carry the working directory, session identifiers and the slash commands of the account that produced them. Never force them into a commit.
- **`bench report` overwrites the tracked `bench/report.md`.** Commit it only together with the `BENCHMARK.md` numbers it belongs to, and keep its header saying which run it is and what that run predates.

A number in `README.md` or `BENCHMARK.md` is the output of a run on a commit of this repository. Changing what a tool prints makes the scenario numbers stale; say so in the pull request rather than leaving them to be found.

## Adding a tool

1. Create a package under `internal/` with a `// Package <name> ...` comment. One package per tool or per family of tools.
2. Expose `Register(*server.Registry)`, which calls `r.Add(server.Tool{...})` for each tool: group, title, definition with an explicit input schema (arrays declare `items`), and a handler that returns text or an error. Tools return text only: no `structuredContent`, no `outputSchema`.
3. Compute a Go struct in the handler and render it in a `render.go` that uses only `internal/format`. Output is English, numbers use a decimal point, and every result is bounded (`--max-rows`, `--max-bytes`, `--max-cell`) and ends with the footer.
4. Put diagnostic SQL in embedded `.sql` files. For each file taken from crystaldba, add a line to `NOTICE`.
5. Add one `Register` line to `registerTools` in `cmd/postgres-steward-mcp/tools.go`.
6. Write the tests: unit tests next to the code (tables with `t.Run`, test data in `testdata/`), and integration tests behind the `integration` build tag, against the fixture. A seed file `testdata/seed/NN_<change>.sql` creates objects in its own schema, never in `public`.
7. Add the tool to the README (tools section) and, if it differs from crystaldba 0.3.0, to `MIGRATION.md`. `go test ./cmd/postgres-steward-mcp` fails when a registered tool or flag is missing from the README.

Rules that apply everywhere: wrap errors with context and test them with `errors.Is` / `errors.As`; `ctx context.Context` is the first parameter of anything doing I/O; a doc comment on every exported identifier; no connection state outside `internal/db`; no mock of the database.

## A new PostgreSQL major

Add it to the CI matrix and raise `newestTestedMajor` in `internal/db/audit.go` (a unit test compares the two). `TestCatalogVolatileClassified` (`internal/safesql`) then names every volatile function of `pg_catalog` that is neither denied nor reviewed. Run each one in a `BEGIN READ ONLY` transaction as a superuser, then either add it to `builtinDeny` in `internal/safesql/denylist.go` with a case in `testdata/safesql/attacks.sql`, or add it to `testdata/safesql/catalog_volatile.txt` with the reason it is safe.

## Clearing an extension function

A `VOLATILE` function an extension owns is refused in restricted mode until it is listed in `reviewedVolatile` (`internal/safesql/reviewed.go`). Before adding one, install the extension on a throwaway server, call the function inside `BEGIN TRANSACTION READ ONLY; … ROLLBACK;`, and then check that nothing survived: no committed row, no file on the server, no effect on another session or backend, no background worker, no reset statistics. Run `DISCARD ALL` and `SELECT hypopg_reset()` too, the two statements the pool issues when a connection goes back, and confirm the state they are supposed to clear is really gone — `hypopg_hide_index` is listed as an example of a function that survives both. A function that only computes or only reads is cleared; anything else stays out.

## Package map

One line per package under `cmd/` and `internal/`. `cmd/postgres-steward-mcp/docs_test.go` checks that every directory holding Go files appears here.

| Package | Owns |
|---|---|
| `cmd/postgres-steward-mcp` | The binary: `main`, version, the `setup` and `role` dispatch, the `--require-observer` check, the transport choice, and `tools.go`, the list of tool packages to register. |
| `internal/config` | The command line and environment turned into a validated `Config`. |
| `internal/db` | The only holder of a database connection: a lazy bounded pool, the read-only and read-write transaction runners, session settings, connection cleanup and the role audit, with the count of tables the role reads. |
| `internal/explain` | The `explain_query` tool: plan summary, verbose plan, hypothetical indexes, always in a rolled-back read-only transaction, through the function gate in restricted mode. |
| `internal/format` | Compact bounded text output: CSV tables with a footer, unit helpers (size, count, duration, percent) and error text. |
| `internal/health` | The `analyze_db_health` tool: seven independent checks plus dead rows, reported as problems only. |
| `internal/httpx` | The HTTP transports (streamable HTTP and SSE) behind the Host and Origin guard. |
| `internal/hypo` | Hypothetical indexes through hypopg, EXPLAIN with generic plans, plan parsing and index size estimates, shared by `explain` and `indexadv`. |
| `internal/indexadv` | The `analyze_query_indexes` and `analyze_workload_indexes` tools: workload intake through the check and the function gate, candidate indexes, greedy search on hypothetical-index costs, rendering. |
| `internal/locks` | The `analyze_locks` tool: one snapshot of the lock waits in progress, with the root of each blocking chain resolved in Go. |
| `internal/query` | The `execute_sql` tool: one statement per call, checked in restricted mode and passed through the function gate, read through a server-side cursor. |
| `internal/safesql` | The SQL check behind restricted mode: parse, statement kinds, function denylist and policy, classification. It needs no database, except `Gate`, which resolves the undecided function calls against `pg_proc`. |
| `internal/schema` | The schema tools `list_schemas`, `list_objects` and `get_object_details`. |
| `internal/setup` | The `setup` subcommand: checks the URI and the role, stores the password in the pgpass file, registers the server with Claude Code, Codex, Copilot CLI and Gemini CLI through their own CLI (or prints the entry with `--print`), and copies the skills of `skills/`. |
| `internal/role` | The `role` subcommand: prints the SQL script of the server's role, observer or with whole tables opened. It never connects. |
| `internal/server` | The MCP plumbing shared by every tool: the registry, argument decoding, error conversion, annotations and the per-call log line. |
| `internal/stats` | The tools reading server statistics, such as `get_top_queries`. |
| `internal/testpg` | Connection strings of the Docker fixture and throwaway databases for integration tests. |

## Releasing

A release is cut by pushing a tag `v*`. `.github/workflows/release.yml` then runs, in this order:

1. the tests, then a goreleaser snapshot build with the smoke test of the binary, the image and the npm packages (`scripts/smoke-initialize.sh`). Nothing is published yet;
2. `scripts/release-preflight.sh`, which fails while one of the six npm packages is missing or the image on GHCR is not public;
3. `goreleaser release --clean`: the GitHub release, the image on GHCR and the Homebrew cask;
4. the MCP Registry, which verifies ownership by reading the image on GHCR;
5. the six npm packages that `scripts/npm-pack.sh` builds from `dist/` (`postgres-steward-mcp` and its five platform packages), through trusted publishing, with no token.

From step 3 on, running the job again does not repair a failure: the GitHub release exists, and the MCP Registry and npm take a version once. A registry step that failed can be run by hand from a checkout of the tag (`mcp-publisher login github`, then `mcp-publisher publish`). Anything else ships as the next patch version.

Before a tag:

- `server.json` carries the version of the tag, in `version` and in the image identifier. The workflow checks it first.
- `goreleaser release --snapshot --clean` passes locally. It publishes nothing.
- Each of the six npm packages names this repository and `release.yml` as its trusted publisher on npmjs.com, with "npm publish" allowed. npm discards a new trusted publisher that has not published within 2 days, so add one the day of a release.
- Private vulnerability reporting is enabled in the repository settings.

### First release under a new name

npm and GHCR hold nothing under a new name, and the workflow cannot create it. npm accepts a trusted publisher only on a package that exists. GHCR creates a package private, and it stays private until someone changes it by hand. The pre-flight of step 2 stops the release while either is missing. Do this once, in this order, before pushing the tag:

1. Rename the repository first when it takes the new name too: the trusted publishers on npm, the source label of the image and `server.json` all name it.
2. Build everything locally, which publishes nothing:

   ```sh
   goreleaser release --snapshot --clean && scripts/npm-pack.sh dist/npm
   ```

3. Publish the six npm packages by hand, the launcher last, under a dist-tag of their own. They carry the pre-release version of the snapshot; the release then moves `latest` to its own version.

   ```sh
   for dir in dist/npm/postgres-steward-mcp-* dist/npm/postgres-steward-mcp; do
     npm publish "./$dir" --access public --tag bootstrap
   done
   ```

4. On npmjs.com, add the trusted publisher to each of the six packages, the day of the tag.
5. Push one image of the snapshot, which creates the package on GHCR:

   ```sh
   docker login ghcr.io # with a token that has write:packages
   docker push "$(docker image ls --format '{{.Repository}}:{{.Tag}}' ghcr.io/a-lafon/postgres-steward-mcp | grep -- '-amd64$' | head -n 1)"
   ```

6. In the settings of that package on GitHub, change its visibility to public, which cannot be undone. Under "Manage Actions access", check that this repository has the Write role and add it when it is missing: without it the workflow cannot push the image of the release.
7. Run the pre-flight. It must print nothing and exit with 0:

   ```sh
   scripts/release-preflight.sh ghcr.io/a-lafon/postgres-steward-mcp $(ls dist/npm)
   ```

8. Push the tag.
9. Once the release is out, deprecate the six bootstrap versions on npm (`npm deprecate <package>@<snapshot version> "use the release"`) and delete the snapshot image in the settings of the GHCR package.

The pre-flight does not see everything: it cannot tell whether a trusted publisher is configured, nor whether the workflow may push to the GHCR package. Steps 4 and 6 are checked by hand.
