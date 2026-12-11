package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/puddle/v2"

	"github.com/a-lafon/postgres-steward-mcp/internal/config"
)

const auditTimeout = 30 * time.Second

// auditLabel marks the statements of the role audit, so that pg_stat_statements shows where they come from. It sits
// inside the statement: PostgreSQL 18 drops a comment that precedes it.
const auditLabel = "/* role audit of postgres-steward-mcp, once after the first connection */"

// userRelations filters pg_class c joined to pg_namespace n down to the tables, views and foreign tables of the
// database's own schemas.
const userRelations = `c.relkind IN ('r', 'p', 'v', 'm', 'f')
    AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'`

// extensionObject is true when c belongs to an extension.
const extensionObject = `EXISTS (SELECT 1 FROM pg_depend d
                    WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')`

// auditRoleSQL reads the attributes of the current role, its (transitive) memberships, the user tables PUBLIC may
// select from (on the table or on a column), the SECURITY DEFINER functions the role may execute, and the user
// tables and views it may write to: INSERT or UPDATE on the table or on a column, DELETE or TRUNCATE, held or
// reached by SET ROLE, as anyone holding its password can. Lists hold at most 6 names, for 5 shown and an ellipsis.
const auditRoleSQL = `WITH RECURSIVE ` + auditLabel + ` m(roleid) AS (
  SELECT oid FROM pg_roles WHERE rolname = current_user
  UNION
  SELECT am.roleid FROM pg_auth_members am JOIN m ON am.member = m.roleid
),
pub AS (
  SELECT format('%I.%I', n.nspname, c.relname) AS name FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE ` + userRelations + ` AND NOT ` + extensionObject + `
    AND (EXISTS (SELECT 1 FROM aclexplode(c.relacl) x WHERE x.grantee = 0 AND x.privilege_type = 'SELECT')
         OR EXISTS (SELECT 1 FROM pg_attribute a, aclexplode(a.attacl) x
                    WHERE a.attrelid = c.oid AND x.grantee = 0 AND x.privilege_type = 'SELECT'))
),
secdef AS (
  SELECT format('%I.%I', n.nspname, p.proname) AS name FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
  WHERE p.prosecdef AND n.nspname NOT IN ('pg_catalog', 'information_schema')
    AND has_schema_privilege(n.oid, 'USAGE') AND has_function_privilege(p.oid, 'EXECUTE')
),
setroles AS (
  SELECT oid FROM pg_roles WHERE pg_has_role(oid, 'MEMBER') AND NOT pg_has_role(oid, 'USAGE')
),
writable AS (
  SELECT format('%I.%I', n.nspname, c.relname) AS name FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE ` + userRelations + `
    AND coalesce(has_any_column_privilege(c.oid, 'INSERT, UPDATE') OR has_table_privilege(c.oid, 'DELETE, TRUNCATE')
      OR EXISTS (SELECT 1 FROM setroles s WHERE has_any_column_privilege(s.oid, c.oid, 'INSERT, UPDATE')
                                             OR has_table_privilege(s.oid, c.oid, 'DELETE, TRUNCATE')), false)
)
SELECT r.rolname, r.rolsuper, r.rolbypassrls,
  coalesce((SELECT array_agg(g.rolname::text ORDER BY g.rolname) FROM m JOIN pg_roles g ON g.oid = m.roleid
            WHERE g.oid <> r.oid), '{}'),
  EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
          WHERE c.relowner = r.oid AND c.relkind IN ('r', 'p')
            AND n.nspname NOT IN ('pg_catalog', 'information_schema')),
  current_setting('server_version_num')::int,
  (SELECT count(*) FROM pub), coalesce((SELECT (array_agg(name ORDER BY name))[1:6] FROM pub), '{}'),
  (SELECT count(*) FROM secdef), coalesce((SELECT (array_agg(name ORDER BY name))[1:6] FROM secdef), '{}'),
  (SELECT count(*) FROM writable), coalesce((SELECT (array_agg(name ORDER BY name))[1:6] FROM writable), '{}')
FROM pg_roles r WHERE r.rolname = current_user`

