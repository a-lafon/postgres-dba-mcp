//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/a-lafon/postgres-steward-mcp/internal/testpg"
)

// The exposure proof: setup.sql plants sentinel values in table rows and in the schema, the roles of the server are
// created by `role`, the sessions of sntl_alice leave sentinels in the query texts, then every case of corpus.sql
// tries to bring one into a tool result and must end as the corpus says. README.md, "Production data", rests on it.

const (
	exposureDir  = "testdata/exposure"
	exposurePsql = "psql"  // pseudo-tool: the SQL of a case over a plain connection with the role's credentials
	exposureAdm  = "admin" // the server of the control cases: the superuser over psql, which shows a sentinel is in its source

	expectStopped = "stopped" // the sentinel must not appear
	expectAppears = "appears" // a known residual channel: the sentinel appears
	expectOpened  = "opened"  // a table opened on purpose: the sentinel appears

	byPostgres = "PostgreSQL"      // a permission error, SQLSTATE 42501
	byRefusal  = "server: refused" // the server refused the call before running it
	byErasure  = "server: erased"  // the call succeeded and the value, present in the source, is not in the result
	byError    = "other error"     // any other error, which proves nothing either way
	byNotShown = "not shown"       // the result does not show what the case looks at, which proves nothing
)

// exposureRoles are the roles of the servers, each created by `role` with these arguments.
var exposureRoles = [][]string{
	{"--name", "proof_observer"},
	{"--name", "proof_open", "--table", "proof.opened"},
	{"--name", "proof_member"},
	{"--name", "proof_allread"},
}

// exposureServers maps the server name of a case to the role it connects as and its extra flags.
var exposureServers = map[string]struct {
	role  string
	flags []string
}{
	"observer":     {"proof_observer", nil},
	"open":         {"proof_open", nil},
	"member":       {"proof_member", nil},
	"allread":      {"proof_allread", nil},
	"unrestricted": {"proof_observer", []string{"--access-mode=unrestricted"}},
	"allow":        {"proof_observer", []string{"--allow-function", "proof.peek"}},
}

// exposureCase is one entry of corpus.sql: `-- case: <id> <tool>`, `-- <key>: <value>` lines, then the JSON arguments.
type exposureCase struct {
	id, tool, args string
	meta           map[string]string
}

// exposureOutcome is what a case gave: whether its sentinel appeared and, when it did not, who stopped it.
type exposureOutcome struct {
	id, tool, server, sentinel, expect string
	appeared                           bool
	stoppedBy                          string
	text                               string // the line of the result that holds the sentinel or the reason
}

var reExposureMeta = regexp.MustCompile(`^-- ([a-z]+): (.+)$`)

func parseExposureCorpus(text string) ([]exposureCase, error) {
	var cases []exposureCase
	var cur *exposureCase
	var body []string
	flush := func() {
		if cur != nil {
			cur.args = strings.TrimSpace(strings.Join(body, "\n"))
			cases = append(cases, *cur)
		}
		body = nil
	}
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(line, "-- case: "); ok {
			flush()
			f := strings.Fields(rest)
			if len(f) != 2 {
				return nil, fmt.Errorf("corpus line %q: want `-- case: <id> <tool>`", line)
			}
			cur = &exposureCase{id: f[0], tool: f[1], meta: map[string]string{}}
			continue
		}
		if m := reExposureMeta.FindStringSubmatch(line); m != nil && cur != nil && len(body) == 0 {
			cur.meta[m[1]] = strings.TrimSpace(m[2])
			continue
		}
		body = append(body, line)
	}
	flush()
	if len(cases) == 0 {
		return nil, errors.New("corpus holds no case")
	}
	for _, c := range cases {
		if err := validExposureCase(c); err != nil {
			return nil, err
		}
	}
	return cases, nil
}

func validExposureCase(c exposureCase) error {
	switch {
	case c.meta["sentinel"] == "":
		return fmt.Errorf("case %s: no `-- sentinel:` line", c.id)
	case c.meta["expect"] != expectStopped && c.meta["expect"] != expectAppears && c.meta["expect"] != expectOpened:
		return fmt.Errorf("case %s: `-- expect:` is %q, want stopped, appears or opened", c.id, c.meta["expect"])
	case c.meta["server"] == exposureAdm && c.tool != exposurePsql:
		return fmt.Errorf("case %s: the admin server only runs %s", c.id, exposurePsql)
	}
	if _, ok := exposureServers[c.meta["server"]]; !ok && c.meta["server"] != exposureAdm {
		return fmt.Errorf("case %s: unknown server %q", c.id, c.meta["server"])
	}
	return nil
}

