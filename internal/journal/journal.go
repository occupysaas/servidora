// Package journal reads and writes comments, internal work notes, and file
// attachments on records, enforcing field-level and record-level access rules.
package journal

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	// maxEntryRunes matches internal/records.maxEntry.
	maxEntryRunes = 100_000
	pageSize      = history.Page
)

var (
	errNoTable  = httpapi.Fail(http.StatusNotFound, "There is no such table.")
	errNoRecord = httpapi.Fail(http.StatusNotFound, "There is no such record.")
	// ErrNoFile is returned when an attachment doesn't exist or isn't visible.
	ErrNoFile = httpapi.Fail(http.StatusNotFound, "There is no such file.")
	errNoFile = ErrNoFile
)

// Service answers requests for journal entries (comments and work notes) and
// attached files on records.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
}

// Routes adds the journal and file endpoints under Servidora's API.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/{id}/journal", s.app(s.listEntries))
	mux.HandleFunc("POST "+auth.Path+"/records/{table}/{id}/journal", s.app(s.addEntry))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/{id}/files", s.app(s.listFiles))
	mux.HandleFunc("POST "+auth.Path+"/records/{table}/{id}/files", s.app(s.uploadFile))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/{id}/files/{fileId}", s.app(s.downloadFile))
	mux.HandleFunc("DELETE "+auth.Path+"/records/{table}/{id}/files/{fileId}", s.app(s.deleteFile))
}

func (s *Service) app(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

// Entry is one comment or work note on a record.
type Entry struct {
	ID       int64     `json:"id"`
	Field    string    `json:"field"`
	Label    string    `json:"label"`
	Internal bool      `json:"internal"`
	Body     string    `json:"body"`
	At       time.Time `json:"at"`
	By       string    `json:"by"`
	ByName   string    `json:"byName"`
}

// FieldInfo describes a journal field visible to the caller on a record.
type FieldInfo struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Internal bool   `json:"internal"`
	Write    bool   `json:"write"`
}

type newEntryRequest struct {
	Field string `json:"field"`
	Body  string `json:"body"`
}

func (s *Service) tableAndID(r *http.Request) (*tables.Catalog, *tables.Table, string, error) {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return nil, nil, "", err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return nil, nil, "", errNoTable
	}
	id := r.PathValue("id")
	if !records.IsID(id) {
		return nil, nil, "", errNoRecord
	}
	return c, t, id, nil
}

// ResolveRecord verifies that the record exists in t (or a subclass of t), is
// readable by p, and returns its concrete class table. When lockForWrite is
// true, it acquires a FOR NO KEY UPDATE lock on the root table row first.
func ResolveRecord(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, lockForWrite bool) (*tables.Table, error) {
	return resolveRecord(ctx, tx, c, t, id, p, lockForWrite)
}

func resolveRecord(ctx context.Context, tx pgx.Tx, c *tables.Catalog, t *tables.Table, id string, p access.Person, lockForWrite bool) (*tables.Table, error) {
	var class int
	root := t.Chain()[0].SQL()
	sql := "SELECT class FROM " + root + " WHERE id = $1::uuid"
	if lockForWrite {
		sql += " FOR NO KEY UPDATE"
	}
	err := tx.QueryRow(ctx, sql, id).Scan(&class)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRecord
	}
	if err != nil {
		return nil, err
	}
	yes, err := records.Readable(ctx, tx, c, t.Name, id, p)
	if err != nil {
		return nil, err
	}
	if !yes {
		return nil, errNoRecord
	}
	own := c.OfID(class)
	if own == nil {
		return nil, httpapi.Fail(http.StatusConflict, "The tables have just changed. Try again.")
	}
	if !slices.Contains(own.Chain(), t) {
		return nil, errNoRecord
	}
	return own, nil
}

// CanPostToField reports whether p may append an entry to journal field f on a
// readable record of class own.
func CanPostToField(own *tables.Table, f *tables.Field, writable bool, p access.Person) bool {
	return canPostToField(own, f, writable, p)
}

