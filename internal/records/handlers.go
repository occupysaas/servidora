package records

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	// apiPath is where programs written for ServiceNow look.
	apiPath   = "/api/now"
	tablePath = apiPath + "/table/"
	// TablePath is the prefix for Table API record links.
	TablePath = tablePath
)

// Service answers requests for records.
type Service struct {
	Tables *tables.Service
	Auth   *auth.Service
	// Changed goes on after someone changed fields of a record or made a new one,
	// in the same transaction. The key is the topmost table.
	Changed map[string]func(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, fields []string, isNew bool, p access.Person) error
}

// Routes adds the operations. They also work with a version in the path.
// Additional /api/now handlers may be registered via extra so they share the
// same /v1 and /v2 version prefix handling and X-HTTP-Method-Override rules.
func (s *Service) Routes(site *http.ServeMux, extra ...func(*http.ServeMux)) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+tablePath+"{table}", s.handle(s.list))
	mux.HandleFunc("POST "+tablePath+"{table}", s.handle(s.create))
	mux.HandleFunc("GET "+tablePath+"{table}/{id}", s.handle(s.get))
	mux.HandleFunc("PUT "+tablePath+"{table}/{id}", s.handle(s.change))
	mux.HandleFunc("PATCH "+tablePath+"{table}/{id}", s.handle(s.change))
	mux.HandleFunc("DELETE "+tablePath+"{table}/{id}", s.handle(s.delete))
	wrongMethod := s.handle(func(http.ResponseWriter, *http.Request, access.Person) error {
		return httpapi.Fail(http.StatusMethodNotAllowed, "This address doesn't support the method.")
	})
	mux.HandleFunc(tablePath+"{table}", wrongMethod)
	mux.HandleFunc(tablePath+"{table}/{id}", wrongMethod)
	for _, register := range extra {
		if register != nil {
			register(mux)
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		refuse(w, r, httpapi.Fail(http.StatusNotFound, "There is nothing at this address."))
	})
	site.HandleFunc(apiPath+"/", func(w http.ResponseWriter, r *http.Request) {
		sent := asked{path: r.URL.Path}
		u := *r.URL
		for _, version := range []string{"/v1/", "/v2/"} {
			if rest, ok := strings.CutPrefix(u.Path, apiPath+version); ok {
				u.Path, u.RawPath = apiPath+"/"+rest, ""
				sent.first = version == "/v1/"
				break
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), askedKey{}, sent))
		r.URL = &u
		// Only for POST: the check for requests from other sites lets GET through.
		if method := strings.ToUpper(r.Header.Get("X-HTTP-Method-Override")); r.Method == http.MethodPost &&
			slices.Contains([]string{"GET", "PUT", "PATCH", "DELETE"}, method) {
			r.Method = method
		}
		mux.ServeHTTP(w, r)
	})
}

type askedKey struct{}

// asked is what the program asked for before Routes made it uniform.
type asked struct {
	path  string
	first bool // version 1, which answers 404 if a list is empty
}

// handle checks who asks, and answers with errors in the documented form. What
// the person may do depends on the records, so h has to ask for that.
func (s *Service) handle(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := func() error {
			user, err := s.Auth.Identify(w, r)
			if err != nil {
				return err
			}
			person, err := access.Load(r.Context(), s.Tables.DB, user)
			if err != nil {
				return err
			}
			if a := r.Header.Get("Accept"); a != "" && !strings.Contains(a, "application/json") && !strings.Contains(a, "*/*") && !strings.Contains(a, "application/*") {
				return httpapi.Fail(http.StatusNotAcceptable, "Servidora answers with application/json only.")
			}
			if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
				// Go would leave out the wrong part, and maybe a condition with it.
				return httpapi.Fail(http.StatusBadRequest, "The parameters in the address are not valid.")
			}
			return h(w, r, person)
		}()
		if err != nil {
			refuse(w, r, err)
		}
	}
}

