// Package cmdb implements Configuration Management Database relationships,
// cycle-safe dependency graph traversal, and idempotent CSV/JSON CI import.
package cmdb

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxGraphDepth = 5
	maxImportRows = 2000
)

var allowedRelTypes = map[string]bool{
	"Depends on::Used by":       true,
	"Runs on::Runs":             true,
	"Connects to::Connected by": true,
	"Hosted on::Hosts":          true,
	"Contains::Contained by":    true,
	"Members::Member of":        true,
}

// Service exposes CMDB graph, relationship, and idempotent import APIs.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
}

// Routes registers CMDB endpoints under /api/servidora/1/cmdb.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/cmdb/graph/{id}", s.Auth.Require(s.graph))
	mux.HandleFunc("POST "+auth.Path+"/cmdb/relationships", s.Auth.Require(s.addRelationship))
	mux.HandleFunc("DELETE "+auth.Path+"/cmdb/relationships/{id}", s.Auth.Require(s.deleteRelationship))
	mux.HandleFunc("POST "+auth.Path+"/cmdb/import", s.Auth.Require(s.importFile))
}

func (s *Service) canEditCMDB(ctx context.Context, u auth.User) (bool, error) {
	if u.Administrator {
		return true, nil
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return false, err
	}
	p, err := access.Load(ctx, s.DB, u)
	if err != nil {
		return false, err
	}
	ci := c.Table("cmdb_ci")
	if ci == nil {
		return false, nil
	}
	all, conds, _ := p.Records(ci, tables.Write)
	return all || len(conds) > 0, nil
}

// Node represents a configuration item inside a dependency map.
type Node struct {
	ID                string `json:"sys_id"`
	Number            string `json:"number"`
	Name              string `json:"name"`
	Class             string `json:"sys_class_name"`
	Environment       string `json:"environment"`
	OperationalStatus string `json:"operational_status"`
	IPAddress         string `json:"ip_address,omitempty"`
}

// Edge represents a directed relationship between two configuration items.
type Edge struct {
	ID       string `json:"sys_id"`
	ParentID string `json:"parent_id"`
	ChildID  string `json:"child_id"`
	RelType  string `json:"rel_type"`
}

type graphResponse struct {
	RootID string `json:"root_id"`
	Depth  int    `json:"depth"`
	Nodes  []Node `json:"nodes"`
	Edges  []Edge `json:"edges"`
}

