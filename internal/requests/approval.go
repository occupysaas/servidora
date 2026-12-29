package requests

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/tables"
)

// approved says whether the tasks of an item may open. If it was refused or
// cancelled and someone opens the item again, people are asked again.
func (g progress) approved(ctx context.Context, item string) (bool, error) {
	var rule *approvals.Rule
	var by, person string
	err := g.tx.QueryRow(ctx, `SELECT d.approval, coalesce(replace(a.opened_by::text, '-', ''), ''), coalesce(replace(q.requested_for::text, '-', ''), '')
		FROM records.sc_req_item i JOIN records.task a ON a.id = i.id LEFT JOIN request_details d ON d.item_id = i.id LEFT JOIN records.sc_request q ON q.id = i.request WHERE i.id = $1::uuid`, item).Scan(&rule, &by, &person)
	if err != nil || rule == nil {
		return err == nil, err
	}
	state, err := approvals.State(ctx, g.tx, item)
	switch {
	case err != nil:
		return false, err
	case state == approvals.Approved:
		return true, nil
	case state == approvals.Requested:
		return false, nil
	}
	return false, g.approvals.Ask(ctx, g.tx, g.c, item, *rule, by, person, g.all)
}

// free says whether an item is approved or never needed it. It asks nobody.
func (g progress) free(ctx context.Context, item string) (bool, error) {
	var needed bool
	if err := g.tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM request_details WHERE item_id = $1::uuid AND approval IS NOT NULL)", item).Scan(&needed); err != nil || !needed {
		return err == nil, err
	}
	state, err := approvals.State(ctx, g.tx, item)
	return state == approvals.Approved, err
}

// Settled goes on with an item after its approval was given or refused.
func (s *Service) Settled(ctx context.Context, tx pgx.Tx, c *tables.Catalog, task string, approved bool, p access.Person) error {
	g := progress{tx, c, p.Unlimited(), s.Approvals}
	var active bool
	err := tx.QueryRow(ctx, "SELECT a.active FROM records.sc_req_item i JOIN records.task a ON a.id = i.id WHERE i.id = $1::uuid FOR NO KEY UPDATE OF a", task).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
		return nil
	} else if err != nil {
		return err
	}
	if approved {
		return g.next(ctx, task)
	}
	if err := g.set(ctx, itemTable, task, stateCancelled, false); err != nil {
		return err
	}
	if err := g.cancelTasks(ctx, task); err != nil {
		return err
	}
	return g.request(ctx, task)
}

// Describe says what an approval is about.
func (s *Service) Describe(ctx context.Context, tx pgx.Tx, task string) (approvals.Subject, error) {
	about := approvals.Subject{Facts: []approvals.Fact{}}
	var answers []answer
	err := tx.QueryRow(ctx, `SELECT coalesce(a.number, ''), coalesce(a.short_description, ''), coalesce(o.name, ''), coalesce(f.name, ''), coalesce(d.answers, '[]')
		FROM records.task a LEFT JOIN users o ON o.id = a.opened_by LEFT JOIN records.sc_req_item i ON i.id = a.id LEFT JOIN records.sc_request q ON q.id = i.request
		LEFT JOIN users f ON f.id = q.requested_for LEFT JOIN request_details d ON d.item_id = a.id WHERE a.id = $1::uuid`, task).
		Scan(&about.Number, &about.Name, &about.OpenedBy, &about.RequestedFor, &answers)
	for _, a := range answers {
		about.Facts = append(about.Facts, approvals.Fact{Label: a.Label, Type: a.Type, Value: a.Value, Shown: a.Shown})
	}
	return about, err
}
