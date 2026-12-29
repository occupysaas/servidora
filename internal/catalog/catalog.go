// Package catalog shows people what they can ask for: items in categories, each
// with its own questions. Items and categories are records.
package catalog

import (
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	page          = 60 // items in one answer
	maxCategories = 200
	maxSearch     = 200
	itemTable     = "sc_cat_item"
)

var (
	errNoItem = httpapi.Fail(http.StatusNotFound, "This item doesn't exist, or you can't see it.")
	validID   = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Service answers requests about the catalog.
type Service struct {
	Tables *tables.Service
	Auth   *auth.Service
}

// Routes adds the catalog's operations.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/catalog", s.person(s.list))
	mux.HandleFunc("GET "+auth.Path+"/catalog/{id}", s.person(s.get))
	mux.HandleFunc("PUT "+auth.Path+"/catalog/{id}/questions", s.person(s.setQuestions))
	mux.HandleFunc("PUT "+auth.Path+"/catalog/{id}/steps", s.person(s.setSteps))
	mux.HandleFunc("PUT "+auth.Path+"/catalog/{id}/approval", s.person(s.setApproval))
}

func (s *Service) person(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.Tables.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

// forThem is the condition for items i without a role or with one that someone
// has. $1 are their roles, and $2 says whether no rule limits them.
const forThem = `($2 OR i.role IS NULL OR i.role = ANY($1::text[]::uuid[]))`

// visible are the items that someone may ask for. One of an inactive category
// is hidden.
const visible = ` FROM records.sc_cat_item i LEFT JOIN records.sc_category c ON c.id = i.category
	WHERE i.active AND coalesce(c.active, true) AND ` + forThem

type category struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Items       int    `json:"items"`
}

type summary struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	ShortDescription string `json:"shortDescription"`
	Category         string `json:"category"`
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, p access.Person) error {
	q := r.URL.Query()
	text, in, offset := strings.TrimSpace(q.Get("text")), q.Get("category"), 0
	wrong := map[string]string{}
	if utf8.RuneCountInString(text) > maxSearch {
		wrong["text"] = "Enter at most 200 characters."
	}
	if in != "" && !validID.MatchString(in) {
		wrong["category"] = "Enter the ID of a category."
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1<<30 {
			wrong["offset"] = "Enter a whole number, 0 or more."
		}
		offset = n
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	roles, all := p.Roles(), p.Everything()
	rows, err := s.Tables.DB.Query(r.Context(), `SELECT replace(c.id::text, '-', ''), coalesce(c.name, ''), coalesce(c.description, ''), count(*)`+visible+
		` AND c.id IS NOT NULL GROUP BY c.id ORDER BY lower(c.name), c.id LIMIT $3`, roles, all, maxCategories)
	if err != nil {
		return err
	}
	categories, err := pgx.CollectRows(rows, pgx.RowToStructByPos[category])
	if err != nil {
		return err
	}
	const where = visible + ` AND ($3::text = '' OR i.category = nullif($3, '')::uuid)
		AND (strpos(lower(i.name), lower($4)) > 0 OR strpos(lower(coalesce(i.short_description, '')), lower($4)) > 0)`
	var total int
	if err := s.Tables.DB.QueryRow(r.Context(), "SELECT count(*)"+where, roles, all, in, text).Scan(&total); err != nil {
		return err
	}
	rows, err = s.Tables.DB.Query(r.Context(), `SELECT replace(i.id::text, '-', ''), coalesce(i.name, ''), coalesce(i.short_description, ''), coalesce(c.name, '')`+where+
		" ORDER BY lower(i.name), i.id LIMIT $5 OFFSET $6", roles, all, in, text, page, offset)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[summary])
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"categories": some(categories), "items": some(items), "total": total, "manage": manages(c, p)})
	return nil
}

func some[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// manages says whether the person may change every item, and so its questions.
func manages(c *tables.Catalog, p access.Person) bool {
	all, _, _ := p.Records(c.Table(itemTable), tables.Write)
	return all
}

// Item is what someone sees before they ask for it.
type Item struct {
	summary
	Description string     `json:"description"`
	Questions   []Question `json:"questions"`
	Revision    int        `json:"revision"` // of the questions
	Manage      bool       `json:"manage"`
	// Steps are only for whoever manages the catalog.
	Steps         []Step `json:"steps,omitempty"`
	StepsRevision int    `json:"stepsRevision,omitempty"`
	// Approval is who has to approve, only for the same people.
	Approval *approvals.Rule `json:"approval,omitempty"`
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	id, manage := r.PathValue("id"), manages(c, p)
	if !validID.MatchString(id) {
		return errNoItem
	}
	// Whoever manages the catalog also prepares items that nobody sees yet.
	item := Item{Manage: manage}
	err = s.Tables.DB.QueryRow(r.Context(), `SELECT replace(i.id::text, '-', ''), coalesce(i.name, ''), coalesce(i.short_description, ''), coalesce(c.name, ''), coalesce(i.description, ''),
		coalesce((SELECT questions FROM catalog_questions WHERE item_id = i.id), '[]'), coalesce((SELECT revision FROM catalog_questions WHERE item_id = i.id), 0)
		FROM records.sc_cat_item i LEFT JOIN records.sc_category c ON c.id = i.category
		WHERE i.id = $3::uuid AND ($4 OR i.active AND coalesce(c.active, true) AND `+forThem+")", p.Roles(), p.Everything(), id, manage).
		Scan(&item.ID, &item.Name, &item.ShortDescription, &item.Category, &item.Description, &item.Questions, &item.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoItem
	} else if err != nil {
		return err
	}
	if manage {
		if err := pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
			item.Steps, item.StepsRevision, err = readSteps(r.Context(), tx, id)
			if err == nil {
				item.Approval, err = readApproval(r.Context(), tx, id)
			}
			return err
		}); err != nil {
			return err
		}
	}
	httpapi.JSON(w, http.StatusOK, item)
	return nil
}

func (s *Service) setQuestions(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[struct {
		Questions []Question `json:"questions"`
		// Revision is that of the questions that someone saw before they changed them.
		Revision *int `json:"revision"`
	}](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	if !manages(c, p) {
		return httpapi.Fail(http.StatusForbidden, "You can't change this item.")
	}
	if in.Questions == nil {
		return httpapi.Invalid(map[string]string{"questions": "Send all questions of the item, or an empty list."})
	}
	if err := check(c, in.Questions); err != nil {
		return err
	}
	revision := 0
	err = s.changeItem(r, func(tx pgx.Tx, id, name string) error {
		old := []Question{}
		revision = 0
		err := tx.QueryRow(r.Context(), "SELECT questions, revision FROM catalog_questions WHERE item_id = $1::uuid", id).Scan(&old, &revision)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if in.Revision != nil && *in.Revision != revision {
			return httpapi.Fail(http.StatusConflict, "Someone else has changed the questions meanwhile. Open them again to see theirs.")
		}
		if reflect.DeepEqual(old, in.Questions) {
			return nil
		}
		revision++
		if _, err := tx.Exec(r.Context(), "INSERT INTO catalog_questions (item_id, questions, revision) VALUES ($1::uuid, $2, $3) ON CONFLICT (item_id) DO UPDATE SET questions = excluded.questions, revision = excluded.revision", id, in.Questions, revision); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, p.Email, history.QuestionsChanged, itemTable, id, map[string]any{"name": name, "old": old, "new": in.Questions, "revision": revision})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"questions": in.Questions, "revision": revision})
	return nil
}