// RequestedPath returns the original URL path before /v1 or /v2 normalization.
func RequestedPath(r *http.Request) string {
	if a, ok := r.Context().Value(askedKey{}).(asked); ok && a.path != "" {
		return a.path
	}
	return r.URL.Path
}

// Refuse answers with an error in the form that ServiceNow-compatible programs expect.
func Refuse(w http.ResponseWriter, r *http.Request, err error) {
	refuse(w, r, err)
}

// refuse answers with an error in the form that programs expect.
func refuse(w http.ResponseWriter, r *http.Request, err error) {
	known := httpapi.Known(r, err)
	if known.Status == http.StatusUnauthorized && r.Header.Get("Sec-Fetch-Site") == "" {
		// Some programs send the password only when asked. A browser would
		// show its own window, so it isn't asked.
		w.Header().Set("WWW-Authenticate", `Basic realm="Servidora", charset="UTF-8"`)
	}
	detail := []string{}
	for _, name := range slices.Sorted(maps.Keys(known.Fields)) {
		detail = append(detail, name+": "+known.Fields[name])
	}
	about := map[string]any{"message": known.Message, "detail": strings.Join(detail, " ")}
	if len(known.Fields) > 0 {
		about["fields"] = known.Fields // our own addition, for forms
	}
	httpapi.JSON(w, known.Status, map[string]any{"error": about, "status": "failure"})
}

func (s *Service) table(r *http.Request) (*tables.Catalog, *tables.Table, error) {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return nil, nil, err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return nil, nil, errNoTable
	}
	return c, t, nil
}

func (s *Service) view(r *http.Request) (view, error) {
	q := r.URL.Query()
	v := view{stored: true}
	switch strings.ToLower(q.Get("sysparm_display_value")) {
	case "", "false":
	case "true":
		v.display, v.stored = true, false
	case "all":
		v.display = true
	default:
		return v, httpapi.Fail(http.StatusBadRequest, "sysparm_display_value must be true, false or all.")
	}
	if !strings.EqualFold(q.Get("sysparm_exclude_reference_link"), "true") {
		v.links = s.Auth.Origin(r) + tablePath
	}
	if f := q.Get("sysparm_fields"); f != "" {
		v.fields = strings.Split(f, ",")
	}
	return v, nil
}

