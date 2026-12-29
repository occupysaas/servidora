// Package engine is a throwaway proof for roadmap item F3: tables and fields
// are rows in a catalog, and a table can extend another. A record has one row
// in its own table and one in each table above it, under the same id.
//
// It is not the start of the real engine. It has no access checks.
package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schema = `
CREATE TABLE catalog_tables(
  id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name text NOT NULL UNIQUE,
  parent int REFERENCES catalog_tables);
CREATE TABLE catalog_fields(
  id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  table_id int NOT NULL REFERENCES catalog_tables,
  name text NOT NULL,
  type text NOT NULL,
  target int REFERENCES catalog_tables,
  UNIQUE(table_id, name))`

// types maps a field's type to its column type. References are uuid columns.
var types = map[string]string{"text": "text", "number": "bigint", "yes_no": "boolean", "time": "timestamptz", "reference": "uuid"}

var validName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

type Engine struct{ db *pgxpool.Pool }

type Field struct {
	Name, Type, Target string
}

// Filter keeps the records whose field equals the value.
type Filter struct {
	Field string
	Value any
}

type field struct {
	Field
	id, table int
}

// column and table names come from catalog numbers, never from what a person
// typed. So a rename changes no table, and no name can clash with SQL.
func (f field) column() string  { return fmt.Sprintf("t%d.f%d", f.table, f.id) }
func physical(table int) string { return fmt.Sprintf("t%d", table) }

// resolved is a table with everything it inherits, itself first.
type resolved struct {
	chain  []int
	fields []field
}

func (r resolved) root() int { return r.chain[len(r.chain)-1] }
func (r resolved) field(name string) (field, error) {
	for _, f := range r.fields {
		if f.Name == name {
			return f, nil
		}
	}
	return field{}, fmt.Errorf("no field %q", name)
}
func (r resolved) from() string {
	s := physical(r.chain[0])
	for _, t := range r.chain[1:] {
		s += " JOIN " + physical(t) + " USING(id)"
	}
	return s
}

func New(ctx context.Context, db *pgxpool.Pool) (*Engine, error) {
	_, err := db.Exec(ctx, schema)
	return &Engine{db}, err
}

// change runs a catalog change. Changes wait for each other, and give up on a
// busy table after a second, so that they don't hold up everyone else.
func (e *Engine) change(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='1s'; SELECT pg_advisory_xact_lock(7203)"); err != nil {
			return err
		}
		return fn(tx)
	})
}

func resolve(ctx context.Context, tx pgx.Tx, name string) (resolved, error) {
	var r resolved
	rows, err := tx.Query(ctx, `WITH RECURSIVE up AS(
		SELECT id,parent,0 AS depth FROM catalog_tables WHERE name=$1
		UNION ALL SELECT t.id,t.parent,depth+1 FROM catalog_tables t JOIN up ON t.id=up.parent)
		SELECT id FROM up ORDER BY depth`, name)
	if err != nil {
		return r, err
	}
	if r.chain, err = pgx.CollectRows(rows, pgx.RowTo[int]); err != nil {
		return r, err
	}
	if len(r.chain) == 0 {
		return r, fmt.Errorf("no table %q", name)
	}
	rows, err = tx.Query(ctx, `SELECT f.id,table_id,f.name,type,COALESCE(t.name,'') FROM catalog_fields f
		LEFT JOIN catalog_tables t ON t.id=target WHERE table_id=ANY($1) ORDER BY f.id`, r.chain)
	if err != nil {
		return r, err
	}
	r.fields, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f field, err error) {
		err = row.Scan(&f.id, &f.table, &f.Name, &f.Type, &f.Target)
		return
	})
	return r, err
}

// CreateTable adds a table. With a parent, it extends that table.
func (e *Engine) CreateTable(ctx context.Context, name, parent string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("invalid table name %q", name)
	}
	return e.change(ctx, func(tx pgx.Tx) error {
		var above *int
		if parent != "" {
			r, err := resolve(ctx, tx, parent)
			if err != nil {
				return err
			}
			above = &r.chain[0]
		}
		var id int
		if err := tx.QueryRow(ctx, "INSERT INTO catalog_tables(name,parent) VALUES($1,$2) RETURNING id", name, above).Scan(&id); err != nil {
			return err
		}
		// Only a table without a parent says which table a record belongs to.
		columns := "id uuid PRIMARY KEY, class int NOT NULL REFERENCES catalog_tables"
		if above != nil {
			columns = "id uuid PRIMARY KEY REFERENCES " + physical(*above) + " ON DELETE CASCADE"
		}
		_, err := tx.Exec(ctx, "CREATE TABLE "+physical(id)+"("+columns+")")
		return err
	})
}

