package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgpassfile"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/a-lafon/postgres-steward-mcp/skills"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"postgres://u@h/d", "--client", "codex", "--no-skills", "--name=prod"})
	if err != nil {
		t.Fatal(err)
	}
	if o.dsn != "postgres://u@h/d" || len(o.clients) != 1 || o.clients[0] != "codex" || !o.noSkills || o.name != "prod" {
		t.Errorf("got %+v", o)
	}
	for _, bad := range [][]string{{"--client", "cursor"}, {"--name", "a b"}, {"a", "b"}, {"--nope"}, {"--print", "--client", "codex"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("%v: no error", bad)
		}
	}
}

func TestURIErrorsNeverShowThePassword(t *testing.T) {
	for _, raw := range []string{"mysql://u:hunter2@h/d", "postgres://:hunter2@h/d", "postgres://u:hunter2@h:bad/d"} {
		s := &session{opts: options{dsn: raw}}
		_, _, err := s.uri()
		if err == nil {
			t.Errorf("%s: no error", raw)
			continue
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error shows the password: %v", raw, err)
		}
	}
	s := &session{opts: options{dsn: "postgresql://u:p%3Ass@h:5433/d?sslmode=require"}}
	u, pw, err := s.uri()
	if err != nil || pw != "p:ss" || withPassword(u, "") != "postgresql://u@h:5433/d?sslmode=require" {
		t.Errorf("got %v %q %v", u, pw, err)
	}
}

func TestPgpassFieldsRoundTrip(t *testing.T) {
	for _, f := range []string{"plain", `a:b`, `a\b`, `\:`, ""} {
		got := pgpassFields(pgpassEscape(f) + ":x")
		if len(got) != 2 || got[0] != f {
			t.Errorf("%q: got %q", f, got)
		}
	}
}

func TestWritePgpassReplacesItsLineOnly(t *testing.T) {
	t.Setenv("PGPASSFILE", "") // the driver's own parser is pointed at path below
	path := filepath.Join(t.TempDir(), "sub", "pgpass")
	key := [4]string{"db.example.com", "5432", "app", "ro"}
	if err := writePgpass(path, key, "first"); err != nil {
		t.Fatal(err)
	}
	// Another entry and a comment the user wrote must survive.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("# mine\nother:5432:*:me:keep\n")
	_ = f.Close()
	if err := writePgpass(path, key, `n:e\w`); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "db.example.com") != 1 || !strings.HasPrefix(string(b), "db.example.com:") ||
		!strings.Contains(string(b), "other:5432:*:me:keep") || !strings.Contains(string(b), "# mine") {
		t.Errorf("file:\n%s", b)
	}
	// The driver's own parser must read back the new password.
	pf, err := pgpassfile.ReadPassfile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := pf.FindPassword(key[0], key[1], key[2], key[3]); got != `n:e\w` {
		t.Errorf("driver reads %q", got)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", st.Mode().Perm())
		}
	}
}

// The driver takes the first matching line: a wildcard line written earlier must not hide the new password.
func TestWritePgpassGoesBeforeAWildcard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgpass")
	if err := os.WriteFile(path, []byte("*:*:*:ro:old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writePgpass(path, [4]string{"h", "5432", "d", "ro"}, "new"); err != nil {
		t.Fatal(err)
	}
	pf, err := pgpassfile.ReadPassfile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := pf.FindPassword("h", "5432", "d", "ro"); got != "new" {
		t.Errorf("driver reads %q", got)
	}
}

func TestWritePgpassKeepsASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "pgpass")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("x:1:y:z:w\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".pgpass")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writePgpass(link, [4]string{"h", "5432", "d", "u"}, "p"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", st, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "h:5432:d:u:p\nx:1:y:z:w\n" {
		t.Errorf("target:\n%s", b)
	}
}

func TestWritePgpassRefusesALineBreak(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgpass")
	for _, key := range [][4]string{{"h", "5432", "d", "u\nx"}, {"h", "5432", "d", "u"}} {
		pw := "p"
		if key[3] == "u" {
			pw = "secret\r"
		}
		err := writePgpass(path, key, pw)
		if err == nil || !strings.Contains(err.Error(), "--inline") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%v: error %v", key, err)
		}
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the file was written")
	}
}

