// Package cmdb draws the map of what depends on what. Configuration items and
// their relationships are ordinary records.
package cmdb

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	itemTable     = "cmdb_ci"
	relationTable = "cmdb_rel_ci"
	typeTable     = "cmdb_rel_type"

	usualDepth = 3
	maxDepth   = 5
	maxNodes   = 200
	maxEdges   = 1000
)

// Service answers with maps.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
}

// Routes adds the operation.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/cmdb/graph/{id}", s.Auth.Require(s.graph))
}

type node struct {
	ID    string `json:"sys_id"`
	Class string `json:"sys_class_name"`
	Label string `json:"label"` // of the class
	Name  string `json:"name"`
	// Level says how far away the item is: above 0 the ones below the first item,
	// and below 0 the ones above it.
	Level int `json:"level"`
}

type edge struct {
	ID     string `json:"sys_id"`
	Parent string `json:"parent"`
	Child  string `json:"child"`
	Type   string `json:"type"`
}

type graph struct {
	Nodes []node `json:"nodes"`
	Edges []edge `json:"edges"`
	More  bool   `json:"more"` // than fit in the answer
}

// graph follows the relationships of an item down, to what it depends on, and
// up, to what depends on it. It only has what the person may read.
func (s *Service) graph(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx, id, depth := r.Context(), r.PathValue("id"), usualDepth
	if raw := r.URL.Query().Get("depth"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxDepth {
			return httpapi.Invalid(map[string]string{"depth": fmt.Sprintf("Enter a whole number from 1 to %d.", maxDepth)})
		}
		depth = n
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	p, err := access.Load(ctx, s.DB, u)
	if err != nil {
		return err
	}
	may := func(table string, fields ...string) bool {
		return !slices.ContainsFunc(fields, func(name string) bool { return !p.Field(c.Table(table).Field(name), tables.Read) })
	}
	gone := httpapi.Fail(http.StatusNotFound, "There is no such item.")
	if !records.IsID(id) {
		return gone
	}
	return pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if yes, err := records.Readable(ctx, tx, c, itemTable, id, p); err != nil {
			return err
		} else if !yes {
			return gone
		}
		levels := map[string]int{id: 0}
		g := graph{Nodes: []node{}, Edges: []edge{}}
		if may(relationTable, "parent", "child") {
			ways := []*way{{from: "parent", to: "child", step: 1}, {from: "child", to: "parent", step: -1}}
			for _, w := range ways {
				w.front, w.followed = []string{id}, []string{id}
			}
			// Both ways step by step, so that what is near comes first.
			for hop := 1; hop <= depth; hop++ {
				for _, w := range ways {
					found, err := w.next(ctx, tx, c, p)
					if err != nil {
						return err
					}
					if len(found) > maxNodes {
						g.More = true
						found = found[:maxNodes]
					}
					w.front = nil
					for _, next := range found {
						if _, seen := levels[next]; !seen {
							if len(levels) == maxNodes {
								g.More = true
								continue
							}
							levels[next] = hop * w.step
						}
						w.front = append(w.front, next)
					}
					w.followed = append(w.followed, w.front...)
				}
			}
		}
		ids := make([]string, 0, len(levels))
		for one := range levels {
			ids = append(ids, one)
		}
		rows, err := tx.Query(ctx, `SELECT replace(i.id::text, '-', ''), i.class, coalesce(nullif(CASE WHEN $2 THEN i.name END, ''), CASE WHEN $3 THEN i.number END, '')
			FROM records.cmdb_ci i WHERE i.id = ANY($1::text[]::uuid[]) ORDER BY 3, i.id`, ids, may(itemTable, "name"), may(itemTable, "number"))
		if err != nil {
			return err
		}
		var n node
		var class int
		if _, err := pgx.ForEachRow(rows, []any{&n.ID, &class, &n.Name}, func() error {
			t := c.OfID(class)
			if t == nil {
				return httpapi.Fail(http.StatusConflict, "The tables have just changed. Try again.")
			}
			n.Class, n.Label, n.Level = t.Name, t.Label, levels[n.ID]
			g.Nodes = append(g.Nodes, n)
			return nil
		}); err != nil {
			return err
		}
		if len(ids) > 1 {
			steps := make([]int, len(ids))
			for i, one := range ids {
				steps[i] = levels[one]
			}
			relations, args, err := records.Visible(c, relationTable, p, ids, may(relationTable, "type") && may(typeTable, "name"), maxEdges+1, steps)
			if err != nil {
				return err
			}
			types, args, err := records.Visible(c, typeTable, p, args...)
			if err != nil {
				return err
			}
			// Those between two steps first, because they hold the map together.
			rows, err := tx.Query(ctx, `WITH l AS (SELECT * FROM unnest($1::text[]::uuid[], $4::int[]) l (id, step))
				SELECT replace(r.id::text, '-', ''), replace(r.parent::text, '-', ''), replace(r.child::text, '-', ''), coalesce(CASE WHEN $2 THEN k.name END, '')
				FROM records.cmdb_rel_ci r JOIN l a ON a.id = r.parent JOIN l b ON b.id = r.child LEFT JOIN records.cmdb_rel_type k ON k.id = r.type AND k.id IN (`+types+`)
				WHERE r.id IN (`+relations+`) ORDER BY a.step = b.step, r.id LIMIT $3`, args...)
			if err != nil {
				return err
			}
			if g.Edges, err = pgx.CollectRows(rows, pgx.RowToStructByPos[edge]); err != nil {
				return err
			}
			if len(g.Edges) > maxEdges {
				g.More, g.Edges = true, g.Edges[:maxEdges]
			}
		}
		httpapi.JSON(w, http.StatusOK, g)
		return nil
	})
}

// way is one direction in which relationships are followed.
type way struct {
	from, to        string // the fields
	step            int
	front, followed []string // the items of the last step, and of all
}

// next finds the items one step on, except those that were followed already. One
// more than fit says that there are more.
func (w *way) next(ctx context.Context, tx pgx.Tx, c *tables.Catalog, p access.Person) ([]string, error) {
	if len(w.front) == 0 {
		return nil, nil
	}
	items, args, err := records.Visible(c, itemTable, p, w.front, w.followed, maxNodes+1)
	if err != nil {
		return nil, err
	}
	relations, args, err := records.Visible(c, relationTable, p, args...)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT DISTINCT replace(r."+w.to+"::text, '-', '') AS id FROM records.cmdb_rel_ci r WHERE r."+w.from+
		" = ANY($1::text[]::uuid[]) AND r."+w.to+" <> ALL($2::text[]::uuid[]) AND r.id IN ("+relations+") AND r."+w.to+" IN ("+items+") ORDER BY id LIMIT $3", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
