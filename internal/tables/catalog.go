// Package tables keeps the tables and fields that people define. They are rows
// in a catalog, and each has a real table and column in the database.
package tables

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Type is what a field holds.
type Type string

const (
	Text      Type = "text"
	Number    Type = "number"
	Date      Type = "date"
	DateTime  Type = "date_time"
	YesNo     Type = "yes_no"
	Choice    Type = "choice"
	Reference Type = "reference"
	// Journal is a list of entries that are only ever added to. It has no column.
	Journal Type = "journal"
)

// Table is a table with its fields, in the order they were added.
type Table struct {
	ID    int    `json:"-"`
	Name  string `json:"name"`
	Label string `json:"label"`
	// Extends is the name of the table that this one adds fields to. Its records
	// are records of that table too.
	Extends string `json:"extends,omitempty"`
	// Prefix is what the numbers of new records start with. Without one, a table
	// uses that of the table it extends.
	Prefix string `json:"numberPrefix,omitempty"`
	// Hidden tables and fields stay as they are, but the pages leave them out.
	Hidden bool `json:"hidden,omitempty"`
	// Form is how the table's own form is arranged, if someone did.
	Form *Form `json:"form,omitempty"`
	// Fields are the table's own. All has the others too.
	Fields []Field `json:"fields"`
	// Rules say who may do what, besides administrators.
	Rules []Rule `json:"-"`
	// SaveRules say what happens when a record is saved.
	SaveRules []SaveRule `json:"-"`
	// AssignmentRules say who gets a task that nobody has.
	AssignmentRules []AssignmentRule `json:"-"`
	// Lookups fill in fields that follow from others.
	Lookups []Lookup `json:"-"`

	parent  *Table
	storage string
	link    bool
	// own are the fields of tables above that have other choices here.
	own map[string]*Field
}

// Field is one field of a table.
type Field struct {
	ID        int    `json:"-"`
	Name      string `json:"name"`
	Label     string `json:"label"`
	Type      Type   `json:"type"`
	Mandatory bool   `json:"mandatory"`
	Hidden    bool   `json:"hidden,omitempty"`
	// MaxLength is for text, in characters.
	MaxLength int `json:"maxLength,omitempty"`
	// Decimals is for numbers: how many digits come after the point.
	Decimals int `json:"decimals,omitempty"`
	// Table is the name of the table that a reference points to.
	Table   string   `json:"table,omitempty"`
	Choices []Option `json:"choices,omitempty"`
	// Default is the value of a new record that comes without one. Only fields
	// that Servidora brings along have it. DefaultNow and DefaultMe are special.
	Default string `json:"default,omitempty"`

	owner   *Table
	storage string
	below   []Option // what tables that extend this one have instead
}

const (
	DefaultNow = "now" // the current time
	DefaultMe  = "me"  // the person who creates the record
)

// Option is one choice. An inactive one stays on records that have it, but
// can't be chosen any more.
type Option struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Active bool   `json:"active"`
}

// SQL is the table's name in the database. Like Column, it comes from a number
// and never from what a person typed.
func (t *Table) SQL() string {
	if t.storage != "" {
		return t.storage
	}
	return fmt.Sprintf("records.t%d", t.ID)
}

// Sequence counts the numbers of a table that has a prefix.
func (t *Table) Sequence() string { return fmt.Sprintf("records.n%d", t.ID) }

// Chain is the table and those that it extends, the topmost first.
func (t *Table) Chain() []*Table {
	if t.parent == nil {
		return []*Table{t}
	}
	return append(t.parent.Chain(), t)
}

// All is every field of the table's records, those of the topmost table first.
func (t *Table) All() []*Field {
	var all []*Field
	for _, level := range t.Chain() {
		for i := range level.Fields {
			all = append(all, t.version(&level.Fields[i]))
		}
	}
	return all
}

// Owner is the table that has the field's column.
func (f *Field) Owner() *Table { return f.owner }

// Restricted says whether only some roles may read the field.
func (f *Field) Restricted() bool {
	restricted := false
	for _, r := range f.Owner().Rules {
		if r.Field == f.Name && r.Action == Read {
			if r.RoleID == "" {
				return false
			}
			restricted = true
		}
	}
	return restricted
}

