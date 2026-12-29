package tables

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Any fixed number works, as long as every Servidora server uses the same one.
const changeLock = 4_710_233_903

// alone runs do while no other server or request changes tables or builds
// indexes. Everyone else asks again and again, without a connection of their own.
// They must not wait in the database: building an index waits for whoever waits
// there, and so neither would ever go on.
func (s *Service) alone(ctx context.Context, do func(*pgxpool.Conn) error) error {
	for end := time.Now().Add(20 * time.Second); ; {
		conn, err := s.DB.Acquire(ctx)
		if err != nil {
			return err
		}
		var mine bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", int64(changeLock)).Scan(&mine); err != nil {
			// The lock may be ours without us knowing. Closing gives it back.
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
			conn.Release()
			return err
		}
		if mine {
			defer conn.Release()
			defer unlock(ctx, conn)
			return do(conn)
		}
		conn.Release()
		if time.Now().After(end) {
			return errBusy
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func unlock(ctx context.Context, conn *pgxpool.Conn) {
	// Also when the request has ended.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(changeLock)); err != nil {
		_ = conn.Conn().Close(ctx)
	}
}

type index struct {
	Name, Schema  string
	Table, Column string
	Broken        bool // half built
}

// missing finds the reference fields without a usable index.
func missing(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]index, error) {
	rows, err := db.Query(ctx, `SELECT 'i' || f.id, s.schema, coalesce(t.storage, 'records.t' || t.id), coalesce(f.storage, 'f' || f.id), i.indexrelid IS NOT NULL
		FROM fields f JOIN tables t ON t.id = f.table_id
		CROSS JOIN LATERAL (SELECT split_part(coalesce(t.storage, 'records.'), '.', 1)) s (schema)
		LEFT JOIN pg_index i ON i.indexrelid = to_regclass(format('%s.i%s', s.schema, f.id))
		WHERE f.type = 'reference' AND i.indisvalid IS NOT TRUE ORDER BY f.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[index])
}

// AddIndexes builds the indexes that reference fields still need. Without one,
// deleting a record would read all records of every table that can point to it.
func (s *Service) AddIndexes(ctx context.Context) error {
	if todo, err := missing(ctx, s.DB); err != nil || len(todo) == 0 {
		return err
	}
	return s.alone(ctx, func(conn *pgxpool.Conn) error { return addIndexes(ctx, conn) })
}

// addIndexes lets people go on saving meanwhile, so it can't be part of the
// change that adds a field. It waits for long reports, but not forever: what it
// leaves half built is made again the next time.
func addIndexes(ctx context.Context, conn *pgxpool.Conn) error {
	todo, err := missing(ctx, conn)
	if err != nil || len(todo) == 0 {
		return err
	}
	if _, err := conn.Exec(ctx, "SET lock_timeout = '10s'"); err != nil {
		return err
	}
	defer func() {
		if _, err := conn.Exec(context.WithoutCancel(ctx), "RESET lock_timeout"); err != nil {
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
		}
	}()
	var failed []error // one busy table doesn't stop the others
	for _, i := range todo {
		if i.Broken {
			if _, err := conn.Exec(ctx, "DROP INDEX CONCURRENTLY "+i.Schema+"."+i.Name); err != nil {
				failed = append(failed, err)
				continue
			}
		}
		if _, err := conn.Exec(ctx, "CREATE INDEX CONCURRENTLY "+i.Name+" ON "+i.Table+" ("+i.Column+")"); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}
