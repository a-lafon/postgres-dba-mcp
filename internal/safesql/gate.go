package safesql

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed gate.sql
var gateSQL string

// FuncRef is a function call that the name rules left undecided.
type FuncRef struct {
	// Schema is the qualifier as written, empty when the call is unqualified.
	Schema string
	// Name is the function name as written.
	Name string
	// Full is every name part joined by '.', as the client wrote them.
	Full string
	// Implicit marks a name written as a field, (expr).name or alias.name: it calls a function with that one
	// value as its argument when there is no field of that name, so only a function callable with one argument
	// counts.
	Implicit bool
	// Denied marks an implicit name that the name rules deny: it is refused as soon as it reaches a function,
	// built-in included.
	Denied bool
}

// Gate refuses the statement when one of its undecided calls reaches a
// function that PostgreSQL does not ship and that is SECURITY DEFINER, or,
// when executes is set, VOLATILE and cleared by no review. A denied name
// written as a field is refused when it reaches any function.
//
// A SECURITY DEFINER function runs with the rights of its owner, so it can
// return what the server's role cannot read. It is refused even when the
// statement is only planned: the planner evaluates STABLE and IMMUTABLE calls
// with constant arguments, and the plan or an error then carries their value.
//
// A READ ONLY transaction refuses SQL writes, but not what an extension does
// in C, in another session or outside the database, so a VOLATILE function
// that nobody classified fails closed. The planner never evaluates one, so a
// statement that is only planned passes executes false.
//
// The query runs in tx, so the names resolve against the same search_path as
// the statement itself.
func Gate(ctx context.Context, tx pgx.Tx, refs []FuncRef, executes bool) error {
	if len(refs) == 0 {
		return nil
	}
	schemas, names := make([]string, len(refs)), make([]string, len(refs))
	implicit, denied := make([]bool, len(refs)), make([]bool, len(refs))
	for i, r := range refs {
		schemas[i], names[i], implicit[i], denied[i] = r.Schema, r.Name, r.Implicit, r.Denied
	}
	rows, err := tx.Query(ctx, gateSQL, schemas, names, implicit, denied)
	if err != nil {
		return unclassified(err)
	}
	defer rows.Close()
	deny, definer, volatile := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for rows.Next() {
		var ord int
		var extension string
		var isVolatile, isDefiner, isDenied bool
		if err := rows.Scan(&ord, &extension, &isVolatile, &isDefiner, &isDenied); err != nil {
			return unclassified(err)
		}
		if ord < 1 || ord > len(refs) {
			continue
		}
		if isDenied {
			deny[ord] = true
		}
		if isDefiner {
			definer[ord] = true
		}
		if isVolatile && executes && !reviewedSafe(extension, refs[ord-1].Name) {
			volatile[ord] = true
		}
	}
	if err := rows.Err(); err != nil {
		return unclassified(err)
	}
	if listed, _ := refused(refs, deny); listed != "" {
		return fmt.Errorf("restricted mode: function %s is not allowed%s", listed, fieldNote(refs, deny))
	}
	if listed, first := refused(refs, definer); listed != "" {
		return fmt.Errorf("restricted mode: %s is SECURITY DEFINER, so it runs with the rights of its owner, "+
			"not those of the server's role; pass --allow-function %s to call it anyway%s", listed, first, fieldNote(refs, definer))
	}
	if listed, first := refused(refs, volatile); listed != "" {
		return fmt.Errorf(
			"restricted mode: %s is VOLATILE and was not reviewed, so a read-only transaction cannot undo what it may do; "+
				"declare it STABLE if it only reads, or pass --allow-function %s%s",
			listed, first, fieldNote(refs, volatile))
	}
	return nil
}

// fieldNote explains a refusal that reached a function through a name written as a field, which a real column of
// that name also is: PostgreSQL reads the column when there is one, but only the plan would tell.
func fieldNote(refs []FuncRef, set map[int]bool) string {
	for i, r := range refs {
		if set[i+1] && r.Implicit {
			return fmt.Sprintf(" (written alias.%[1]s or (expr).%[1]s, it calls %[1]s(expr) when there is no column %[1]s; "+
				"to read a column of that name, select it without a qualifier, from a subquery if needed)", r.Full)
		}
	}
	return ""
}

// refused lists the calls of refs whose 1-based position is in set, and names the first one.
func refused(refs []FuncRef, set map[int]bool) (listed, first string) {
	var names []string
	for i, r := range refs {
		if !set[i+1] {
			continue
		}
		if len(names) == 0 {
			first = r.Full
		}
		names = append(names, r.Full+"()")
	}
	return strings.Join(names, ", "), first
}

// unclassified reports that the catalog query itself failed: the gate cannot
// tell what the call reaches, so the statement does not run.
func unclassified(err error) error {
	return fmt.Errorf("restricted mode: cannot classify the functions of the query: %w", err)
}
