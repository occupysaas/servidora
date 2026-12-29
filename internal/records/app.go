package records

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxLists       = 100 // of one person, or for everyone, for each table
	maxListName    = 100
	maxListQuery   = 8000
	maxListColumns = 50
	maxFound       = 20  // records in one answer to a search
	maxSearch      = 200 // characters
)

var errNoList = httpapi.Fail(http.StatusNotFound, "There is no such list.")

// AppRoutes adds what the web app needs besides the records: which tables,
// fields and actions someone has, and their saved lists.
func (s *Service) AppRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/records", s.app(s.readable))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}", s.app(s.describe))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/{id}", s.app(s.actions))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/search", s.app(s.search))
	mux.HandleFunc("GET "+auth.Path+"/records/{table}/{id}/history", s.app(s.history))
	mux.HandleFunc("POST "+auth.Path+"/records/{table}/lists", s.app(s.addList))
	mux.HandleFunc("PUT "+auth.Path+"/records/{table}/lists/{id}", s.app(s.changeList))
	mux.HandleFunc("DELETE "+auth.Path+"/records/{table}/lists/{id}", s.app(s.deleteList))
}

func (s *Service) app(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.Tables.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

// open are the tables that have records which the person can read. That can be
// just those of a table that extends it.
func open(c *tables.Catalog, p access.Person) map[*tables.Table]bool {
	found := map[*tables.Table]bool{}
	for _, t := range c.Tables {
		if all, some, _ := p.Records(t, tables.Read); all || len(some) > 0 {
			for _, level := range t.Chain() {
				found[level] = true
			}
		}
	}
	return found
}

// opened is the table of the request, if the person can read any of its records.
func (s *Service) opened(r *http.Request, p access.Person) (*tables.Catalog, *tables.Table, map[*tables.Table]bool, error) {
	c, t, err := s.table(r)
	if err != nil {
		return nil, nil, nil, err
	}
	can := open(c, p)
	if !can[t] {
		return nil, nil, nil, httpapi.Fail(http.StatusForbidden, "You can't read this table.")
	}
	return c, t, can, nil
}

type tableName struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

func (s *Service) readable(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	can := open(c, p)
	found := []tableName{}
	for _, t := range c.Tables {
		if can[t] && !t.Hidden {
			found = append(found, tableName{t.Name, t.Label})
		}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"tables": found})
	return nil
}

// formField is a field that the person can read.
type formField struct {
	tables.Field
	// Write says whether they can change it, in records that they can change.
	Write bool `json:"write"`
	// TargetTitle is the field that names the records which a reference points
	// to, if there is one that the person can read.
	TargetTitle string `json:"targetTitle,omitempty"`
	// Internal journals are only for some roles, such as the agents.
	Internal bool `json:"internal,omitempty"`
}

// related is a field of another table that points to records of this one.
type related struct {
	Table      string `json:"table"`
	Label      string `json:"label"`
	Field      string `json:"field"`
	FieldLabel string `json:"fieldLabel"`
}

type form struct {
	Name    string      `json:"name"`
	Label   string      `json:"label"`
	Title   string      `json:"title,omitempty"` // the field that names a record
	Create  bool        `json:"create"`
	Numbers bool        `json:"numbers"` // new records get a number by themselves
	Fields  []formField `json:"fields"`
	// Sections are the parts of the form with the names of their fields. Fields
	// that aren't in any are still there for lists and filters.
	Sections []tables.Section `json:"sections"`
	// Hidden are fields that lists leave out, even if one was saved with them.
	Hidden  []string    `json:"hidden"`
	Related []related   `json:"related"`
	Lists   []savedList `json:"lists"`
}

func (s *Service) describe(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, t, can, err := s.opened(r, p)
	if err != nil {
		return err
	}
	create, some, _ := p.Records(t, tables.Create)
	f := form{Name: t.Name, Label: t.Label, Title: readableTitle(t, p), Create: create || len(some) > 0, Fields: []formField{}, Related: []related{}}
	f.Numbers = t.Field("number") != nil && slices.ContainsFunc(t.Chain(), func(level *tables.Table) bool { return level.Prefix != "" })
	readable := func(name string) bool { return p.Field(t.Field(name), tables.Read) }
	order := []*tables.Field{}
	f.Sections = []tables.Section{}
	for _, section := range t.Arranged() {
		section.Fields = slices.DeleteFunc(section.Fields, func(name string) bool { return !readable(name) })
		if len(section.Fields) > 0 {
			f.Sections = append(f.Sections, section)
		}
		for _, name := range section.Fields {
			order = append(order, t.Field(name))
		}
	}
	f.Hidden = []string{}
	placed := map[*tables.Field]bool{}
	for _, field := range order {
		placed[field] = true
	}
	for _, field := range t.All() {
		if field.Hidden {
			f.Hidden = append(f.Hidden, field.Name)
		} else if readable(field.Name) && !placed[field] {
			order = append(order, field)
		}
	}
	for _, field := range order {
		shown := formField{Field: *field, Write: p.Field(field, tables.Write), Internal: field.Type == tables.Journal && field.Restricted()}
		if field.Type == tables.Reference {
			if target := c.Table(field.Table); can[target] {
				shown.TargetTitle = readableTitle(target, p)
			}
		}
		f.Fields = append(f.Fields, shown)
	}
	chain := t.Chain()
	for _, other := range c.Tables {
		for i := range other.Fields {
			field := &other.Fields[i]
			if can[other] && !other.Hidden && !field.Hidden && field.Type == tables.Reference && slices.Contains(chain, c.Table(field.Table)) && p.Field(field, tables.Read) {
				f.Related = append(f.Related, related{other.Name, other.Label, field.Name, field.Label})
			}
		}
	}
	// First what is of the same kind, such as the tasks below a task.
	slices.SortStableFunc(f.Related, func(a, b related) int {
		far := func(r related) int {
			if c.Table(r.Table).Chain()[0] == chain[0] {
				return 0
			}
			return 1
		}
		return far(a) - far(b)
	})
	if f.Lists, err = s.lists(r.Context(), t, p); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, f)
	return nil
}

