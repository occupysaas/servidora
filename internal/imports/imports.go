// Package imports brings exported files into tables. Every row is saved the way
// a request to the Table API is, with all rules and with a history.
package imports

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxFile     = 10 << 20
	maxSample   = 5   // values shown for each column
	maxChecked  = 50  // rows in a check
	maxProblems = 100 // in one answer
	// patience is how long one request goes on. The page then sends the next one.
	patience = 8 * time.Second
)

// Service imports files. Only administrators may.
type Service struct {
	Tables  *tables.Service
	Auth    *auth.Service
	Records *records.Service
}

// Routes adds the operations.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+auth.Path+"/imports/preview", s.Auth.RequireAdministrator(s.preview))
	mux.HandleFunc("POST "+auth.Path+"/imports/run", s.Auth.RequireAdministrator(s.run))
}

type request struct {
	Table   string `json:"table"`
	Format  string `json:"format"`
	Content string `json:"content"`
	// Mapping has the field for each column that is imported.
	Mapping map[string]string `json:"mapping"`
	// Match are the columns that say which record a row is, the best one first.
	Match []string `json:"match"`
	// Check only tries the first rows and saves nothing.
	Check bool `json:"check"`
	// From is the first row, counted from 0.
	From int `json:"from"`
}

type field struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Mandatory bool   `json:"mandatory"`
}

type column struct {
	Name   string   `json:"name"`
	Sample []string `json:"sample"`
	Field  string   `json:"field,omitempty"` // a suggestion
	Match  bool     `json:"match"`           // too
}

type problem struct {
	Row  int    `json:"row"` // counted from 1, without the names of the columns
	Text string `json:"text"`
}

type result struct {
	Rows     int       `json:"rows"`
	Next     int       `json:"next"` // where to go on, or Rows
	Created  int       `json:"created"`
	Updated  int       `json:"updated"`
	Failed   int       `json:"failed"`
	Problems []problem `json:"problems"` // the first ones
}

// job is a file on its way into a table.
type job struct {
	s     *Service
	c     *tables.Catalog
	t     *tables.Table
	p     access.Person
	file  file
	to    []*tables.Field // for each column, nil if it isn't imported
	match []int           // columns
}

func (s *Service) open(w http.ResponseWriter, r *http.Request, u auth.User) (*job, request, error) {
	in, err := httpapi.ReadUpTo[request](w, r, maxFile)
	if err != nil {
		return nil, in, err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return nil, in, err
	}
	t := c.Table(in.Table)
	if t == nil {
		return nil, in, httpapi.Invalid(map[string]string{"table": "There is no such table."})
	}
	if slices.Contains([]string{"sys_user_role", "sys_user_has_role", "sys_group_has_role", "sysapproval_approver"}, t.Chain()[0].Name) {
		return nil, in, httpapi.Invalid(map[string]string{"table": "Files can't give roles or approvals."})
	}
	f, err := parse(in.Format, in.Content)
	if err != nil {
		return nil, in, httpapi.Invalid(map[string]string{"content": err.Error()})
	}
	p, err := access.Load(r.Context(), s.Tables.DB, u)
	if err != nil {
		return nil, in, err
	}
	return &job{s: s, c: c, t: t, p: p, file: f}, in, nil
}

func (s *Service) preview(w http.ResponseWriter, r *http.Request, u auth.User) error {
	j, _, err := s.open(w, r, u)
	if err != nil {
		return err
	}
	fields, byName := []field{}, map[string]string{}
	for _, f := range j.t.All() {
		fields = append(fields, field{f.Name, f.Label, f.Mandatory})
		if _, ok := byName[strings.ToLower(f.Label)]; !ok {
			byName[strings.ToLower(f.Label)] = f.Name
		}
	}
	for _, f := range fields {
		byName[f.Name] = f.Name // a name counts more than a label
	}
	columns, sure := make([]column, len(j.file.columns)), false
	for i, name := range j.file.columns {
		c := column{Name: name, Sample: []string{}, Field: byName[strings.ToLower(name)]}
		for _, row := range j.file.rows {
			if value := strings.TrimSpace(row[i]); value != "" && !slices.Contains(c.Sample, short(value)) {
				if c.Sample = append(c.Sample, short(value)); len(c.Sample) == maxSample {
					break
				}
			}
		}
		c.Match = isID(name) || slices.Contains([]string{"number", "email", "serial_number", "asset_tag"}, c.Field)
		sure = sure || c.Match
		columns[i] = c
	}
	for i := range columns {
		if !sure && columns[i].Field == "name" {
			columns[i].Match = true
		}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"rows": len(j.file.rows), "fields": fields, "columns": columns})
	return nil
}

