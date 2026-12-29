package approvals

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	page      = 60 // approvals in one answer
	maxReason = 1000
)

// Routes adds the operations. Those for a link work without signing in.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/approvals", s.person(s.list))
	mux.HandleFunc("GET "+auth.Path+"/approvals/{id}", s.person(s.get))
	mux.HandleFunc("POST "+auth.Path+"/approvals/{id}", s.person(s.answer))
	mux.HandleFunc("POST "+auth.Path+"/approval-link", httpapi.Handle(s.look))
	mux.HandleFunc("POST "+auth.Path+"/approval-link/answer", httpapi.Handle(s.answerLink))
	mux.HandleFunc("GET "+auth.Path+"/absence", s.Auth.RequireSession(s.absence))
	mux.HandleFunc("PUT "+auth.Path+"/absence", s.Auth.RequireSession(s.setAbsence))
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

// Fact is something about a task that helps to answer, such as an answer to a question.
type Fact struct {
	Label string      `json:"label"`
	Type  tables.Type `json:"type"`
	Value string      `json:"value"`
	Shown string      `json:"shown,omitempty"`
}

// Subject is what an approval is about.
type Subject struct {
	Number       string `json:"number"`
	Name         string `json:"name"`
	OpenedBy     string `json:"openedBy"`
	RequestedFor string `json:"requestedFor"`
	Facts        []Fact `json:"facts"`
}

type line struct {
	ID       string    `json:"id"`
	Number   string    `json:"number"`
	Name     string    `json:"name"`
	OpenedBy string    `json:"openedBy"`
	Approver string    `json:"approver"`
	State    string    `json:"state"`
	AskedAt  time.Time `json:"askedAt"`
}

const lineColumns = `replace(a.id::text, '-', ''), coalesce(t.number, ''), coalesce(t.short_description, ''), coalesce(o.name, ''), coalesce(v.name, ''), coalesce(a.state, ''), a.created_at`

const listFrom = ` FROM records.sysapproval_approver a JOIN records.task t ON t.id = a.sysapproval JOIN users v ON v.id = a.approver LEFT JOIN users o ON o.id = t.opened_by
		WHERE a.round IS NOT NULL AND (a.state = 'requested') = $2
		AND a.approver = ANY(ARRAY(SELECT $1::uuid UNION SELECT u.id FROM users u JOIN users d ON ` + away + ` WHERE d.id = $1::uuid))`

// WaitingCount returns how many pending approvals the person can answer now,
// including those delegated to them as an active deputy.
func (s *Service) WaitingCount(ctx context.Context, userID string) (int, error) {
	var total int
	err := s.Tables.DB.QueryRow(ctx, "SELECT count(*)"+listFrom, userID, true).Scan(&total)
	return total, err
}

func (s *Service) list(w http.ResponseWriter, r *http.Request, p access.Person) error {
	q := r.URL.Query()
	offset, err := strconv.Atoi("0" + q.Get("offset"))
	if err != nil || offset > 1<<30 {
		return httpapi.Invalid(map[string]string{"offset": "Enter a whole number, 0 or more."})
	}
	open := q.Get("answered") != "true"
	var total int
	if err := s.Tables.DB.QueryRow(r.Context(), "SELECT count(*)"+listFrom, p.ID, open).Scan(&total); err != nil {
		return err
	}
	rows, err := s.Tables.DB.Query(r.Context(), "SELECT "+lineColumns+listFrom+" ORDER BY a.id DESC LIMIT $3 OFFSET $4", p.ID, open, page, offset)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	if found == nil {
		found = []line{}
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"approvals": found, "total": total})
	return nil
}

type view struct {
	line
	Subject   Subject `json:"subject"`
	Reason    string  `json:"reason"`
	DecidedBy string  `json:"decidedBy"`
	// CanAnswer says whether the person may answer now.
	CanAnswer bool `json:"canAnswer"`
}

func (s *Service) view(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person) (view, error) {
	var v view
	if !validID.MatchString(id) {
		return v, errNoApproval
	}
	see, answer, err := may(ctx, tx, id, p)
	if err != nil {
		return v, err
	}
	var task, round string
	if see {
		err = tx.QueryRow(ctx, "SELECT "+lineColumns+`, coalesce(a.comments, ''), coalesce(d.name, ''), replace(t.id::text, '-', ''), coalesce(a.round::text, '')
			FROM records.sysapproval_approver a JOIN records.task t ON t.id = a.sysapproval LEFT JOIN users v ON v.id = a.approver LEFT JOIN users o ON o.id = t.opened_by LEFT JOIN users d ON d.id = a.decided_by
			WHERE a.id = $1::uuid`, id).
			Scan(&v.ID, &v.Number, &v.Name, &v.OpenedBy, &v.Approver, &v.State, &v.AskedAt, &v.Reason, &v.DecidedBy, &task, &round)
	}
	if !see || errors.Is(err, pgx.ErrNoRows) {
		return v, errNoApproval
	} else if err != nil {
		return v, err
	}
	v.CanAnswer = answer && v.State == Requested
	v.Subject, err = s.Describe(ctx, tx, c, task, round)
	return v, err
}

func (s *Service) get(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var v view
	err = pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) (err error) {
		v, err = s.view(r.Context(), tx, c, r.PathValue("id"), p)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, v)
	return nil
}

