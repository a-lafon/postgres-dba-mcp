package role

import (
	"bytes"
	"strings"
	"testing"
)

func run(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := Run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestObserverScript(t *testing.T) {
	code, out, errOut := run()
	if code != 0 || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"BEGIN;\n",
		"CREATE ROLE steward_observer LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS\n  CONNECTION LIMIT 5;\n",
		"CONNECTION LIMIT is 5 times the number of server\n-- instances",
		"\\password steward_observer",
		"format('GRANT CONNECT ON DATABASE %I TO steward_observer', current_database())",
		"-- Remove this block for the strict setting",
		"\n  GRANT pg_read_all_stats TO steward_observer;\nEXCEPTION WHEN insufficient_privilege THEN\n  RAISE WARNING 'pg_read_all_stats not granted: %;",
		"-- Defaults a session can change, not protections",
		"\nALTER ROLE steward_observer SET default_transaction_read_only = on;\n",
		"\nALTER ROLE steward_observer SET statement_timeout = '30s';\n",
		"\n  ALTER ROLE steward_observer SET log_statement = 'all';\nEXCEPTION WHEN insufficient_privilege THEN\n  RAISE WARNING 'log_statement not set: %;",
		"format('GRANT SELECT ON SEQUENCE %s TO steward_observer', s)",
		"EXCEPTION WHEN insufficient_privilege THEN",
		"ALTER DEFAULT PRIVILEGES FOR ROLE %I GRANT SELECT ON SEQUENCES TO steward_observer",
		"column defaults, CHECK\n-- constraints",
		"\nCOMMIT;\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("script lacks %q:\n%s", want, out)
		}
	}
	// No password, no table, no write privilege of any kind.
	for _, bad := range []string{"PASSWORD", "ON TABLE", "USAGE ON SCHEMA", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "CREATE ON", "pg_read_all_data", "pg_write"} {
		if strings.Contains(out, bad) {
			t.Errorf("observer script holds %q:\n%s", bad, out)
		}
	}
}

func TestOpenTables(t *testing.T) {
	code, out, _ := run("--name", "agent_ro", "--table", "public.orders", "--table=app.Line Items", "--table", "public.accounts", "--table", "public.orders")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	want := `-- Opened tables: the role reads every row and column of these tables, and the tools send
-- what they read to the model provider. explain_query and the index advice work on them.
GRANT USAGE ON SCHEMA "public" TO agent_ro;
GRANT USAGE ON SCHEMA "app" TO agent_ro;
GRANT SELECT ON TABLE "public"."orders" TO agent_ro;
GRANT SELECT ON TABLE "app"."Line Items" TO agent_ro;
GRANT SELECT ON TABLE "public"."accounts" TO agent_ro;

COMMIT;
`
	if !strings.HasSuffix(out, want) {
		t.Errorf("script ends with:\n%s\nwant:\n%s", out[strings.LastIndex(out, "-- A role that"):], want)
	}
	if !strings.HasPrefix(out, "-- Role of postgres-steward-mcp, observer with 3 table(s) opened.\n") {
		t.Errorf("header: %q", out[:80])
	}
}

func TestArgs(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"--table", "orders"}, `error: invalid value "orders" for flag -table: "orders" is not schema.table` + "\n"},
		{[]string{"--table", "a.b.c"}, `error: invalid value "a.b.c" for flag -table: "a.b.c" is not schema.table` + "\n"},
		{[]string{"--name", "Bad-Name"}, `error: --name: "Bad-Name": use lower-case letters, digits and _, starting with a letter or _` + "\n"},
		{[]string{"postgres://x"}, `error: unexpected argument "postgres://x"` + "\n"},
	}
	for _, tt := range tests {
		code, out, errOut := run(tt.args...)
		if code != 2 || out != "" || errOut != tt.want {
			t.Errorf("%v: code %d, stdout %q, stderr %q, want %q", tt.args, code, out, errOut, tt.want)
		}
	}
	code, out, _ := run("--help")
	if code != 0 || out != Usage {
		t.Errorf("--help: code %d, stdout %q", code, out)
	}
}