func readableTitle(t *tables.Table, p access.Person) string {
	if f := titleField(t); f != nil && !f.Hidden && p.Field(f, tables.Read) {
		return f.Name
	}
	return ""
}

// actions says what the person can do with one record, and which table it
// belongs to. That can be one that extends the table of the request.
func (s *Service) actions(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoRecord
	}
	var found struct {
		Table   string   `json:"table"`
		Extends []string `json:"extends"`
		Title   string   `json:"title"`
		Write   bool     `json:"write"`
		Delete  bool     `json:"delete"`
	}
	found.Extends = []string{}
	err = pgx.BeginTxFunc(r.Context(), s.Tables.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		b := newBuilder(c, t, p)
		sql := "SELECT (SELECT name FROM tables WHERE id = a.class), " + b.title(t, "a") + b.from() + " WHERE a.id = " + b.arg(id) + "::uuid AND " + b.permit(t, "a", tables.Read)
		if b.err != nil {
			return b.err
		}
		err := tx.QueryRow(r.Context(), sql, b.args...).Scan(&found.Table, &found.Title)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		}
		if err != nil {
			return err
		}
		if found.Write, err = allowed(r.Context(), tx, c, t, id, p, tables.Write); err != nil {
			return err
		}
		found.Delete, err = allowed(r.Context(), tx, c, t, id, p, tables.Delete)
		return err
	})
	if err != nil {
		return err
	}
	if own := c.Table(found.Table); own != nil {
		for _, up := range own.Chain() {
			if up != own {
				found.Extends = append(found.Extends, up.Name)
			}
		}
	}
	httpapi.JSON(w, http.StatusOK, found)
	return nil
}

type recordName struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// search finds records by a part of their name, whether it is written in
// capitals or not, for choosing one.
func (s *Service) search(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, t, _, err := s.opened(r, p)
	if err != nil {
		return err
	}
	text := strings.TrimSpace(r.URL.Query().Get("text"))
	if utf8.RuneCountInString(text) > maxSearch {
		return httpapi.Invalid(map[string]string{"text": fmt.Sprintf("Enter at most %d characters.", maxSearch)})
	}
	b := newBuilder(c, t, p)
	title := b.title(t, "a")
	sql := "SELECT replace(a.id::text, '-', ''), " + title + b.from() + " WHERE " + b.permit(t, "a", tables.Read)
	if text != "" {
		sql += " AND strpos(lower(" + title + "), lower(" + b.arg(text) + "::text)) > 0"
	}
	if b.err != nil {
		return b.err
	}
	found := []recordName{}
	err = pgx.BeginTxFunc(r.Context(), s.Tables.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), "SET LOCAL statement_timeout = '10s'"); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), sql+" ORDER BY lower("+title+"), a.id LIMIT "+strconv.Itoa(maxFound+1), b.args...)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[recordName])
		found = append(found, all...)
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" && r.Context().Err() == nil {
		return httpapi.Fail(http.StatusServiceUnavailable, "The search took too long. Enter more of the name.")
	}
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"records": found[:min(len(found), maxFound)], "more": len(found) > maxFound})
	return nil
}

// savedList is a filter, an order and columns with a name.
type savedList struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Query   string   `json:"query"`
	Columns []string `json:"columns"`
	// Shared lists are for everyone who can read the table. Only administrators
	// change them.
	Shared bool `json:"shared"`
}

// lists are those for everyone and the person's own, by name.
func (s *Service) lists(ctx context.Context, t *tables.Table, p access.Person) ([]savedList, error) {
	rows, err := s.Tables.DB.Query(ctx, `SELECT replace(id::text, '-', ''), name, query, columns, user_id IS NULL FROM saved_lists
		WHERE table_id = $1 AND (user_id IS NULL OR user_id = $2::uuid) ORDER BY user_id IS NOT NULL, lower(name), id`, t.ID, p.ID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[savedList])
	if found == nil {
		found = []savedList{}
	}
	return found, err
}

