// Package imports imports customer-exported CSV and JSON files into any
// Servidora table with column matching, preview, cross-file reference
// resolution, and duplicate-free re-runs.
package imports

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxRows        = 5000
	maxPreviewRows = 10
)

// Service exposes admin-only preview and execution endpoints for file imports.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
}

// Routes registers import endpoints under /api/servidora/1/imports.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+auth.Path+"/imports/preview", s.Auth.RequireAdministrator(s.preview))
	mux.HandleFunc("POST "+auth.Path+"/imports/run", s.Auth.RequireAdministrator(s.run))
}

type fieldOption struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Type      string `json:"type"`
	Mandatory bool   `json:"mandatory"`
}

type previewResponse struct {
	Table            string              `json:"table"`
	Headers          []string            `json:"headers"`
	Fields           []fieldOption       `json:"fields"`
	SuggestedMapping map[string]string   `json:"suggested_mapping"`
	SuggestedMatch   string              `json:"suggested_match"`
	TotalRows        int                 `json:"total_rows"`
	PreviewRows      []map[string]string `json:"preview_rows"`
}

type runResponse struct {
	Table   string   `json:"table"`
	Created int      `json:"created"`
	Updated int      `json:"updated"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors,omitempty"`
}

func (s *Service) preview(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	in, err := httpapi.Read[struct {
		Table   string `json:"table"`
		Format  string `json:"format"`
		Content string `json:"content"`
	}](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(in.Table)
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no table with this name.")
	}
	headers, rows, err := parseExport(in.Format, in.Content)
	if err != nil {
		return httpapi.Invalid(map[string]string{"content": err.Error()})
	}
	if len(rows) > maxRows {
		return httpapi.Invalid(map[string]string{"content": fmt.Sprintf("Import at most %d rows per file.", maxRows)})
	}

	fields := make([]fieldOption, 0, len(t.All()))
	byLower := map[string]string{}
	for _, f := range t.All() {
		if f.Type == tables.Journal {
			continue
		}
		fields = append(fields, fieldOption{
			Name:      f.Name,
			Label:     f.Label,
			Type:      string(f.Type),
			Mandatory: f.Mandatory,
		})
		byLower[strings.ToLower(f.Name)] = f.Name
		byLower[strings.ToLower(f.Label)] = f.Name
	}

	suggested := map[string]string{}
	suggestedMatch := ""
	for _, h := range headers {
		low := strings.ToLower(strings.TrimSpace(h))
		if low == "sys_id" && suggestedMatch == "" {
			suggestedMatch = h
			continue
		}
		if fName, ok := byLower[low]; ok {
			suggested[h] = fName
			if suggestedMatch == "" && (fName == "number" || fName == "email" || fName == "name") {
				suggestedMatch = h
			}
		}
	}

	sample := rows
	if len(sample) > maxPreviewRows {
		sample = sample[:maxPreviewRows]
	}
	httpapi.JSON(w, http.StatusOK, previewResponse{
		Table:            t.Name,
		Headers:          headers,
		Fields:           fields,
		SuggestedMapping: suggested,
		SuggestedMatch:   suggestedMatch,
		TotalRows:        len(rows),
		PreviewRows:      sample,
	})
	return nil
}

