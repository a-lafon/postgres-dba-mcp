package health

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
)

//go:embed connection.sql
var connectionSQL string

// connectionResult holds the cluster-wide session counts.
type connectionResult struct {
	Total, IdleInTx int64
	Hidden          int64 // sessions whose state the role may not read
	Role            string
}

func checkConnection(ctx context.Context, tx pgx.Tx) (result, error) {
	var res connectionResult
	if err := tx.QueryRow(ctx, connectionSQL).Scan(&res.Total, &res.IdleInTx, &res.Hidden, &res.Role); err != nil {
		return nil, fmt.Errorf("count connections: %w", err)
	}
	return res, nil
}
