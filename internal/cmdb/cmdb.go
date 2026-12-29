// Package cmdb draws the map of what depends on what. Configuration items and
// their relationships are ordinary records.
package cmdb

import (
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
			for _, way := range []struct {
				from, to string
				step     int
			}{{"parent", "child", 1}, {"child", "parent", -1}} {
				front, followed := []string{id}, map[string]bool{id: true} // in this direction
				for hop := 1; hop <= depth && len(front) > 0; hop++ {
					args := []any{front, maxNodes + 1}
					items, args, err := records.Visible(c, itemTable, p, args...)
					if err != nil {
						return err
					}
					relations, args, err := records.Visible(c, relationTable, p, args...)
					if err != nil {
						return err
					}
					rows, err := tx.Query(ctx, "SELECT DISTINCT replace(r."+way.to+"::text, '-', '') AS id FROM records.cmdb_rel_ci r WHERE r."+way.from+
						" = ANY($1::text[]::uuid[]) AND r.id IN ("+relations+") AND r."+way.to+" IN ("+items+") ORDER BY id LIMIT $2", args...)
					if err != nil {
						return err
					}
					found, err := pgx.CollectRows(rows, pgx.RowTo[string])
					if err != nil {
						return err
					}
					front = nil
					if len(found) > maxNodes {
						g.More = true
					}
					for _, next := range found {
						if followed[next] {
							continue
						}
						if _, seen := levels[next]; !seen {
							if len(levels) >= maxNodes {
								g.More = true
								break
							}
							levels[next] = hop * way.step
						}
						followed[next] = true
						front = append(front, next)
					}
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
			n.Class, n.Label, n.Level = t.Name, t.Label, levels[n.ID]
			g.Nodes = append(g.Nodes, n)
			return nil
		}); err != nil {
			return err
		}
		if len(ids) > 1 {
			relations, args, err := records.Visible(c, relationTable, p, ids, may(relationTable, "type") && may(typeTable, "name"), 5*maxNodes)
			if err != nil {
				return err
			}
			types, args, err := records.Visible(c, typeTable, p, args...)
			if err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT replace(r.id::text, '-', ''), replace(r.parent::text, '-', ''), replace(r.child::text, '-', ''), coalesce(CASE WHEN $2 THEN k.name END, '')
				FROM records.cmdb_rel_ci r LEFT JOIN records.cmdb_rel_type k ON k.id = r.type AND k.id IN (`+types+`)
				WHERE r.parent = ANY($1::text[]::uuid[]) AND r.child = ANY($1::text[]::uuid[]) AND r.id IN (`+relations+`) ORDER BY r.id LIMIT $3`, args...)
			if err != nil {
				return err
			}
			if g.Edges, err = pgx.CollectRows(rows, pgx.RowToStructByPos[edge]); err != nil {
				return err
			}
			g.More = g.More || len(g.Edges) == 5*maxNodes
		}
		httpapi.JSON(w, http.StatusOK, g)
		return nil
	})
}