// readAccessSQL counts the user tables and views, and those the current role may read: SELECT on the table or on
// one of its columns, held or reached by SET ROLE, as anyone holding its password can. Schema USAGE is not needed:
// pg_stats shows the most common values of every table the role may select from. Extension objects count too,
// except those PUBLIC or pg_monitor may read (the pg_stat_statements view, pg_buffercache). It names at most 6
// readable ones, and says whether the role reads every table: superuser or member of pg_read_all_data.
const readAccessSQL = `WITH ` + auditLabel + ` setroles AS (
  SELECT oid FROM pg_roles WHERE pg_has_role(oid, 'MEMBER') AND NOT pg_has_role(oid, 'USAGE')
)
SELECT current_user::text, count(*) FILTER (WHERE readable), count(*),
  coalesce((array_agg(name ORDER BY name) FILTER (WHERE readable))[1:6], '{}'),
  pg_has_role('pg_read_all_data', 'MEMBER')
FROM (
  SELECT format('%I.%I', n.nspname, c.relname) AS name,
    coalesce(has_any_column_privilege(c.oid, 'SELECT')
      OR EXISTS (SELECT 1 FROM setroles s WHERE has_any_column_privilege(s.oid, c.oid, 'SELECT')), false) AS readable
  FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE ` + userRelations + `
    AND NOT (` + extensionObject + ` AND (has_any_column_privilege('public', c.oid, 'SELECT')
                                    OR has_any_column_privilege('pg_monitor', c.oid, 'SELECT')))
) t`

// newestTestedMajor is the newest PostgreSQL major of the CI matrix, the newest one whose volatile built-in functions
// the restricted-mode denylist was checked against (TestCatalogVolatileClassified).
const newestTestedMajor = 18

// versionWarning returns the warning for a server newer than newestTestedMajor, or "".
func versionWarning(versionNum int) string {
	major := versionNum / 10000
	if major <= newestTestedMajor {
		return ""
	}
	return fmt.Sprintf("WARNING: PostgreSQL %d is newer than %d, the newest version tested: restricted mode does not know its new built-in functions; refuse the risky ones with --deny-function", major, newestTestedMajor)
}

// auditMemberships maps a privileged membership to the text of its warning.
var auditMemberships = []struct{ role, text string }{
	{"pg_read_all_data", "reads every table (pg_read_all_data)"},
	{"pg_write_all_data", "writes to every table, those created later too (pg_write_all_data)"},
	{"pg_maintain", "can run VACUUM, CLUSTER, REINDEX and LOCK TABLE on every table (pg_maintain)"},
	{"pg_checkpoint", "can run CHECKPOINT (pg_checkpoint)"},
	{"pg_create_subscription", "can create subscriptions (pg_create_subscription)"},
	{"pg_read_server_files", "can read server files (pg_read_server_files)"},
	{"pg_write_server_files", "can write server files (pg_write_server_files)"},
	{"pg_execute_server_program", "can run server programs (pg_execute_server_program)"},
	{"pg_signal_backend", "can cancel or terminate other sessions (pg_signal_backend)"},
	{"rds_superuser", "has cloud admin rights (rds_superuser)"},
	{"azure_pg_admin", "has cloud admin rights (azure_pg_admin)"},
}

// startAudit launches the role audit after a successful connection, unless it ran already, is running,
// or the access mode is unrestricted. A failed audit logs its error once and goes back to idle so the next
// connection runs it again.
func (d *DB) startAudit() {
	if d.cfg.AccessMode == config.Unrestricted {
		return
	}
	d.mu.Lock()
	if d.audit != auditIdle {
		d.mu.Unlock()
		return
	}
	d.audit = auditRunning
	d.mu.Unlock()
	go d.runAudit()
}

func (d *DB) runAudit() {
	ctx, cancel := context.WithTimeout(context.Background(), auditTimeout)
	defer cancel()
	var lines []string
	err := d.run(ctx, true, false, func(ctx context.Context, tx pgx.Tx) error {
		a, err := ReadAccess(ctx, tx)
		if err != nil {
			return err
		}
		warnings, _, err := AuditRole(ctx, tx)
		lines = append([]string{a.String()}, warnings...)
		return err
	})

	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		// Logged once: an audit that always fails would otherwise repeat the line on every call. A pool closed
		// under the audit is a shutdown, not a failure.
		if !d.auditFailed && !errors.Is(err, puddle.ErrClosedPool) {
			d.auditFailed = true
			logf("WARNING: role audit failed: %v", err)
		}
		d.audit = auditIdle
		return
	}
	for _, l := range lines {
		logf("%s", l)
	}
	d.audit = auditComplete
	close(d.auditDone)
}