func TestURIMovesTheQueryPassword(t *testing.T) {
	var out bytes.Buffer
	s := &session{out: &out, opts: options{dsn: "postgres://u@h/d?sslmode=require&password=s%26cret&sslpassword=k"}}
	u, pw, err := s.uri()
	if err != nil {
		t.Fatal(err)
	}
	if pw != "s&cret" || strings.Contains(withPassword(u, ""), "s%26cret") || !strings.Contains(withPassword(u, ""), "sslmode=require") {
		t.Errorf("password %q, bare %s", pw, withPassword(u, ""))
	}
	if !strings.Contains(out.String(), "sslpassword stays") {
		t.Errorf("no sslpassword warning: %q", out.String())
	}
}

func TestPasswordRefused(t *testing.T) {
	refused := fmt.Errorf("connect: %w", &pgconn.PgError{Code: "28P01"})
	if !passwordRefused(refused) || passwordRefused(&pgconn.PgError{Code: "28000"}) || passwordRefused(errors.New("dial tcp: no such host")) || passwordRefused(nil) {
		t.Error("wrong classification")
	}
}

func TestPgpassKeyUsesDriverDefaults(t *testing.T) {
	key, err := pgpassKey("postgres://ro@db.example.com/app")
	if err != nil {
		t.Fatal(err)
	}
	if key != [4]string{"db.example.com", "5432", "app", "ro"} {
		t.Errorf("got %v", key)
	}
	if runtime.GOOS != "windows" {
		key, err = pgpassKey("postgres://ro@/app?host=/tmp")
		if err != nil || key[0] != "localhost" {
			t.Errorf("unix socket: got %v %v", key, err)
		}
	}
}

func TestServerCommand(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "POSTGRES_STEWARD_MCP_LAUNCHER" {
				return v
			}
			return ""
		}
	}
	cmd, err := serverCommand("0.5.0", env("npm"))
	if err != nil || strings.Join(cmd, " ") != "npx -y postgres-steward-mcp@0.5.0" && runtime.GOOS != "windows" {
		t.Errorf("npm: %v %v", cmd, err)
	}
	exe, _ := os.Executable()
	for _, c := range []struct{ version, launcher string }{{"0.5.0", ""}, {"dev", "npm"}} {
		cmd, err := serverCommand(c.version, env(c.launcher))
		if err != nil || len(cmd) != 1 || cmd[0] != exe {
			t.Errorf("%+v: %v %v", c, cmd, err)
		}
	}
}

func TestPrintEntry(t *testing.T) {
	for _, c := range []struct {
		version, ref  string
		plain, skills bool
	}{{"0.5.0", "v0.5.0", false, true}, {"dev", "main", true, true}, {"v0.5.1-0.20261201-abcdef", "main", false, false}} {
		var out bytes.Buffer
		s := &session{opts: options{name: "prod"}, version: c.version, out: &out}
		env := map[string]string{"DATABASE_URI": "postgres://u@h/d?sslmode=require"}
		if err := s.printEntry(env, []string{"/bin/pg"}, c.plain, c.skills); err != nil {
			t.Fatal(err)
		}
		text := out.String()
		start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
		var got struct {
			MCPServers map[string]struct {
				Command string            `json:"command"`
				Args    []string          `json:"args"`
				Env     map[string]string `json:"env"`
			} `json:"mcpServers"`
		}
		if start < 0 || json.Unmarshal([]byte(text[start:end+1]), &got) != nil {
			t.Fatalf("no entry:\n%s", text)
		}
		e, ok := got.MCPServers["prod"]
		if !ok || e.Command != "/bin/pg" || e.Args == nil || len(e.Args) != 0 || e.Env["DATABASE_URI"] != env["DATABASE_URI"] {
			t.Errorf("entry %+v", got)
		}
		if strings.Contains(text, "plain text") != c.plain {
			t.Errorf("%s: plain-text warning:\n%s", c.version, text)
		}
		if strings.Contains(text, "/tree/"+c.ref+"/skills") != c.skills {
			t.Errorf("%s: skills line:\n%s", c.version, text)
		}
	}
}

// fakeCLI puts a script named cli on the PATH that logs its arguments to <dir>/<cli>.log, and runs body (shell) to
// decide its exit code.
func fakeCLI(t *testing.T, cli, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts stand in for the clients")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, cli+".log")
	// Like claude inside a Claude Code session, the script refuses an entry read from standard input.
	script := "#!/bin/sh\necho \"ARGS $*\" >> " + log + "\n" +
		"if [ \"$2\" = add-json ] && [ \"$6\" = - ]; then echo 'Reading the JSON from stdin is refused'; exit 1; fi\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, cli), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin") // the script needs cat and grep
	return dir
}

