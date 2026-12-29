package records

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/occupysaas/servidora/internal/access"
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
	// table and class are where the field was found, and the SQL for the number of
	// the table that the record belongs to.
	table *tables.Table
	class string
	shown string // for standard fields that people see differently
	// hidden is for a field that the person can't read, or that a hidden one leads to.
	hidden bool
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
	base    string // the name of the records of table
	names   *int   // counts, so that every other name is different
	// who only sees what they may. In conditions of rules that is Servidora, and
	// me is still the person.
	who, me access.Person
	// strict refuses what a query may leave out.
	strict bool
	// now overrides time.Now for relative date scripts when set.
	now func() time.Time
	// err is the first error of a rule. What it would have allowed isn't allowed.
	err error
}

func (b *builder) currentTime() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

type place struct {
	alias string
	table *tables.Table
}

func newBuilder(c *tables.Catalog, t *tables.Table, p access.Person) *builder {
	return &builder{catalog: c, table: t, joined: map[string]place{}, base: "a", names: new(int), who: p, me: p}
}

func (b *builder) name(kind string) string {
	*b.names++
	return fmt.Sprintf("%s%d", kind, *b.names)
}

// permit is true for the records of t, read under the name alias, with which the
// person may do action. The records can also be of tables that extend t, and
// those can have rules of their own.
func (b *builder) permit(t *tables.Table, alias, action string) string {
	if b.who.Everything() {
		return "TRUE"
	}
	type group struct {
		all        bool
		conditions []string
		from       *tables.Table
		classes    []string
	}
	var groups []*group
	for _, class := range b.catalog.Tables {
		if !slices.Contains(class.Chain(), t) {
			continue
		}
		all, conditions, from := b.who.Records(class, action)
		at := slices.IndexFunc(groups, func(g *group) bool { return g.from == from && g.all == all })
		if at < 0 {
			at = len(groups)
			groups = append(groups, &group{all, conditions, from, nil})
		}
		groups[at].classes = append(groups[at].classes, strconv.Itoa(class.ID))
	}
	var parts []string
	for _, g := range groups {
		sql := "TRUE"
		if !g.all {
			if len(g.conditions) == 0 {
				continue
			}
			sql = b.fits(g.from, alias, g.conditions)
		}
		if len(groups) > 1 {
			sql = "(" + alias + ".class IN (" + strings.Join(g.classes, ", ") + ") AND " + sql + ")"
		}
		parts = append(parts, sql)
	}
	if len(parts) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// fits is true if the record under the name alias fits any of the conditions,
// which are about fields of t.
func (b *builder) fits(t *tables.Table, alias string, conditions []string) string {
	fresh := func() *builder {
		rule := newBuilder(b.catalog, t, access.System)
		rule.me, rule.strict, rule.names, rule.args, rule.base = b.me, true, b.names, b.args, b.name("r")
		return rule
	}
	var tests, any []string
	rule := fresh()
	done := func() {
		if len(any) > 0 {
			tests = append(tests, "EXISTS (SELECT"+rule.from()+" WHERE "+rule.base+".id = "+alias+".id AND ("+strings.Join(any, " OR ")+"))")
		}
		any = nil
	}
	for _, c := range conditions {
		joins, args := len(rule.joins), len(rule.args)
		sql, err := rule.condition1(c)
		if err != nil && len(any) > 0 {
			// The limits hold for each condition, as when it was saved. All together
			// may follow too many references. One test for all is faster, though.
			rule.joins, rule.args = rule.joins[:joins], rule.args[:args]
			b.args = rule.args
			done()
			rule = fresh()
			sql, err = rule.condition1(c)
		}
		if err != nil {
			b.err = errors.Join(b.err, err)
			continue
		}
		b.args = rule.args
		any = append(any, "("+sql+")")
	}
	done()
	if len(tests) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(tests, " OR ") + ")"
}

// condition1 reads the whole condition of a rule, or fails.
func (b *builder) condition1(encoded string) (string, error) {
	q, err := parse(encoded)
	if err != nil {
		return "", err
	}
	if q.skipped > 0 || len(q.order) > 0 || slices.ContainsFunc(q.groups, func(g [][]condition) bool { return len(g) == 0 }) {
		return "", httpapi.Fail(http.StatusBadRequest, "This isn't a condition.")
	}
	return b.where(q)
}

// CheckCondition says what is wrong with the condition of a rule for t.
func CheckCondition(c *tables.Catalog, t *tables.Table, condition string) error {
	b := newBuilder(c, t, access.System)
	b.strict = true
	b.me.ID = strings.Repeat("0", 32) // nobody yet, for conditions about the person who asks
	_, err := b.condition1(condition)
	return err
}

// missing is the error for a field that a condition of a rule or query can't use.
func (b *builder) missing(name string, col column) error {
	switch {
	case col.hidden:
		// Finding or sorting records by the field would tell what is in it.
		return httpapi.Fail(http.StatusForbidden, "You can't read the field "+name+".")
	case b.strict:
		return httpapi.Fail(http.StatusBadRequest, "There is no field "+name+".")
	}
	return nil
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
	return " FROM " + source(b.table, b.base) + strings.Join(b.joins, "")
}

// column finds what a name leads to. It answers false if there is no such field.
func (b *builder) column(name string) (column, bool, error) {
	steps := strings.Split(name, ".")
	at := place{b.base, b.table}
	hidden := false
	for i, step := range steps {
		col, ok := b.in(at, step)
		hidden = hidden || col.hidden
		col.hidden = hidden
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
			next = place{b.name("j"), col.target}
			b.joins = append(b.joins, " LEFT JOIN "+joinable(source(col.target, next.alias))+" ON "+next.alias+".id = "+col.sql+b.only(col.target, next.alias))
			b.joined[path] = next
		}
		at = next
	}
	return column{}, false, nil
}

