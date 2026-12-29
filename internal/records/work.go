package records

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/tables"
)

// work is a transaction that remembers which records changed. What follows from
// them, such as service levels and flows, waits until the change is complete, so
// that it doesn't see half of an order. A part that is rolled back is forgotten.
type work struct {
	pgx.Tx
	above *work
	todo  []*job
	spent int // of the topmost one
}

// job is a record with what changed in it.
type job struct {
	ctx    context.Context // of the change
	c      *tables.Catalog
	t      *tables.Table
	id     string
	fields []string
	isNew  bool
	p      access.Person
}

func (w *work) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := w.Tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &work{Tx: tx, above: w}, nil
}

func (w *work) Commit(ctx context.Context) error {
	if err := w.Tx.Commit(ctx); err != nil {
		return err
	}
	if w.above != nil {
		for _, j := range w.todo {
			w.above.add(j)
		}
	}
	w.todo = nil
	return nil
}

func (w *work) Rollback(ctx context.Context) error {
	w.todo = nil
	return w.Tx.Rollback(ctx)
}

// add counts several changes of a record that wait as one.
func (w *work) add(j *job) {
	i := slices.IndexFunc(w.todo, func(other *job) bool { return other.id == j.id })
	if i < 0 {
		w.todo = append(w.todo, j)
		return
	}
	known := w.todo[i]
	known.isNew = known.isNew || j.isNew
	for _, name := range j.fields {
		if !slices.Contains(known.fields, name) {
			known.fields = append(known.fields, name)
		}
	}
}

func (w *work) top() *work {
	for w.above != nil {
		w = w.above
	}
	return w
}

// after remembers a change, also one of Servidora's own.
func after(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, fields []string, isNew bool, p access.Person) error {
	if c.After == nil || !isNew && len(fields) == 0 {
		return nil
	}
	w, ok := tx.(*work)
	if !ok {
		w = &work{Tx: tx}
	}
	w.add(&job{ctx, c, t, id, slices.Clone(fields), isNew, p})
	if !ok {
		return Follow(ctx, w)
	}
	return nil
}

// Follow does now what follows from the changes so far in tx, and from those that
// this leads to. Writing does it at the end.
func Follow(_ context.Context, tx pgx.Tx) error {
	w, ok := tx.(*work)
	if !ok {
		return nil
	}
	for len(w.todo) > 0 {
		j := w.todo[0]
		w.todo = w.todo[1:]
		if err := j.c.After(j.ctx, w, j.c, j.t, j.id, j.fields, j.isNew, j.p); err != nil {
			return err
		}
	}
	return nil
}

// Spend counts a step that follows from one change by a person, and returns how
// many there were. Whoever takes steps has to stop at some point.
func Spend(tx pgx.Tx) int {
	w, ok := tx.(*work)
	if !ok {
		return 1
	}
	w = w.top()
	w.spent++
	return w.spent
}

// afresh starts to count again, for a change by a person.
func afresh(tx pgx.Tx) {
	if w, ok := tx.(*work); ok {
		w.top().spent = 0
	}
}
