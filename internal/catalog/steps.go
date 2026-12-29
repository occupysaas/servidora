package catalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxSteps       = 50 // of one item
	maxTitle       = 255
	maxDescription = 10_000
)

// Step is a task that opens for everyone who asks for the item, after the one
// before it is closed.
type Step struct {
	ShortDescription string `json:"shortDescription"`
	Description      string `json:"description,omitempty"`
	// Group is the ID of the group that gets the task.
	Group string `json:"group,omitempty"`
	// GroupName is only for reading.
	GroupName string `json:"groupName,omitempty"`
}

func readSteps(ctx context.Context, tx pgx.Tx, id string) ([]Step, error) {
	steps := []Step{}
	err := tx.QueryRow(ctx, "SELECT steps FROM catalog_steps WHERE item_id = $1::uuid", id).Scan(&steps)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return steps, nameGroups(ctx, tx, steps)
}

// nameGroups fills in the names of the groups, and takes out those that are gone.
func nameGroups(ctx context.Context, tx pgx.Tx, steps []Step) error {
	var ids []string
	for _, s := range steps {
		if s.Group != "" {
			ids = append(ids, s.Group)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, "SELECT replace(id::text, '-', ''), coalesce(name, '') FROM records.sys_user_group WHERE id = ANY($1::text[]::uuid[])", ids)
	if err != nil {
		return err
	}
	names := map[string]string{}
	var id, name string
	if _, err := pgx.ForEachRow(rows, []any{&id, &name}, func() error { names[id] = name; return nil }); err != nil {
		return err
	}
	for i := range steps {
		s := &steps[i]
		if _, ok := names[s.Group]; !ok {
			s.Group = ""
		}
		s.GroupName = names[s.Group]
	}
	return nil
}

func (s *Service) setSteps(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[struct {
		Steps []Step `json:"steps"`
		// Was are the steps that someone saw before they changed them.
		Was *[]Step `json:"was"`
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
	wrong := map[string]string{}
	if in.Steps == nil {
		wrong["steps"] = "Send all tasks of the item, or an empty list."
	} else if len(in.Steps) > maxSteps {
		wrong["steps"] = fmt.Sprintf("An item can't have more than %d tasks.", maxSteps)
	}
	for i := range in.Steps {
		step := &in.Steps[i]
		step.ShortDescription, step.Description, step.GroupName = strings.TrimSpace(step.ShortDescription), strings.TrimSpace(step.Description), ""
		if !line(step.ShortDescription, maxTitle) {
			wrong[fmt.Sprintf("steps.%d.shortDescription", i)] = fmt.Sprintf("Enter one line of up to %d characters.", maxTitle)
		}
		if !utf8.ValidString(step.Description) || strings.ContainsRune(step.Description, 0) || utf8.RuneCountInString(step.Description) > maxDescription {
			wrong[fmt.Sprintf("steps.%d.description", i)] = fmt.Sprintf("Enter at most %d characters.", maxDescription)
		}
		if step.Group != "" && !validID.MatchString(step.Group) {
			wrong[fmt.Sprintf("steps.%d.group", i)] = "There is no such group."
		}
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	err = s.changeItem(r, func(tx pgx.Tx, id, name string) error {
		old, err := readSteps(r.Context(), tx, id)
		if err != nil {
			return err
		}
		sent := slices.Clone(in.Steps)
		if err := nameGroups(r.Context(), tx, sent); err != nil {
			return err
		}
		for i := range sent {
			if sent[i].Group != in.Steps[i].Group {
				return httpapi.Invalid(map[string]string{fmt.Sprintf("steps.%d.group", i): "There is no such group."})
			}
		}
		if in.Was != nil && !slices.EqualFunc(old, *in.Was, sameStep) {
			return httpapi.Fail(http.StatusConflict, "Someone else has changed the tasks meanwhile. Open them again to see theirs.")
		}
		in.Steps = sent
		if slices.EqualFunc(old, sent, sameStep) {
			return nil
		}
		if _, err := tx.Exec(r.Context(), "INSERT INTO catalog_steps (item_id, steps) VALUES ($1::uuid, $2) ON CONFLICT (item_id) DO UPDATE SET steps = excluded.steps", id, sent); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, p.Email, history.StepsChanged, itemTable, id, map[string]any{"name": name, "old": old, "new": sent})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"steps": in.Steps})
	return nil
}

// sameStep doesn't look at the name of the group, which can change by itself.
func sameStep(a, b Step) bool {
	a.GroupName, b.GroupName = "", ""
	return a == b
}

// changeItem runs do while nobody else changes the item or what belongs to it.
func (s *Service) changeItem(r *http.Request, do func(tx pgx.Tx, id, name string) error) error {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		return errNoItem
	}
	return pgx.BeginFunc(r.Context(), s.Tables.DB, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(r.Context(), "SELECT coalesce(name, '') FROM records.sc_cat_item WHERE id = $1::uuid FOR UPDATE", id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoItem
		} else if err != nil {
			return err
		}
		return do(tx, id, name)
	})
}

// Offer is an item as someone asks for it.
type Offer struct {
	Name      string
	Questions []Question
	Steps     []Step
}

// Ask returns the item if the person may ask for it now. Nobody deletes it until
// the end of the transaction.
func Ask(ctx context.Context, tx pgx.Tx, p access.Person, id string) (Offer, error) {
	var o Offer
	if !validID.MatchString(id) {
		return o, errNoItem
	}
	err := tx.QueryRow(ctx, "SELECT coalesce(i.name, ''), coalesce((SELECT questions FROM catalog_questions WHERE item_id = i.id), '[]')"+visible+" AND i.id = $3::uuid FOR KEY SHARE OF i",
		p.Roles(), p.Everything(), id).Scan(&o.Name, &o.Questions)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, errNoItem
	} else if err != nil {
		return o, err
	}
	o.Steps, err = readSteps(ctx, tx, id)
	return o, err
}

// Field is the field that checks an answer to the question.
func (q Question) Field() tables.Field {
	return tables.Field{Name: q.Name, Label: q.Label, Type: q.Type, Mandatory: q.Mandatory, MaxLength: q.MaxLength, Decimals: q.Decimals, Table: q.Table, Choices: q.Choices}
}