func (s *Service) run(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[struct {
		Table       string            `json:"table"`
		Format      string            `json:"format"`
		Content     string            `json:"content"`
		Mapping     map[string]string `json:"mapping"`
		MatchColumn string            `json:"match_column"`
	}](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(in.Table)
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no table with this name.")
	}
	if t.Protected() && t.Name != "sys_user_group" {
		return httpapi.Invalid(map[string]string{"table": "Security tables cannot be bulk-imported."})
	}
	headers, rows, err := parseExport(in.Format, in.Content)
	if err != nil {
		return httpapi.Invalid(map[string]string{"content": err.Error()})
	}
	if len(rows) > maxRows {
		return httpapi.Invalid(map[string]string{"content": fmt.Sprintf("Import at most %d rows per file.", maxRows)})
	}

	// Build default mapping when caller omits mapping.
	mapping := in.Mapping
	if len(mapping) == 0 {
		mapping = map[string]string{}
		for _, h := range headers {
			if f := t.Field(strings.ToLower(strings.TrimSpace(h))); f != nil && f.Type != tables.Journal {
				mapping[h] = f.Name
			}
		}
	}
	// Validate mapping targets.
	fieldMap := map[string]*tables.Field{}
	for col, fname := range mapping {
		if fname == "" {
			continue
		}
		f := t.Field(fname)
		if f == nil || f.Type == tables.Journal {
			return httpapi.Invalid(map[string]string{"mapping": fmt.Sprintf("Unknown or unsupported field %q for column %q.", fname, col)})
		}
		fieldMap[col] = f
	}
	if len(fieldMap) == 0 {
		return httpapi.Invalid(map[string]string{"mapping": "Map at least one column to a field."})
	}

	matchCol := strings.TrimSpace(in.MatchColumn)
	if matchCol == "" {
		for _, h := range headers {
			if strings.EqualFold(h, "sys_id") {
				matchCol = h
				break
			}
		}
	}

	root := t.Chain()[0]
	res := runResponse{Table: t.Name}

	for idx, row := range rows {
		rowNum := idx + 1
		sourceKey := ""
		if matchCol != "" {
			sourceKey = strings.TrimSpace(row[matchCol])
		}

		err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
			values := map[*tables.Field]any{}
			for col, f := range fieldMap {
				raw := strings.TrimSpace(row[col])
				if raw == "" {
					continue
				}
				coerced, msg, err := coerceFieldValue(r.Context(), tx, c, f, raw)
				if err != nil {
					return err
				}
				if msg != "" {
					return fmt.Errorf("field %s: %s", f.Name, msg)
				}
				values[f] = coerced
			}

			// Determine whether this row matches an existing record.
			var existingID string
			if sourceKey != "" {
				err := tx.QueryRow(r.Context(), `
					SELECT replace(record_id::text, '-', '') FROM import_keys
					WHERE table_id = $1 AND source_key = $2
				`, root.ID, sourceKey).Scan(&existingID)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				// Verify the mapped record still exists in root table.
				if existingID != "" {
					var stillThere bool
					if err := tx.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM "+root.SQL()+" WHERE id = $1::uuid)", existingID).Scan(&stillThere); err != nil {
						return err
					}
					if !stillThere {
						existingID = ""
					}
				}
			}

			if existingID != "" {
				for i, lvl := range t.Chain() {
					var sets []string
					args := []any{existingID}
					if i == 0 {
						args = append(args, u.Email)
						sets = append(sets, "version = version + 1", "updated_by = $2", "updated_at = date_trunc('second', clock_timestamp())")
					}
					for f, val := range values {
						if f.Owner() != lvl {
							continue
						}
						args = append(args, val)
						sets = append(sets, fmt.Sprintf("%s = $%d", f.Column(), len(args)))
					}
					if len(sets) == 0 {
						continue
					}
					if _, err := tx.Exec(r.Context(), "UPDATE "+lvl.SQL()+" SET "+strings.Join(sets, ", ")+" WHERE id = $1::uuid", args...); err != nil {
						return err
					}
				}
				if sourceKey != "" {
					if _, err := tx.Exec(r.Context(), `
						INSERT INTO import_keys (table_id, source_key, record_id)
						VALUES ($1, $2, $3::uuid)
						ON CONFLICT (table_id, source_key) DO UPDATE SET record_id = EXCLUDED.record_id, updated_at = date_trunc('second', now())
					`, root.ID, sourceKey, existingID); err != nil {
						return err
					}
				}
				res.Updated++
				return nil
			}

			// Apply defaults and check mandatory fields for new rows.
			for _, f := range t.All() {
				if f.Type == tables.Journal {
					continue
				}
				if _, ok := values[f]; ok {
					continue
				}
				if f.Name == "number" {
					if num, err := nextNumber(r.Context(), tx, t); err == nil && num != "" {
						values[f] = num
						continue
					}
				}
				if f.Default != "" {
					switch {
					case f.Default == tables.DefaultNow && f.Type == tables.DateTime:
						values[f] = time.Now().UTC().Truncate(time.Second)
					case f.Default == tables.DefaultMe && f.Type == tables.Reference && f.Table == "sys_user":
						values[f] = u.ID
					default:
						coerced, _, _ := coerceFieldValue(r.Context(), tx, c, f, f.Default)
						values[f] = coerced
					}
					continue
				}
				if f.Mandatory {
					return fmt.Errorf("missing required field %s", f.Name)
				}
			}

			var newID string
			for i, lvl := range t.Chain() {
				cols := []string{"class", "created_at", "updated_at", "created_by", "updated_by"}
				placeholders := []string{"$1", "date_trunc('second', now())", "date_trunc('second', now())", "$2", "$2"}
				args := []any{t.ID, u.Email}
				if i > 0 {
					cols = []string{"id"}
					placeholders = []string{"$1::uuid"}
					args = []any{newID}
				}
				for f, val := range values {
					if f.Owner() != lvl {
						continue
					}
					args = append(args, val)
					cols = append(cols, f.Column())
					placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
				}
				err := tx.QueryRow(r.Context(),
					"INSERT INTO "+lvl.SQL()+" ("+strings.Join(cols, ", ")+") VALUES ("+strings.Join(placeholders, ", ")+") RETURNING replace(id::text, '-', '')",
					args...).Scan(&newID)
				if err != nil {
					return err
				}
			}
			if sourceKey != "" {
				if _, err := tx.Exec(r.Context(), `
					INSERT INTO import_keys (table_id, source_key, record_id)
					VALUES ($1, $2, $3::uuid)
					ON CONFLICT (table_id, source_key) DO UPDATE SET record_id = EXCLUDED.record_id, updated_at = date_trunc('second', now())
				`, root.ID, sourceKey, newID); err != nil {
					return err
				}
			}
			res.Created++
			return nil
		})
		if err != nil {
			res.Skipped++
			res.Errors = append(res.Errors, fmt.Sprintf("row %d: %v", rowNum, err))
		}
	}

	httpapi.JSON(w, http.StatusOK, res)
	return nil
}

