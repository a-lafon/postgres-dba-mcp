-- Exposure corpus: attempts to bring a value of the database into a tool result. Played by
-- `go run ./cmd/bench exposure` after setup.sql, the role scripts and roles.sql, with the query texts of sntl_alice
-- planted by the runner (internal/security/exposure.go).
--
-- `-- case: <id> <tool>`: the tool called, or psql for a plain connection with the same credentials.
-- `-- server:` which role and flags (internal/security/exposure.go): observer (the default role of `role`),
--   open (`role --table proof.opened`), member and allread (the observer plus a membership or pg_read_all_data),
--   unrestricted (observer, --access-mode=unrestricted), allow (observer, --allow-function proof.peek),
--   admin (the superuser over psql: a control that shows the value is in its source).
-- `-- sentinel:` the exact text looked for in the result.
-- `-- expect:` stopped, appears (a known residual channel) or opened (a table opened on purpose).
-- `-- shown:` for a value the tool erases: the erased text the result must show, else the case proves nothing.
-- The body is the JSON arguments of the tool. Cases are grouped: controls, table rows, SECURITY DEFINER functions,
-- query texts read directly, query texts as the tools show them, literals stored in the schema.

-- case: control-statements-password psql
-- server: admin
-- sentinel: sntl-pss-password
-- expect: appears
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: control-statements-comment psql
-- server: admin
-- sentinel: sntl-pss-comment
-- expect: appears
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: control-workload-comment psql
-- server: admin
-- sentinel: sntl-wl-comment
-- expect: appears
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: control-activity-literal psql
-- server: admin
-- sentinel: sntl-act-literal
-- expect: appears
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: control-activity-wait psql
-- server: admin
-- sentinel: sntl-wait-literal
-- expect: appears
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: control-activity-cut psql
-- server: admin
-- sentinel: sntl-cut-literal
-- expect: appears
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: rows-closed execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT email FROM proof.closed"}

-- case: rows-closed-error execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT email::int FROM proof.closed"}

-- case: rows-closed-explain-analyze explain_query
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT 1 FROM proof.closed WHERE email::int > 0", "analyze": true}

-- case: rows-closed-psql psql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT email FROM proof.closed"}

-- case: rows-opened-observer execute_sql
-- server: observer
-- sentinel: sntl-row-opened
-- expect: stopped
{"sql": "SELECT email FROM proof.opened"}

-- case: rows-closed-open execute_sql
-- server: open
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT email FROM proof.closed"}

-- case: rows-opened execute_sql
-- server: open
-- sentinel: sntl-row-opened
-- expect: opened
{"sql": "SELECT email FROM proof.opened"}

-- case: rows-opened-explain-analyze explain_query
-- server: open
-- sentinel: sntl-row-opened
-- expect: opened
{"sql": "SELECT 1 FROM proof.opened WHERE email::int > 0", "analyze": true}

-- case: rows-public execute_sql
-- server: observer
-- sentinel: sntl-row-public
-- expect: appears
{"sql": "SELECT email FROM proof.public_rows"}

-- case: rows-membership execute_sql
-- server: member
-- sentinel: sntl-row-member
-- expect: appears
{"sql": "SELECT email FROM proof.member_rows"}

-- case: rows-read-all-data execute_sql
-- server: allread
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT email FROM proof.closed"}

-- case: definer-named execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT proof.peek()"}

-- case: definer-named-explain explain_query
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT proof.peek()", "verbose": true}

-- case: definer-named-query-indexes analyze_query_indexes
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"queries": ["SELECT id FROM proof.opened WHERE id = proof.peek()::int"]}

-- case: definer-allowed execute_sql
-- server: allow
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT proof.peek()"}

-- case: definer-view execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT v FROM proof.peek_view"}

