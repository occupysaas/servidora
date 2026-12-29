package compat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxImportBody     = 10 << 20
	maxImportBatch    = 1000
	maxCoalesceFields = 10
)

type importRowResult struct {
	TransformMap   string `json:"transform_map"`
	Table          string `json:"table"`
	DisplayName    string `json:"display_name,omitempty"`
	DisplayValue   string `json:"display_value,omitempty"`
	RecordLink     string `json:"record_link,omitempty"`
	Status         string `json:"status"`
	SysID          string `json:"sys_id,omitempty"`
	ImportSetRowID string `json:"import_set_row_sys_id,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
	StatusMessage  string `json:"status_message,omitempty"`
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, limit int64) (any, error) {
	if kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); kind != "" && !strings.EqualFold(strings.TrimSpace(kind), "application/json") {
		return nil, httpapi.Fail(http.StatusUnsupportedMediaType, "Send the import payload as application/json.")
	}
	raw, err := httpapi.ReadUpTo[json.RawMessage](w, r, limit)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var body any
	if err := dec.Decode(&body); err != nil {
		return nil, httpapi.Fail(http.StatusBadRequest, "The request body is not valid JSON.")
	}
	return body, nil
}

func (s *Service) parseImportOptions(r *http.Request, t *tables.Table, p access.Person) (shown bool, coalesce []*tables.Field, err error) {
	q := r.URL.Query()
	shown = true
	switch strings.ToLower(strings.TrimSpace(q.Get("sysparm_input_display_value"))) {
	case "", "true":
		shown = true
	case "false":
		shown = false
	default:
		return false, nil, httpapi.Fail(http.StatusBadRequest, "sysparm_input_display_value must be true or false.")
	}
	names := splitCSV(q.Get("sysparm_coalesce"))
	if len(names) > maxCoalesceFields {
		return false, nil, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_coalesce can list at most %d fields.", maxCoalesceFields))
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		f := t.Field(name)
		if f == nil {
			return false, nil, httpapi.Fail(http.StatusBadRequest, "There is no field "+name+" for sysparm_coalesce.")
		}
		if f.Type == tables.Journal {
			return false, nil, httpapi.Fail(http.StatusBadRequest, "Journal fields can't be used in sysparm_coalesce: "+name)
		}
		if !p.Field(f, tables.Read) {
			return false, nil, httpapi.Fail(http.StatusForbidden, "You can't read the field "+name+".")
		}
		coalesce = append(coalesce, f)
	}
	return shown, coalesce, nil
}

func checkImportTablePermission(t *tables.Table, p access.Person) error {
	if t.Protected() && !p.Everything() {
		return httpapi.Fail(http.StatusForbidden, "You can't import records into this table.")
	}
	canCreateAll, canCreateSome, _ := p.Records(t, tables.Create)
	canWriteAll, canWriteSome, _ := p.Records(t, tables.Write)
	if !canCreateAll && len(canCreateSome) == 0 && !canWriteAll && len(canWriteSome) == 0 {
		return httpapi.Fail(http.StatusForbidden, "You can't import records into this table.")
	}
	return nil
}

func (s *Service) nextImportSet(ctx context.Context) (string, error) {
	var seq int64
	if err := s.DB.QueryRow(ctx, "SELECT nextval('compat_import_set_seq')").Scan(&seq); err != nil {
		return "", err
	}
	return fmt.Sprintf("ISET%07d", seq), nil
}

// refusedRow undoes everything that a row did before it was refused.
type refusedRow struct{ error }

func (s *Service) processImportRow(ctx context.Context, r *http.Request, c *tables.Catalog, t *tables.Table, p access.Person, importSet string, row map[string]any, shown bool, coalesce []*tables.Field) (importRowResult, error) {
	var res importRowResult
	res.TransformMap = "direct"
	res.Table = t.Name

	top := t.Chain()[0]
	var rowErr error

	err := records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		if row == nil {
			return refusedRow{httpapi.Fail(http.StatusBadRequest, "The record must be a JSON object.")}
		}
		var existingID, keepID string

		if rawID, ok := row["sys_id"]; ok && rawID != nil && rawID != "" {
			strID, isStr := rawID.(string)
			low := strings.ToLower(strings.TrimSpace(strID))
			if !isStr || !records.IsID(low) {
				return refusedRow{httpapi.Fail(http.StatusBadRequest, "sys_id must be 32 hexadecimal characters.")}
			}
			existsTop, err := records.WithID(ctx, tx, top, low)
			if err != nil {
				return err
			}
			if existsTop {
				readable, err := records.Readable(ctx, tx, c, t.Name, low, p)
				if err != nil {
					return err
				}
				if !readable {
					// Which table it is in is only for people who can read it there.
					elsewhere, err := records.Readable(ctx, tx, c, top.Name, low, p)
					if err != nil {
						return err
					}
					inTable, err := records.WithID(ctx, tx, t, low)
					if err != nil {
						return err
					}
					if elsewhere && !inTable {
						return refusedRow{httpapi.Fail(http.StatusConflict, "This record exists in another table.")}
					}
					return refusedRow{httpapi.Fail(http.StatusForbidden, "You can't use this sys_id.")}
				}
				existingID = low
			} else {
				keepID = low
			}
		}

		if existingID == "" && len(coalesce) > 0 {
			vals := make([]string, len(coalesce))
			allPresent := true
			for i, f := range coalesce {
				raw, ok := row[f.Name]
				if !ok || raw == nil {
					allPresent = false
					break
				}
				sv := strings.TrimSpace(fmt.Sprint(raw))
				if sv == "" {
					allPresent = false
					break
				}
				vals[i] = sv
			}
			if allPresent {
				found, err := s.Records.With(ctx, tx, c, t, coalesce, vals, p)
				if err != nil {
					return err
				}
				if len(found) > 1 {
					return refusedRow{httpapi.Fail(http.StatusConflict, "Several records match the coalesce fields.")}
				}
				if len(found) == 1 {
					existingID = found[0]
				}
			}
		}

		var targetID, status string
		var saveErr error
		if existingID == "" {
			if all, some, _ := p.Records(t, tables.Create); !all && len(some) == 0 {
				return refusedRow{httpapi.Fail(http.StatusForbidden, "You can't create records in this table.")}
			}
			if keepID != "" {
				targetID, saveErr = s.Records.ImportValues(ctx, tx, c, t, keepID, row, shown, p)
			} else {
				targetID, saveErr = s.Records.Save(ctx, tx, c, t, "", row, shown, p)
			}
			status = "inserted"
		} else {
			before, err := records.Summary(ctx, tx, c, t, existingID, p)
			if err != nil {
				return err
			}
			targetID, saveErr = s.Records.Save(ctx, tx, c, t, existingID, row, shown, p)
			if saveErr == nil {
				after, err := records.Summary(ctx, tx, c, t, targetID, p)
				if err != nil {
					return err
				}
				if after.Version == before.Version {
					status = "ignored"
				} else {
					status = "updated"
				}
			}
		}

		if saveErr != nil {
			known := httpapi.Known(r, saveErr)
			if known.Status == http.StatusInternalServerError {
				return saveErr
			}
			return refusedRow{saveErr}
		}

		summary, err := records.Summary(ctx, tx, c, t, targetID, p)
		if err != nil {
			return err
		}
		// Like the Table API: of a record that they can't read, people only get the ID.
		if readable, err := records.Readable(ctx, tx, c, t.Name, targetID, p); err != nil {
			return err
		} else if !readable {
			summary.DisplayName, summary.DisplayValue = "sys_id", ""
		}
		var rowID string
		if err := tx.QueryRow(ctx, `INSERT INTO compat_import_rows (import_set, table_id, target_id, status, display_name, display_value, created_by)
			VALUES ($1, $2, $3::uuid, $4, $5, $6, $7)
			RETURNING replace(id::text, '-', '')`,
			importSet, t.ID, targetID, status, summary.DisplayName, summary.DisplayValue, p.Email).Scan(&rowID); err != nil {
			return err
		}
		res.Status = status
		res.SysID = targetID
		res.ImportSetRowID = rowID
		res.DisplayName = summary.DisplayName
		res.DisplayValue = summary.DisplayValue
		res.RecordLink = s.Auth.Origin(r) + records.TablePath + t.Name + "/" + targetID
		return nil
	})
	var refused refusedRow
	if errors.As(err, &refused) {
		rowErr = refused.error
	} else if err != nil {
		return res, err
	}

	if rowErr != nil {
		known := httpapi.Known(r, rowErr)
		msg := known.Message
		if len(known.Fields) > 0 {
			var details []string
			for _, k := range slices.Sorted(func(yield func(string) bool) {
				for key := range known.Fields {
					if !yield(key) {
						return
					}
				}
			}) {
				details = append(details, k+": "+known.Fields[k])
			}
			msg = msg + " " + strings.Join(details, " ")
		}
		var rowID string
		if logErr := s.DB.QueryRow(ctx, `INSERT INTO compat_import_rows (import_set, table_id, target_id, status, error_message, created_by)
			VALUES ($1, $2, NULL, 'error', $3, $4)
			RETURNING replace(id::text, '-', '')`,
			importSet, t.ID, msg, p.Email).Scan(&rowID); logErr != nil {
			return res, logErr
		}
		res.Status = "error"
		res.ImportSetRowID = rowID
		res.ErrorMessage = msg
		res.StatusMessage = msg
	}
	return res, nil
}

func (s *Service) importSingle(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	body, err := decodeJSONBody(w, r, maxImportBody)
	if err != nil {
		return err
	}
	row, ok := body.(map[string]any)
	if !ok {
		return httpapi.Fail(http.StatusBadRequest, "The request body must be a JSON object.")
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}
	if err := checkImportTablePermission(t, p); err != nil {
		return err
	}
	shown, coalesce, err := s.parseImportOptions(r, t, p)
	if err != nil {
		return err
	}
	importSet, err := s.nextImportSet(ctx)
	if err != nil {
		return err
	}
	rowRes, err := s.processImportRow(ctx, r, c, t, p, importSet, row, shown, coalesce)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, map[string]any{
		"import_set":    importSet,
		"staging_table": t.Name,
		"result":        []importRowResult{rowRes},
	})
	return nil
}

func (s *Service) importMultiple(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	body, err := decodeJSONBody(w, r, maxImportBody)
	if err != nil {
		return err
	}
	var rawRows []any
	switch v := body.(type) {
	case []any:
		rawRows = v
	case map[string]any:
		list, ok := v["records"].([]any)
		if !ok {
			return httpapi.Fail(http.StatusBadRequest, "Send either a JSON array of records or an object with a \"records\" array.")
		}
		rawRows = list
	default:
		return httpapi.Fail(http.StatusBadRequest, "Send either a JSON array of records or an object with a \"records\" array.")
	}
	if len(rawRows) == 0 || len(rawRows) > maxImportBatch {
		return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("insertMultiple accepts between 1 and %d records per request.", maxImportBatch))
	}
	rows := make([]map[string]any, len(rawRows))
	for i, item := range rawRows {
		obj, ok := item.(map[string]any)
		if ok && obj != nil {
			rows[i] = obj
		}
	}

	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}
	if err := checkImportTablePermission(t, p); err != nil {
		return err
	}
	shown, coalesce, err := s.parseImportOptions(r, t, p)
	if err != nil {
		return err
	}
	importSet, err := s.nextImportSet(ctx)
	if err != nil {
		return err
	}

	results := make([]importRowResult, 0, len(rows))
	for _, row := range rows {
		res, err := s.processImportRow(ctx, r, c, t, p, importSet, row, shown, coalesce)
		if err != nil {
			return err
		}
		results = append(results, res)
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"import_set":    importSet,
		"staging_table": t.Name,
		"result":        results,
	})
	return nil
}

func (s *Service) getImportRow(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}
	id := strings.ToLower(r.PathValue("sys_id"))
	if !records.IsID(id) {
		return httpapi.Fail(http.StatusNotFound, "There is no such import record.")
	}

	var out map[string]any
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var rowID, importSet, status, displayName, displayValue, errorMessage, createdBy string
		var targetID *string
		var createdAt time.Time
		err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), import_set, replace(target_id::text, '-', ''),
			status, display_name, display_value, error_message, created_at, created_by
			FROM compat_import_rows
			WHERE table_id = $1 AND (id = $2::uuid OR target_id = $2::uuid)
			ORDER BY created_at DESC, id DESC
			LIMIT 1`, t.ID, id).
			Scan(&rowID, &importSet, &targetID, &status, &displayName, &displayValue, &errorMessage, &createdAt, &createdBy)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpapi.Fail(http.StatusNotFound, "There is no such import record.")
		}
		if err != nil {
			return err
		}

		if targetID != nil && *targetID != "" {
			readable, err := records.Readable(ctx, tx, c, t.Name, *targetID, p)
			if err != nil {
				return err
			}
			if !readable {
				return httpapi.Fail(http.StatusNotFound, "There is no such import record.")
			}
			// What the person who asks may see, and not the one who imported it.
			now, err := records.Summary(ctx, tx, c, t, *targetID, p)
			if err != nil {
				return err
			}
			displayName, displayValue = now.DisplayName, now.DisplayValue
		} else if !p.Everything() && !strings.EqualFold(createdBy, p.Email) {
			return httpapi.Fail(http.StatusNotFound, "There is no such import record.")
		}

		out = map[string]any{
			"sys_id":         rowID,
			"import_set":     importSet,
			"staging_table":  t.Name,
			"table":          t.Name,
			"transform_map":  "direct",
			"status":         status,
			"display_name":   displayName,
			"display_value":  displayValue,
			"error_message":  errorMessage,
			"sys_created_on": createdAt.UTC().Format(snTimeLayout),
			"sys_created_by": createdBy,
		}
		if targetID != nil && *targetID != "" {
			out["target_sys_id"] = *targetID
			out["record_link"] = s.Auth.Origin(r) + records.TablePath + t.Name + "/" + *targetID
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"result": out})
	return nil
}
