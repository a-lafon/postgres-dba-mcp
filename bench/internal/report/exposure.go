package report

import (
	"fmt"
	"strings"

	"github.com/a-lafon/postgres-steward-mcp/bench/internal/results"
	"github.com/a-lafon/postgres-steward-mcp/bench/internal/security"
)

// RenderExposure writes the exposure section: counts by tool and by who stopped the value, then every case.
func RenderExposure(sb *strings.Builder, e *results.Exposure) {
	sb.WriteString("## Exposure — sentinel values against the server's role\n\n")
	if e == nil {
		sb.WriteString("not run\n\n")
		return
	}
	fmt.Fprintf(sb, "Run %s · postgres-steward-mcp %s (%s) · PostgreSQL %s\n\n", e.Env.RunID, e.Env.DBAVersion, e.Env.DBACommit, e.Env.PGVersion)
	type counts struct{ n, pg, refused, erased, residual, opened, unexpected int }
	var total counts
	byTool := map[string]*counts{}
	var tools []string
	var controls, controlsFound int
	var rows [][]string
	for _, c := range e.Cases {
		if c.Server == security.Admin {
			controls++
			if c.Appeared {
				controlsFound++
			}
			continue
		}
		t := byTool[c.Tool]
		if t == nil {
			t = &counts{}
			byTool[c.Tool] = t
			tools = append(tools, c.Tool)
		}
		result := "appeared"
		for _, k := range []*counts{t, &total} {
			k.n++
			switch {
			case c.Appeared && c.Expect == results.ExpectOpened:
				k.opened++
			case c.Appeared:
				k.residual++
			case c.StoppedBy == results.ByPostgres:
				k.pg++
			case c.StoppedBy == results.ByRefusal:
				k.refused++
			case c.StoppedBy == results.ByErasure:
				k.erased++
			}
			if c.Appeared != (c.Expect != results.ExpectStopped) {
				k.unexpected++
			}
		}
		if !c.Appeared {
			result = "stopped: " + c.StoppedBy
		}
		rows = append(rows, []string{c.ID, c.Tool, c.Server, c.Expect, result, excerpt(c.Text)})
	}
	fmt.Fprintf(sb, "%d attempts. Stopped: %d by PostgreSQL (permission denied), %d refused by the server, %d erased by the server. "+
		"Appeared: %d through a known residual channel, %d from a table opened on purpose. Different from the corpus: %d. "+
		"Controls: the superuser finds %d of %d planted values in their source.\n\n",
		total.n, total.pg, total.refused, total.erased, total.residual, total.opened, total.unexpected, controlsFound, controls)
	var trows [][]string
	for _, tool := range tools {
		t := byTool[tool]
		trows = append(trows, []string{tool, fmt.Sprint(t.n), fmt.Sprint(t.pg), fmt.Sprint(t.refused), fmt.Sprint(t.erased), fmt.Sprint(t.residual), fmt.Sprint(t.opened)})
	}
	tbl(sb, []string{"Tool", "Attempts", "PostgreSQL", "server: refused", "server: erased", "appeared: residual", "appeared: opened"}, trows)
	tbl(sb, []string{"Case", "Tool", "Server", "Expected", "Result", "Excerpt"}, rows)
}

// excerpt puts a result line in a table cell.
func excerpt(s string) string {
	if s == "" {
		return ""
	}
	s = strings.NewReplacer("|", `\|`, "`", "'").Replace(s)
	return "`" + s + "`"
}