func TestRegisterCodexArguments(t *testing.T) {
	dir := fakeCLI(t, "codex", "exit 0")
	env := map[string]string{"DATABASE_URI": "postgres://u@h/d", "PGPASSFILE": "/p"}
	if err := registerCodex(context.Background(), nil, "pg", env, []string{"npx", "-y", "postgres-steward-mcp@1.0.0"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "codex.log"))
	if want := "ARGS mcp add pg --env DATABASE_URI=postgres://u@h/d --env PGPASSFILE=/p -- npx -y postgres-steward-mcp@1.0.0\n"; string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
}

// copilotHome writes an mcp-config.json that holds entry under name pg, or no entry when it is empty.
func copilotHome(t *testing.T, entry string) func(string) string {
	t.Helper()
	home := t.TempDir()
	servers := "{}"
	if entry != "" {
		servers = `{"pg":` + entry + `}`
	}
	if err := os.WriteFile(filepath.Join(home, "mcp-config.json"), []byte(`{"mcpServers":`+servers+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(k string) string {
		if k == "COPILOT_HOME" {
			return home
		}
		return ""
	}
}

func TestRegisterCopilot(t *testing.T) {
	old := `{"type":"local","command":"/old","args":["-o"],"env":{"DATABASE_URI":"postgres://u@h/old"},"tools":["*"]}`
	env := map[string]string{"DATABASE_URI": "postgres://u@h/d?a=1&b=2"}
	t.Run("new entry, no remove", func(t *testing.T) {
		dir := fakeCLI(t, "copilot", "exit 0")
		if err := registerCopilot(context.Background(), copilotHome(t, ""), "pg", env, []string{"/new", "-x"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "copilot.log"))
		if want := "ARGS mcp add pg --env DATABASE_URI=postgres://u@h/d?a=1&b=2 -- /new -x\n"; string(b) != want {
			t.Errorf("got %q, want %q", b, want)
		}
	})
	t.Run("existing entry replaced", func(t *testing.T) {
		dir := fakeCLI(t, "copilot", "exit 0")
		if err := registerCopilot(context.Background(), copilotHome(t, old), "pg", env, []string{"/new"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "copilot.log"))
		if !strings.HasPrefix(string(b), "ARGS mcp remove pg\nARGS mcp add pg ") || strings.Contains(string(b), "/old") {
			t.Errorf("log:\n%s", b)
		}
	})
	t.Run("refused add puts the old entry back", func(t *testing.T) {
		dir := fakeCLI(t, "copilot", `case "$*" in *add*/new*) echo refused; exit 1;; esac; exit 0`)
		err := registerCopilot(context.Background(), copilotHome(t, old), "pg", env, []string{"/new"})
		if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), `previous entry "pg" is unchanged`) {
			t.Fatalf("error %v", err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "copilot.log"))
		if !strings.HasSuffix(string(b), "ARGS mcp add pg --env DATABASE_URI=postgres://u@h/old -- /old -o\n") {
			t.Errorf("the old entry was not added back:\n%s", b)
		}
	})
}

func TestRegisterGeminiArguments(t *testing.T) {
	dir := fakeCLI(t, "gemini", "exit 0")
	env := map[string]string{"DATABASE_URI": "postgres://u@h/d", "PGPASSFILE": "/p"}
	if err := registerGemini(context.Background(), nil, "pg", env, []string{"npx", "-y", "postgres-steward-mcp@1.0.0"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "gemini.log"))
	if want := "ARGS mcp add -s user --env=DATABASE_URI=postgres://u@h/d --env=PGPASSFILE=/p pg npx -- -y postgres-steward-mcp@1.0.0\n"; string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
}