// canPostToField reports whether p may append an entry to journal field f on a
// readable record of class own.
func canPostToField(own *tables.Table, f *tables.Field, writable bool, p access.Person) bool {
	if own.Protected() && !p.Everything() {
		return false
	}
	if !p.Field(f, tables.Write) {
		return false
	}
	if writable {
		return true
	}
	// On task-family records (tasks, incidents, requests), someone who can read
	// their own record may add customer-visible comments without needing full
	// record write access.
	return own.Chain()[0].Name == "task" && f.Name == "comments" && !f.Restricted()
}

// staffFields are the journals of own that decide who sees files that are only
// for staff: its work notes, or else every journal that only some roles read.
func staffFields(own *tables.Table) []*tables.Field {
	if f := own.Field("work_notes"); f != nil && f.Type == tables.Journal && f.Restricted() {
		return []*tables.Field{f}
	}
	var all []*tables.Field
	for _, f := range own.All() {
		if f.Type == tables.Journal && f.Restricted() {
			all = append(all, f)
		}
	}
	return all
}

// isStaff says whether p has the permission for the staff's journals of own.
// Without any, only administrators are staff: nothing else says who is.
func isStaff(own *tables.Table, action string, p access.Person) bool {
	fields := staffFields(own)
	return p.Everything() || len(fields) > 0 && !slices.ContainsFunc(fields, func(f *tables.Field) bool { return !p.Field(f, action) })
}

// CanReadInternal reports whether p may see internal (staff-only) items on own.
func CanReadInternal(own *tables.Table, p access.Person) bool {
	return canReadInternal(own, p)
}

// canReadInternal reports whether p may see internal (staff-only) files on own.
func canReadInternal(own *tables.Table, p access.Person) bool {
	return isStaff(own, tables.Read, p)
}

// CanWriteInternal reports whether p may create or delete internal (staff-only)
// files on own.
func CanWriteInternal(own *tables.Table, writable bool, p access.Person) bool {
	return canWriteInternal(own, writable, p)
}

func canWriteInternal(own *tables.Table, writable bool, p access.Person) bool {
	if p.Everything() {
		return true
	}
	return writable && !own.Protected() && isStaff(own, tables.Read, p) && isStaff(own, tables.Write, p)
}

// CanUploadFiles reports whether p may attach customer-visible files to a
// readable record of class own.
func CanUploadFiles(own *tables.Table, writable bool, p access.Person) bool {
	return canUploadFiles(own, writable, p)
}

func canUploadFiles(own *tables.Table, writable bool, p access.Person) bool {
	if own.Protected() && !p.Everything() {
		return false
	}
	if writable {
		return true
	}
	if own.Chain()[0].Name == "task" {
		if f := own.Field("comments"); f != nil && f.Type == tables.Journal && !f.Restricted() && p.Field(f, tables.Write) {
			return true
		}
	}
	return false
}

func parseBefore(r *http.Request) (int64, error) {
	raw := r.URL.Query().Get("before")
	if raw == "" {
		return math.MaxInt64, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, httpapi.Invalid(map[string]string{"before": "Enter a whole number of at least 0."})
	}
	return n, nil
}

// BumpRecord increments the record's version and updates its audit timestamp.
func BumpRecord(ctx context.Context, tx pgx.Tx, own *tables.Table, id, who string) error {
	return bumpRecord(ctx, tx, own, id, who)
}

func bumpRecord(ctx context.Context, tx pgx.Tx, own *tables.Table, id, who string) error {
	_, err := tx.Exec(ctx, "UPDATE "+own.Chain()[0].SQL()+
		" SET version = version + 1, updated_by = $2, updated_at = greatest(updated_at, date_trunc('second', clock_timestamp())) WHERE id = $1::uuid",
		id, who)
	return err
}