func isID(column string) bool { return strings.EqualFold(column, "sys_id") }

func short(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

func (s *Service) run(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx, start := r.Context(), time.Now()
	j, in, err := s.open(w, r, u)
	if err != nil {
		return err
	}
	if err := j.choose(in); err != nil {
		return err
	}
	res := result{Rows: len(j.file.rows), Next: in.From, Problems: []problem{}}
	row := func(tx pgx.Tx, i int) error {
		var isNew bool
		err := pgx.BeginFunc(ctx, tx, func(tx pgx.Tx) (err error) {
			isNew, err = j.row(ctx, tx, j.file.rows[i])
			return err
		})
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "40P01" {
				return err // the whole row again
			}
			known := httpapi.Known(r, err)
			if known.Status == http.StatusInternalServerError {
				return err // the server's fault, not the file's
			}
			res.Failed++
			if len(res.Problems) < maxProblems {
				res.Problems = append(res.Problems, problem{i + 1, j.explain(known)})
			}
		} else if isNew {
			res.Created++
		} else {
			res.Updated++
		}
		res.Next = i + 1
		return nil
	}
	if in.Check {
		// All in one, because rows can point to earlier ones. Nothing stays.
		tx, err := s.Tables.DB.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		for i := in.From; i < min(len(j.file.rows), in.From+maxChecked) && time.Since(start) < patience; i++ {
			if err := row(tx, i); err != nil {
				return err
			}
		}
		httpapi.JSON(w, http.StatusOK, res)
		return nil
	}
	for i := in.From; i < len(j.file.rows) && (i == in.From || time.Since(start) < patience); i++ {
		before := res
		// Each row by itself, so that one that fails doesn't take others along.
		if err := records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
			res = before // for another try
			return row(tx, i)
		}); err != nil {
			return err
		}
	}
	if res.Created+res.Updated > 0 {
		if err := pgx.BeginFunc(ctx, s.Tables.DB, func(tx pgx.Tx) error {
			return history.Log(ctx, tx, u.Email, history.Imported, j.t.Name, "", map[string]any{"created": res.Created, "updated": res.Updated, "failed": res.Failed})
		}); err != nil {
			return err
		}
	}
	httpapi.JSON(w, http.StatusOK, res)
	return nil
}

// choose checks which columns go where.
func (j *job) choose(in request) error {
	wrong := map[string]string{}
	j.to = make([]*tables.Field, len(j.file.columns))
	taken := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(in.Mapping)) {
		to := in.Mapping[name]
		if to == "" {
			continue
		}
		at, f := slices.Index(j.file.columns, name), j.t.Field(to)
		switch {
		case at < 0:
			wrong["mapping"] = fmt.Sprintf("The file has no column %q.", name)
		case f == nil:
			wrong["mapping"] = fmt.Sprintf("The table has no field %q.", to)
		case taken[to]:
			wrong["mapping"] = fmt.Sprintf("Two columns go into the field %q.", to)
		default:
			j.to[at], taken[to] = f, true
		}
	}
	if len(taken) == 0 && len(wrong) == 0 {
		wrong["mapping"] = "Choose a field for at least one column."
	}
	for _, name := range in.Match {
		if at := slices.Index(j.file.columns, name); at < 0 {
			wrong["match"] = fmt.Sprintf("The file has no column %q.", name)
		} else if j.to[at] != nil && j.to[at].Type == tables.Journal {
			wrong["match"] = "Entries can't say which record a row is."
		} else if !slices.Contains(j.match, at) {
			j.match = append(j.match, at)
		}
	}
	if in.From < 0 || in.From > len(j.file.rows) {
		wrong["from"] = "The file has no such row."
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
}