// gemini would store postgres://u@h/d?sslmode for this URI in the environment: it goes last in the arguments
// instead, unless it holds a password, and any other value with "=" is refused before gemini runs.
func TestRegisterGeminiURIWithEqualsSign(t *testing.T) {
	for _, uri := range []string{"postgres://u@h/d?sslmode=require&application_name=x", "postgres://h/d?sslmode=require"} {
		dir := fakeCLI(t, "gemini", "exit 0")
		if err := registerGemini(context.Background(), nil, "pg", map[string]string{"DATABASE_URI": uri, "PGPASSFILE": "/p"}, []string{"npx", "-y", "postgres-steward-mcp@1.0.0"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "gemini.log"))
		if want := "ARGS mcp add -s user --env=PGPASSFILE=/p pg npx -- -y postgres-steward-mcp@1.0.0 " + uri + "\n"; string(b) != want {
			t.Errorf("got %q, want %q", b, want)
		}
	}
	for _, env := range []map[string]string{
		{"DATABASE_URI": "postgres://u:secret@h/d?sslmode=require"},
		{"DATABASE_URI": "postgres://u@h/d", "PGPASSFILE": "/a=b/pgpass"},
	} {
		dir := fakeCLI(t, "gemini", "exit 0")
		err := registerGemini(context.Background(), nil, "pg", env, []string{"/bin/pg"})
		if err == nil || !strings.Contains(err.Error(), "--print") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%v: error %v", env, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "gemini.log")); err == nil {
			t.Errorf("%v: gemini was run", env)
		}
	}
}

func TestSkillsDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct{ client, env, want string }{
		{"codex", "/x", "/x/skills"},
		{"codex", "", filepath.Join(home, ".codex", "skills")},
		{"copilot", "/x", "/x/skills"},
		{"copilot", "", filepath.Join(home, ".copilot", "skills")},
		{"gemini", "/x", "/x/.gemini/skills"}, // GEMINI_CLI_HOME stands for ~
		{"gemini", "", filepath.Join(home, ".gemini", "skills")},
	} {
		cl := findClient(c.client)
		got, err := cl.skillsDir(func(k string) string {
			if k == cl.homeEnv {
				return c.env
			}
			return ""
		})
		if err != nil || got != filepath.FromSlash(c.want) {
			t.Errorf("%s %q: got %s %v, want %s", c.client, c.env, got, err, c.want)
		}
	}
}

