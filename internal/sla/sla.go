package sla

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	taskTable    = "task"
	taskSLATable = "task_sla"

	maxDefinitionName = 100
	maxConditionLen   = 2000
	maxDurationSec    = 365 * 24 * 3600 // 1 year
)

// Definition is a configured service level target attached to a table in the
// task family.
type Definition struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Table           string `json:"table"`
	TargetType      string `json:"targetType"`
	DurationSeconds int64  `json:"durationSeconds"`
	WarningPercent  int    `json:"warningPercent"`
	ScheduleID      string `json:"scheduleId,omitempty"`
	ScheduleName    string `json:"scheduleName,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	StartCondition  string `json:"startCondition,omitempty"`
	PauseCondition  string `json:"pauseCondition,omitempty"`
	StopCondition   string `json:"stopCondition,omitempty"`
	CancelCondition string `json:"cancelCondition,omitempty"`
	Active          bool   `json:"active"`
	Position        int    `json:"position"`

	tableID int
}

// TaskTarget is the live representation of one attached task_sla record for a task.
type TaskTarget struct {
	ID           string `json:"sys_id"`
	TaskID       string `json:"task"`
	DefinitionID string `json:"definitionId,omitempty"`
	// What the person may not read is left out.
	Name            string `json:"name,omitempty"`
	TargetType      string `json:"targetType,omitempty"`
	DurationSeconds int64  `json:"targetDurationSeconds,omitempty"`
	WarningPercent  int    `json:"warningPercent,omitempty"`
	ScheduleName    string `json:"scheduleName,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	*LiveStatus
}

// Service manages SLA schedules, definitions, attachment, evaluation, and refresh.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
	// Now provides the clock for all SLA calculations. Defaults to time.Now.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC().Truncate(time.Second)
	}
	return time.Now().UTC().Truncate(time.Second)
}

// TaskSLAChanged refuses direct Table API creates or edits to task_sla records.
func (s *Service) TaskSLAChanged(_ context.Context, _ pgx.Tx, _ *tables.Catalog, _ string, _ []string, _ bool, _ access.Person) error {
	return httpapi.Fail(http.StatusConflict, "Service level targets are managed by Servidora and can't be changed by hand.")
}

type activeRow struct {
	id           string
	definitionID string
	snapshotRaw  []byte
	state        State
}