func (s *Service) graph(w http.ResponseWriter, r *http.Request, u auth.User) error {
	rootID, ok := normalizeUUID(r.PathValue("id"))
	if !ok {
		return httpapi.Fail(http.StatusNotFound, "Configuration item not found.")
	}
	depth := 3
	if raw := r.URL.Query().Get("depth"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxGraphDepth {
			return httpapi.Invalid(map[string]string{"depth": fmt.Sprintf("Enter a whole number from 1 to %d.", maxGraphDepth)})
		}
		depth = n
	}

	// Verify root CI exists.
	var exists bool
	if err := s.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM records.cmdb_ci WHERE id = $1::uuid)`, rootID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return httpapi.Fail(http.StatusNotFound, "Configuration item not found.")
	}

	// Cycle-safe bounded BFS up to depth hops in both directions.
	visited := map[string]bool{rootID: true}
	frontier := []string{rootID}
	edgeSeen := map[string]bool{}
	var edges []Edge

	for hop := 0; hop < depth && len(frontier) > 0; hop++ {
		rows, err := s.DB.Query(r.Context(), `
			SELECT replace(id::text, '-', ''), replace(parent_id::text, '-', ''), replace(child_id::text, '-', ''), rel_type
			FROM cmdb_rel_ci
			WHERE parent_id = ANY($1::uuid[]) OR child_id = ANY($1::uuid[])
			ORDER BY created_at, id
		`, frontier)
		if err != nil {
			return err
		}
		var next []string
		for rows.Next() {
			var e Edge
			if err := rows.Scan(&e.ID, &e.ParentID, &e.ChildID, &e.RelType); err != nil {
				rows.Close()
				return err
			}
			if !edgeSeen[e.ID] {
				edgeSeen[e.ID] = true
				edges = append(edges, e)
			}
			for _, endpoint := range []string{e.ParentID, e.ChildID} {
				if !visited[endpoint] {
					visited[endpoint] = true
					next = append(next, endpoint)
				}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		frontier = next
	}

	nodeIDs := make([]string, 0, len(visited))
	for id := range visited {
		nodeIDs = append(nodeIDs, id)
	}
	rows, err := s.DB.Query(r.Context(), `
		SELECT replace(c.id::text, '-', ''), coalesce(c.number, ''), coalesce(c.name, ''), t.name,
		       coalesce(c.environment, ''), coalesce(c.operational_status, ''), coalesce(c.ip_address, '')
		FROM records.cmdb_ci c
		JOIN tables t ON t.id = c.class
		WHERE c.id = ANY($1::uuid[])
		ORDER BY c.name, c.id
	`, nodeIDs)
	if err != nil {
		return err
	}
	defer rows.Close()
	nodes := []Node{}
	for rows.Next() {
		var n Node
		if err := rows.Scan(&n.ID, &n.Number, &n.Name, &n.Class, &n.Environment, &n.OperationalStatus, &n.IPAddress); err != nil {
			return err
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if edges == nil {
		edges = []Edge{}
	}
	httpapi.JSON(w, http.StatusOK, graphResponse{
		RootID: rootID,
		Depth:  depth,
		Nodes:  nodes,
		Edges:  edges,
	})
	return nil
}

func (s *Service) addRelationship(w http.ResponseWriter, r *http.Request, u auth.User) error {
	allowed, err := s.canEditCMDB(r.Context(), u)
	if err != nil {
		return err
	}
	if !allowed {
		return httpapi.Fail(http.StatusForbidden, "You can't change CMDB relationships.")
	}
	in, err := httpapi.Read[struct {
		ParentID string `json:"parent_id"`
		ChildID  string `json:"child_id"`
		RelType  string `json:"rel_type"`
	}](w, r)
	if err != nil {
		return err
	}
	if in.RelType == "" {
		in.RelType = "Depends on::Used by"
	}
	wrong := map[string]string{}
	pid, pok := normalizeUUID(in.ParentID)
	cid, cok := normalizeUUID(in.ChildID)
	if !pok {
		wrong["parent_id"] = "Enter a valid configuration item sys_id."
	}
	if !cok {
		wrong["child_id"] = "Enter a valid configuration item sys_id."
	}
	if pok && cok && pid == cid {
		wrong["child_id"] = "A configuration item can't depend on itself."
	}
	if !allowedRelTypes[in.RelType] {
		wrong["rel_type"] = "Unsupported relationship type."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	var id string
	err = s.DB.QueryRow(r.Context(), `
		INSERT INTO cmdb_rel_ci (parent_id, child_id, rel_type, created_by)
		VALUES ($1::uuid, $2::uuid, $3, $4)
		RETURNING replace(id::text, '-', '')
	`, pid, cid, in.RelType, u.Email).Scan(&id)
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			switch pg.Code {
			case "23503":
				return httpapi.Invalid(map[string]string{"parent_id": "Parent or child configuration item does not exist."})
			case "23505":
				return httpapi.Fail(http.StatusConflict, "This relationship already exists.")
			}
		}
		return err
	}
	httpapi.JSON(w, http.StatusCreated, Edge{ID: id, ParentID: pid, ChildID: cid, RelType: in.RelType})
	return nil
}

func (s *Service) deleteRelationship(w http.ResponseWriter, r *http.Request, u auth.User) error {
	allowed, err := s.canEditCMDB(r.Context(), u)
	if err != nil {
		return err
	}
	if !allowed {
		return httpapi.Fail(http.StatusForbidden, "You can't delete CMDB relationships.")
	}
	id, ok := normalizeUUID(r.PathValue("id"))
	if !ok {
		return httpapi.Fail(http.StatusNotFound, "Relationship not found.")
	}
	tag, err := s.DB.Exec(r.Context(), `DELETE FROM cmdb_rel_ci WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpapi.Fail(http.StatusNotFound, "Relationship not found.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type importResult struct {
	Created int      `json:"created"`
	Updated int      `json:"updated"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors,omitempty"`
}