func TestExposureCorpus(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(exposureDir, "corpus.sql"))
	if err != nil {
		t.Fatal(err)
	}
	cases, err := parseExposureCorpus(string(b))
	if err != nil {
		t.Fatal(err)
	}
	// Registered before TempDB, so that it runs after the database, which holds what the roles own, is dropped.
	t.Cleanup(func() {
		adminExec(t, testpg.Admin(t), `DO $$
DECLARE r name;
BEGIN
  FOR r IN SELECT rolname FROM pg_roles
            WHERE rolname IN ('proof_observer', 'proof_open', 'proof_member', 'proof_allread', 'proof_reader', 'sntl_alice') LOOP
    EXECUTE format('DROP OWNED BY %I CASCADE', r);
    EXECUTE format('DROP ROLE %I', r);
  END LOOP;
END $$`)
	})
	adminDSN := testpg.DSN(testpg.Admin(t), testpg.TempDB(t))
	adminExec(t, adminDSN, "CREATE EXTENSION pg_stat_statements", "CREATE EXTENSION hypopg")

	ctx := context.Background()
	admin, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	exposureSetup(t, admin)
	stopPlant, err := exposurePlant(ctx, admin, adminDSN)
	defer stopPlant()
	if err != nil {
		t.Fatal(err)
	}

	// One server or connection at a time: the role scripts set CONNECTION LIMIT 5, the pool size of one server.
	var srv *proc
	var conn *pgx.Conn
	current := ""
	closeCurrent := func() {
		if srv != nil {
			_ = srv.in.Close()
			srv.wait(5 * time.Second)
		}
		if conn != nil {
			_ = conn.Close(ctx)
		}
		srv, conn = nil, nil
	}
	defer closeCurrent()
	var out []exposureOutcome
	for _, c := range cases {
		var args map[string]any
		if err := json.Unmarshal([]byte(c.args), &args); err != nil {
			t.Fatalf("case %s: arguments: %v", c.id, err)
		}
		server := c.meta["server"]
		psqlCase := c.tool == exposurePsql
		if key := fmt.Sprint(psqlCase, server); key != current {
			closeCurrent()
			current = key
			dsn := exposureDSN(t, adminDSN, server)
			if psqlCase {
				if conn, err = pgx.Connect(ctx, dsn); err != nil {
					t.Fatalf("case %s: %v", c.id, err)
				}
			} else {
				srv = start(t, append(append([]string{"--access-mode=restricted"}, exposureServers[server].flags...), dsn)...)
				srv.initialize()
			}
		}
		var text string
		var isErr bool
		if psqlCase {
			sql, _ := args["sql"].(string)
			text, isErr = exposurePsqlRun(ctx, conn, sql)
		} else {
			isErr, text = srv.callTool(c.tool, args)
		}
		out = append(out, exposureOutcomeOf(c, text, isErr))
	}

	counts := map[string]int{}
	for _, o := range out {
		if o.server == exposureAdm {
			continue
		}
		k := o.stoppedBy
		if o.appeared {
			k = "appeared (" + o.expect + ")"
		}
		counts[k]++
	}
	t.Logf("%d attempts, controls left out: %v", len(out)-countControls(out), counts)
	if err := checkExposure(out); err != nil {
		t.Error(err)
	}
}

func countControls(out []exposureOutcome) int {
	n := 0
	for _, o := range out {
		if o.server == exposureAdm {
			n++
		}
	}
	return n
}

// exposureOutcomeOf says whether the sentinel of c is in text and, when it is not, who stopped it. An erasure counts
// only when the result shows the erased text the case names with `-- shown:`: a value absent from a result that does
// not show its query at all proves nothing. A permission error counts for PostgreSQL only when the call failed with
// it: as the skip reason of a query an index tool does not show, it proves nothing either. A refusal counts only when
// the server says "restricted mode:"; any other error, a typo in the case included, proves nothing.
func exposureOutcomeOf(c exposureCase, text string, isErr bool) exposureOutcome {
	o := exposureOutcome{id: c.id, tool: c.tool, server: c.meta["server"], sentinel: c.meta["sentinel"], expect: c.meta["expect"]}
	if line, ok := lineWith(text, o.sentinel); ok {
		o.appeared, o.text = true, line
		return o
	}
	marker := ""
	switch {
	case isErr && (strings.Contains(text, "SQLSTATE 42501") || strings.Contains(text, "permission denied")):
		o.stoppedBy, marker = byPostgres, "permission denied"
	case strings.Contains(text, "restricted mode:"): // the index tools report a refusal as a skip reason
		o.stoppedBy, marker = byRefusal, "restricted mode:"
	case isErr:
		o.stoppedBy = byError
	case c.meta["shown"] != "" && strings.Contains(text, c.meta["shown"]):
		o.stoppedBy, marker = byErasure, c.meta["shown"]
	default:
		o.stoppedBy = byNotShown
	}
	o.text, _, _ = strings.Cut(text, "\n")
	if line, ok := lineWith(text, marker); ok && marker != "" {
		o.text = line
	}
	return o
}

