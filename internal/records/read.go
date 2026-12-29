// Package records reads and changes the records of the tables that people
// define. Its API follows ServiceNow's public documentation of the Table API.
package records

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxPage    = 10_000 // records in one answer
	maxColumns = 830    // fields of a record in one answer
)

var (
	errNoTable  = httpapi.Fail(http.StatusNotFound, "There is no such table.")
	errNoRecord = httpapi.Fail(http.StatusNotFound, "There is no such record.")
)

// view says how a program wants to see records.
type view struct {
	fields          []string // nil for all
	display, stored bool     // at least one is true
	links           string   // what addresses of records start with, or empty for none
}

type output struct {
	name string
	column
}

func (b *builder) outputs(v view) ([]output, error) {
	names := v.fields
	if names == nil {
		for _, s := range standard {
			names = append(names, s.name)
		}
		for _, f := range b.table.All() {
			names = append(names, f.Name)
		}
	}
	var all []output
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if seen[name] {
			continue
		}
		seen[name] = true
		col, ok, err := b.column(name)
		if err != nil {
			return nil, err
		}
		if ok && !col.hidden {
			all = append(all, output{name, col})
		}
		if len(all) > maxColumns {
			return nil, httpapi.Fail(http.StatusBadRequest, "The request asks for too many fields.")
		}
	}
	return all, nil
}

func (b *builder) selecting(all []output, v view) string {
	columns := []string{"1"} // for a request without any field that exists
	for _, o := range all {
		columns = append(columns, o.value())
		if v.display {
			columns = append(columns, b.display(o.column))
		}
	}
	return "SELECT " + strings.Join(columns, ", ")
}

// writeRecord writes the current row as JSON.
func writeRecord(w *bufio.Writer, rows pgx.Rows, all []output, v view) error {
	var one int
	values := make([]*string, 0, 2*len(all))
	into := []any{&one}
	step := 1
	if v.display {
		step = 2
	}
	for range len(all) * step {
		values = append(values, nil)
	}
	for i := range values {
		into = append(into, &values[i])
	}
	if err := rows.Scan(into...); err != nil {
		return err
	}
	get := func(i int) string {
		if values[i] == nil {
			return ""
		}
		return *values[i]
	}
	_ = w.WriteByte('{')
	for i, o := range all {
		if i > 0 {
			_ = w.WriteByte(',')
		}
		stored, shown := get(i*step), ""
		if v.display {
			shown = get(i*step + 1)
		}
		link := ""
		if o.kind == tables.Reference && v.links != "" && stored != "" {
			link = v.links + o.target.Name + "/" + stored
		}
		var value any = stored
		switch {
		case v.display && v.stored:
			both := map[string]string{"display_value": shown, "value": stored}
			if link != "" {
				both["link"] = link
			}
			value = both
		case v.display && link != "":
			value = map[string]string{"display_value": shown, "link": link}
		case v.display:
			value = shown
		case link != "":
			value = map[string]string{"link": link, "value": stored}
		}
		if err := writeJSON(w, o.name); err != nil {
			return err
		}
		_ = w.WriteByte(':')
		if err := writeJSON(w, value); err != nil {
			return err
		}
	}
	return w.WriteByte('}')
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err == nil {
		_, err = w.Write(data)
	}
	return err
}

// one writes the answer with a single record, or errNoRecord.
func one(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, v view, out *bufio.Writer) error {
	b := newBuilder(c, t, p)
	all, err := b.outputs(v)
	if err != nil {
		return err
	}
	sql := b.selecting(all, v) + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid AND " + b.permit(t, "a", tables.Read)
	if b.err != nil {
		return b.err
	}
	rows, err := tx.Query(ctx, sql, b.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return errNoRecord
	}
	_, _ = out.WriteString(`{"result":`)
	if err := writeRecord(out, rows, all, v); err != nil {
		return err
	}
	_, _ = out.WriteString("}\n")
	rows.Close()
	return rows.Err()
}
