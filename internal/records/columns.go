package records

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// identity is the type of sys_id. The other standard fields have a type that
// people's fields can have too.
const identity tables.Type = "id"

// column is a value that a name like "caller.department.name" leads to.
type column struct {
	sql  string
	kind tables.Type
	// field is nil for standard fields.
	field *tables.Field
	// target is the table that a reference points to.
	target *tables.Table
	// record is the ID of the record that has the value.
	record string
	shown  string // for standard fields that people see differently
}

// standard are the fields that every record has.
var standard = []struct {
	name, sql string
	kind      tables.Type
}{
	{"sys_id", "%s.id", identity},
	{"sys_class_name", "(SELECT name FROM tables WHERE id = %s.class)", tables.Text},
	{"sys_created_on", "%s.created_at", tables.DateTime},
	{"sys_created_by", "%s.created_by", tables.Text},
	{"sys_updated_on", "%s.updated_at", tables.DateTime},
	{"sys_updated_by", "%s.updated_by", tables.Text},
	{"sys_mod_count", "%s.version", tables.Number},
}

const (
	maxSteps = 5  // references to follow in one name
	maxJoins = 50 // for all names of a request

	// What an answer shows of a journal: its newest entries.
	maxEntries = 100
	maxJournal = 200_000 // characters
)

// builder makes one SELECT. It joins the tables that names lead to.
type builder struct {
	catalog *tables.Catalog
	table   *tables.Table
	joins   []string
	joined  map[string]place
	args    []any
}

type place struct {
	alias string
	table *tables.Table
}

func newBuilder(c *tables.Catalog, t *tables.Table) *builder {
	return &builder{catalog: c, table: t, joined: map[string]place{}}
}

// source reads the records of t under the name alias, with the tables that t
// extends. The topmost table has what every record has, and is called alias.
func source(t *tables.Table, alias string) string {
	sql := ""
	for i, level := range t.Chain() {
		if i == 0 {
			sql = level.SQL() + " " + alias
			continue
		}
		name := levelName(level, alias)
		sql += " JOIN " + level.SQL() + " " + name + " ON " + name + ".id = " + alias + ".id"
	}
	return sql
}

// joinable puts several joined tables in brackets, and leaves a single one alone.
func joinable(source string) string {
	if strings.Contains(source, " JOIN ") {
		return "(" + source + ")"
	}
	return source
}

func levelName(t *tables.Table, alias string) string {
	if depth := len(t.Chain()) - 1; depth > 0 {
		return fmt.Sprintf("%s_%d", alias, depth)
	}
	return alias
}

func fieldSQL(f *tables.Field, alias string) string {
	return levelName(f.Owner(), alias) + "." + f.Column()
}

func (b *builder) arg(v any) string {
	b.args = append(b.args, v)
	return fmt.Sprintf("$%d", len(b.args))
}

func (b *builder) from() string {
	return " FROM " + source(b.table, "a") + strings.Join(b.joins, "")
}

// column finds what a name leads to. It answers false if there is no such field.
func (b *builder) column(name string) (column, bool, error) {
	steps := strings.Split(name, ".")
	at := place{"a", b.table}
	for i, step := range steps {
		col, ok := b.in(at, step)
		if !ok || i == len(steps)-1 {
			return col, ok, nil
		}
		if col.kind != tables.Reference {
			return column{}, false, nil
		}
		path := strings.Join(steps[:i+1], ".")
		next, known := b.joined[path]
		if !known {
			if i >= maxSteps || len(b.joins) >= maxJoins {
				return column{}, false, httpapi.Fail(http.StatusBadRequest, "The request follows too many references: "+name)
			}
			next = place{fmt.Sprintf("j%d", len(b.joins)), col.target}
			b.joins = append(b.joins, " LEFT JOIN "+joinable(source(col.target, next.alias))+" ON "+next.alias+".id = "+col.sql)
			b.joined[path] = next
		}
		at = next
	}
	return column{}, false, nil
}

func (b *builder) in(at place, name string) (column, bool) {
	for _, s := range standard {
		if s.name == name {
			col := column{sql: fmt.Sprintf(s.sql, at.alias), kind: s.kind, record: at.alias + ".id"}
			if name == "sys_class_name" {
				col.shown = fmt.Sprintf("(SELECT label FROM tables WHERE id = %s.class)", at.alias)
			}
			return col, true
		}
	}
	f := at.table.Field(name)
	if f == nil {
		return column{}, false
	}
	return column{sql: fieldSQL(f, at.alias), kind: f.Type, field: f, target: b.catalog.Table(f.Table), record: at.alias + ".id"}, true
}

// value is the stored value as text, or NULL if there is none.
func (c column) value() string {
	switch c.kind {
	case identity, tables.Reference:
		return "replace(" + c.sql + "::text, '-', '')"
	case tables.Number, tables.YesNo:
		return c.sql + "::text"
	case tables.Date:
		return "to_char(" + c.sql + ", 'YYYY-MM-DD')"
	case tables.DateTime:
		return "to_char(" + c.sql + " AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')"
	case tables.Journal:
		return "NULL::text"
	}
	return c.sql
}

// display is the value as people see it, as text.
func (c column) display() string {
	switch {
	case c.shown != "":
		return c.shown
	case c.kind == tables.Choice:
		return fmt.Sprintf("coalesce((SELECT label FROM field_choices WHERE field_id = %d AND value = %s), %s)", c.field.ID, c.sql, c.sql)
	case c.kind == tables.Reference:
		return fmt.Sprintf("(SELECT %s FROM %s WHERE d.id = %s)", title(c.target, "d"), source(c.target, "d"), c.sql)
	case c.kind == tables.Journal:
		return fmt.Sprintf(`(SELECT CASE WHEN length(s) > %d THEN left(s, %d) || E'\n…' ELSE s END FROM (
			SELECT string_agg(to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS') || ' - ' || created_by || E'\n' || body, E'\n\n' ORDER BY id DESC)
			FROM (SELECT * FROM journal_entries WHERE record_id = %s AND field_id = %d ORDER BY id DESC LIMIT %d) e) j (s))`,
			maxJournal, maxJournal, c.record, c.field.ID, maxEntries)
	}
	return c.value()
}

// title is what a record of t is called where another one points to it: its name,
// its number, or else its first text.
func title(t *tables.Table, alias string) string {
	id := "replace(" + alias + ".id::text, '-', '')"
	var best *tables.Field
	for _, f := range t.All() {
		if f.Type != tables.Text {
			continue
		}
		if f.Name == "name" {
			best = f
			break
		}
		if best == nil || f.Name == "number" {
			best = f
		}
	}
	if best == nil {
		return id
	}
	return "coalesce(" + fieldSQL(best, alias) + ", " + id + ")"
}