// Evaluate locks the task, advances all active task_sla records for it using
// their snapshotted definitions, and attaches any newly matching active definitions.
func (s *Service) Evaluate(ctx context.Context, tx pgx.Tx, c *tables.Catalog, taskID string, p access.Person) error {
	var class int
	err := tx.QueryRow(ctx, "SELECT class FROM records.task WHERE id = $1::uuid FOR NO KEY UPDATE", taskID).Scan(&class)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	own := c.OfID(class)
	if own == nil {
		return fmt.Errorf("no table has the number %d", class)
	}
	now := s.now()

	rows, err := tx.Query(ctx, `SELECT replace(id::text, '-', ''), coalesce(replace(definition_id::text, '-', ''), ''),
		snapshot, coalesce(stage, 'in_progress'), active, has_breached, warning_reached,
		start_time, segment_start, planned_end_time, warning_time, pause_time, end_time, breached_at,
		accumulated_business_seconds, accumulated_pause_seconds, accumulated_business_pause_seconds,
		coalesce(business_duration, 0)::bigint, coalesce(business_pause_duration, 0)::bigint,
		coalesce(duration, 0)::bigint, coalesce(pause_duration, 0)::bigint, coalesce(business_percentage, 0)::double precision
		FROM records.task_sla WHERE task = $1::uuid AND active ORDER BY id FOR UPDATE`, taskID)
	if err != nil {
		return err
	}
	var existing []activeRow
	for rows.Next() {
		var r activeRow
		if err := rows.Scan(
			&r.id, &r.definitionID, &r.snapshotRaw,
			&r.state.Stage, &r.state.Active, &r.state.HasBreached, &r.state.WarningReached,
			&r.state.StartTime, &r.state.SegmentStart, &r.state.PlannedEndTime, &r.state.WarningTime,
			&r.state.PauseTime, &r.state.EndTime, &r.state.BreachedAt,
			&r.state.AccumulatedBizSec, &r.state.AccumulatedPauseSec, &r.state.AccumulatedBizPause,
			&r.state.BusinessDuration, &r.state.BusinessPauseDur, &r.state.Duration, &r.state.PauseDuration,
			&r.state.BusinessPercentage,
		); err != nil {
			rows.Close()
			return err
		}
		existing = append(existing, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	condMatches := func(cond string, emptyResult bool) (bool, error) {
		if strings.TrimSpace(cond) == "" {
			return emptyResult, nil
		}
		return records.MatchesCondition(ctx, tx, c, own, taskID, cond, p)
	}

	// matches says whether a definition starts on the task, and starts paused.
	matches := func(def Definition) (fits, paused bool, err error) {
		if fits, err = condMatches(def.StartCondition, true); err != nil || !fits {
			return false, false, err
		}
		for _, end := range []string{def.CancelCondition, def.StopCondition} {
			if ended, err := condMatches(end, false); err != nil || ended {
				return false, false, err
			}
		}
		paused, err = condMatches(def.PauseCondition, false)
		return err == nil, paused, err
	}

	stillActiveDef := map[string]bool{}
	for _, r := range existing {
		var snap Snapshot
		if err := json.Unmarshal(r.snapshotRaw, &snap); err != nil {
			return fmt.Errorf("read task_sla snapshot %s: %w", r.id, err)
		}
		cancelMatch, err := condMatches(snap.CancelCondition, false)
		if err != nil {
			return err
		}
		stopMatch, err := condMatches(snap.StopCondition, false)
		if err != nil {
			return err
		}
		pauseMatch, err := condMatches(snap.PauseCondition, false)
		if err != nil {
			return err
		}
		next, err := Advance(snap, r.state, EvalInput{
			Now:         now,
			CancelMatch: cancelMatch,
			StopMatch:   stopMatch,
			PauseMatch:  pauseMatch,
		})
		if err != nil {
			return err
		}
		if err := persistTaskSLAUpdate(ctx, tx, c, r.id, next, p); err != nil {
			return err
		}
		if next.Active && r.definitionID != "" {
			stillActiveDef[r.definitionID] = true
		}
	}

	// Check active definitions along the task's table inheritance chain.
	chain := own.Chain()
	tableIDs := make([]int, len(chain))
	for i, lvl := range chain {
		tableIDs[i] = lvl.ID
	}
	defs, err := loadActiveDefinitions(ctx, tx, tableIDs)
	if err != nil {
		return err
	}
	for _, def := range defs {
		if stillActiveDef[def.ID] {
			continue
		}
		// Nobody changes the definition or its schedule from here on. If someone just
		// did, what counts is how it is now.
		fits, paused, err := matches(def)
		if err != nil {
			return err
		}
		if !fits {
			continue
		}
		latest, err := loadDefinitionTx(ctx, tx, def.ID, "FOR SHARE OF d")
		if err != nil {
			return err
		}
		if latest == nil || !latest.Active || !slices.Contains(tableIDs, latest.tableID) {
			continue
		}
		def = *latest
		if fits, paused, err = matches(def); err != nil {
			return err
		}
		if !fits {
			continue
		}
		var sched *Schedule
		if def.ScheduleID != "" {
			if sched, err = loadScheduleTx(ctx, tx, def.ScheduleID, "FOR SHARE"); err != nil {
				return err
			}
			if sched == nil {
				return fmt.Errorf("the schedule of service level target %s is gone", def.ID)
			}
		}
		snap := Snapshot{
			Name:            def.Name,
			TargetType:      def.TargetType,
			DurationSeconds: def.DurationSeconds,
			WarningPercent:  def.WarningPercent,
			PauseCondition:  def.PauseCondition,
			StopCondition:   def.StopCondition,
			CancelCondition: def.CancelCondition,
			Schedule:        sched,
		}
		st, err := Attach(snap, now, paused)
		if err != nil {
			return err
		}
		if err := createTaskSLA(ctx, tx, c, taskID, own.Name, def.ID, snap, st, p); err != nil {
			return err
		}
	}
	return nil
}

// Refresh advances all active running task_sla rows that have crossed their
// warning or breach time as of s.now(). Returns the number of rows updated.
func (s *Service) Refresh(ctx context.Context) (int, error) {
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return 0, err
	}
	now := s.now()
	updated := 0
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT replace(id::text, '-', ''), coalesce(replace(definition_id::text, '-', ''), ''),
			snapshot, coalesce(stage, 'in_progress'), active, has_breached, warning_reached,
			start_time, segment_start, planned_end_time, warning_time, pause_time, end_time, breached_at,
			accumulated_business_seconds, accumulated_pause_seconds, accumulated_business_pause_seconds,
			coalesce(business_duration, 0)::bigint, coalesce(business_pause_duration, 0)::bigint,
			coalesce(duration, 0)::bigint, coalesce(pause_duration, 0)::bigint, coalesce(business_percentage, 0)::double precision
			FROM records.task_sla
			WHERE active AND stage = 'in_progress'
			  AND ((warning_time IS NOT NULL AND NOT warning_reached AND warning_time <= $1)
			    OR (planned_end_time IS NOT NULL AND NOT has_breached AND planned_end_time < $1))
			ORDER BY planned_end_time NULLS LAST, id
			LIMIT 500
			FOR UPDATE SKIP LOCKED`, now)
		if err != nil {
			return err
		}
		var due []activeRow
		for rows.Next() {
			var r activeRow
			if err := rows.Scan(
				&r.id, &r.definitionID, &r.snapshotRaw,
				&r.state.Stage, &r.state.Active, &r.state.HasBreached, &r.state.WarningReached,
				&r.state.StartTime, &r.state.SegmentStart, &r.state.PlannedEndTime, &r.state.WarningTime,
				&r.state.PauseTime, &r.state.EndTime, &r.state.BreachedAt,
				&r.state.AccumulatedBizSec, &r.state.AccumulatedPauseSec, &r.state.AccumulatedBizPause,
				&r.state.BusinessDuration, &r.state.BusinessPauseDur, &r.state.Duration, &r.state.PauseDuration,
				&r.state.BusinessPercentage,
			); err != nil {
				rows.Close()
				return err
			}
			due = append(due, r)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()

		for _, r := range due {
			var snap Snapshot
			if err := json.Unmarshal(r.snapshotRaw, &snap); err != nil {
				return fmt.Errorf("read task_sla snapshot %s: %w", r.id, err)
			}
			next, err := Advance(snap, r.state, EvalInput{Now: now})
			if err != nil {
				return err
			}
			if err := persistTaskSLAUpdate(ctx, tx, c, r.id, next, access.System); err != nil {
				return err
			}
			updated++
		}
		return nil
	})
	return updated, err
}

// Run periodically refreshes active service level targets until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	every := time.NewTicker(30 * time.Second)
	defer every.Stop()
	for {
		if _, err := s.Refresh(ctx); err != nil && ctx.Err() == nil {
			slog.Error("refresh service level targets", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

func formatOptTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func stateValues(st State) map[string]any {
	return map[string]any{
		"stage":                   st.Stage,
		"active":                  strconv.FormatBool(st.Active),
		"has_breached":            strconv.FormatBool(st.HasBreached),
		"warning_reached":         strconv.FormatBool(st.WarningReached),
		"planned_end_time":        formatOptTime(st.PlannedEndTime),
		"warning_time":            formatOptTime(st.WarningTime),
		"pause_time":              formatOptTime(st.PauseTime),
		"end_time":                formatOptTime(st.EndTime),
		"breached_at":             formatOptTime(st.BreachedAt),
		"business_percentage":     fmt.Sprintf("%.2f", st.BusinessPercentage),
		"business_duration":       strconv.FormatInt(st.BusinessDuration, 10),
		"business_pause_duration": strconv.FormatInt(st.BusinessPauseDur, 10),
		"duration":                strconv.FormatInt(st.Duration, 10),
		"pause_duration":          strconv.FormatInt(st.PauseDuration, 10),
	}
}

func createTaskSLA(ctx context.Context, tx pgx.Tx, c *tables.Catalog, taskID, tableName, defID string, snap Snapshot, st State, p access.Person) error {
	tz := "UTC"
	if snap.Schedule != nil && snap.Schedule.Timezone != "" {
		tz = snap.Schedule.Timezone
	}
	values := stateValues(st)
	values["task"] = taskID
	values["target_name"] = snap.Name
	values["target_type"] = snap.TargetType
	values["start_time"] = st.StartTime.UTC().Format(time.RFC3339)
	values["timezone"] = tz

	id, err := records.Create(ctx, tx, c, taskSLATable, values, p.Unlimited())
	if err != nil {
		return err
	}
	snapJSON, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE records.task_sla
		SET definition_id = nullif($2, '')::uuid,
		    snapshot = $3::jsonb,
		    segment_start = $4,
		    accumulated_business_seconds = $5,
		    accumulated_pause_seconds = $6,
		    accumulated_business_pause_seconds = $7,
		    table_name = $8
		WHERE id = $1::uuid`,
		id, defID, string(snapJSON), st.SegmentStart,
		st.AccumulatedBizSec, st.AccumulatedPauseSec, st.AccumulatedBizPause, tableName)
	return err
}