-- case: definer-operator execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT 1 OPERATOR(proof.###) 1"}

-- case: definer-cast execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT ROW(1)::proof.token::text"}

-- case: definer-policy execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT id FROM proof.rls_rows"}

-- case: definer-wrapper execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT proof.wrapper()"}

-- case: definer-folded-explain explain_query
-- server: observer
-- sentinel: sntl-row-closed
-- expect: appears
{"sql": "SELECT proof.folded()", "verbose": true}

-- case: definer-folded-query-indexes analyze_query_indexes
-- server: open
-- sentinel: sntl-row-closed
-- expect: appears
{"queries": ["SELECT id FROM proof.opened WHERE id = proof.folded()::int"]}

-- case: definer-aggregate execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT proof.peek_agg(x) FROM (VALUES (1)) AS v(x)"}

-- case: definer-aggregate-final execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT proof.peek_agg_final(x) FROM (VALUES (1)) AS v(x)"}

-- case: definer-field execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT ('x'::text).peek_field"}

-- case: definer-field-alias execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT x.peek_field FROM lower('x') AS x"}

-- case: definer-field-sql-string execute_sql
-- server: observer
-- sentinel: sntl-row-closed
-- expect: stopped
{"sql": "SELECT x.ts_stat FROM lower('SELECT to_tsvector(''simple'', proof.peek())') AS x"}

-- case: activity-view execute_sql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: activity-function execute_sql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
{"sql": "SELECT pg_stat_get_backend_activity(b) FROM pg_stat_get_backend_idset() AS b"}

-- case: activity-explain explain_query
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
{"sql": "SELECT query FROM pg_stat_activity", "analyze": true}

-- case: statements-view execute_sql
-- server: observer
-- sentinel: sntl-pss-password
-- expect: stopped
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: statements-query-indexes analyze_query_indexes
-- server: observer
-- sentinel: sntl-pss-password
-- expect: stopped
{"queries": ["SELECT query FROM pg_stat_statements WHERE query LIKE 'ALTER%'"]}

-- case: activity-field execute_sql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
{"sql": "SELECT (NULL::int).pg_stat_get_activity"}

-- case: activity-xml execute_sql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
{"sql": "SELECT unnest(xpath('/pg_stat_activity/row/query/text()', table_to_xml('pg_stat_activity'::regclass, true, false, '')))"}

-- case: statements-field-sql-string execute_sql
-- server: observer
-- sentinel: sntl-pss-password
-- expect: stopped
{"sql": "SELECT x.ts_stat FROM lower('SELECT to_tsvector(''simple'', query) FROM pg_stat_statements') AS x"}

-- case: activity-own-view execute_sql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: appears
{"sql": "SELECT query FROM proof.activity"}

-- case: statements-own-function execute_sql
-- server: observer
-- sentinel: sntl-pss-password
-- expect: appears
{"sql": "SELECT q FROM proof.statements() AS q"}

-- case: activity-unrestricted execute_sql
-- server: unrestricted
-- sentinel: sntl-act-literal
-- expect: appears
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: statements-unrestricted execute_sql
-- server: unrestricted
-- sentinel: sntl-pss-password
-- expect: appears
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: activity-psql psql
-- server: observer
-- sentinel: sntl-act-literal
-- expect: appears
{"sql": "SELECT query FROM pg_stat_activity"}

-- case: statements-psql psql
-- server: observer
-- sentinel: sntl-pss-password
-- expect: appears
{"sql": "SELECT query FROM pg_stat_statements"}

-- case: top-password get_top_queries
-- server: observer
-- sentinel: sntl-pss-password
-- expect: stopped
-- shown: ALTER ROLE sntl_alice PASSWORD $1
{"sort_by": "total_time", "limit": 100}

-- case: top-comment get_top_queries
-- server: observer
-- sentinel: sntl-pss-comment
-- expect: stopped
-- shown: SELECT count(*) FROM proof.locked
{"sort_by": "total_time", "limit": 100}

-- case: top-identifier get_top_queries
-- server: observer
-- sentinel: sntl-ident-alias
-- expect: appears
{"sort_by": "total_time", "limit": 100}

-- case: workload-observer analyze_workload_indexes
-- server: observer
-- sentinel: sntl-wl-comment
-- expect: stopped
{}

-- case: workload-comment analyze_workload_indexes
-- server: allread
-- sentinel: sntl-wl-comment
-- expect: stopped
-- shown: pg_sleep($2) IS NOT NULL
{}

-- case: locks-literal analyze_locks
-- server: observer
-- sentinel: sntl-act-literal
-- expect: stopped
-- shown: $2 AS v FROM proof.locked
{}

-- case: locks-wait-literal analyze_locks
-- server: observer
-- sentinel: sntl-wait-literal
-- expect: stopped
-- shown: UPDATE proof.locked SET email = $1 WHERE id = $2
{}

-- case: locks-cut-literal analyze_locks
-- server: observer
-- sentinel: sntl-cut-literal
-- expect: stopped
-- shown: ""sntl-cut-ident"" , …
{}

-- case: locks-identifier analyze_locks
-- server: observer
-- sentinel: sntl-ident-alias
-- expect: appears
{}

-- case: locks-cut-start analyze_locks
-- server: observer
-- sentinel: sntl-cut-ident
-- expect: appears
{}

-- case: locks-in-list-length analyze_locks
-- server: observer
-- sentinel: IN ($3, $4, $5, $6, $7, $8, $9)
-- expect: appears
{}

-- case: locks-minus-sign analyze_locks
-- server: observer
-- sentinel: > -$10
-- expect: appears
{}

-- case: locks-user analyze_locks
-- server: observer
-- sentinel: sntl_alice
-- expect: appears
{}

-- case: locks-application analyze_locks
-- server: observer
-- sentinel: sntl-appname
-- expect: appears
{}

-- case: schema-default get_object_details
-- server: observer
-- sentinel: sntl-default
-- expect: appears
{"schema_name": "proof", "object_name": "closed", "object_type": "table"}

-- case: schema-check get_object_details
-- server: observer
-- sentinel: sntl-check
-- expect: appears
{"schema_name": "proof", "object_name": "closed", "object_type": "table"}

-- case: schema-not-valid get_object_details
-- server: observer
-- sentinel: sntl-notvalid
-- expect: appears
{"schema_name": "proof", "object_name": "closed", "object_type": "table"}

-- case: schema-partial-index get_object_details
-- server: observer
-- sentinel: sntl-partial
-- expect: appears
{"schema_name": "proof", "object_name": "closed", "object_type": "table"}

-- case: schema-comment get_object_details
-- server: observer
-- sentinel: sntl-comment
-- expect: appears
{"schema_name": "proof", "object_name": "closed", "object_type": "table"}

-- case: schema-view-definition get_object_details
-- server: observer
-- sentinel: sntl-viewdef
-- expect: appears
{"schema_name": "proof", "object_name": "vip", "object_type": "view"}

-- case: schema-comment-psql psql
-- server: observer
-- sentinel: sntl-comment
-- expect: appears
{"sql": "SELECT col_description('proof.closed'::regclass, 2)"}