func (s *Service) listEntries(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	before, err := parseBefore(r)
	if err != nil {
		return err
	}
	filterField := strings.TrimSpace(r.URL.Query().Get("field"))
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}
	entries := []Entry{}
	fieldsInfo := []FieldInfo{}
	more := false

	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, false)
		if err != nil {
			return err
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		byID := map[int]*tables.Field{}
		readableIDs := []int{}
		for _, f := range own.All() {
			if f.Type != tables.Journal {
				continue
			}
			if !p.Field(f, tables.Read) {
				continue
			}
			byID[f.ID] = f
			readableIDs = append(readableIDs, f.ID)
			fieldsInfo = append(fieldsInfo, FieldInfo{
				Name:     f.Name,
				Label:    f.Label,
				Internal: f.Restricted(),
				Write:    canPostToField(own, f, writable, p),
			})
		}

		queryIDs := readableIDs
		if filterField != "" {
			f := own.Field(filterField)
			if f == nil || f.Type != tables.Journal {
				return httpapi.Invalid(map[string]string{"field": "There is no such journal field."})
			}
			if !p.Field(f, tables.Read) {
				return httpapi.Fail(http.StatusForbidden, "You can't read the field "+f.Name+".")
			}
			queryIDs = []int{f.ID}
		}

		if len(queryIDs) == 0 {
			return nil
		}

		rows, err := tx.Query(ctx, `SELECT j.id, j.field_id, j.body, j.created_at, j.created_by, coalesce(u.name, j.created_by)
			FROM journal_entries j
			LEFT JOIN users u ON u.email = lower(j.created_by)
			WHERE j.record_id = $1::uuid AND j.field_id = ANY($2) AND j.id < $3
			ORDER BY j.id DESC
			LIMIT $4`, id, queryIDs, before, pageSize+1)
		if err != nil {
			return err
		}
		var e Entry
		var fieldID int
		_, err = pgx.ForEachRow(rows, []any{&e.ID, &fieldID, &e.Body, &e.At, &e.By, &e.ByName}, func() error {
			f := byID[fieldID]
			e.Field = f.Name
			e.Label = f.Label
			e.Internal = f.Restricted()
			entries = append(entries, e)
			return nil
		})
		if err != nil {
			return err
		}
		if len(entries) > pageSize {
			more = true
			entries = entries[:pageSize]
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"fields":  fieldsInfo,
		"more":    more,
	})
	return nil
}

func (s *Service) addEntry(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	req, err := httpapi.Read[newEntryRequest](w, r)
	if err != nil {
		return err
	}
	c, t, id, err := s.tableAndID(r)
	if err != nil {
		return err
	}

	req.Field = strings.TrimSpace(req.Field)
	body := strings.TrimSpace(req.Body)
	wrong := map[string]string{}
	if req.Field == "" {
		wrong["field"] = "Choose a journal field."
	}
	switch {
	case body == "":
		wrong["body"] = "Enter a message."
	case !utf8.ValidString(body) || strings.ContainsRune(body, 0):
		wrong["body"] = "The message contains characters that can't be stored."
	case utf8.RuneCountInString(body) > maxEntryRunes:
		wrong["body"] = fmt.Sprintf("Enter at most %d characters.", maxEntryRunes)
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}

	var created Entry
	err = records.Writing(ctx, s.DB, func(tx pgx.Tx) error {
		own, err := resolveRecord(ctx, tx, c, t, id, p, true)
		if err != nil {
			return err
		}
		f := own.Field(req.Field)
		if f == nil || f.Type != tables.Journal {
			return httpapi.Invalid(map[string]string{"field": "There is no such journal field."})
		}
		if !p.Field(f, tables.Write) {
			return httpapi.Fail(http.StatusForbidden, "You can't write to this field.")
		}
		writable, err := records.Writable(ctx, tx, c, t.Name, id, p)
		if err != nil {
			return err
		}
		if !canPostToField(own, f, writable, p) {
			return httpapi.Fail(http.StatusForbidden, "You can't add entries to this record.")
		}
		created = Entry{
			Field:    f.Name,
			Label:    f.Label,
			Internal: f.Restricted(),
			Body:     body,
			By:       p.Email,
			ByName:   p.Name,
		}
		if created.ByName == "" {
			created.ByName = p.Email
		}
		// Like any other change, so that service levels and flows see it. What the
		// person may do was checked above.
		if err := records.Change(ctx, tx, c, own.Name, id, map[string]any{f.Name: body}, p.Unlimited()); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT id, created_at FROM journal_entries WHERE record_id = $1::uuid AND field_id = $2 ORDER BY id DESC LIMIT 1", id, f.ID).Scan(&created.ID, &created.At)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, created)
	return nil
}