// row saves one row, and says whether it became a new record.
func (j *job) row(ctx context.Context, tx pgx.Tx, row []string) (isNew bool, err error) {
	top := j.t.Chain()[0]
	id, keep := "", "" // keep is the ID that a new record gets
	var keys []string
	for _, at := range j.match {
		value := strings.TrimSpace(row[at])
		if value == "" {
			continue
		}
		var found []string
		if isID(j.file.columns[at]) && records.IsID(strings.ToLower(value)) {
			value = strings.ToLower(value)
			if found, err = records.WithID(ctx, tx, top, value); err != nil {
				return false, err
			}
			if len(found) == 0 && keep == "" {
				keep = value
			}
		}
		if f := j.to[at]; len(found) == 0 && f != nil {
			if found, err = j.s.Records.With(ctx, tx, j.c, j.t, f, value, j.p); err != nil {
				return false, err
			}
			if len(found) > 1 {
				return false, httpapi.Invalid(map[string]string{f.Name: "Several records have this value."})
			}
		} else if len(found) == 0 {
			if found, err = known(ctx, tx, top, value); err != nil {
				return false, err
			}
		}
		if j.to[at] == nil {
			keys = append(keys, value)
		}
		if id == "" && len(found) > 0 {
			id = found[0]
		}
	}
	values := map[string]any{}
	for at, f := range j.to {
		// An empty value doesn't say that the record should lose its own.
		value := row[at]
		if f == nil || strings.TrimSpace(value) == "" {
			continue
		}
		if f.Type != tables.Text && f.Type != tables.Journal {
			value = strings.TrimSpace(value)
		}
		if f.Type == tables.Reference {
			if value, err = j.reference(ctx, tx, f, value); err != nil {
				return false, err
			}
		}
		values[f.Name] = value
	}
	isNew = id == ""
	if isNew {
		id, err = j.s.Records.Import(ctx, tx, j.c, j.t, keep, values, j.p)
	} else {
		id, err = j.s.Records.Save(ctx, tx, j.c, j.t, id, values, true, j.p)
	}
	if err != nil {
		return isNew, err
	}
	for _, key := range keys {
		if key == id {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO import_keys (table_id, source_key, record_id) VALUES ($1, $2, $3::uuid)
			ON CONFLICT (table_id, source_key) DO UPDATE SET record_id = excluded.record_id, updated_at = excluded.updated_at
			WHERE import_keys.record_id <> excluded.record_id`, top.ID, key, id); err != nil {
			return isNew, err
		}
	}
	return isNew, nil
}

// known finds the record that an earlier file called key, if it is still there.
func known(ctx context.Context, tx pgx.Tx, top *tables.Table, key string) ([]string, error) {
	var id string
	err := tx.QueryRow(ctx, "SELECT replace(record_id::text, '-', '') FROM import_keys WHERE table_id = $1 AND source_key = $2", top.ID, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return records.WithID(ctx, tx, top, id)
}

// reference finds what a value points to: the record with this ID, the one that
// an imported file called so, or the one with this email address or number.
// Otherwise the value stays, and has to be what people call the record.
func (j *job) reference(ctx context.Context, tx pgx.Tx, f *tables.Field, value string) (string, error) {
	target := j.c.Table(f.Table)
	top := target.Chain()[0]
	if low := strings.ToLower(value); records.IsID(low) {
		if found, err := records.WithID(ctx, tx, top, low); err != nil || len(found) > 0 {
			return low, err
		}
		value = low
	}
	if found, err := known(ctx, tx, top, value); err != nil {
		return "", err
	} else if len(found) > 0 {
		return found[0], nil
	}
	for _, name := range []string{"email", "number"} {
		by := target.Field(name)
		if by == nil {
			continue
		}
		found, err := j.s.Records.With(ctx, tx, j.c, target, by, value, j.p)
		if err != nil {
			return "", err
		}
		if len(found) == 1 {
			return found[0], nil
		}
	}
	return value, nil
}

// explain writes a problem in one line, with the names that people see.
func (j *job) explain(e *httpapi.Error) string {
	if len(e.Fields) == 0 {
		return e.Message
	}
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(e.Fields)) {
		label := name
		if f := j.t.Field(name); f != nil {
			label = f.Label
		}
		parts = append(parts, label+": "+e.Fields[name])
	}
	return strings.Join(parts, " ")
}