func (s *Service) importFile(w http.ResponseWriter, r *http.Request, u auth.User) error {
	allowed, err := s.canEditCMDB(r.Context(), u)
	if err != nil {
		return err
	}
	if !allowed {
		return httpapi.Fail(http.StatusForbidden, "You can't import configuration items.")
	}
	in, err := httpapi.Read[struct {
		Format  string `json:"format"`
		Class   string `json:"class"`
		Content string `json:"content"`
	}](w, r)
	if err != nil {
		return err
	}
	if in.Class == "" {
		in.Class = "cmdb_ci"
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	target := c.Table(in.Class)
	if target == nil || target.Chain()[0].Name != "cmdb_ci" {
		return httpapi.Invalid(map[string]string{"class": "Choose cmdb_ci or a table that extends cmdb_ci."})
	}
	rows, err := parseRows(in.Format, in.Content)
	if err != nil {
		return httpapi.Invalid(map[string]string{"content": err.Error()})
	}
	if len(rows) > maxImportRows {
		return httpapi.Invalid(map[string]string{"content": fmt.Sprintf("Import at most %d rows at once.", maxImportRows)})
	}

	baseTable := target.Chain()[0]
	var res importResult
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		for idx, row := range rows {
			name := strings.TrimSpace(row["name"])
			serial := strings.TrimSpace(row["serial_number"])
			assetTag := strings.TrimSpace(row["asset_tag"])
			if name == "" {
				res.Skipped++
				res.Errors = append(res.Errors, fmt.Sprintf("row %d: missing name", idx+1))
				continue
			}

			existingID, err := findExistingCI(r.Context(), tx, serial, assetTag, name)
			if err != nil {
				return err
			}

			env := defaultStr(strings.TrimSpace(row["environment"]), "production")
			status := defaultStr(strings.TrimSpace(row["operational_status"]), "operational")
			ipAddr := strings.TrimSpace(row["ip_address"])
			desc := strings.TrimSpace(row["description"])

			if existingID != "" {
				_, err := tx.Exec(r.Context(), `
					UPDATE records.cmdb_ci
					SET name = $2,
					    asset_tag = coalesce(nullif($3, ''), asset_tag),
					    serial_number = coalesce(nullif($4, ''), serial_number),
					    environment = $5,
					    operational_status = $6,
					    ip_address = coalesce(nullif($7, ''), ip_address),
					    description = coalesce(nullif($8, ''), description),
					    version = version + 1,
					    updated_by = $9,
					    updated_at = date_trunc('second', clock_timestamp())
					WHERE id = $1::uuid
				`, existingID, name, assetTag, serial, env, status, ipAddr, desc, u.Email)
				if err != nil {
					return err
				}
				res.Updated++
				continue
			}

			var seqNum int64
			if err := tx.QueryRow(r.Context(), "SELECT nextval('"+baseTable.Sequence()+"')").Scan(&seqNum); err != nil {
				return err
			}
			number := fmt.Sprintf("%s%07d", baseTable.Prefix, seqNum)
			var newID string
			if err := tx.QueryRow(r.Context(), `
				INSERT INTO records.cmdb_ci (
					class, created_by, updated_by, number, name, asset_tag, serial_number,
					environment, operational_status, ip_address, description
				) VALUES ($1, $2, $2, $3, $4, nullif($5, ''), nullif($6, ''), $7, $8, nullif($9, ''), nullif($10, ''))
				RETURNING replace(id::text, '-', '')
			`, target.ID, u.Email, number, name, assetTag, serial, env, status, ipAddr, desc).Scan(&newID); err != nil {
				return err
			}
			// Insert subclass rows along chain if importing into a subclass like cmdb_ci_server.
			for _, lvl := range target.Chain()[1:] {
				if _, err := tx.Exec(r.Context(), "INSERT INTO "+lvl.SQL()+" (id) VALUES ($1::uuid)", newID); err != nil {
					return err
				}
			}
			res.Created++
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, res)
	return nil
}

func findExistingCI(ctx context.Context, tx pgx.Tx, serial, assetTag, name string) (string, error) {
	var id string
	if serial != "" {
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', '') FROM records.cmdb_ci WHERE serial_number = $1 LIMIT 1`, serial).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	if assetTag != "" {
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', '') FROM records.cmdb_ci WHERE asset_tag = $1 LIMIT 1`, assetTag).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', '') FROM records.cmdb_ci WHERE lower(name) = lower($1) LIMIT 1`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return "", err
}

func parseRows(format, content string) ([]map[string]string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "csv":
		r := csv.NewReader(strings.NewReader(content))
		recs, err := r.ReadAll()
		if err != nil {
			return nil, fmt.Errorf("invalid csv: %w", err)
		}
		if len(recs) < 2 {
			return nil, errors.New("csv must include a header row and at least one data row")
		}
		headers := make([]string, len(recs[0]))
		for i, h := range recs[0] {
			headers[i] = strings.ToLower(strings.TrimSpace(h))
		}
		out := make([]map[string]string, 0, len(recs)-1)
		for _, rec := range recs[1:] {
			m := make(map[string]string, len(headers))
			for i, h := range headers {
				if i < len(rec) {
					m[h] = rec[i]
				}
			}
			out = append(out, m)
		}
		return out, nil
	case "json":
		var raw []map[string]any
		if err := json.Unmarshal([]byte(content), &raw); err != nil {
			return nil, fmt.Errorf("invalid json array: %w", err)
		}
		out := make([]map[string]string, 0, len(raw))
		for _, item := range raw {
			m := make(map[string]string, len(item))
			for k, v := range item {
				if v != nil {
					m[strings.ToLower(strings.TrimSpace(k))] = fmt.Sprint(v)
				}
			}
			out = append(out, m)
		}
		return out, nil
	default:
		return nil, errors.New("format must be csv or json")
	}
}

func normalizeUUID(raw string) (string, bool) {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "-", ""))
	if len(s) != 32 {
		return "", false
	}
	for _, ch := range s {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return "", false
		}
	}
	return s, true
}

func defaultStr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