func number(q url.Values, name string, otherwise, most int) (int, error) {
	if q.Get(name) == "" {
		return otherwise, nil
	}
	n, err := strconv.Atoi(q.Get(name))
	if err != nil || n < 0 || n > most {
		return 0, httpapi.Fail(http.StatusBadRequest, name+" must be a whole number from 0 to "+strconv.Itoa(most)+".")
	}
	return n, nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	v, err := s.view(r)
	if err != nil {
		return err
	}
	params := r.URL.Query()
	limit, err := number(params, "sysparm_limit", maxPage, maxPage)
	if err != nil {
		return err
	}
	offset, err := number(params, "sysparm_offset", 0, 1<<40)
	if err != nil {
		return err
	}
	q, err := parse(params.Get("sysparm_query"))
	if err != nil {
		return err
	}
	if !params.Has("sysparm_query") {
		// Conditions can also be parameters of their own.
		for _, name := range slices.Sorted(maps.Keys(params)) {
			if strings.HasPrefix(name, "sysparm_") {
				continue
			}
			if len(q.groups[0]) >= maxConditions {
				return httpapi.Fail(http.StatusBadRequest, "The query has too many conditions.")
			}
			for _, value := range params[name] {
				q.groups[0] = append(q.groups[0], []condition{{field: name, operator: "=", value: value, loose: true}})
			}
		}
	}

	b := newBuilder(c, t, p)
	permit := b.permit(t, "a", tables.Read)
	if permit == "FALSE" {
		return httpapi.Fail(http.StatusForbidden, "You can't read this table.")
	}
	where, err := b.where(q)
	if err != nil {
		return err
	}
	if where == "" {
		where = "TRUE"
	}
	where = " WHERE " + permit + " AND (" + where + ")"
	filtered, filterArgs := b.from()+where, slices.Clone(b.args)
	order, err := b.order(q)
	if err != nil {
		return err
	}
	// First only the IDs. Otherwise the database would work out the fields of all
	// records that it skips.
	page := "WITH page AS MATERIALIZED (SELECT a.id" + b.from() + where + order + " LIMIT " + strconv.Itoa(limit) + " OFFSET " + strconv.Itoa(offset) + ") "
	all, err := b.outputs(v)
	if err != nil {
		return err
	}
	sql := page + b.selecting(all, v) + b.from() + " WHERE a.id IN (SELECT id FROM page)" + order
	if b.err != nil {
		return b.err
	}

	started := false
	err = pgx.BeginTxFunc(ctx, s.Tables.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
			return err
		}
		total, more := -1, false
		if params.Get("sysparm_no_count") != "true" {
			if err := tx.QueryRow(ctx, "SELECT count(*)"+filtered, filterArgs...).Scan(&total); err != nil {
				return err
			}
			more = offset+limit < total
		} else if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT"+filtered+" OFFSET "+strconv.Itoa(offset+limit)+")", filterArgs...).Scan(&more); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sql, b.args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		found := rows.Next()
		if err := rows.Err(); err != nil {
			return err
		}
		if !found && r.Context().Value(askedKey{}).(asked).first {
			return errNoRecord
		}
		if total >= 0 {
			w.Header().Set("X-Total-Count", strconv.Itoa(total))
		}
		if links := s.links(r, params, offset, limit, total, more); links != "" && !strings.EqualFold(params.Get("sysparm_suppress_pagination_header"), "true") {
			w.Header().Set("Link", links)
		}
		// Records go out as they come in, because a page of them can be large.
		headers(w)
		w.WriteHeader(http.StatusOK)
		started = true
		out := bufio.NewWriterSize(w, 64<<10)
		_, _ = out.WriteString(`{"result":[`)
		for n := 0; found; n++ {
			if n > 0 {
				_ = out.WriteByte(',')
			}
			if err := writeRecord(out, rows, all, v); err != nil {
				return err
			}
			found = rows.Next()
		}
		if err := rows.Err(); err != nil {
			return err
		}
		_, _ = out.WriteString("]}\n")
		return out.Flush()
	})
	var pg *pgconn.PgError
	switch {
	case err != nil && started:
		// The status is already sent. Only a broken connection can still tell
		// the program that records are missing.
		if ctx.Err() == nil {
			slog.Error("a list of records ended early", "table", t.Name, "error", err)
		}
		panic(http.ErrAbortHandler)
	case errors.As(err, &pg) && pg.Code == "57014" && ctx.Err() == nil:
		return httpapi.Fail(http.StatusServiceUnavailable, "The query took too long. Ask for fewer records.")
	}
	return err
}

func headers(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
}

// links are the addresses of other pages. Without a count, the last is unknown.
func (s *Service) links(r *http.Request, params url.Values, offset, limit, total int, more bool) string {
	if limit == 0 {
		return ""
	}
	base := s.Auth.Origin(r) + r.Context().Value(askedKey{}).(asked).path + "?"
	var all []string
	add := func(rel string, to int) {
		q := maps.Clone(params)
		q.Set("sysparm_offset", strconv.Itoa(to))
		q.Set("sysparm_limit", strconv.Itoa(limit))
		all = append(all, "<"+base+q.Encode()+`>;rel="`+rel+`"`)
	}
	add("first", 0)
	if offset > 0 {
		add("prev", max(offset-limit, 0))
	}
	if more {
		add("next", offset+limit)
	}
	if total >= 0 {
		add("last", max(total-1, 0)/limit*limit)
	}
	return strings.Join(all, ",")
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	v, err := s.view(r)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoRecord
	}
	var body bytes.Buffer
	err = pgx.BeginTxFunc(r.Context(), s.Tables.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return into(&body, func(out *bufio.Writer) error { return one(r.Context(), tx, c, t, id, p, v, out) })
	})
	if err != nil {
		return err
	}
	send(w, http.StatusOK, &body)
	return nil
}

