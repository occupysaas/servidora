// Package tables keeps the tables and fields that people define. They are rows
// in a catalog, and each has a real table and column in the database.
package tables

import (
	"context"
	"encoding/json"
	"fmt"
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
	// Lookups derive a target field's value when matching fields hold given values.
	Lookups []Lookup `json:"-"`

	parent  *Table
	storage string
	link    bool
}

// Lookup sets Target to Value whenever every field in Match holds its value on
// a record of the table.
type Lookup struct {
	Match  map[string]string
	Target *Field
	Value  string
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
			all = append(all, &level.Fields[i])
		}
	}
	return all
}

// AllLookups returns all field lookups along t's inheritance chain, topmost first.
func (t *Table) AllLookups() []Lookup {
	var all []Lookup
	for _, level := range t.Chain() {
		all = append(all, level.Lookups...)
	}
	return all
}

// Owner is the table that has the field's column.
func (f *Field) Owner() *Table { return f.owner }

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
	for ; t != nil; t = t.parent {
		for i := range t.Fields {
			if t.Fields[i].Name == name {
				return &t.Fields[i]
			}
		}
	}
	return nil
}

// Catalog is all tables at one moment. Nobody may change it.
type Catalog struct {
	Tables   []*Table // by name
	revision int64
	byName   map[string]*Table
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

	mu    sync.Mutex // held while the catalog is read, so that only one request does
	known *Catalog
}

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
	if err := readLookups(ctx, tx, byID); err != nil {
		return nil, err
	}
	return c, readRules(ctx, tx, byID)
}

func readLookups(ctx context.Context, tx pgx.Tx, byID map[int]*Table) error {
	fieldByID := map[int]*Field{}
	for _, t := range byID {
		for i := range t.Fields {
			fieldByID[t.Fields[i].ID] = &t.Fields[i]
		}
	}
	rows, err := tx.Query(ctx, `SELECT table_id, match_values, target_field, target_value FROM field_lookups ORDER BY position, id`)
	if err != nil {
		return err
	}
	var tableID, targetID int
	var matchRaw []byte
	var targetVal string
	_, err = pgx.ForEachRow(rows, []any{&tableID, &matchRaw, &targetID, &targetVal}, func() error {
		t, f := byID[tableID], fieldByID[targetID]
		if t == nil || f == nil {
			return nil
		}
		var m map[string]string
		if err := json.Unmarshal(matchRaw, &m); err != nil {
			return err
		}
		t.Lookups = append(t.Lookups, Lookup{Match: m, Target: f, Value: targetVal})
		return nil
	})
	return err
}
