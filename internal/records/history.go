package records

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// maxShown is how many characters of a value the history shows.
const maxShown = 1000

type shownValue struct {
	Value   string `json:"value"`
	Display string `json:"display"`
}

type fieldChange struct {
	Field string     `json:"field"`
	Label string     `json:"label"`
	Old   shownValue `json:"old"`
	New   shownValue `json:"new"`
}

type recordChange struct {
	Version int           `json:"version"`
	At      time.Time     `json:"at"`
	By      string        `json:"by"`
	Fields  []fieldChange `json:"fields"`
}

// remember keeps what a change did to one field.
func remember(ctx context.Context, tx pgx.Tx, id string, version int, f *tables.Field, old, now *string, who string) error {
	_, err := tx.Exec(ctx, `INSERT INTO record_history (record_id, version, field_id, old_value, new_value, at, by)
		VALUES ($1::uuid, $2, $3, $4, $5, date_trunc('second', clock_timestamp()), $6)`, id, version, f.ID, old, now, who)
	return err
}

// history lists the changes of a record, the newest first. Fields that the
// person can't read are left out, and a change of only such fields too.
func (s *Service) history(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	before, err := history.Before(r)
	if err != nil {
		return err
	}
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoRecord
	}
	changes, more := []recordChange{}, false
	err = pgx.BeginTxFunc(ctx, s.Tables.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if yes, err := allowed(ctx, tx, c, t, id, p, tables.Read); err != nil {
			return err
		} else if !yes {
			return errNoRecord
		}
		// The record can be of a table that extends t and has more fields.
		var class int
		err := tx.QueryRow(ctx, "SELECT class FROM "+t.Chain()[0].SQL()+" WHERE id = $1::uuid", id).Scan(&class)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		} else if err != nil {
			return err
		}
		fields, ids := map[int]*tables.Field{}, []int{}
		for _, own := range c.Tables {
			if own.ID != class {
				continue
			}
			for _, f := range own.All() {
				if p.Field(f, tables.Read) {
					fields[f.ID] = f
					ids = append(ids, f.ID)
				}
			}
		}
		rows, err := tx.Query(ctx, fmt.Sprintf(`SELECT version, at, by, field_id, coalesce(left(old_value, %d), ''), coalesce(left(new_value, %[1]d), '')
			FROM record_history WHERE record_id = $1::uuid AND field_id = ANY($2) AND version IN (
				SELECT DISTINCT version FROM record_history WHERE record_id = $1::uuid AND field_id = ANY($2) AND version < $3 ORDER BY version DESC LIMIT $4)
			ORDER BY version DESC, id`, maxShown+1), id, ids, before, history.Page+1)
		if err != nil {
			return err
		}
		var one recordChange
		var field int
		var old, now string
		if _, err := pgx.ForEachRow(rows, []any{&one.Version, &one.At, &one.By, &field, &old, &now}, func() error {
			if n := len(changes); n == 0 || changes[n-1].Version != one.Version {
				changes = append(changes, one)
			}
			last := &changes[len(changes)-1]
			f := fields[field]
			last.Fields = append(last.Fields, fieldChange{f.Name, f.Label, shownAs(f, old), shownAs(f, now)})
			return nil
		}); err != nil {
			return err
		}
		if more = len(changes) > history.Page; more {
			changes = changes[:history.Page]
		}
		return nameReferences(ctx, tx, c, t, class, p, changes)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"changes": changes, "more": more})
	return nil
}

func shownAs(f *tables.Field, value string) shownValue {
	if text := []rune(value); len(text) > maxShown {
		value = string(text[:maxShown]) + "…"
	}
	v := shownValue{value, value}
	switch f.Type {
	case tables.Choice:
		for _, o := range f.Choices {
			if o.Value == value {
				v.Display = o.Label
			}
		}
	case tables.Reference:
		v.Display = "" // until nameReferences finds its name
	}
	return v
}

// nameReferences fills in the names of records that fields pointed to, as far as
// they still exist and the person can read them.
func nameReferences(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, class int, p access.Person, changes []recordChange) error {
	own := t
	for _, other := range c.Tables {
		if other.ID == class {
			own = other
		}
	}
	values := map[*tables.Table][]*shownValue{}
	for i := range changes {
		for j := range changes[i].Fields {
			change := &changes[i].Fields[j]
			if f := own.Field(change.Field); f.Type == tables.Reference {
				target := c.Table(f.Table)
				values[target] = append(values[target], &change.Old, &change.New)
			}
		}
	}
	for target, all := range values {
		var ids []string
		for _, v := range all {
			if v.Value != "" && !slices.Contains(ids, v.Value) {
				ids = append(ids, v.Value)
			}
		}
		b := newBuilder(c, target, p)
		sql := "SELECT replace(a.id::text, '-', ''), " + b.title(target, "a") + b.from() + " WHERE a.id = ANY(" + b.arg(ids) + "::text[]::uuid[]) AND " + b.permit(target, "a", tables.Read)
		if b.err != nil {
			return b.err
		}
		rows, err := tx.Query(ctx, sql, b.args...)
		if err != nil {
			return err
		}
		names := map[string]string{}
		var id, name string
		if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
			return err
		}
		for _, v := range all {
			v.Display = names[strings.ToLower(v.Value)]
		}
	}
	return nil
}

// logged adds a change of people, groups and roles to the administration log.
func logged(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id, action string, ch change, who string) error {
	if !t.Protected() {
		return nil
	}
	detail := map[string]any{}
	for _, s := range ch.sets {
		if s.value != nil && len(*s.value) <= maxShown {
			detail[s.field.Name] = *s.value
		} else {
			detail[s.field.Name] = nil
		}
	}
	names, err := linked(ctx, tx, c, t, id)
	if err != nil {
		return err
	}
	return history.Log(ctx, tx, who, action, t.Name, id, map[string]any{"values": detail, "names": names})
}

// linked returns what the records are called that a record points to. The log
// has to say who got which role even after both are gone.
func linked(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string) (map[string]string, error) {
	names := map[string]string{}
	for _, f := range t.All() {
		if f.Type != tables.Reference {
			continue
		}
		target := c.Table(f.Table)
		b := newBuilder(c, target, access.System)
		var name string
		err := tx.QueryRow(ctx, "SELECT "+b.title(target, "b")+" FROM "+source(t, "a")+" JOIN "+joinable(source(target, "b"))+" ON b.id = "+fieldSQL(f, "a")+" WHERE a.id = $1::uuid", id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		names[f.Name] = name
	}
	return names, nil
}