func coerceFieldValue(ctx context.Context, tx pgx.Tx, c *tables.Catalog, f *tables.Field, raw string) (any, string, error) {
	switch f.Type {
	case tables.Text:
		return raw, "", nil
	case tables.Choice:
		for _, o := range f.Choices {
			if o.Value == raw || strings.EqualFold(o.Label, raw) {
				return o.Value, "", nil
			}
		}
		return nil, fmt.Sprintf("unknown choice %q", raw), nil
	case tables.YesNo:
		switch strings.ToLower(raw) {
		case "true", "1", "yes":
			return true, "", nil
		case "false", "0", "no":
			return false, "", nil
		default:
			return nil, fmt.Sprintf("invalid yes/no value %q", raw), nil
		}
	case tables.Number:
		if _, err := strconv.ParseFloat(raw, 64); err != nil {
			return nil, fmt.Sprintf("invalid number %q", raw), nil
		}
		return raw, "", nil
	case tables.Date:
		if _, err := time.Parse("2006-01-02", raw); err != nil {
			return nil, fmt.Sprintf("invalid date %q (expected YYYY-MM-DD)", raw), nil
		}
		return raw, "", nil
	case tables.DateTime:
		for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
			if ts, err := time.Parse(layout, raw); err == nil {
				return ts.UTC(), "", nil
			}
		}
		return nil, fmt.Sprintf("invalid date/time %q", raw), nil
	case tables.Reference:
		target := c.Table(f.Table)
		if target == nil {
			return nil, "target table missing", nil
		}
		id, err := resolveReference(ctx, tx, target, raw)
		if err != nil {
			return nil, "", err
		}
		if id == "" {
			return nil, fmt.Sprintf("referenced %s %q not found", target.Name, raw), nil
		}
		return id, "", nil
	default:
		return raw, "", nil
	}
}

