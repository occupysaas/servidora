package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/approvals"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
)

func readApproval(ctx context.Context, tx pgx.Tx, id string) (*approvals.Rule, error) {
	var rule approvals.Rule
	err := tx.QueryRow(ctx, "SELECT rule FROM catalog_approvals WHERE item_id = $1::uuid", id).Scan(&rule)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &rule, err
}

func (s *Service) setApproval(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[struct {
		// Approval is nil if nobody has to approve.
		Approval json.RawMessage `json:"approval"`
	}](w, r)
	if err != nil {
		return err
	}
	var rule *approvals.Rule
	if len(in.Approval) == 0 || json.Unmarshal(in.Approval, &rule) != nil {
		return httpapi.Invalid(map[string]string{"approval": "Send a rule, or null if nobody has to approve."})
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	if !manages(c, p) {
		return httpapi.Fail(http.StatusForbidden, "You can't change this item.")
	}
	err = s.changeItem(r, func(tx pgx.Tx, id, name string) error {
		old, err := readApproval(r.Context(), tx, id)
		if err != nil {
			return err
		}
		if rule == nil {
			if old == nil {
				return nil
			}
			_, err = tx.Exec(r.Context(), "DELETE FROM catalog_approvals WHERE item_id = $1::uuid", id)
		} else {
			if err := rule.Check(r.Context(), tx); err != nil {
				return err
			}
			if old != nil && *old == *rule {
				return nil
			}
			_, err = tx.Exec(r.Context(), "INSERT INTO catalog_approvals (item_id, rule) VALUES ($1::uuid, $2) ON CONFLICT (item_id) DO UPDATE SET rule = excluded.rule", id, rule)
		}
		if err != nil {
			return err
		}
		return history.Log(r.Context(), tx, p.Email, history.ApprovalChanged, itemTable, id, map[string]any{"name": name, "old": old, "new": rule})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"approval": rule})
	return nil
}
