package storage

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/shopspring/decimal"
)

// sortedKeys gives maps one order, so the same history always replays the same.
func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// forEachRow runs a query and visits its rows. The connection is free again
// when it returns.
func forEachRow(ctx context.Context, q querier, visit func(*sql.Rows) error, query string, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := visit(rows); err != nil {
			return errors.Join(err, rows.Close())
		}
	}
	return closeRows(rows)
}

// sumColumn adds amounts as decimals; SQLite would add them as floats.
func sumColumn(ctx context.Context, q querier, query string, args ...any) (decimal.Decimal, error) {
	total := decimal.Zero
	err := forEachRow(ctx, q, func(rows *sql.Rows) error {
		var v decColumn
		err := rows.Scan(&v)
		total = total.Add(dec(v))
		return err
	}, query, args...)
	return total, err
}