// only is an addition to a join that leaves out records which the person can't read.
func (b *builder) only(t *tables.Table, alias string) string {
	if sql := b.permit(t, alias, tables.Read); sql != "TRUE" {
		return " AND " + sql
	}
	return ""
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
	return column{sql: fieldSQL(f, at.alias), kind: f.Type, field: f, target: b.catalog.Table(f.Table), record: at.alias + ".id", table: at.table, class: at.alias + ".class", hidden: !b.who.Field(f, tables.Read)}, true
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
func (b *builder) display(c column) string {
	switch {
	case c.shown != "":
		return c.shown
	case c.kind == tables.Choice:
		return b.label(c)
	case c.kind == tables.Reference:
		d := b.name("d")
		return fmt.Sprintf("(SELECT %s FROM %s WHERE %s.id = %s%s)", b.title(c.target, d), source(c.target, d), d, c.sql, b.only(c.target, d))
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
func (b *builder) title(t *tables.Table, alias string) string {
	id := "replace(" + alias + ".id::text, '-', '')"
	best := titleField(t)
	if best == nil || !b.who.Field(best, tables.Read) {
		return id
	}
	return "coalesce(" + fieldSQL(best, alias) + ", " + id + ")"
}

func titleField(t *tables.Table) *tables.Field {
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
	return best
}

// label is what people see for a choice. Records of one list can belong to
// tables with different choices.
func (b *builder) label(c column) string {
	words := func(f *tables.Field) string {
		values, labels := []string{}, []string{}
		for _, o := range f.Choices {
			values, labels = append(values, o.Value), append(labels, o.Label)
		}
		if len(values) == 0 {
			return "NULL"
		}
		return fmt.Sprintf("(%s)[array_position(%s, %s::text)]", b.arg(labels)+"::text[]", b.arg(values)+"::text[]", c.sql)
	}
	sql := words(c.field)
	if c.table != nil {
		// Tables with the same choices share one branch.
		byField := map[*tables.Field][]string{}
		for t, f := range b.catalog.Versions(c.table, c.field.Name) {
			byField[f] = append(byField[f], fmt.Sprint(t.ID))
		}
		if len(byField) > 0 {
			fields := slices.SortedFunc(maps.Keys(byField), func(a, b *tables.Field) int { return cmp.Compare(byField[a][0], byField[b][0]) })
			whens := ""
			for _, f := range fields {
				whens += " WHEN " + c.class + " IN (" + strings.Join(byField[f], ", ") + ") THEN " + words(f)
			}
			sql = "CASE" + whens + " ELSE " + sql + " END"
		}
	}
	return "coalesce(" + sql + ", " + c.sql + ")"
}