// AddField adds a field to a table, and so to every table that extends it.
func (e *Engine) AddField(ctx context.Context, table string, f Field) error {
	column, ok := types[f.Type]
	if !validName.MatchString(f.Name) || f.Name == "id" || f.Name == "class" || !ok {
		return fmt.Errorf("invalid field %q of type %q", f.Name, f.Type)
	}
	return e.change(ctx, func(tx pgx.Tx) error {
		r, err := resolve(ctx, tx, table)
		if err != nil {
			return err
		}
		// Neither a table above nor one below may already use the name.
		var taken bool
		if err = tx.QueryRow(ctx, `WITH RECURSIVE down AS(
			SELECT $1::int AS id UNION ALL SELECT t.id FROM catalog_tables t JOIN down ON t.parent=down.id)
			SELECT EXISTS(SELECT FROM catalog_fields WHERE name=$2 AND (table_id=ANY($3) OR table_id IN(SELECT id FROM down)))`,
			r.chain[0], f.Name, r.chain).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return fmt.Errorf("field %q already exists in this family of tables", f.Name)
		}
		var target *int
		if f.Type == "reference" {
			to, err := resolve(ctx, tx, f.Target)
			if err != nil {
				return err
			}
			target = &to.chain[0]
			column += " REFERENCES " + physical(*target)
		}
		var id int
		if err = tx.QueryRow(ctx, "INSERT INTO catalog_fields(table_id,name,type,target) VALUES($1,$2,$3,$4) RETURNING id", r.chain[0], f.Name, f.Type, target).Scan(&id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, fmt.Sprintf("ALTER TABLE %s ADD f%d %s", physical(r.chain[0]), id, column))
		return err
	})
}

// Insert saves a record. An empty id makes a new one. Any 32 hexadecimal
// digits can be given instead, so imported records keep their ids.
func (e *Engine) Insert(ctx context.Context, table, id string, values map[string]any) (string, error) {
	err := pgx.BeginFunc(ctx, e.db, func(tx pgx.Tx) error {
		r, err := resolve(ctx, tx, table)
		if err != nil {
			return err
		}
		if id == "" {
			if err = tx.QueryRow(ctx, "SELECT replace(uuidv7()::text,'-','')").Scan(&id); err != nil {
				return err
			}
		} else if raw, err := hex.DecodeString(id); err != nil || len(raw) != 16 {
			return errors.New("an id is 32 hexadecimal digits")
		}
		id = strings.ToLower(id)
		byTable := map[int][]field{}
		for name := range values {
			f, err := r.field(name)
			if err != nil {
				return err
			}
			byTable[f.table] = append(byTable[f.table], f)
		}
		for _, t := range slices.Backward(r.chain) {
			names, places, args := "id", "$1", []any{id}
			if t == r.root() {
				args = append(args, r.chain[0])
				names, places = "id,class", "$1,$2"
			}
			for _, f := range byTable[t] {
				args = append(args, values[f.Name])
				names += fmt.Sprintf(",f%d", f.id)
				places += fmt.Sprintf(",$%d", len(args))
			}
			if _, err = tx.Exec(ctx, "INSERT INTO "+physical(t)+"("+names+") VALUES("+places+")", args...); err != nil {
				return err
			}
		}
		return nil
	})
	return id, err
}

// List returns the records of a table and of every table that extends it, with
// the table's own and inherited fields. "class" names the record's real table.
func (e *Engine) List(ctx context.Context, table, order string, filters ...Filter) (out []map[string]any, err error) {
	err = pgx.BeginTxFunc(ctx, e.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		r, err := resolve(ctx, tx, table)
		if err != nil {
			return err
		}
		names := []string{"id", "class"}
		columns := fmt.Sprintf("replace(id::text,'-',''),(SELECT name FROM catalog_tables c WHERE c.id=%s.class)", physical(r.root()))
		for _, f := range r.fields {
			names = append(names, f.Name)
			column := f.column()
			if f.Type == "reference" {
				column = "replace(" + column + "::text,'-','')"
			}
			columns += "," + column
		}
		where, args := "true", []any{}
		for _, f := range filters {
			c, err := r.field(f.Field)
			if err != nil {
				return err
			}
			args = append(args, f.Value)
			where += fmt.Sprintf(" AND %s=$%d", c.column(), len(args))
		}
		by := "id"
		if order != "" {
			c, err := r.field(order)
			if err != nil {
				return err
			}
			by = c.column() + ",id"
		}
		rows, err := tx.Query(ctx, "SELECT "+columns+" FROM "+r.from()+" WHERE "+where+" ORDER BY "+by, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
			values, err := row.Values()
			record := map[string]any{}
			for i, v := range values {
				record[names[i]] = v
			}
			return record, err
		})
		return err
	})
	return out, err
}