// readList checks the list that a request sends.
func (s *Service) readList(w http.ResponseWriter, r *http.Request, p access.Person) (*tables.Table, savedList, error) {
	l, err := httpapi.Read[savedList](w, r)
	if err != nil {
		return nil, l, err
	}
	c, t, _, err := s.opened(r, p)
	if err != nil {
		return nil, l, err
	}
	if l.Shared && !p.Administrator {
		return nil, l, httpapi.Fail(http.StatusForbidden, "Only administrators can change lists for everyone.")
	}
	wrong := map[string]string{}
	l.Name = strings.TrimSpace(l.Name)
	if n := utf8.RuneCountInString(l.Name); n == 0 || n > maxListName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxListName)
	}
	b := newBuilder(c, t, p)
	if len(l.Query) > maxListQuery {
		wrong["query"] = fmt.Sprintf("Enter at most %d characters.", maxListQuery)
	} else if q, err := parse(l.Query); err != nil {
		wrong["query"] = err.Error()
	} else if _, err := b.where(q); err != nil {
		wrong["query"] = err.Error()
	} else if _, err := b.order(q); err != nil {
		wrong["query"] = err.Error()
	}
	if l.Columns == nil {
		l.Columns = []string{}
	}
	if len(l.Columns) > maxListColumns {
		wrong["columns"] = fmt.Sprintf("Choose at most %d fields.", maxListColumns)
	} else {
		for i, name := range l.Columns {
			col, ok, err := newBuilder(c, t, p).column(name)
			if err != nil || !ok || col.hidden || slices.Contains(l.Columns[:i], name) {
				wrong["columns"] = "Choose fields of the table, each once: " + name
				break
			}
		}
	}
	if len(wrong) > 0 {
		return nil, l, httpapi.Invalid(wrong)
	}
	return t, l, nil
}

// owner is whose list it is, or nil for everyone's.
func (l savedList) owner(p access.Person) *string {
	if l.Shared {
		return nil
	}
	return &p.ID
}

func (s *Service) addList(w http.ResponseWriter, r *http.Request, p access.Person) error {
	t, l, err := s.readList(w, r, p)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
		if err := room(r.Context(), tx, t, l, p); err != nil {
			return err
		}
		return tx.QueryRow(r.Context(), `INSERT INTO saved_lists (table_id, user_id, name, query, columns) VALUES ($1, $2::text::uuid, $3, $4, $5)
			RETURNING replace(id::text, '-', '')`, t.ID, l.owner(p), l.Name, l.Query, l.Columns).Scan(&l.ID)
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, l)
	return nil
}

// room refuses one more list if there are too many already.
func room(ctx context.Context, tx pgx.Tx, t *tables.Table, l savedList, p access.Person) error {
	// One after another, so that two at once can't both be the last one.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('saved_lists' || $1::int || coalesce($2::text, ''), 0))", t.ID, l.owner(p)); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM saved_lists WHERE table_id = $1 AND user_id IS NOT DISTINCT FROM $2::text::uuid", t.ID, l.owner(p)).Scan(&count); err != nil {
		return err
	}
	if count >= maxLists {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("There can't be more than %d lists. Delete one first.", maxLists))
	}
	return nil
}

func (s *Service) changeList(w http.ResponseWriter, r *http.Request, p access.Person) error {
	t, l, err := s.readList(w, r, p)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoList
	}
	l.ID = id
	err = pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
		was, err := ownList(r.Context(), tx, t, id, p)
		if err != nil {
			return err
		}
		if was.Shared != l.Shared {
			if err := room(r.Context(), tx, t, l, p); err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(), "UPDATE saved_lists SET user_id = $2::text::uuid, name = $3, query = $4, columns = $5 WHERE id = $1::uuid", id, l.owner(p), l.Name, l.Query, l.Columns)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, l)
	return nil
}

func (s *Service) deleteList(w http.ResponseWriter, r *http.Request, p access.Person) error {
	_, t, err := s.table(r)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoList
	}
	err = pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
		if _, err := ownList(r.Context(), tx, t, id, p); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), "DELETE FROM saved_lists WHERE id = $1::uuid", id)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ownList finds a list that the person may change, and keeps others from
// changing it. Someone else's list doesn't exist for them.
func ownList(ctx context.Context, tx pgx.Tx, t *tables.Table, id string, p access.Person) (savedList, error) {
	l := savedList{ID: id}
	err := tx.QueryRow(ctx, `SELECT name, user_id IS NULL FROM saved_lists
		WHERE id = $1::uuid AND table_id = $2 AND (user_id IS NULL OR user_id = $3::uuid) FOR UPDATE`, id, t.ID, p.ID).Scan(&l.Name, &l.Shared)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, errNoList
	}
	if err == nil && l.Shared && !p.Administrator {
		return l, httpapi.Fail(http.StatusForbidden, "Only administrators can change lists for everyone.")
	}
	return l, err
}
