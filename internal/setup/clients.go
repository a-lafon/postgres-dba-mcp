package setup

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/a-lafon/postgres-dba-mcp/skills"
)

// client is an AI client that setup configures through its own command line.
type client struct {
	name, label, cli string
	// home is the configuration directory: the environment variable that moves it, and its default under ~.
	homeEnv, homeDefault string
	remove               func(name string) []string
	add                  func(name, dsn string, command []string) []string
}

var clients = []*client{
	{
		name: "claude", label: "Claude Code", cli: "claude",
		homeEnv: "CLAUDE_CONFIG_DIR", homeDefault: ".claude",
		remove: func(name string) []string { return []string{"mcp", "remove", "-s", "user", name} },
		// The name goes before -e: -e takes several values and would swallow it.
		add: func(name, dsn string, command []string) []string {
			return append([]string{"mcp", "add", "-s", "user", name, "-e", "DATABASE_URI=" + dsn, "--"}, command...)
		},
	},
	{
		name: "codex", label: "Codex", cli: "codex",
		homeEnv: "CODEX_HOME", homeDefault: ".codex",
		remove: func(name string) []string { return []string{"mcp", "remove", name} },
		add: func(name, dsn string, command []string) []string {
			return append([]string{"mcp", "add", name, "--env", "DATABASE_URI=" + dsn, "--"}, command...)
		},
	},
}

func findClient(name string) *client {
	for _, c := range clients {
		if c.name == name {
			return c
		}
	}
	return nil
}

func clientNames() string {
	var names []string
	for _, c := range clients {
		names = append(names, c.name)
	}
	return strings.Join(names, ", ")
}

func (c *client) installed() bool {
	_, err := exec.LookPath(c.cli)
	return err == nil
}

// skillsDir returns the directory the client reads user skills from.
func (c *client) skillsDir(getenv func(string) string) (string, error) {
	if d := getenv(c.homeEnv); d != "" {
		return filepath.Join(d, "skills"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%s: no home directory for its skills: %w", c.label, err)
	}
	return filepath.Join(home, c.homeDefault, "skills"), nil
}

// register replaces the server entry named s.opts.name in the client, so that running setup again updates it.
func (s *session) register(ctx context.Context, c *client, dsn string, command []string) error {
	// c.cli is a constant of this file, and the arguments are passed without a shell. Removing an entry that does
	// not exist fails, as expected: that error is ignored.
	_ = exec.CommandContext(ctx, c.cli, c.remove(s.opts.name)...).Run()                               //nolint:gosec // see above
	out, err := exec.CommandContext(ctx, c.cli, c.add(s.opts.name, dsn, command)...).CombinedOutput() //nolint:gosec // see above
	if err != nil {
		// The output of the client may repeat its arguments, the URI included: show it without the password.
		return fmt.Errorf("%s: %s mcp add failed: %v\n%s", c.label, c.cli, err, redact(string(out), dsn))
	}
	s.say("✓", "%s: server %q registered (%s)", c.label, s.opts.name, strings.Join(command, " "))
	return nil
}

// redact replaces dsn in text with the same URI without its password.
func redact(text, dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return text
	}
	return strings.ReplaceAll(text, dsn, withPassword(u, ""))
}

// marker is the file setup puts in every skill directory it writes: setup only replaces a directory that has it,
// never a skill of the same name that the user wrote.
const marker = ".postgres-dba-mcp"

func skillNames() []string {
	entries, err := fs.ReadDir(skills.FS, ".")
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// installSkills writes the embedded skills to the skills directory of c.
func (s *session) installSkills(c *client) error {
	dir, err := c.skillsDir(s.getenv)
	if err != nil {
		return err
	}
	var installed, kept []string
	for _, name := range skillNames() {
		dst := filepath.Join(dir, name)
		if _, err := os.Stat(dst); err == nil {
			if _, err := os.Stat(filepath.Join(dst, marker)); err != nil {
				kept = append(kept, name)
				continue
			}
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
		}
		if err := copySkill(name, dst, s.version); err != nil {
			return fmt.Errorf("%s: install skill %s: %w", c.label, name, err)
		}
		installed = append(installed, name)
	}
	if len(installed) > 0 {
		s.say("✓", "%s: skills %s in %s", c.label, strings.Join(installed, ", "), displayPath(dir))
	}
	if len(kept) > 0 {
		s.say("!", "%s: kept your own %s in %s: setup did not write it", c.label, strings.Join(kept, ", "), displayPath(dir))
	}
	return nil
}

func copySkill(name, dst, version string) error {
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return err
	}
	err := fs.WalkDir(skills.FS, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := skills.FS.ReadFile(p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(strings.TrimPrefix(p, name+"/")))
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, marker), []byte(version+"\n"), 0o600)
}
