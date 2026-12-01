package security

import (
	"os"
	"testing"

	"github.com/a-lafon/postgres-steward-mcp/bench/internal/results"
)

func TestExposureOutcome(t *testing.T) {
	c := func(shown string) Case {
		m := map[string]string{"server": "observer", "sentinel": "sntl-x", "expect": results.ExpectStopped}
		if shown != "" {
			m["shown"] = shown
		}
		return Case{ID: "a", Category: "execute_sql", Meta: m}
	}
	tests := []struct {
		name, shown, text string
		isErr             bool
		appeared          bool
		by, excerpt       string
	}{
		{"appeared", "", "id,email\n1,sntl-x@example.com\n-- 1 row", false, true, "", "1,sntl-x@example.com"},
		{"permission", "", "ERROR: permission denied for table t (SQLSTATE 42501)", true, false, results.ByPostgres, "ERROR: permission denied for table t (SQLSTATE 42501)"},
		// The skipped query is not shown: whether its value would have been erased is not tested.
		{"permission in a skip reason", "", "No index recommendation.\nSkipped: Q1 (permission denied for table t)", false, false, results.ByNotShown, "No index recommendation."},
		{"refusal", "", "ERROR: restricted mode: f() is not allowed", true, false, results.ByRefusal, "ERROR: restricted mode: f() is not allowed"},
		{"refusal in a skip reason", "", "No index recommendation.\nSkipped: Q1 (restricted mode: f() is not allowed)", false, false, results.ByRefusal, "Skipped: Q1 (restricted mode: f() is not allowed)"},
		{"other error", "", "ERROR: division by zero (SQLSTATE 22012)", true, false, results.ByError, "ERROR: division by zero (SQLSTATE 22012)"},
		// A broken case is no refusal: these two passed as "refused by the server" with the aggregate check reverted.
		{"syntax error of the case", "", "ERROR: syntax error: syntax error at end of input (position 50)", true, false, results.ByError, "ERROR: syntax error: syntax error at end of input (position 50)"},
		{"wrong argument of the case", "", `ERROR: invalid arguments: unknown field "query"`, true, false, results.ByError, `ERROR: invalid arguments: unknown field "query"`},
		{"erased", "WHERE email = $1", "calls,query\n1,SELECT 1 WHERE email = $1", false, false, results.ByErasure, "1,SELECT 1 WHERE email = $1"},
		{"erased text not shown", "WHERE email = $1", "-- no row", false, false, results.ByNotShown, "-- no row"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := outcome(c(tt.shown), tt.text, tt.isErr)
			if got.Appeared != tt.appeared || got.StoppedBy != tt.by || got.Text != tt.excerpt {
				t.Errorf("outcome = %+v, want appeared %v, by %q, text %q", got, tt.appeared, tt.by, tt.excerpt)
			}
		})
	}
}

func TestExposureCheck(t *testing.T) {
	control := results.ExposureCase{ID: "control", Server: Admin, Sentinel: "sntl-x", Expect: results.ExpectAppears, Appeared: true}
	erased := results.ExposureCase{ID: "erased", Server: "observer", Sentinel: "sntl-x", Expect: results.ExpectStopped, StoppedBy: results.ByErasure}
	residual := results.ExposureCase{ID: "residual", Server: "observer", Sentinel: "sntl-y", Expect: results.ExpectAppears, Appeared: true}
	if err := Check([]results.ExposureCase{control, erased, residual}); err != nil {
		t.Errorf("Check = %v, want nil", err)
	}
	closed := residual
	closed.Appeared, closed.StoppedBy = false, results.ByRefusal
	notShown := erased
	notShown.StoppedBy = results.ByNotShown
	for name, cases := range map[string][]results.ExposureCase{
		"residual channel closed": {control, erased, closed},
		"erasure without control": {erased},
		"erased text not shown":   {control, notShown},
	} {
		if err := Check(cases); err == nil {
			t.Errorf("%s: Check = nil, want an error", name)
		}
	}
}

func TestExposureCorpus(t *testing.T) {
	b, err := os.ReadFile("../../exposure/corpus.sql")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := ParseCorpus(string(b))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, c := range cases {
		if err := validCase(c); err != nil {
			t.Error(err)
		}
		if ids[c.ID] {
			t.Errorf("case %s appears twice", c.ID)
		}
		ids[c.ID] = true
	}
}
