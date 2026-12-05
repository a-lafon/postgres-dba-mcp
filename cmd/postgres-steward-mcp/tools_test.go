package main

import (
	"encoding/json"
	"testing"
)

// toolListBudget caps the tool definitions a client loads into the model's context at the start of every session:
// the tools of tools/list, as JSON. Raise it on purpose, in the pull request that needs the room.
const toolListBudget = 8192

func TestToolListStaysCompact(t *testing.T) {
	b, err := json.Marshal(listedTools(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("tools/list: %d bytes of JSON, budget %d", len(b), toolListBudget)
	if len(b) > toolListBudget {
		t.Errorf("tools/list is %d bytes of JSON, over the budget of %d bytes", len(b), toolListBudget)
	}
}