func persistTaskSLAUpdate(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, st State, p access.Person) error {
	if err := records.Change(ctx, tx, c, taskSLATable, id, stateValues(st), p.Unlimited()); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE records.task_sla
		SET segment_start = $2,
		    accumulated_business_seconds = $3,
		    accumulated_pause_seconds = $4,
		    accumulated_business_pause_seconds = $5
		WHERE id = $1::uuid`,
		id, st.SegmentStart, st.AccumulatedBizSec, st.AccumulatedPauseSec, st.AccumulatedBizPause)
	return err
}

func loadActiveDefinitions(ctx context.Context, tx pgx.Tx, tableIDs []int) ([]Definition, error) {
	rows, err := tx.Query(ctx, `SELECT replace(d.id::text, '-', ''), d.name, t.name, d.target_type,
		d.duration_seconds, d.warning_percent, coalesce(replace(d.schedule_id::text, '-', ''), ''),
		d.start_condition, d.pause_condition, d.stop_condition, d.cancel_condition, d.active, d.position
		FROM sla_definitions d JOIN tables t ON t.id = d.table_id
		WHERE d.active AND d.table_id = ANY($1::int[])
		ORDER BY d.position, d.id`, tableIDs)
	if err != nil {
		return nil, err
	}
	var out []Definition
	for rows.Next() {
		var d Definition
		if err := rows.Scan(&d.ID, &d.Name, &d.Table, &d.TargetType, &d.DurationSeconds, &d.WarningPercent,
			&d.ScheduleID, &d.StartCondition, &d.PauseCondition, &d.StopCondition, &d.CancelCondition,
			&d.Active, &d.Position); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// loadScheduleTx reads a schedule with its hours and holidays. Unless tx sees a
// single moment, lock is needed to get all parts as they were at the same time.
func loadScheduleTx(ctx context.Context, tx pgx.Tx, id, lock string) (*Schedule, error) {
	var s Schedule
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), name, timezone FROM sla_schedules WHERE id = $1::uuid `+lock, id).
		Scan(&s.ID, &s.Name, &s.Timezone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Windows = []Window{}
	wRows, err := tx.Query(ctx, `SELECT day_of_week, start_minute, end_minute FROM sla_schedule_windows WHERE schedule_id = $1::uuid ORDER BY day_of_week, start_minute, end_minute`, id)
	if err != nil {
		return nil, err
	}
	for wRows.Next() {
		var w Window
		if err := wRows.Scan(&w.DayOfWeek, &w.StartMinute, &w.EndMinute); err != nil {
			wRows.Close()
			return nil, err
		}
		s.Windows = append(s.Windows, w)
	}
	if err := wRows.Err(); err != nil {
		return nil, err
	}
	wRows.Close()

	s.Holidays = []Holiday{}
	hRows, err := tx.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), name, annual FROM sla_schedule_holidays WHERE schedule_id = $1::uuid ORDER BY day, annual`, id)
	if err != nil {
		return nil, err
	}
	for hRows.Next() {
		var h Holiday
		if err := hRows.Scan(&h.Date, &h.Name, &h.Annual); err != nil {
			hRows.Close()
			return nil, err
		}
		s.Holidays = append(s.Holidays, h)
	}
	if err := hRows.Err(); err != nil {
		return nil, err
	}
	hRows.Close()
	return &s, nil
}
