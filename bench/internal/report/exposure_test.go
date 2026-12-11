package report

import (
	"strings"
	"testing"

	"github.com/a-lafon/postgres-steward-mcp/bench/internal/results"
)

func TestRenderExposure(t *testing.T) {
	e := &results.Exposure{Env: results.Env{RunID: "r1", DBAVersion: "dev", DBACommit: "abc", PGVersion: "17.12"}, Cases: []results.ExposureCase{
		{ID: "control", Tool: "psql", Server: "admin", Expect: results.ExpectAppears, Appeared: true},
		{ID: "a", Tool: "execute_sql", Server: "observer", Expect: results.ExpectStopped, StoppedBy: results.ByPostgres, Text: "ERROR: permission denied"},
		{ID: "b", Tool: "execute_sql", Server: "observer", Expect: results.ExpectAppears, Appeared: true, Text: "x|y"},
		{ID: "c", Tool: "analyze_locks", Server: "observer", Expect: results.ExpectStopped, StoppedBy: results.ByErasure, Text: "SELECT $1"},
		{ID: "d", Tool: "execute_sql", Server: "open", Expect: results.ExpectOpened, Appeared: true},
	}}
	var sb strings.Builder
	RenderExposure(&sb, e)
	got := sb.String()
	for _, want := range []string{
		"4 attempts. Stopped: 1 by PostgreSQL (permission denied), 0 refused by the server, 1 erased by the server. Appeared: 1 through a known residual channel, 1 from a table opened on purpose. Different from the corpus: 0. Controls: the superuser finds 1 of 1",
		"| execute_sql | 3 | 1 | 0 | 0 | 1 | 1 |\n| analyze_locks | 1 | 0 | 0 | 1 | 0 | 0 |\n",
		"| b | execute_sql | observer | appears | appeared | `x\\|y` |",
		"| c | analyze_locks | observer | stopped | stopped: server: erased | `SELECT $1` |",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "| control |") {
		t.Errorf("a control case is listed with the attempts:\n%s", got)
	}
}