// Column is the field's column in its table. A journal has none.
func (f *Field) Column() string {
	if f.storage != "" {
		return f.storage
	}
	return fmt.Sprintf("f%d", f.ID)
}

// Field finds a field by name, also one of a table that t extends. It is nil if
// there is none.
func (t *Table) Field(name string) *Field {
	for level := t; level != nil; level = level.parent {
		for i := range level.Fields {
			if level.Fields[i].Name == name {
				return t.version(&level.Fields[i])
			}
		}
	}
	return nil
}

// version is the field as the records of t have it. A table can have other
// choices for a field than the table that it extends.
func (t *Table) version(f *Field) *Field {
	for level := t; level != nil && level != f.owner; level = level.parent {
		if own := level.own[f.Name]; own != nil {
			return own
		}
	}
	return f
}

// Varies says whether tables below have other choices for the field.
func (f *Field) Varies() bool { return len(f.below) > 0 }

// Possible says whether a record of the table, or of one that extends it, can
// have a choice.
func (f *Field) Possible(value string) bool {
	is := func(o Option) bool { return o.Value == value }
	return slices.ContainsFunc(f.Choices, is) || slices.ContainsFunc(f.below, is)
}

// Versions are the choices of a field in t and the tables below, where they are
// not those that f has in t itself. The key is the table.
func (c *Catalog) Versions(t *Table, name string) map[*Table]*Field {
	versions, here := map[*Table]*Field{}, t.Field(name)
	if here == nil || !here.Varies() {
		return versions
	}
	for _, other := range c.Tables {
		if slices.Contains(other.Chain(), t) {
			if f := other.Field(name); f != here {
				versions[other] = f
			}
		}
	}
	return versions
}

