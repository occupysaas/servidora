package sla

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

var (
	errNoSchedule   = httpapi.Fail(http.StatusNotFound, "There is no such schedule.")
	errNoDefinition = httpapi.Fail(http.StatusNotFound, "There is no such service level target.")
	errNoTask       = httpapi.Fail(http.StatusNotFound, "There is no such task.")
)

// Routes registers all SLA endpoints on mux.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/sla/schedules", s.Auth.RequireAdministrator(s.listSchedules))
	mux.HandleFunc("POST "+auth.Path+"/sla/schedules", s.Auth.RequireAdministrator(s.createSchedule))
	mux.HandleFunc("GET "+auth.Path+"/sla/schedules/{id}", s.Auth.RequireAdministrator(s.getSchedule))
	mux.HandleFunc("PUT "+auth.Path+"/sla/schedules/{id}", s.Auth.RequireAdministrator(s.updateSchedule))
	mux.HandleFunc("DELETE "+auth.Path+"/sla/schedules/{id}", s.Auth.RequireAdministrator(s.deleteSchedule))

	mux.HandleFunc("GET "+auth.Path+"/sla/definitions", s.Auth.RequireAdministrator(s.listDefinitions))
	mux.HandleFunc("POST "+auth.Path+"/sla/definitions", s.Auth.RequireAdministrator(s.createDefinition))
	mux.HandleFunc("GET "+auth.Path+"/sla/definitions/{id}", s.Auth.RequireAdministrator(s.getDefinition))
	mux.HandleFunc("PUT "+auth.Path+"/sla/definitions/{id}", s.Auth.RequireAdministrator(s.updateDefinition))
	mux.HandleFunc("DELETE "+auth.Path+"/sla/definitions/{id}", s.Auth.RequireAdministrator(s.deleteDefinition))

	mux.HandleFunc("GET "+auth.Path+"/sla/tasks/{id}", s.Auth.Require(s.taskTargets))
}

// brief is a schedule in the list of all.
type brief struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
	Windows  int    `json:"windows"`
	Holidays int    `json:"holidays"`
}

func (s *Service) listSchedules(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	page, err := httpapi.ReadPage(r)
	if err != nil {
		return err
	}
	found, total := []brief{}, 0
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), "SELECT count(*) FROM sla_schedules WHERE strpos(lower(name), lower($1)) > 0", page.Search).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `SELECT replace(s.id::text, '-', ''), s.name, s.timezone,
			(SELECT count(*) FROM sla_schedule_windows w WHERE w.schedule_id = s.id),
			(SELECT count(*) FROM sla_schedule_holidays h WHERE h.schedule_id = s.id)
			FROM sla_schedules s WHERE strpos(lower(s.name), lower($1)) > 0 ORDER BY lower(s.name), s.id OFFSET $2 LIMIT $3`, page.Search, page.Offset, page.Limit)
		if err != nil {
			return err
		}
		found, err = pgx.AppendRows(found, rows, pgx.RowToStructByPos[brief])
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"schedules": found, "total": total})
	return nil
}