type reply struct {
	Approve *bool  `json:"approve"`
	Reason  string `json:"reason"`
}

func (a *reply) check() error {
	a.Reason = strings.TrimSpace(a.Reason)
	switch {
	case a.Approve == nil:
		return httpapi.Invalid(map[string]string{"approve": "Send true or false."})
	case !*a.Approve && a.Reason == "":
		return httpapi.Invalid(map[string]string{"reason": "Say why you refuse."})
	case utf8.RuneCountInString(a.Reason) > maxReason:
		return httpapi.Invalid(map[string]string{"reason": "Enter at most 1000 characters."})
	}
	return nil
}

func (s *Service) save(ctx context.Context, id string, a reply, byEmail bool, p access.Person, first func(pgx.Tx) error) error {
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	return records.Writing(ctx, s.Tables.DB, func(tx pgx.Tx) error {
		if first != nil {
			if err := first(tx); err != nil {
				return err
			}
		}
		return s.decide(ctx, tx, c, id, *a.Approve, a.Reason, byEmail, p)
	})
}

func (s *Service) answer(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[reply](w, r)
	if err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		return errNoApproval
	}
	if err := s.save(r.Context(), id, in, false, p, nil); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

var errLink = httpapi.Fail(http.StatusGone, "This link has ended or was used already. Sign in to see your approvals.")

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newToken() string { return rand.Text() + rand.Text() }

// linked finds the approval of a link and whose link it is.
func (s *Service) linked(ctx context.Context, token string) (string, access.Person, error) {
	var id string
	var u auth.User
	err := s.Tables.DB.QueryRow(ctx, `SELECT replace(l.approval_id::text, '-', ''), replace(u.id::text, '-', ''), u.email, u.name
		FROM approval_links l JOIN users u ON u.id = l.user_id AND u.active WHERE l.token_hash = $1 AND l.expires_at > now()`, hash(token)).Scan(&id, &u.ID, &u.Email, &u.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", access.Person{}, errLink
	} else if err != nil {
		return "", access.Person{}, err
	}
	// Not as an administrator: a link is only for this approval.
	return id, access.Person{User: u}, nil
}

// look shows what a link is about. It changes nothing, because programs that
// check emails open links too.
func (s *Service) look(w http.ResponseWriter, r *http.Request) error {
	in, err := httpapi.Read[struct {
		Token string `json:"token"`
	}](w, r)
	if err != nil {
		return err
	}
	id, p, err := s.linked(r.Context(), in.Token)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var v view
	err = pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) (err error) {
		v, err = s.view(r.Context(), tx, c, id, p)
		return err
	})
	if errors.Is(err, errNoApproval) {
		return errLink // a deputy whose time is over
	} else if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, v)
	return nil
}

func (s *Service) answerLink(w http.ResponseWriter, r *http.Request) error {
	in, err := httpapi.Read[struct {
		Token string `json:"token"`
		reply
	}](w, r)
	if err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	id, p, err := s.linked(r.Context(), in.Token)
	if err != nil {
		return err
	}
	err = s.save(r.Context(), id, in.reply, true, p, func(tx pgx.Tx) error {
		if err := lockTask(r.Context(), tx, id); err != nil {
			return err
		}
		// Of two answers at once, only one finds it.
		tag, err := tx.Exec(r.Context(), "DELETE FROM approval_links WHERE token_hash = $1 AND expires_at > now()", hash(in.Token))
		if err == nil && tag.RowsAffected() == 0 {
			return errLink
		}
		return err
	})
	if errors.Is(err, errNoApproval) {
		return errLink
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type absence struct {
	Deputy     string  `json:"deputy"`
	DeputyName string  `json:"deputyName"`
	Until      *string `json:"until"` // the last day, such as 2026-12-31
}

func (s *Service) absence(w http.ResponseWriter, r *http.Request, u auth.User) error {
	var a absence
	if err := s.Tables.DB.QueryRow(r.Context(), `SELECT coalesce(replace(d.id::text, '-', ''), ''), coalesce(d.name, ''), u.away_until::text
		FROM users u LEFT JOIN users d ON d.id = u.deputy WHERE u.id = $1::uuid`, u.ID).Scan(&a.Deputy, &a.DeputyName, &a.Until); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, a)
	return nil
}

func (s *Service) setAbsence(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[absence](w, r)
	if err != nil {
		return err
	}
	if in.Deputy == "" {
		in.Until = nil
	} else {
		wrong := map[string]string{}
		if in.Until == nil {
			wrong["until"] = "Enter a date such as 2026-12-31."
		} else if _, err := time.Parse(time.DateOnly, *in.Until); err != nil {
			wrong["until"] = "Enter a date such as 2026-12-31."
		}
		active := false
		if validID.MatchString(in.Deputy) && in.Deputy != u.ID {
			if err := s.Tables.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT FROM users WHERE id = $1::uuid AND active)", in.Deputy).Scan(&active); err != nil {
				return err
			}
		}
		if !active {
			wrong["deputy"] = "Choose someone else who is active."
		}
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
	}
	if _, err := s.Tables.DB.Exec(r.Context(), "UPDATE users SET deputy = nullif($2, '')::uuid, away_until = $3::text::date WHERE id = $1::uuid", u.ID, in.Deputy, in.Until); err != nil {
		return err
	}
	return s.absence(w, r, u)
}
