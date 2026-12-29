package tables

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Lookup gives the field Target the value Value when every field in Match got
// the value there. It counts for the tables that extend its table too.
type Lookup struct {
	Match  map[string]string
	Target string
	Value  string
	// Firm lookups count even if the person chose another value for Target, because
	// the fields have to fit together.
	Firm bool
}

func readLookups(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	rows, err := tx.Query(ctx, `SELECT l.table_id, l.match_values, f.name, l.target_value, l.firm
		FROM field_lookups l JOIN fields f ON f.id = l.target_field ORDER BY l.table_id, l.position, l.id`)
	if err != nil {
		return err
	}
	var table int
	var l Lookup
	_, err = pgx.ForEachRow(rows, []any{&table, &l.Match, &l.Target, &l.Value, &l.Firm}, func() error {
		byID[table].Lookups = append(byID[table].Lookups, l)
		l.Match = nil // the next one gets its own memory
		return nil
	})
	return err
}

// AllLookups are the lookups for records of t, those of the topmost table first.
func (t *Table) AllLookups() []Lookup {
	var all []Lookup
	for _, level := range t.Chain() {
		all = append(all, level.Lookups...)
	}
	return all
}