func into(body *bytes.Buffer, do func(*bufio.Writer) error) error {
	out := bufio.NewWriter(body)
	if err := do(out); err != nil {
		return err
	}
	return out.Flush()
}

func send(w http.ResponseWriter, status int, body *bytes.Buffer) {
	headers(w)
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// fields reads the request body: an object, or a list of which only the first
// one counts, as documented.
func fields(w http.ResponseWriter, r *http.Request) (map[string]any, error) {
	if kind, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); kind != "" && !strings.EqualFold(strings.TrimSpace(kind), "application/json") {
		return nil, httpapi.Fail(http.StatusUnsupportedMediaType, "Send the record as application/json.")
	}
	raw, err := httpapi.Read[json.RawMessage](w, r)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber() // keeps every digit
	var body any
	if err := decoder.Decode(&body); err != nil {
		return nil, err
	}
	if list, ok := body.([]any); ok && len(list) > 0 {
		body = list[0]
	}
	object, ok := body.(map[string]any)
	if !ok {
		return nil, httpapi.Fail(http.StatusBadRequest, "The request body must be a JSON object with the fields of the record.")
	}
	return object, nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, p access.Person) error {
	return s.save(w, r, p, "")
}

func (s *Service) change(w http.ResponseWriter, r *http.Request, p access.Person) error {
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoRecord
	}
	return s.save(w, r, p, id)
}

// save adds a record if id is empty, and changes that one otherwise.
func (s *Service) save(w http.ResponseWriter, r *http.Request, p access.Person, id string) error {
	ctx := r.Context()
	v, err := s.view(r)
	if err != nil {
		return err
	}
	sent, err := fields(w, r)
	if err != nil {
		return err
	}
	// After the body, which can take a while to arrive: the fields may change.
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	isNew := id == ""
	if all, some, _ := p.Records(t, tables.Create); isNew && !all && len(some) == 0 {
		return httpapi.Fail(http.StatusForbidden, "You can't create records in this table.")
	}
	quiet := r.Header.Get("X-No-Response-Body") == "true"
	var body bytes.Buffer
	made := id // a new one for each try
	err = writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		body.Reset()
		saved, err := s.Save(ctx, tx, c, t, id, sent, r.URL.Query().Get("sysparm_input_display_value") == "true", p)
		made = saved
		if err != nil || quiet {
			return err
		}
		err = into(&body, func(out *bufio.Writer) error { return one(ctx, tx, c, t, made, p, v, out) })
		if errors.Is(err, errNoRecord) {
			// The person may write the record but not read it, or not any more.
			body.Reset()
			body.WriteString(`{"result":{"sys_id":"` + made + "\"}}\n")
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	status := http.StatusOK
	if isNew {
		status = http.StatusCreated
		w.Header().Set("Location", s.Auth.Origin(r)+tablePath+t.Name+"/"+made)
	} else if quiet {
		status = http.StatusNoContent
	}
	if quiet {
		w.WriteHeader(status)
		return nil
	}
	send(w, status, &body)
	return nil
}

func (s *Service) delete(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, t, err := s.table(r)
	if err != nil {
		return err
	}
	id, ok := recordID(r.PathValue("id"))
	if !ok {
		return errNoRecord
	}
	if t.Chain()[0].Name == "sysapproval_approver" {
		return httpapi.Fail(http.StatusConflict, "Approvals can't be deleted. They go with what they are for.")
	}
	if t.Chain()[0].Name == "task_sla" {
		return httpapi.Fail(http.StatusConflict, "Service level targets can't be deleted. They go with their task.")
	}
	if err := writing(r.Context(), s.Tables.DB, func(tx pgx.Tx) error { return remove(r.Context(), tx, c, t, id, p) }); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
