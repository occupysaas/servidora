// Package history keeps the administration log: who changed tables, rules,
// people and roles, and who deleted records.
package history

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
)

// What the log has.
const (
	TableCreated           = "table_created"
	TableChanged           = "table_changed"
	FormChanged            = "form_changed"
	FieldAdded             = "field_added"
	FieldChanged           = "field_changed"
	RulesChanged           = "rules_changed"
	SaveRulesChanged       = "save_rules_changed"
	AssignmentRulesChanged = "assignment_rules_changed"
	QuestionsChanged       = "questions_changed"
	StepsChanged           = "steps_changed"
	ApprovalChanged        = "approval_changed" // of an item in the catalog
	GidoraChanged          = "gidora_changed"   // settings for the Gidora connection
	SLAScheduleChanged     = "sla_schedule_changed"
	SLADefinitionChanged   = "sla_definition_changed"
	FlowCreated            = "flow_created"
	FlowChanged            = "flow_changed"
	FlowDeleted            = "flow_deleted"
	EmailSettingsChanged   = "email_settings_changed"
	EmailTemplateChanged   = "email_template_changed"
	EmailTokenChanged      = "email_token_changed"
	ReportChanged          = "report_changed"
	DashboardChanged       = "dashboard_changed"
	Imported               = "imported"       // a part of a file
	RecordCreated          = "record_created" // these two only where records decide who can do what
	RecordChanged          = "record_changed"
	RecordDeleted          = "record_deleted"
)

// Entry is one line of the log.
type Entry struct {
	ID     int64           `json:"id"`
	At     time.Time       `json:"at"`
	By     string          `json:"by"`
	Action string          `json:"action"`
	Table  string          `json:"table"`
	Record string          `json:"record,omitempty"`
	Detail json.RawMessage `json:"detail"`
}

// Log adds a line in the transaction of the change, so that neither is saved
// without the other. record is empty if the change isn't about one.
func Log(ctx context.Context, tx pgx.Tx, by, action, table, record string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	data, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO admin_log (by, action, table_name, record_id, detail) VALUES ($1, $2, $3, nullif($4, '')::uuid, $5::text::jsonb)",
		by, action, table, record, string(data))
	return err
}

// Page is how many entries or changes are in one answer.
const Page = 50

// Before reads the parameter that asks for older ones than an earlier answer had.
func Before(r *http.Request) (int64, error) {
	text := r.URL.Query().Get("before")
	if text == "" {
		return 1<<31 - 1, nil // also fits the version of a record
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, httpapi.Invalid(map[string]string{"before": fmt.Sprintf("Enter a whole number from 0 to %d.", 1<<31-1)})
	}
	return n, nil
}

// Routes adds the operation to read the log. Only administrators may use it.
func Routes(mux *http.ServeMux, a *auth.Service, db *pgxpool.Pool) {
	mux.HandleFunc("GET "+auth.Path+"/log", a.RequireAdministrator(func(w http.ResponseWriter, r *http.Request, _ auth.User) error {
		before, err := Before(r)
		if err != nil {
			return err
		}
		rows, err := db.Query(r.Context(), `SELECT id, at, by, action, table_name, coalesce(replace(record_id::text, '-', ''), ''), detail
			FROM admin_log WHERE id < $1 ORDER BY id DESC LIMIT $2`, before, Page+1)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Entry])
		if err != nil {
			return err
		}
		more := len(found) > Page
		if more {
			found = found[:Page]
		}
		if found == nil {
			found = []Entry{}
		}
		httpapi.JSON(w, http.StatusOK, map[string]any{"entries": found, "more": more})
		return nil
	}))
}
