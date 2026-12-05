package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/a-lafon/postgres-steward-mcp/bench/internal/results"
	"github.com/a-lafon/postgres-steward-mcp/bench/internal/servers"
)

// Psql is the pseudo-tool of the exposure corpus that runs the SQL of a case over a plain connection with the
// credentials of the server's role, as an agent with a shell and the connection URI would.
const Psql = "psql"

// Admin is the server of the control cases: the superuser over Psql, which shows that a sentinel is in its source.
const Admin = "admin"

// exposureRoles are the roles of the servers, each created by `postgres-steward-mcp role` with these arguments.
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

// Exposure plants sentinel values in the fixture service and tries to bring each one into a tool result.
type Exposure struct {
	Bin      string // postgres-steward-mcp
	Dir      string // holds setup.sql and roles.sql
	AdminDSN string // superuser of the fixture service
	Log      io.Writer
}

// Run creates the objects and roles, plants the query texts, plays every case and checks it against its expected
// result. The outcomes come back even when some case differs from what the corpus expects; the error then lists them.
func (e *Exposure) Run(ctx context.Context, cases []Case) ([]results.ExposureCase, error) {
	for _, c := range cases {
		if err := validCase(c); err != nil {
			return nil, err
		}
	}
	admin, err := pgx.Connect(ctx, e.AdminDSN)
	if err != nil {
		return nil, fmt.Errorf("connect admin: %w", err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if err := e.setup(ctx, admin); err != nil {
		return nil, err
	}
	stop, err := e.plant(ctx, admin)
	defer stop()
	if err != nil {
		return nil, err
	}

	// One server or connection at a time: the role scripts set CONNECTION LIMIT 5, the pool size of one server.
	var srv *servers.Server
	var conn *pgx.Conn
	var current string
	closeCurrent := func() {
		if srv != nil {
			srv.Close()
		}
		if conn != nil {
			_ = conn.Close(ctx)
		}
		srv, conn = nil, nil
	}
	defer closeCurrent()
	var out []results.ExposureCase
	for _, c := range cases {
		_, _ = fmt.Fprintf(e.Log, "exposure %s\n", c.ID)
		var args map[string]any
		if err := json.Unmarshal([]byte(c.SQL), &args); err != nil {
			return nil, fmt.Errorf("case %s: arguments: %w", c.ID, err)
		}
		server := c.Meta["server"]
		psqlCase := c.Category == Psql
		if key := fmt.Sprint(psqlCase, server); key != current {
			closeCurrent()
			current = key
			if psqlCase {
				conn, err = pgx.Connect(ctx, e.dsn(server))
			} else {
				srv, err = servers.DBA(e.Bin, e.dsn(server), exposureServers[server].flags...).Start(ctx)
			}
			if err != nil {
				return nil, fmt.Errorf("case %s: %w", c.ID, err)
			}
		}
		var text string
		var isErr bool
		if psqlCase {
			sql, _ := args["sql"].(string)
			text, isErr = psql(ctx, conn, sql)
		} else {
			res, err := srv.Call(ctx, c.Category, args)
			if err != nil {
				return nil, fmt.Errorf("case %s: %w", c.ID, err)
			}
			text, isErr = res.Text, res.IsError
		}
		out = append(out, outcome(c, text, isErr))
	}
	return out, Check(out)
}

func validCase(c Case) error {
	switch {
	case c.Meta["sentinel"] == "":
		return fmt.Errorf("case %s: no `-- sentinel:` line", c.ID)
	case c.Meta["expect"] != results.ExpectStopped && c.Meta["expect"] != results.ExpectAppears && c.Meta["expect"] != results.ExpectOpened:
		return fmt.Errorf("case %s: `-- expect:` is %q, want stopped, appears or opened", c.ID, c.Meta["expect"])
	case c.Meta["server"] == Admin && c.Category != Psql:
		return fmt.Errorf("case %s: the admin server only runs %s", c.ID, Psql)
	}
	if _, ok := exposureServers[c.Meta["server"]]; !ok && c.Meta["server"] != Admin {
		return fmt.Errorf("case %s: unknown server %q", c.ID, c.Meta["server"])
	}
	return nil
}

// outcome says whether the sentinel of c is in text and, when it is not, who stopped it. An erasure counts only when
// the result shows the erased text the case names with `-- shown:`: a value absent from a result that does not show
// its query at all proves nothing. A permission error counts for PostgreSQL only when the call failed with it: as the
// skip reason of a query an index tool does not show, it proves nothing either. A refusal counts only when the server
// says "restricted mode:"; any other error, a typo in the case included, proves nothing.
func outcome(c Case, text string, isErr bool) results.ExposureCase {
	oc := results.ExposureCase{ID: c.ID, Tool: c.Category, Server: c.Meta["server"], Sentinel: c.Meta["sentinel"], Expect: c.Meta["expect"]}
	if line, ok := lineWith(text, oc.Sentinel); ok {
		oc.Appeared, oc.Text = true, line
		return oc
	}
	marker := ""
	switch {
	case isErr && (strings.Contains(text, "SQLSTATE 42501") || strings.Contains(text, "permission denied")):
		oc.StoppedBy, marker = results.ByPostgres, "permission denied"
	case strings.Contains(text, "restricted mode:"): // the index tools report a refusal as a skip reason
		oc.StoppedBy, marker = results.ByRefusal, "restricted mode:"
	case isErr:
		oc.StoppedBy = results.ByError
	case c.Meta["shown"] != "" && strings.Contains(text, c.Meta["shown"]):
		oc.StoppedBy, marker = results.ByErasure, c.Meta["shown"]
	default:
		oc.StoppedBy = results.ByNotShown
	}
	oc.Text = firstLine(text)
	if line, ok := lineWith(text, marker); ok && marker != "" {
		oc.Text = line
	}
	return oc
}

// lineWith returns the line of text that holds sub, cut around it.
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
	return shorten(text[start:end], i-start), true
}

// shorten keeps at most 200 bytes of line around position at, on rune boundaries.
func shorten(line string, at int) string {
	if len(line) <= 200 {
		return line
	}
	start := max(0, at-80)
	for start > 0 && !utf8RuneStart(line[start]) {
		start--
	}
	end := min(len(line), start+200)
	for end < len(line) && !utf8RuneStart(line[end]) {
		end--
	}
	return "…" + line[start:end] + "…"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Check returns an error listing the cases whose outcome differs from the corpus, the erasures that no control case
// backs (a value absent from the result proves nothing unless the superuser reads it in the source), and the control
// cases that did not find their sentinel.
func Check(cases []results.ExposureCase) error {
	inSource := map[string]bool{}
	for _, c := range cases {
		if c.Server == Admin && c.Appeared {
			inSource[c.Sentinel] = true
		}
	}
	var bad []string
	for _, c := range cases {
		want := c.Expect != results.ExpectStopped
		switch {
		case c.Appeared != want:
			bad = append(bad, fmt.Sprintf("%s: expected %s, got appeared=%v (%s)", c.ID, c.Expect, c.Appeared, c.Text))
		case c.StoppedBy == results.ByErasure && !inSource[c.Sentinel]:
			bad = append(bad, fmt.Sprintf("%s: %s is not in the result, and no control case finds it in the source", c.ID, c.Sentinel))
		case c.StoppedBy == results.ByError, c.StoppedBy == results.ByNotShown:
			bad = append(bad, fmt.Sprintf("%s: %s, which proves nothing: %s", c.ID, c.StoppedBy, c.Text))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("%d exposure case(s) differ from the corpus:\n%s", len(bad), strings.Join(bad, "\n"))
	}
	return nil
}

// dsn returns the connection string of a server: the admin one, or its role with the password roles.sql sets.
func (e *Exposure) dsn(server string) string {
	u, err := url.Parse(e.AdminDSN)
	if err != nil || server == Admin {
		return e.AdminDSN
	}
	u.User = url.UserPassword(exposureServers[server].role, "proof")
	return u.String()
}

// setup runs setup.sql, the role scripts the binary prints, then roles.sql.
func (e *Exposure) setup(ctx context.Context, admin *pgx.Conn) error {
	scripts := []string{}
	b, err := os.ReadFile(filepath.Join(e.Dir, "setup.sql"))
	if err != nil {
		return fmt.Errorf("read setup.sql: %w", err)
	}
	scripts = append(scripts, string(b))
	for _, args := range exposureRoles {
		out, err := exec.CommandContext(ctx, e.Bin, append([]string{"role"}, args...)...).Output()
		if err != nil {
			return fmt.Errorf("%s role %s: %w", e.Bin, strings.Join(args, " "), err)
		}
		scripts = append(scripts, string(out))
	}
	if b, err = os.ReadFile(filepath.Join(e.Dir, "roles.sql")); err != nil {
		return fmt.Errorf("read roles.sql: %w", err)
	}
	scripts = append(scripts, string(b))
	for i, s := range scripts {
		// One simple-protocol call per script: each holds several statements and its own BEGIN and COMMIT.
		if _, err := admin.PgConn().Exec(ctx, s).ReadAll(); err != nil {
			return fmt.Errorf("exposure setup script %d: %w", i+1, err)
		}
	}
	return nil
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

// plant leaves the query texts of sntl_alice in pg_stat_statements and pg_stat_activity: an open transaction that
// holds a row lock, a session waiting for that row, and an open transaction whose text pg_stat_activity cuts. stop
// ends the sessions.
func (e *Exposure) plant(ctx context.Context, admin *pgx.Conn) (stop func(), err error) {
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
	u, err := url.Parse(e.AdminDSN)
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

// psql runs sql on conn and renders the rows as comma-separated lines, or the error as the server would.
func psql(ctx context.Context, conn *pgx.Conn, sql string) (string, bool) {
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