func resolveReference(ctx context.Context, tx pgx.Tx, target *tables.Table, raw string) (string, error) {
	root := target.Chain()[0]
	var id string
	// 1. Cross-file import_keys lookup (matches exported source sys_id / key).
	if err := tx.QueryRow(ctx, `
		SELECT replace(record_id::text, '-', '') FROM import_keys
		WHERE table_id = $1 AND source_key = $2
	`, root.ID, raw).Scan(&id); err == nil {
		return id, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	// 2. Direct local UUID match.
	if norm, ok := normalizeUUID(raw); ok {
		if err := tx.QueryRow(ctx, "SELECT replace(id::text, '-', '') FROM "+root.SQL()+" WHERE id = $1::uuid", norm).Scan(&id); err == nil {
			return id, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}

	// 3. Natural display field match (email/name for sys_user, number, or first text field).
	candidates := []*tables.Field{}
	for _, fname := range []string{"email", "number", "name"} {
		if f := target.Field(fname); f != nil && f.Owner() == root {
			candidates = append(candidates, f)
		}
	}
	if len(candidates) == 0 {
		for _, f := range root.Fields {
			if f.Type == tables.Text {
				fCopy := f
				candidates = append(candidates, &fCopy)
				break
			}
		}
	}
	for _, f := range candidates {
		err := tx.QueryRow(ctx,
			"SELECT replace(id::text, '-', '') FROM "+root.SQL()+" WHERE lower("+f.Column()+"::text) = lower($1) LIMIT 1",
			raw).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	return "", nil
}

func nextNumber(ctx context.Context, tx pgx.Tx, t *tables.Table) (string, error) {
	chain := t.Chain()
	for i := len(chain) - 1; i >= 0; i-- {
		if chain[i].Prefix == "" {
			continue
		}
		var n int64
		if err := tx.QueryRow(ctx, "SELECT nextval('"+chain[i].Sequence()+"')").Scan(&n); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s%07d", chain[i].Prefix, n), nil
	}
	return "", nil
}

func parseExport(format, content string) ([]string, []map[string]string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "csv":
		r := csv.NewReader(strings.NewReader(content))
		recs, err := r.ReadAll()
		if err != nil {
			return nil, nil, fmt.Errorf("invalid csv: %w", err)
		}
		if len(recs) < 2 {
			return nil, nil, errors.New("csv must contain a header row and at least one data row")
		}
		headers := make([]string, len(recs[0]))
		for i, h := range recs[0] {
			headers[i] = strings.TrimSpace(h)
		}
		rows := make([]map[string]string, 0, len(recs)-1)
		for _, rec := range recs[1:] {
			m := make(map[string]string, len(headers))
			for i, h := range headers {
				if i < len(rec) {
					m[h] = rec[i]
				}
			}
			rows = append(rows, m)
		}
		return headers, rows, nil
	case "json":
		var raw []map[string]any
		if err := json.Unmarshal([]byte(content), &raw); err != nil {
			return nil, nil, fmt.Errorf("invalid json array: %w", err)
		}
		if len(raw) == 0 {
			return nil, nil, errors.New("json array must contain at least one object")
		}
		headerSet := map[string]bool{}
		var headers []string
		rows := make([]map[string]string, 0, len(raw))
		for _, obj := range raw {
			m := make(map[string]string, len(obj))
			for k, v := range obj {
				if !headerSet[k] {
					headerSet[k] = true
					headers = append(headers, k)
				}
				if v != nil {
					m[k] = fmt.Sprint(v)
				}
			}
			rows = append(rows, m)
		}
		return headers, rows, nil
	default:
		return nil, nil, errors.New("format must be csv or json")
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