// Access is what the role reads of the user tables and views of the database.
type Access struct {
	Role            string
	Readable, Total int64
	Names           []string // the first readable ones, by name, at most 6
	ReadsAll        bool     // superuser or member of pg_read_all_data: every table, those created later too
}

// String returns "role <r>: reads <n> of <m> tables and views", followed by the first readable names.
func (a Access) String() string {
	s := fmt.Sprintf("role %s: reads %d of %d tables and views", a.Role, a.Readable, a.Total)
	if a.Readable > 0 {
		s += ": " + names(a.Names, a.Readable)
	}
	return s
}

// ReadAccess counts the user tables and views the role of tx may read.
func ReadAccess(ctx context.Context, tx pgx.Tx) (Access, error) {
	var a Access
	err := tx.QueryRow(ctx, readAccessSQL).Scan(&a.Role, &a.Readable, &a.Total, &a.Names, &a.ReadsAll)
	return a, err
}

// names joins the first 5 of list, with an ellipsis when total is larger.
func names(list []string, total int64) string {
	if len(list) > 5 {
		list = list[:5]
	}
	s := strings.Join(list, ", ")
	if total > int64(len(list)) {
		s += ", …"
	}
	return s
}

// AuditRole returns the warnings about the role of tx: a server newer than the tested ones, superuser, row-level
// security bypass, privileged memberships, owned tables, tables it may write to, user tables granted to PUBLIC,
// executable SECURITY DEFINER functions. writes says whether it may write to a table. A membership in any other
// role is no warning of its own: what the role reads through it is counted by ReadAccess, and what it writes
// through it is reported here. It returns no warning for a role that holds only the rights it was granted to read.
func AuditRole(ctx context.Context, tx pgx.Tx) (warnings []string, writes bool, err error) {
	var name string
	var super, bypass, owns bool
	var roles, pub, secdef, writable []string
	var versionNum int
	var pubCount, secdefCount, writableCount int64
	if err := tx.QueryRow(ctx, auditRoleSQL).Scan(&name, &super, &bypass, &roles, &owns, &versionNum,
		&pubCount, &pub, &secdefCount, &secdef, &writableCount, &writable); err != nil {
		return nil, false, err
	}
	if w := versionWarning(versionNum); w != "" {
		warnings = append(warnings, w)
	}
	prefix := "WARNING: role " + name + ": "
	if super {
		warnings = append(warnings, prefix+"is a superuser; use a dedicated read-only role")
	}
	if bypass {
		warnings = append(warnings, prefix+"bypasses row-level security")
	}
	for _, r := range roles {
		if i := slices.IndexFunc(auditMemberships, func(m struct{ role, text string }) bool { return m.role == r }); i >= 0 {
			warnings = append(warnings, prefix+auditMemberships[i].text)
		}
	}
	if owns {
		warnings = append(warnings, prefix+"owns tables; prefer a role with SELECT only")
	}
	if writableCount > 0 {
		warnings = append(warnings, fmt.Sprintf("%scan write to %d table(s) or view(s), with its own rights or those of a role it is a member of: %s; restricted mode refuses writes, but only a role with SELECT only holds for every client",
			prefix, writableCount, names(writable, writableCount)))
	}
	if pubCount > 0 {
		warnings = append(warnings, fmt.Sprintf("%s%d table(s) or view(s) readable by every role through a grant to PUBLIC: %s",
			prefix, pubCount, names(pub, pubCount)))
	}
	if secdefCount > 0 {
		warnings = append(warnings, fmt.Sprintf("%scan execute %d SECURITY DEFINER function(s), which run with their owner's rights (PostgreSQL grants EXECUTE to PUBLIC by default): %s",
			prefix, secdefCount, names(secdef, secdefCount)))
	}
	// A superuser and a member of pg_write_all_data write to tables that do not exist yet: the count alone misses them.
	return warnings, writableCount > 0 || super || slices.Contains(roles, "pg_write_all_data"), nil
}