func (s *Service) getSchedule(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoSchedule
	}
	var out *Schedule
	err := pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = loadScheduleTx(r.Context(), tx, id, "")
		return err
	})
	if err != nil {
		return err
	}
	if out == nil {
		return errNoSchedule
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

// scheduleInput is a schedule in a request. What someone left out must not turn
// into midnight, Sunday or UTC.
type scheduleInput struct {
	Name     string  `json:"name"`
	Timezone *string `json:"timezone"`
	Windows  []struct {
		DayOfWeek   *int `json:"dayOfWeek"`
		StartMinute *int `json:"startMinute"`
		EndMinute   *int `json:"endMinute"`
	} `json:"windows"`
	Holidays []Holiday `json:"holidays"`
}

func readSchedule(w http.ResponseWriter, r *http.Request) (Schedule, *CompiledSchedule, error) {
	in, err := httpapi.Read[scheduleInput](w, r)
	if err != nil {
		return Schedule{}, nil, err
	}
	out := Schedule{Name: in.Name, Windows: []Window{}, Holidays: in.Holidays}
	wrong := map[string]string{}
	if in.Timezone == nil || strings.TrimSpace(*in.Timezone) == "" {
		wrong["timezone"] = "Enter a time zone such as UTC or America/New_York."
	} else {
		out.Timezone = *in.Timezone
	}
	for i, win := range in.Windows {
		var filled Window
		for name, part := range map[string]struct {
			from *int
			to   *int
		}{"dayOfWeek": {win.DayOfWeek, &filled.DayOfWeek}, "startMinute": {win.StartMinute, &filled.StartMinute}, "endMinute": {win.EndMinute, &filled.EndMinute}} {
			if part.from == nil {
				wrong[fmt.Sprintf("windows.%d.%s", i, name)] = "Enter a value."
			} else {
				*part.to = *part.from
			}
		}
		out.Windows = append(out.Windows, filled)
	}
	compiled, more := ValidateSchedule(&out)
	for name, text := range more {
		if wrong[name] == "" {
			wrong[name] = text
		}
	}
	if len(wrong) > 0 {
		return out, nil, httpapi.Invalid(wrong)
	}
	return out, compiled, nil
}

func (s *Service) createSchedule(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, _, err := readSchedule(w, r)
	if err != nil {
		return err
	}
	var out *Schedule
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(r.Context(), `INSERT INTO sla_schedules (name, timezone) VALUES ($1, $2) RETURNING replace(id::text, '-', '')`,
			in.Name, in.Timezone).Scan(&id)
		if err != nil {
			return explainScheduleErr(err)
		}
		if err := replaceScheduleChildren(r.Context(), tx, id, in); err != nil {
			return err
		}
		if err := history.Log(r.Context(), tx, u.Email, history.SLAScheduleChanged, taskSLATable, id, map[string]any{"name": in.Name, "new": in}); err != nil {
			return err
		}
		out, err = loadScheduleTx(r.Context(), tx, id, "")
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, out)
	return nil
}

func (s *Service) updateSchedule(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoSchedule
	}
	in, compiled, err := readSchedule(w, r)
	if err != nil {
		return err
	}
	var out *Schedule
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		old, err := loadScheduleTx(r.Context(), tx, id, "FOR UPDATE")
		if err != nil {
			return err
		}
		if old == nil {
			return errNoSchedule
		}
		var longest int64
		if err := tx.QueryRow(r.Context(), "SELECT coalesce(max(duration_seconds), 0) FROM sla_definitions WHERE schedule_id = $1::uuid", id).Scan(&longest); err != nil {
			return err
		}
		if !compiled.Reaches(s.now(), time.Duration(longest)*time.Second) {
			return httpapi.Invalid(map[string]string{"windows": "A target with this schedule would take more than 20 years. Add hours, or change the target first."})
		}
		if _, err := tx.Exec(r.Context(), `UPDATE sla_schedules SET name = $2, timezone = $3, updated_at = date_trunc('second', now()) WHERE id = $1::uuid`,
			id, in.Name, in.Timezone); err != nil {
			return explainScheduleErr(err)
		}
		if err := replaceScheduleChildren(r.Context(), tx, id, in); err != nil {
			return err
		}
		out, err = loadScheduleTx(r.Context(), tx, id, "")
		if err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.SLAScheduleChanged, taskSLATable, id, map[string]any{"name": out.Name, "old": old, "new": out})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) deleteSchedule(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoSchedule
	}
	err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		old, err := loadScheduleTx(r.Context(), tx, id, "FOR UPDATE")
		if err != nil {
			return err
		}
		if old == nil {
			return errNoSchedule
		}
		if _, err := tx.Exec(r.Context(), "DELETE FROM sla_schedules WHERE id = $1::uuid", id); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && (pg.Code == "23001" || pg.Code == "23503") {
				return httpapi.Fail(http.StatusConflict, "Service level targets still use this schedule. Change them first.")
			}
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.SLAScheduleChanged, taskSLATable, id, map[string]any{"name": old.Name, "old": old})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func replaceScheduleChildren(ctx context.Context, tx pgx.Tx, id string, s Schedule) error {
	if _, err := tx.Exec(ctx, "DELETE FROM sla_schedule_windows WHERE schedule_id = $1::uuid", id); err != nil {
		return err
	}
	for _, w := range s.Windows {
		if _, err := tx.Exec(ctx, `INSERT INTO sla_schedule_windows (schedule_id, day_of_week, start_minute, end_minute) VALUES ($1::uuid, $2, $3, $4)`,
			id, w.DayOfWeek, w.StartMinute, w.EndMinute); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM sla_schedule_holidays WHERE schedule_id = $1::uuid", id); err != nil {
		return err
	}
	for _, h := range s.Holidays {
		if _, err := tx.Exec(ctx, `INSERT INTO sla_schedule_holidays (schedule_id, day, name, annual) VALUES ($1::uuid, $2::date, $3, $4)`,
			id, h.Date, h.Name, h.Annual); err != nil {
			return err
		}
	}
	return nil
}

func explainScheduleErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return httpapi.Invalid(map[string]string{"name": "Another schedule has this name."})
	}
	return err
}

const definitionSQL = `SELECT replace(d.id::text, '-', ''), d.name, t.name, t.id, d.target_type, d.duration_seconds, d.warning_percent,
	coalesce(replace(d.schedule_id::text, '-', ''), ''), coalesce(sc.name, ''), coalesce(sc.timezone, 'UTC'),
	d.start_condition, d.pause_condition, d.stop_condition, d.cancel_condition, d.active, d.position
	FROM sla_definitions d
	JOIN tables t ON t.id = d.table_id
	LEFT JOIN sla_schedules sc ON sc.id = d.schedule_id `

func scanDefinition(row pgx.CollectableRow) (Definition, error) {
	var d Definition
	err := row.Scan(&d.ID, &d.Name, &d.Table, &d.tableID, &d.TargetType, &d.DurationSeconds, &d.WarningPercent,
		&d.ScheduleID, &d.ScheduleName, &d.Timezone, &d.StartCondition, &d.PauseCondition,
		&d.StopCondition, &d.CancelCondition, &d.Active, &d.Position)
	return d, err
}

func (s *Service) listDefinitions(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	page, err := httpapi.ReadPage(r)
	if err != nil {
		return err
	}
	table := strings.TrimSpace(r.URL.Query().Get("table"))
	const which = "WHERE strpos(lower(d.name), lower($1)) > 0 AND ($2 = '' OR t.name = $2)"
	found, total := []Definition{}, 0
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), "SELECT count(*) FROM sla_definitions d JOIN tables t ON t.id = d.table_id "+which, page.Search, table).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), definitionSQL+which+" ORDER BY t.name, d.position, lower(d.name), d.id OFFSET $3 LIMIT $4", page.Search, table, page.Offset, page.Limit)
		if err != nil {
			return err
		}
		found, err = pgx.AppendRows(found, rows, scanDefinition)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"definitions": found, "total": total})
	return nil
}

// loadDefinitionTx reads a definition, and locks it if lock says so.
func loadDefinitionTx(ctx context.Context, tx pgx.Tx, id, lock string) (*Definition, error) {
	rows, err := tx.Query(ctx, definitionSQL+"WHERE d.id = $1::uuid "+lock, id)
	if err != nil {
		return nil, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scanDefinition)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &d, err
}

