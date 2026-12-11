//go:build integration

package setup

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-lafon/postgres-steward-mcp/internal/db"
	"github.com/a-lafon/postgres-steward-mcp/internal/testpg"
)

// fakeClients puts claude and codex scripts on the PATH that append their arguments to <dir>/<cli>.log; like claude
// inside a Claude Code session, they refuse an entry read from standard input. It points HOME, the client homes and PGPASSFILE into the temporary
// directory, and returns it.
func fakeClients(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, cli := range []string{"claude", "codex"} {
		log := filepath.Join(dir, cli+".log")
		script := "#!/bin/sh\necho \"$*\" >> " + log + "\n[ \"$2\" = add-json ] && [ \"$6\" = - ] && exit 1\nexit 0\n"
		if err := os.WriteFile(filepath.Join(dir, cli), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin") // the scripts need cat
	t.Setenv("HOME", dir)
	// In the process environment, not only in setup's: the driver reads PGPASSFILE from there.
	t.Setenv("PGPASSFILE", filepath.Join(dir, "pgpass"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, "claude-home"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, "codex-home"))
	return dir
}

func env(string) func(string) string { return os.Getenv }

func readLog(t *testing.T, dir, cli string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, cli+".log"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// split returns the read-only DSN of the fixture without its password, and that password.
func split(t *testing.T) (string, string) {
	t.Helper()
	u, err := url.Parse(testpg.RO(t))
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	return withPassword(u, ""), pw
}

func TestSetupStoresThePasswordInPgpass(t *testing.T) {
	dir := fakeClients(t)
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{testpg.RO(t)}, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	bare, pw := split(t)
	for _, cli := range []string{"claude", "codex"} {
		log := readLog(t, dir, cli)
		if strings.Contains(log, ":"+pw+"@") {
			t.Errorf("%s received the password:\n%s", cli, log)
		}
		pgpass := filepath.Join(dir, "pgpass")
		want := []string{"DATABASE_URI=" + bare + " ", "PGPASSFILE=" + pgpass + " "}
		if cli == "claude" {
			want = []string{`"DATABASE_URI":"` + bare + `"`, `"PGPASSFILE":"` + pgpass + `"`}
		}
		for _, w := range want {
			if !strings.Contains(log, w) {
				t.Errorf("%s did not receive %s:\n%s", cli, w, log)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "pgpass")); err != nil || !strings.HasSuffix(string(b), ":"+pw+"\n") {
		t.Errorf("pgpass %q %v", b, err)
	}
	for _, home := range []string{"claude-home", "codex-home"} {
		if _, err := os.Stat(filepath.Join(dir, home, "skills", "pg-incident", "SKILL.md")); err != nil {
			t.Error(err)
		}
	}
	for _, want := range []string{"Connected to PostgreSQL", "PostgreSQL will show the server's sessions as " + db.ApplicationName(nil) + ", after the system account", "Password stored in", "Done."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
}

// A client started from a desktop or an IDE does not inherit PGPASSWORD: setup stores it like a password it was
// given, instead of registering an entry that connects only from this shell.
func TestSetupStoresPGPASSWORD(t *testing.T) {
	dir := fakeClients(t)
	bare, pw := split(t)
	t.Setenv("PGPASSWORD", pw)
	var out, errOut bytes.Buffer
	args := []string{"--client=codex", "--no-skills", bare}
	if code := Run(context.Background(), args, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	if b, err := os.ReadFile(filepath.Join(dir, "pgpass")); err != nil || !strings.HasSuffix(string(b), ":"+pw+"\n") {
		t.Errorf("pgpass %q %v", b, err)
	}
	if log := readLog(t, dir, "codex"); !strings.Contains(log, "DATABASE_URI="+bare+" ") || strings.Contains(log, ":"+pw+"@") {
		t.Errorf("codex log:\n%s", log)
	}
}

func TestSetupInlineNoSkillsOneClient(t *testing.T) {
	dir := fakeClients(t)
	var out, errOut bytes.Buffer
	args := []string{"--client=codex", "--inline", "--no-skills", "--name", "prod", testpg.RO(t)}
	if code := Run(context.Background(), args, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	if log := readLog(t, dir, "codex"); !strings.Contains(log, "mcp add prod --env DATABASE_URI="+testpg.RO(t)+" -- ") || strings.Contains(log, "PGPASSFILE") {
		t.Errorf("codex:\n%s", log)
	}
	if _, err := os.Stat(filepath.Join(dir, "claude.log")); err == nil {
		t.Error("claude was configured")
	}
	if _, err := os.Stat(filepath.Join(dir, "pgpass")); err == nil {
		t.Error("pgpass was written")
	}
	if _, err := os.Stat(filepath.Join(dir, "codex-home", "skills")); err == nil {
		t.Error("skills were installed")
	}
	if !strings.Contains(out.String(), "plain text") {
		t.Errorf("no plain-text warning:\n%s", out.String())
	}
}

func TestSetupPasswordStdin(t *testing.T) {
	dir := fakeClients(t)
	bare, pw := split(t)
	var out, errOut bytes.Buffer
	args := []string{"--client=claude", "--password-stdin", bare}
	if code := Run(context.Background(), args, "1.2.3", env(dir), strings.NewReader(pw+"\n"), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	if b, err := os.ReadFile(filepath.Join(dir, "pgpass")); err != nil || !strings.HasSuffix(string(b), ":"+pw+"\n") {
		t.Errorf("pgpass %q %v", b, err)
	}
}

func TestSetupWrongPasswordWritesNothing(t *testing.T) {
	dir := fakeClients(t)
	bare, _ := split(t)
	u, _ := url.Parse(bare)
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{withPassword(u, "wrong-pass")}, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "cannot connect") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
	if strings.Contains(errOut.String(), "wrong-pass") {
		t.Errorf("the error shows the password: %s", errOut.String())
	}
	for _, f := range []string{"pgpass", "claude.log", "codex.log", "claude-home"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s was written", f)
		}
	}
}

func TestSetupWarnsAboutAWritableRole(t *testing.T) {
	dir := fakeClients(t)
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"--client=codex", "--no-skills", testpg.RW(t)}, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Role pgdba_rw can create objects in schema app_rw") {
		t.Errorf("stdout:\n%s", out.String())
	}
}

// The interactive path: the URI is asked, the password is asked after the bare URI fails, and every
// question takes its default.
func TestSetupInteractive(t *testing.T) {
	dir := fakeClients(t)
	bare, pw := split(t)
	var out bytes.Buffer
	s := &session{
		opts: options{name: defaultName}, version: "1.2.3", getenv: env(dir), out: &out, interactive: true,
		in:           bufio.NewReader(strings.NewReader(bare + "\n\n\n\n")),
		readPassword: func() (string, error) { return pw, nil },
	}
	if err := s.run(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{"Database URI", "Password: ", "Configure Claude Code and Codex? [Y/n]", "Store the password in", "Install the 4 DBA skills? [Y/n]", "Done."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "pgpass")); err != nil {
		t.Error(err)
	}
}

// Before PostgreSQL 15 every role may create in schema public: the read-only fixture role is reported for it
// there, and as read-only from 15 on.
func TestSetupReportsTheReadOnlyRole(t *testing.T) {
	r, err := check(context.Background(), testpg.RO(t))
	if err != nil {
		t.Fatal(err)
	}
	if r.canWrite {
		t.Error("pgdba_ro reported as able to write")
	}
	major := 0
	_, _ = fmt.Sscanf(r.version, "%d", &major)
	if want := major < 15; (len(r.createIn) > 0) != want {
		t.Errorf("PostgreSQL %d: createIn %v", major, r.createIn)
	}
	if !r.statements || !r.hypopg {
		t.Errorf("the fixture has both extensions: %+v", r)
	}
}

// The report names the server's sessions as the server will: after the system account, or after the
// application_name of the URI.
func TestSetupReportsTheApplicationName(t *testing.T) {
	t.Setenv("PGAPPNAME", "")
	r, err := check(context.Background(), testpg.RO(t))
	if err != nil {
		t.Fatal(err)
	}
	if r.app != db.ApplicationName(nil) || r.appGiven {
		t.Errorf("app %q given %v, want %q from the system account", r.app, r.appGiven, db.ApplicationName(nil))
	}
	u, err := url.Parse(testpg.RO(t))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", "alice")
	u.RawQuery = q.Encode()
	if r, err = check(context.Background(), u.String()); err != nil {
		t.Fatal(err)
	}
	if r.app != "postgres-steward-mcp/alice" || !r.appGiven {
		t.Errorf("app %q given %v, want postgres-steward-mcp/alice from the URI", r.app, r.appGiven)
	}
}

// Only a refused password makes setup ask for one: an unreachable host fails at once, without the question.
func TestSetupAsksNoPasswordForANetworkError(t *testing.T) {
	dir := fakeClients(t)
	var out bytes.Buffer
	s := &session{
		opts: options{name: defaultName, dsn: "postgres://u@127.0.0.1:1/d?sslmode=disable"}, version: "1.2.3", getenv: env(dir),
		out: &out, interactive: true, in: bufio.NewReader(strings.NewReader("")),
		readPassword: func() (string, error) { t.Error("the password was asked"); return "", nil },
	}
	if err := s.run(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot connect") {
		t.Errorf("error %v", err)
	}
}

// A password given as ?password= ends up in the pgpass file, not in the client configuration.
func TestSetupMovesTheQueryPassword(t *testing.T) {
	dir := fakeClients(t)
	bare, pw := split(t)
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"--client=codex", "--no-skills", bare + "&password=" + pw}, "1.2.3", env(dir), strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	if log := readLog(t, dir, "codex"); strings.Contains(log, "password=") || !strings.Contains(log, "DATABASE_URI="+bare+" ") {
		t.Errorf("codex:\n%s", log)
	}
}