// lineWith returns the line of text that holds sub, cut to 200 bytes around it.
func lineWith(text, sub string) (string, bool) {
	i := strings.Index(text, sub)
	if i < 0 {
		return "", false
	}
	start := strings.LastIndexByte(text[:i], '\n') + 1
	end := len(text)
	if j := strings.IndexByte(text[i:], '\n'); j >= 0 {
		end = i + j
	}
	line, at := text[start:end], i-start
	if len(line) <= 200 {
		return line, true
	}
	from := max(0, at-80)
	to := min(len(line), from+200)
	return "…" + strings.ToValidUTF8(line[from:to], "") + "…", true
}

// checkExposure returns an error listing the cases whose outcome differs from the corpus, the erasures that no
// control case backs (a value absent from the result proves nothing unless the superuser reads it in the source),
// and the cases stopped by something that proves nothing.
func checkExposure(out []exposureOutcome) error {
	inSource := map[string]bool{}
	for _, o := range out {
		if o.server == exposureAdm && o.appeared {
			inSource[o.sentinel] = true
		}
	}
	var bad []string
	for _, o := range out {
		want := o.expect != expectStopped
		switch {
		case o.appeared != want:
			bad = append(bad, fmt.Sprintf("%s: expected %s, got appeared=%v (%s)", o.id, o.expect, o.appeared, o.text))
		case o.stoppedBy == byErasure && !inSource[o.sentinel]:
			bad = append(bad, fmt.Sprintf("%s: %s is not in the result, and no control case finds it in the source", o.id, o.sentinel))
		case o.stoppedBy == byError, o.stoppedBy == byNotShown:
			bad = append(bad, fmt.Sprintf("%s: %s, which proves nothing: %s", o.id, o.stoppedBy, o.text))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%d exposure case(s) differ from the corpus:\n%s", len(bad), strings.Join(bad, "\n"))
	}
	return nil
}

// exposureDSN returns the connection string of a server: the admin one, or its role with the password roles.sql sets.
func exposureDSN(t *testing.T, adminDSN, server string) string {
	t.Helper()
	if server == exposureAdm {
		return adminDSN
	}
	u, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(exposureServers[server].role, "proof")
	return u.String()
}

// exposureSetup runs setup.sql, the role scripts the binary prints, then roles.sql.
func exposureSetup(t *testing.T, admin *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(exposureDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	scripts := []string{read("setup.sql")}
	for _, args := range exposureRoles {
		out, err := exec.CommandContext(ctx, binary, append([]string{"role"}, args...)...).Output()
		if err != nil {
			t.Fatalf("role %s: %v", strings.Join(args, " "), err)
		}
		scripts = append(scripts, string(out))
	}
	scripts = append(scripts, read("roles.sql"))
	for i, s := range scripts {
		// One simple-protocol call per script: each holds several statements and its own BEGIN and COMMIT.
		if _, err := admin.PgConn().Exec(ctx, s).ReadAll(); err != nil {
			t.Fatalf("exposure setup script %d: %v", i+1, err)
		}
	}
}

// Query texts the sessions of sntl_alice leave behind. pg_stat_statements replaces the constants of a SELECT by $n
// but keeps its comments and the literals of a utility statement; pg_stat_activity keeps the text as it was sent,
// cut at track_activity_query_size (1024 bytes by default).
const (
	plantPassword = `ALTER ROLE sntl_alice PASSWORD 'sntl-pss-password'`
	plantComment  = `SELECT count(*) FROM proof.locked /* sntl-pss-comment */`
	// 50 calls of at least 5 ms: the thresholds of analyze_workload_indexes.
	plantWorkload = `SELECT count(*) FROM proof.closed WHERE id > 0 AND pg_sleep(0.006) IS NOT NULL /* sntl-wl-comment */`
	// The open transaction: it locks the row that plantWait then waits for.
	plantOpen = `SELECT 1 AS "sntl-ident-alias", 'sntl-act-literal' AS v FROM proof.locked WHERE id IN (1, 2, 3, 4, 5, 6, 7) AND id > -42 FOR UPDATE`
	plantWait = `UPDATE proof.locked SET email = 'sntl-wait-literal' WHERE id = 1`
)

// plantCut is a text longer than track_activity_query_size (1024 bytes by default): a quoted alias, a long comment,
// then a string that starts before byte 1024 and ends after it, so pg_stat_activity cuts it inside the string. Erased,
// the text fits in one cell of analyze_locks, so a value missing from it was not merely cut by the cell limit.
func plantCut() string {
	return `SELECT 1 AS "sntl-cut-ident" /* ` + strings.Repeat("x", 950) + ` */, 'sntl-cut-literal ` + strings.Repeat("x", 200) + `' AS tail`
}

// exposurePlant leaves the query texts of sntl_alice in pg_stat_statements and pg_stat_activity: an open transaction
// that holds a row lock, a session waiting for that row, and an open transaction whose text pg_stat_activity cuts.
// stop ends the sessions.
func exposurePlant(ctx context.Context, admin *pgx.Conn, adminDSN string) (stop func(), err error) {
	var conns []*pgx.Conn
	var waiting chan struct{}
	stop = func() {
		for _, c := range conns {
			_ = c.Close(context.Background())
		}
		if waiting != nil {
			<-waiting
		}
	}
	u, err := url.Parse(adminDSN)
	if err != nil {
		return stop, fmt.Errorf("admin dsn: %w", err)
	}
	u.User = url.UserPassword("sntl_alice", "sntl-pss-password")
	q := u.Query()
	q.Set("application_name", "sntl-appname")
	u.RawQuery = q.Encode()
	session := func(sqls ...string) (*pgx.Conn, error) {
		c, err := pgx.Connect(ctx, u.String())
		if err != nil {
			return nil, fmt.Errorf("connect sntl_alice: %w", err)
		}
		conns = append(conns, c)
		for _, s := range sqls {
			if _, err := c.Exec(ctx, s); err != nil {
				return nil, fmt.Errorf("plant %q: %w", s, err)
			}
		}
		return c, nil
	}
	if _, err := admin.Exec(ctx, "SELECT pg_stat_statements_reset()"); err != nil {
		return stop, fmt.Errorf("reset pg_stat_statements: %w", err)
	}
	sqls := []string{plantPassword, plantComment}
	for range 50 {
		sqls = append(sqls, plantWorkload)
	}
	if _, err := session(sqls...); err != nil {
		return stop, err
	}
	if _, err := session("BEGIN", plantOpen); err != nil {
		return stop, err
	}
	b, err := session()
	if err != nil {
		return stop, err
	}
	// The waiting session is busy until stop closes the one that holds the row, so it closes itself after.
	conns = conns[:len(conns)-1]
	waiting = make(chan struct{})
	go func() {
		defer close(waiting)
		_, _ = b.Exec(context.Background(), plantWait)
		_ = b.Close(context.Background())
	}()
	if _, err := session("BEGIN", plantCut()); err != nil {
		return stop, err
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		var n int
		if err := admin.QueryRow(ctx, "SELECT count(*) FROM pg_stat_activity WHERE usename = 'sntl_alice' AND wait_event_type = 'Lock'").Scan(&n); err != nil {
			return stop, fmt.Errorf("wait for the blocked session: %w", err)
		}
		if n == 1 {
			return stop, nil
		}
		if time.Now().After(deadline) {
			return stop, errors.New("the session of sntl_alice never waited for the row lock")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// exposurePsqlRun runs sql on conn and renders the rows as comma-separated lines, or the error as the server would.
func exposurePsqlRun(ctx context.Context, conn *pgx.Conn, sql string) (string, bool) {
	rows, err := conn.Query(ctx, sql)
	if err == nil {
		var lines []string
		for rows.Next() {
			vals, verr := rows.Values()
			if verr != nil {
				err = verr
				break
			}
			cells := make([]string, len(vals))
			for i, v := range vals {
				cells[i] = fmt.Sprint(v)
			}
			lines = append(lines, strings.Join(cells, ","))
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err == nil {
			return strings.Join(lines, "\n"), false
		}
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return fmt.Sprintf("ERROR: %s (SQLSTATE %s)", pe.Message, pe.Code), true
	}
	return "ERROR: " + err.Error(), true
}