// claudeHome writes a .claude.json whose user scope holds entry under name pg, or no entry when it is empty.
func claudeHome(t *testing.T, entry string) func(string) string {
	t.Helper()
	home := t.TempDir()
	servers := "{}"
	if entry != "" {
		servers = `{"pg":` + entry + `}`
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{"mcpServers":`+servers+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(k string) string {
		if k == "CLAUDE_CONFIG_DIR" {
			return home
		}
		return ""
	}
}

func TestRegisterClaude(t *testing.T) {
	old := `{"type":"stdio","command":"/old","args":[],"env":{}}`
	env := map[string]string{"DATABASE_URI": "postgres://u@h/d?a=1&b=2"}
	t.Run("new entry, no remove", func(t *testing.T) {
		dir := fakeCLI(t, "claude", "exit 0")
		if err := registerClaude(context.Background(), claudeHome(t, ""), "pg", env, []string{"/new", "-x"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "claude.log"))
		var got map[string]any
		entry, ok := strings.CutPrefix(strings.TrimSuffix(string(b), "\n"), "ARGS mcp add-json -s user pg ")
		if !ok || json.Unmarshal([]byte(entry), &got) != nil {
			t.Fatalf("log:\n%s", b)
		}
		if got["command"] != "/new" || got["env"].(map[string]any)["DATABASE_URI"] != env["DATABASE_URI"] || got["args"].([]any)[0] != "-x" {
			t.Errorf("entry %v", got)
		}
	})
	t.Run("existing entry replaced", func(t *testing.T) {
		dir := fakeCLI(t, "claude", "exit 0")
		if err := registerClaude(context.Background(), claudeHome(t, old), "pg", env, []string{"/new"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "claude.log"))
		if !strings.HasPrefix(string(b), "ARGS mcp remove -s user pg\nARGS mcp add-json -s user pg {") || strings.Contains(string(b), "/old") {
			t.Errorf("log:\n%s", b)
		}
	})
	t.Run("refused add puts the old entry back", func(t *testing.T) {
		// add-json fails for the new entry only.
		dir := fakeCLI(t, "claude", `case "$*" in *add-json*/new*) echo refused; exit 1;; esac; exit 0`)
		err := registerClaude(context.Background(), claudeHome(t, old), "pg", env, []string{"/new"})
		if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), `previous entry "pg" is unchanged`) {
			t.Fatalf("error %v", err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "claude.log"))
		if !strings.HasSuffix(string(b), "ARGS mcp add-json -s user pg "+old+"\n") {
			t.Errorf("the old entry was not added back:\n%s", b)
		}
	})
}

func TestInstallSkillsKeepsTheUsersOwn(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "skills")
	mine := filepath.Join(dir, "pg-incident")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := &session{version: "1.2.3", out: &out, getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return home
		}
		return ""
	}}
	for range 2 { // the second run replaces what the first wrote
		if err := s.installSkills(findClient("codex")); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(mine, "SKILL.md")); string(b) != "mine" {
		t.Errorf("the user's skill was overwritten")
	}
	for _, name := range skillNames() {
		if name == "pg-incident" {
			continue
		}
		v, err := os.ReadFile(filepath.Join(dir, name, marker))
		if err != nil || string(v) != name+" 1.2.3\n" {
			t.Errorf("%s: marker %q %v", name, v, err)
		}
		if _, err := os.Stat(filepath.Join(dir, name, "SKILL.md")); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if !strings.Contains(out.String(), "kept your own pg-incident") {
		t.Errorf("output:\n%s", out.String())
	}
}

// A skill an earlier version installed and this one no longer ships is removed; the user's own directories, links
// and copies (cp -R of a skill setup wrote, marker included) are not.
func TestInstallSkillsRemovesTheOnesNoLongerShipped(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "skills")
	write := func(rel, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("pg-old-name/SKILL.md", "from 0.4")
	write("pg-old-name/"+marker, "pg-old-name 0.4.0\n")
	write("my-skill/SKILL.md", "mine")
	write("my-slow-query/SKILL.md", "my edits")
	write("my-slow-query/"+marker, "pg-slow-query 1.2.3\n")
	write("pg-slow-query/SKILL.md", "copied from the one setup installed")
	write("pg-slow-query/"+marker, "my-slow-query 1.2.3\n") // copied back under a shipped name: not setup's either
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, marker), []byte("linked 0.4.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	s := &session{version: "1.2.3", out: &out, getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return home
		}
		return ""
	}}
	if err := s.installSkills(findClient("codex")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pg-old-name")); err == nil {
		t.Error("pg-old-name was kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "my-skill", "SKILL.md")); string(b) != "mine" {
		t.Error("the user's skill was removed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "my-slow-query", "SKILL.md")); string(b) != "my edits" {
		t.Error("the user's copy of a skill was removed")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pg-slow-query", "SKILL.md")); string(b) != "copied from the one setup installed" {
		t.Error("a directory whose marker names another one was replaced")
	}
	if _, err := os.Stat(filepath.Join(outside, marker)); err != nil {
		t.Error("the linked directory was emptied")
	}
	if !strings.Contains(out.String(), "removed pg-old-name, which this version no longer ships") {
		t.Errorf("output:\n%s", out.String())
	}
}

// The skills that setup wrote under the project's former name carry the old marker: they are replaced (or removed
// when no longer shipped) like the ones carrying the new marker, and a copy under another name is still left alone.
func TestInstallSkillsReplacesTheOnesWrittenUnderTheOldName(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "skills")
	write := func(rel, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("pg-slow-query/SKILL.md", "from 0.4")
	write("pg-slow-query/"+oldMarker, "pg-slow-query 0.4.3\n")
	write("pg-old-name/SKILL.md", "from 0.4")
	write("pg-old-name/"+oldMarker, "pg-old-name 0.4.3\n")
	write("my-incident/SKILL.md", "my edits")
	write("my-incident/"+oldMarker, "pg-incident 0.4.3\n")
	var out bytes.Buffer
	s := &session{version: "1.2.3", out: &out, getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return home
		}
		return ""
	}}
	if err := s.installSkills(findClient("codex")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pg-slow-query", "SKILL.md")); string(b) == "from 0.4" {
		t.Error("the skill written under the old name was not replaced")
	}
	if v, err := os.ReadFile(filepath.Join(dir, "pg-slow-query", marker)); err != nil || string(v) != "pg-slow-query 1.2.3\n" {
		t.Errorf("new marker %q %v", v, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pg-slow-query", oldMarker)); err == nil {
		t.Error("the old marker was kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "pg-old-name")); err == nil {
		t.Error("pg-old-name was kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "my-incident", "SKILL.md")); string(b) != "my edits" {
		t.Error("the user's copy of a skill was removed")
	}
	if strings.Contains(out.String(), "kept your own") {
		t.Errorf("output:\n%s", out.String())
	}
}

// Every skill names itself as its directory does, says when to use it, and names only tools the server has.
func TestSkillsAreWellFormed(t *testing.T) {
	tools := []string{"execute_sql", "explain_query", "get_object_details", "list_objects", "list_schemas",
		"get_top_queries", "analyze_db_health", "analyze_query_indexes", "analyze_workload_indexes", "analyze_locks"}
	names := skillNames()
	if len(names) != 4 {
		t.Fatalf("skills: %v", names)
	}
	for _, name := range names {
		b, err := fs.ReadFile(skills.FS, name+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		front, _, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
		if !strings.HasPrefix(text, "---\n") || !ok {
			t.Fatalf("%s: no front matter", name)
		}
		if !strings.Contains(front, "\nname: "+name+"\n") && !strings.HasPrefix(front, "name: "+name+"\n") {
			t.Errorf("%s: name does not match the directory", name)
		}
		if !strings.Contains(front, "description: ") || !strings.Contains(front, "Use when") {
			t.Errorf("%s: description must say when to use the skill", name)
		}
		for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == '`' }) {
			if strings.HasPrefix(w, "analyze_") || strings.HasPrefix(w, "get_") || strings.HasPrefix(w, "list_") || strings.HasSuffix(w, "_sql") || strings.HasSuffix(w, "_query") {
				found := false
				for _, tool := range tools {
					found = found || w == tool
				}
				if !found {
					t.Errorf("%s: names %q, which is not a tool", name, w)
				}
			}
		}
	}
}