// OfID finds a table by the number that its records have as their class.
func (c *Catalog) OfID(id int) *Table {
	for _, t := range c.Tables {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Catalog is all tables at one moment. Nobody may change it.
type Catalog struct {
	Tables   []*Table // by name
	revision int64
	byName   map[string]*Table
	// These come from the Service.
	After After                                                    `json:"-"`
	Gone  func(ctx context.Context, tx pgx.Tx, ids []string) error `json:"-"`
}

// UnmarshalJSON tells a length of 0, which is wrong, from none.
func (f *Field) UnmarshalJSON(data []byte) error {
	type plain Field
	in := struct {
		*plain
		MaxLength *int `json:"maxLength"`
	}{plain: (*plain)(f)}
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	if in.MaxLength != nil {
		if f.MaxLength = *in.MaxLength; f.MaxLength == 0 {
			f.MaxLength = -1
		}
	}
	return nil
}

// UnmarshalJSON makes a choice active unless it says otherwise.
func (o *Option) UnmarshalJSON(data []byte) error {
	type plain Option
	in := plain{Active: true}
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	*o = Option(in)
	return nil
}

// Table finds a table by name. It is nil if there is none.
func (c *Catalog) Table(name string) *Table { return c.byName[name] }

// Service reads and changes tables.
type Service struct {
	DB *pgxpool.Pool
	// CheckCondition says what is wrong with the condition of a rule for t.
	CheckCondition func(c *Catalog, t *Table, condition string) error
	// CheckValue returns a value the way it is stored, or says what is wrong with it.
	CheckValue func(f *Field, value string) (stored, wrong string)
	// After goes on after a record was made or fields of it changed, by a person or
	// by Servidora itself, in the same transaction.
	After After
	// Gone goes on when records are about to be deleted, in the same transaction.
	Gone func(ctx context.Context, tx pgx.Tx, ids []string) error

	mu    sync.Mutex // held while the catalog is read, so that only one request does
	known *Catalog
}

// After is what follows from every change of a record. who is the access.Person
// that it counts for. This package can't name that type.
type After func(ctx context.Context, tx pgx.Tx, c *Catalog, t *Table, id string, fields []string, isNew bool, who any) error

// Load returns the current catalog. It only asks the database for the revision
// if nothing changed. Tables and columns are never taken away, so a catalog
// stays usable even if someone adds to it right after.
func (s *Service) Load(ctx context.Context) (*Catalog, error) {
	var revision int64
	if err := s.DB.QueryRow(ctx, "SELECT revision FROM tables_revision").Scan(&revision); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known != nil && s.known.revision >= revision {
		return s.known, nil
	}
	var c *Catalog
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		c, err = read(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	c.After, c.Gone = s.After, s.Gone
	s.known = c
	return c, nil
}

func read(ctx context.Context, tx pgx.Tx) (*Catalog, error) {
	c := &Catalog{byName: map[string]*Table{}}
	if err := tx.QueryRow(ctx, "SELECT revision FROM tables_revision").Scan(&c.revision); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, name, label, coalesce(prefix, ''), coalesce(storage, ''), coalesce(parent, 0), link, hidden, form FROM tables ORDER BY name COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	parents := map[*Table]int{}
	c.Tables, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*Table, error) {
		t := &Table{Fields: []Field{}}
		var parent int
		err := row.Scan(&t.ID, &t.Name, &t.Label, &t.Prefix, &t.storage, &parent, &t.link, &t.Hidden, &t.Form)
		parents[t] = parent
		return t, err
	})
	if err != nil {
		return nil, err
	}
	byID := map[int]*Table{}
	for _, t := range c.Tables {
		c.byName[t.Name], byID[t.ID] = t, t
	}
	for t, parent := range parents {
		if t.parent = byID[parent]; t.parent != nil {
			t.Extends = t.parent.Name
		}
	}

	choices := map[int][]Option{}
	rows, err = tx.Query(ctx, "SELECT field_id, value, label, active FROM field_choices ORDER BY field_id, position")
	if err != nil {
		return nil, err
	}
	var field int
	var o Option
	if _, err = pgx.ForEachRow(rows, []any{&field, &o.Value, &o.Label, &o.Active}, func() error {
		choices[field] = append(choices[field], o)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = tx.Query(ctx, `SELECT f.id, table_id, f.name, f.label, type, mandatory, coalesce(max_length, 0), coalesce(decimals, 0), coalesce(t.name, ''), coalesce(preset, ''), coalesce(f.storage, ''), f.hidden
		FROM fields f LEFT JOIN tables t ON t.id = f.target ORDER BY f.id`)
	if err != nil {
		return nil, err
	}
	var f Field
	var table int
	_, err = pgx.ForEachRow(rows, []any{&f.ID, &table, &f.Name, &f.Label, &f.Type, &f.Mandatory, &f.MaxLength, &f.Decimals, &f.Table, &f.Default, &f.storage, &f.Hidden}, func() error {
		f.Choices, f.owner = choices[f.ID], byID[table]
		byID[table].Fields = append(byID[table].Fields, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := readOwnChoices(ctx, tx, byID); err != nil {
		return nil, err
	}
	if err := readLookups(ctx, tx, byID); err != nil {
		return nil, err
	}
	if err := readAssignmentRules(ctx, tx, byID); err != nil {
		return nil, err
	}
	if err := readSaveRules(ctx, tx, byID); err != nil {
		return nil, err
	}
	return c, readRules(ctx, tx, byID)
}

// readOwnChoices reads what tables have instead of the choices of a table above.
func readOwnChoices(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	rows, err := tx.Query(ctx, `SELECT o.table_id, f.name, o.preset, o.choices FROM own_choices o JOIN fields f ON f.id = o.field_id ORDER BY o.table_id, f.id`)
	if err != nil {
		return err
	}
	var table int
	var name, preset string
	var choices []Option
	_, err = pgx.ForEachRow(rows, []any{&table, &name, &preset, &choices}, func() error {
		t := byID[table]
		var above *Field
		for level := t.parent; level != nil && above == nil; level = level.parent {
			for i := range level.Fields {
				if level.Fields[i].Name == name {
					above = &level.Fields[i]
				}
			}
		}
		if above == nil {
			return fmt.Errorf("the table %q has choices for %q, which no table above has", t.Name, name)
		}
		own := *above
		own.Choices, own.Default, own.below = choices, preset, nil
		if t.own == nil {
			t.own = map[string]*Field{}
		}
		t.own[name] = &own
		above.below = append(above.below, choices...)
		choices = nil // the next one gets its own memory
		return nil
	})
	return err
}