func (s *Service) getDefinition(w http.ResponseWriter, r *http.Request, _ auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoDefinition
	}
	var out *Definition
	err := pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out, err = loadDefinitionTx(r.Context(), tx, id, "")
		return err
	})
	if err != nil {
		return err
	}
	if out == nil {
		return errNoDefinition
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

type definitionInput struct {
	Name            string `json:"name"`
	Table           string `json:"table"`
	TargetType      string `json:"targetType"`
	DurationSeconds int64  `json:"durationSeconds"`
	WarningPercent  *int   `json:"warningPercent"`
	ScheduleID      string `json:"scheduleId"`
	StartCondition  string `json:"startCondition"`
	PauseCondition  string `json:"pauseCondition"`
	StopCondition   string `json:"stopCondition"`
	CancelCondition string `json:"cancelCondition"`
	Active          *bool  `json:"active"`
	Position        int    `json:"position"`
}

func (s *Service) validateDefinition(ctx context.Context, tx pgx.Tx, c *tables.Catalog, in definitionInput) (Definition, int, error) {
	wrong := map[string]string{}
	d := Definition{
		Name:            strings.TrimSpace(in.Name),
		Table:           strings.TrimSpace(in.Table),
		TargetType:      strings.TrimSpace(in.TargetType),
		DurationSeconds: in.DurationSeconds,
		WarningPercent:  75,
		ScheduleID:      strings.TrimSpace(in.ScheduleID),
		StartCondition:  strings.TrimSpace(in.StartCondition),
		PauseCondition:  strings.TrimSpace(in.PauseCondition),
		StopCondition:   strings.TrimSpace(in.StopCondition),
		CancelCondition: strings.TrimSpace(in.CancelCondition),
		Active:          true,
		Position:        in.Position,
	}
	if in.WarningPercent != nil {
		d.WarningPercent = *in.WarningPercent
	}
	if in.Active != nil {
		d.Active = *in.Active
	}
	if n := utf8.RuneCountInString(d.Name); n == 0 || n > maxDefinitionName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxDefinitionName)
	}
	t := c.Table(d.Table)
	switch {
	case t == nil:
		wrong["table"] = "There is no such table."
	case t.Chain()[0].Name != taskTable:
		wrong["table"] = "Service level targets apply to tasks and tables that extend task."
	}
	if d.TargetType != TypeResponse && d.TargetType != TypeResolution {
		wrong["targetType"] = "Choose response or resolution."
	}
	if d.DurationSeconds <= 0 || d.DurationSeconds > maxDurationSec {
		wrong["durationSeconds"] = fmt.Sprintf("Enter a duration between 1 second and %d seconds.", maxDurationSec)
	}
	if d.WarningPercent < 0 || d.WarningPercent > 99 {
		wrong["warningPercent"] = "Enter a whole number from 0 to 99."
	}
	if d.Position < 0 || d.Position > 100000 {
		wrong["position"] = "Enter a whole number from 0 to 100000."
	}
	if d.ScheduleID != "" {
		if !records.IsID(d.ScheduleID) {
			wrong["scheduleId"] = "There is no such schedule."
		} else {
			schedule, err := loadScheduleTx(ctx, tx, d.ScheduleID, "FOR SHARE")
			if err != nil {
				return d, 0, err
			}
			compiled, err := Compile(schedule)
			switch {
			case err != nil:
				return d, 0, err
			case schedule == nil:
				wrong["scheduleId"] = "There is no such schedule."
			case wrong["durationSeconds"] == "" && !compiled.Reaches(s.now(), time.Duration(d.DurationSeconds)*time.Second):
				wrong["durationSeconds"] = "With this schedule, the target would take more than 20 years."
			}
		}
	}
	if t != nil && t.Chain()[0].Name == taskTable {
		for field, cond := range map[string]string{
			"startCondition":  d.StartCondition,
			"pauseCondition":  d.PauseCondition,
			"stopCondition":   d.StopCondition,
			"cancelCondition": d.CancelCondition,
		} {
			if len(cond) > maxConditionLen {
				wrong[field] = fmt.Sprintf("Enter at most %d characters.", maxConditionLen)
			} else if cond != "" {
				if err := records.CheckCondition(c, t, cond); err != nil {
					wrong[field] = err.Error()
				}
			}
		}
	}
	if len(wrong) > 0 {
		return d, 0, httpapi.Invalid(wrong)
	}
	return d, t.ID, nil
}