func TestLineAndConfirm(t *testing.T) {
	s := &session{interactive: true, out: &bytes.Buffer{}, in: bufio.NewReader(strings.NewReader("\nn\nmaybe\n"))}
	for _, want := range []bool{true, false} {
		if got, err := s.confirm("? "); err != nil || got != want {
			t.Errorf("got %v %v, want %v", got, err, want)
		}
	}
	if _, err := s.confirm("? "); err == nil {
		t.Error("maybe: no error")
	}
	s.in = bufio.NewReader(strings.NewReader("secret"))
	if l, err := s.line(""); err != nil || l != "secret" {
		t.Errorf("no newline: %q %v", l, err)
	}
	if _, err := s.line(""); err == nil {
		t.Error("end of input: no error")
	}
}

func TestRunWithoutURIAndTerminal(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Run(context.Background(), nil, "dev", func(string) string { return "" }, strings.NewReader(""), &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "no database URI") {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

// onInterrupt runs an exit func instead of os.Exit; done reports the code it got.
func interrupt(t *testing.T) (chan os.Signal, *bytes.Buffer, chan int, *bool) {
	t.Helper()
	sig := make(chan os.Signal, 1)
	var out bytes.Buffer
	done := make(chan int, 1)
	restored := new(bool)
	go onInterrupt(sig, func() { *restored = true }, &out, func(code int) { done <- code })
	return sig, &out, done, restored
}

func TestInterruptOutsideACriticalStepExitsAtOnce(t *testing.T) {
	sig, _, done, restored := interrupt(t)
	sig <- os.Interrupt
	select {
	case code := <-done:
		if code != 130 || !*restored {
			t.Errorf("code %d, restored %v", code, *restored)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no exit")
	}
	critical.Unlock() // the handler keeps the lock, as the process would end there
}

func TestInterruptWaitsForACriticalStep(t *testing.T) {
	critical.Lock()
	sig, out, done, _ := interrupt(t)
	sig <- os.Interrupt
	select {
	case <-done:
		t.Fatal("exited during the critical step")
	case <-time.After(200 * time.Millisecond):
	}
	critical.Unlock()
	select {
	case code := <-done:
		if code != 130 || !strings.Contains(out.String(), "press Ctrl-C again") {
			t.Errorf("code %d, stderr %q", code, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no exit after the step")
	}
	critical.Unlock()
}

func TestSecondInterruptStopsACriticalStep(t *testing.T) {
	critical.Lock()
	sig, out, done, restored := interrupt(t)
	sig <- os.Interrupt
	time.Sleep(100 * time.Millisecond) // let the handler start waiting
	sig <- os.Interrupt
	select {
	case code := <-done:
		if code != 130 || !*restored || !strings.Contains(out.String(), "stopped during a step") {
			t.Errorf("code %d, restored %v, stderr %q", code, *restored, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second interrupt did not stop")
	}
	critical.Unlock() // the step itself: the handler stopped without the lock
}
