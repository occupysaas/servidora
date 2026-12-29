package tables

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// maxPage is the most tables in one answer.
const maxPage = 100

// Routes adds the operations to manage tables. Only administrators may use them.
func (s *Service) Routes(mux *http.ServeMux, a *auth.Service) {
	mux.HandleFunc("GET "+auth.Path+"/tables", a.RequireAdministrator(s.list))
	mux.HandleFunc("POST "+auth.Path+"/tables", a.RequireAdministrator(s.create))
	mux.HandleFunc("GET "+auth.Path+"/tables/{table}", a.RequireAdministrator(s.get))
	mux.HandleFunc("PATCH "+auth.Path+"/tables/{table}", a.RequireAdministrator(s.changeTable))
	mux.HandleFunc("PUT "+auth.Path+"/tables/{table}/form", a.RequireAdministrator(s.setForm))
	mux.HandleFunc("GET "+auth.Path+"/tables/{table}/rules", a.RequireAdministrator(s.rules))
	mux.HandleFunc("PUT "+auth.Path+"/tables/{table}/rules", a.RequireAdministrator(s.setRules))
	mux.HandleFunc("GET "+auth.Path+"/tables/{table}/save-rules", a.RequireAdministrator(s.saveRules))
	mux.HandleFunc("PUT "+auth.Path+"/tables/{table}/save-rules", a.RequireAdministrator(s.setSaveRules))
	mux.HandleFunc("GET "+auth.Path+"/tables/{table}/assignment-rules", a.RequireAdministrator(s.assignmentRules))
	mux.HandleFunc("PUT "+auth.Path+"/tables/{table}/assignment-rules", a.RequireAdministrator(s.setAssignmentRules))
	mux.HandleFunc("POST "+auth.Path+"/tables/{table}/fields", a.RequireAdministrator(s.addField))
	mux.HandleFunc("PATCH "+auth.Path+"/tables/{table}/fields/{field}", a.RequireAdministrator(s.changeField))
}

type summary struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Extends string `json:"extends,omitempty"`
	Hidden  bool   `json:"hidden,omitempty"`
	Fields  int    `json:"fields"`
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	q := r.URL.Query()
	offset, limit := 0, maxPage
	wrong := map[string]string{}
	for _, p := range []struct {
		name  string
		to    *int
		least int
		most  int
	}{{"offset", &offset, 0, 1 << 30}, {"limit", &limit, 1, maxPage}} {
		if !q.Has(p.name) {
			continue
		}
		n, err := strconv.Atoi(q.Get(p.name))
		if err != nil || n < p.least || n > p.most {
			wrong[p.name] = "Enter a whole number from " + strconv.Itoa(p.least) + " to " + strconv.Itoa(p.most) + "."
			continue
		}
		*p.to = n
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	c, err := s.Load(r.Context())
	if err != nil {
		return err
	}
	search := strings.ToLower(strings.TrimSpace(q.Get("search")))
	family := q.Get("extends")
	found := []summary{}
	total := 0
	for _, t := range c.Tables {
		if family != "" && !slices.ContainsFunc(t.Chain(), func(above *Table) bool { return above.Name == family }) {
			continue
		}
		if !strings.Contains(t.Name, search) && !strings.Contains(strings.ToLower(t.Label), search) {
			continue
		}
		if total >= offset && len(found) < limit {
			found = append(found, summary{t.Name, t.Label, t.Extends, t.Hidden, len(t.Fields)})
		}
		total++
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"tables": found, "total": total})
	return nil
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	c, err := s.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return errNoTable
	}
	httpapi.JSON(w, http.StatusOK, t)
	return nil
}

func (s *Service) create(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[Table](w, r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusCreated)(s.Create(r.Context(), u.Email, in))
}

func (s *Service) changeTable(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[TableChange](w, r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK)(s.ChangeTable(r.Context(), u.Email, r.PathValue("table"), in))
}

func (s *Service) setForm(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[Form](w, r)
	if err != nil {
		return err
	}
	if in.Sections == nil {
		return httpapi.Invalid(map[string]string{"sections": "Send all sections of the form, or an empty list."})
	}
	return answer(w, http.StatusOK)(s.SetForm(r.Context(), u.Email, r.PathValue("table"), in))
}

func (s *Service) addField(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[Field](w, r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusCreated)(s.AddField(r.Context(), u.Email, r.PathValue("table"), in))
}

func (s *Service) changeField(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[FieldChange](w, r)
	if err != nil {
		return err
	}
	return answer(w, http.StatusOK)(s.ChangeField(r.Context(), u.Email, r.PathValue("table"), r.PathValue("field"), in))
}

type ruleList struct {
	Rules []Rule `json:"rules"`
}

type newRules struct {
	ruleList
	// Was are the rules that someone saw before they changed them.
	Was *[]Rule `json:"was"`
}

func sendRules(w http.ResponseWriter, t *Table) {
	list := ruleList{t.Rules}
	if list.Rules == nil {
		list.Rules = []Rule{}
	}
	httpapi.JSON(w, http.StatusOK, list)
}

func (s *Service) rules(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	c, err := s.Load(r.Context())
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return errNoTable
	}
	sendRules(w, t)
	return nil
}

func (s *Service) setRules(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[newRules](w, r)
	if err != nil {
		return err
	}
	if in.Rules == nil {
		return httpapi.Invalid(map[string]string{"rules": "Send all rules of the table, or an empty list."})
	}
	t, err := s.SetRules(r.Context(), u.Email, r.PathValue("table"), in.Rules, in.Was)
	if err != nil {
		return err
	}
	sendRules(w, t)
	return nil
}

// answer sends the table as it is after a change.
func answer(w http.ResponseWriter, status int) func(*Table, error) error {
	return func(t *Table, err error) error {
		if err != nil {
			return err
		}
		httpapi.JSON(w, status, t)
		return nil
	}
}
