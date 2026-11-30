package setup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// pgpassPath returns the pgpass file the driver reads: PGPASSFILE, else %APPDATA%\postgresql\pgpass.conf on
// Windows, else ~/.pgpass. It returns "" when the home directory is unknown.
func pgpassPath(getenv func(string) string) string {
	if p := getenv("PGPASSFILE"); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		if a := getenv("APPDATA"); a != "" {
			return filepath.Join(a, "postgresql", "pgpass.conf")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pgpass")
}

// displayPath shortens a path under the home directory to ~/...
func displayPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// storePassword writes the password of the bare URI to the pgpass file, then connects with the bare URI to prove
// the driver finds it there.
func (s *session) storePassword(ctx context.Context, bare, password string) error {
	path := pgpassPath(s.getenv)
	if path == "" {
		return errors.New("no home directory to put the pgpass file in: set PGPASSFILE, or use --inline")
	}
	key, err := pgpassKey(bare)
	if err != nil {
		return err
	}
	if err := writePgpass(path, key, password); err != nil {
		return err
	}
	if _, err := check(ctx, bare); err != nil {
		return fmt.Errorf("%s was written, but the connection without a password still fails: %w", displayPath(path), err)
	}
	s.say("✓", "Password stored in %s (readable by you only)", displayPath(path))
	return nil
}

// pgpassKey returns the host, port, database and user under which the driver looks the password up for dsn:
// the values it resolves itself, with localhost for a Unix socket.
func pgpassKey(dsn string) ([4]string, error) {
	pc, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return [4]string{}, fmt.Errorf("parse database URI: %w", err)
	}
	host := pc.Host
	if network, _ := pgconn.NetworkAddress(pc.Host, pc.Port); network == "unix" {
		host = "localhost"
	}
	return [4]string{host, strconv.Itoa(int(pc.Port)), pc.Database, pc.User}, nil
}

// writePgpass sets the password of key in the pgpass file at path: it replaces the line with the same four fields,
// or appends one, and keeps every other line. The file is replaced atomically and left readable by its owner only,
// which libpq requires.
func writePgpass(path string, key [4]string, password string) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	fields := make([]string, 0, 5)
	for _, f := range append(key[:], password) {
		fields = append(fields, pgpassEscape(f))
	}
	entry := strings.Join(fields, ":")
	var lines []string
	replaced := false
	if len(old) > 0 {
		lines = strings.Split(strings.TrimRight(string(old), "\n"), "\n")
	}
	for i, l := range lines {
		if f := pgpassFields(l); len(f) == 5 && [4]string(f[:4]) == key && !strings.HasPrefix(l, "#") {
			lines[i], replaced = entry, true
		}
	}
	if !replaced {
		lines = append(lines, entry)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pgpass-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails harmlessly once renamed
	if _, err := tmp.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// pgpassEscape escapes \ and : as libpq expects in a pgpass field.
func pgpassEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(s)
}

// pgpassFields splits a pgpass line on its unescaped colons and unescapes each field.
func pgpassFields(line string) []string {
	var fields []string
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i++
			b.WriteByte(line[i])
		case c == ':':
			fields = append(fields, b.String())
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(fields, b.String())
}