func (s *Service) createDefinition(w http.ResponseWriter, r *http.Request, u auth.User) error {
	in, err := httpapi.Read[definitionInput](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var out *Definition
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		d, tableID, err := s.validateDefinition(r.Context(), tx, c, in)
		if err != nil {
			return err
		}
		var id string
		err = tx.QueryRow(r.Context(), `INSERT INTO sla_definitions
			(name, table_id, target_type, duration_seconds, warning_percent, schedule_id, start_condition, pause_condition, stop_condition, cancel_condition, active, position)
			VALUES ($1, $2, $3, $4, $5, nullif($6, '')::uuid, $7, $8, $9, $10, $11, $12)
			RETURNING replace(id::text, '-', '')`,
			d.Name, tableID, d.TargetType, d.DurationSeconds, d.WarningPercent, d.ScheduleID,
			d.StartCondition, d.PauseCondition, d.StopCondition, d.CancelCondition, d.Active, d.Position).Scan(&id)
		if err != nil {
			return explainDefErr(err)
		}
		out, err = loadDefinitionTx(r.Context(), tx, id, "")
		if err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.SLADefinitionChanged, d.Table, id, map[string]any{"name": out.Name, "new": out})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, out)
	return nil
}

func (s *Service) updateDefinition(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoDefinition
	}
	in, err := httpapi.Read[definitionInput](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var out *Definition
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		old, err := loadDefinitionTx(r.Context(), tx, id, "FOR UPDATE OF d")
		if err != nil {
			return err
		}
		if old == nil {
			return errNoDefinition
		}
		d, tableID, err := s.validateDefinition(r.Context(), tx, c, in)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE sla_definitions
			SET name = $2, table_id = $3, target_type = $4, duration_seconds = $5, warning_percent = $6,
			    schedule_id = nullif($7, '')::uuid, start_condition = $8, pause_condition = $9,
			    stop_condition = $10, cancel_condition = $11, active = $12, position = $13,
			    updated_at = date_trunc('second', now())
			WHERE id = $1::uuid`,
			id, d.Name, tableID, d.TargetType, d.DurationSeconds, d.WarningPercent, d.ScheduleID,
			d.StartCondition, d.PauseCondition, d.StopCondition, d.CancelCondition, d.Active, d.Position); err != nil {
			return explainDefErr(err)
		}
		out, err = loadDefinitionTx(r.Context(), tx, id, "")
		if err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.SLADefinitionChanged, d.Table, id, map[string]any{"name": out.Name, "old": old, "new": out})
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}

func (s *Service) deleteDefinition(w http.ResponseWriter, r *http.Request, u auth.User) error {
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoDefinition
	}
	err := pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		old, err := loadDefinitionTx(r.Context(), tx, id, "FOR UPDATE OF d")
		if err != nil {
			return err
		}
		if old == nil {
			return errNoDefinition
		}
		if _, err := tx.Exec(r.Context(), "DELETE FROM sla_definitions WHERE id = $1::uuid", id); err != nil {
			return err
		}
		return history.Log(r.Context(), tx, u.Email, history.SLADefinitionChanged, old.Table, id, map[string]any{"name": old.Name, "old": old})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func explainDefErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return httpapi.Invalid(map[string]string{"name": "Another service level target has this name."})
	}
	return err
}

// taskTargets returns all visible attached service level targets for a task,
// projected live at s.now().
func (s *Service) taskTargets(w http.ResponseWriter, r *http.Request, u auth.User) error {
	ctx := r.Context()
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoTask
	}
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	p, err := access.Load(ctx, s.DB, u)
	if err != nil {
		return err
	}
	now := s.now()
	reads := func(names ...string) bool {
		return !slices.ContainsFunc(names, func(name string) bool {
			f := c.Table(taskSLATable).Field(name)
			return f == nil || !p.Field(f, tables.Read)
		})
	}
	// Each of these follows from the others, so it is all or nothing.
	status := reads("stage", "active", "has_breached", "warning_reached", "start_time", "planned_end_time", "warning_time", "pause_time", "end_time",
		"breached_at", "business_percentage", "business_duration", "business_pause_duration", "duration", "pause_duration")
	targets := []TaskTarget{}
	if !reads("task") {
		// Then nobody can tell which task a target belongs to.
		return errNoTask
	}
	err = pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		yes, err := records.Readable(ctx, tx, c, taskTable, id, p)
		if err != nil {
			return err
		}
		if !yes {
			return errNoTask
		}
		visibleSQL, args, err := records.Visible(c, taskSLATable, p, id, status)
		if err != nil {
			return err
		}
		// An order by fields that they can't read would tell what is in them.
		rows, err := tx.Query(ctx, `SELECT replace(s.id::text, '-', ''), coalesce(replace(s.definition_id::text, '-', ''), ''),
			coalesce(s.target_name, ''), coalesce(s.target_type, ''), coalesce(s.timezone, 'UTC'), s.snapshot,
			coalesce(s.stage, 'in_progress'), s.active, s.has_breached, s.warning_reached,
			s.start_time, s.segment_start, s.planned_end_time, s.warning_time, s.pause_time, s.end_time, s.breached_at,
			s.accumulated_business_seconds, s.accumulated_pause_seconds, s.accumulated_business_pause_seconds,
			coalesce(s.business_duration, 0)::bigint, coalesce(s.business_pause_duration, 0)::bigint,
			coalesce(s.duration, 0)::bigint, coalesce(s.pause_duration, 0)::bigint, coalesce(s.business_percentage, 0)::double precision
			FROM records.task_sla s
			WHERE s.task = $1::uuid AND s.id IN (`+visibleSQL+`)
			ORDER BY CASE WHEN $2 THEN s.active END DESC, CASE WHEN $2 THEN s.planned_end_time END ASC NULLS LAST, CASE WHEN $2 THEN s.start_time END DESC, s.id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var tt TaskTarget
			var snapRaw []byte
			var st State
			tt.TaskID = id
			if err := rows.Scan(
				&tt.ID, &tt.DefinitionID, &tt.Name, &tt.TargetType, &tt.Timezone, &snapRaw,
				&st.Stage, &st.Active, &st.HasBreached, &st.WarningReached,
				&st.StartTime, &st.SegmentStart, &st.PlannedEndTime, &st.WarningTime, &st.PauseTime, &st.EndTime, &st.BreachedAt,
				&st.AccumulatedBizSec, &st.AccumulatedPauseSec, &st.AccumulatedBizPause,
				&st.BusinessDuration, &st.BusinessPauseDur, &st.Duration, &st.PauseDuration, &st.BusinessPercentage,
			); err != nil {
				return err
			}
			var snap Snapshot
			if err := json.Unmarshal(snapRaw, &snap); err != nil {
				return fmt.Errorf("read task_sla snapshot %s: %w", tt.ID, err)
			}
			tt.DurationSeconds = snap.DurationSeconds
			tt.WarningPercent = snap.WarningPercent
			if snap.Schedule != nil {
				tt.ScheduleName = snap.Schedule.Name
			}
			live, err := Project(snap, st, now)
			if err != nil {
				return err
			}
			if !reads("target_name") {
				tt.Name = ""
			}
			if !reads("target_type") {
				tt.TargetType = ""
			}
			if !reads("timezone") {
				tt.Timezone, tt.ScheduleName = "", ""
			}
			if status {
				tt.LiveStatus = &live
			} else {
				tt.DurationSeconds, tt.WarningPercent = 0, 0
			}
			targets = append(targets, tt)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"targets": targets, "now": now})
	return nil
}
