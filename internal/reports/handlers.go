package reports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

// Routes registers all report and dashboard endpoints on mux.
func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+auth.Path+"/reports", s.withPerson(s.listReports))
	mux.HandleFunc("POST "+auth.Path+"/reports", s.withPerson(s.createReport))
	mux.HandleFunc("POST "+auth.Path+"/reports/run", s.withPerson(s.runAdHoc))
	mux.HandleFunc("POST "+auth.Path+"/reports/export", s.withPerson(s.exportAdHoc))
	mux.HandleFunc("GET "+auth.Path+"/reports/{id}", s.withPerson(s.getReport))
	mux.HandleFunc("PUT "+auth.Path+"/reports/{id}", s.withPerson(s.updateReport))
	mux.HandleFunc("DELETE "+auth.Path+"/reports/{id}", s.withPerson(s.deleteReport))
	mux.HandleFunc("GET "+auth.Path+"/reports/{id}/run", s.withPerson(s.runSavedReport))
	mux.HandleFunc("GET "+auth.Path+"/reports/{id}/export", s.withPerson(s.exportSavedReport))

	mux.HandleFunc("GET "+auth.Path+"/dashboards", s.withPerson(s.listDashboards))
	mux.HandleFunc("POST "+auth.Path+"/dashboards", s.withPerson(s.createDashboard))
	mux.HandleFunc("GET "+auth.Path+"/dashboards/{id}", s.withPerson(s.getDashboard))
	mux.HandleFunc("PUT "+auth.Path+"/dashboards/{id}", s.withPerson(s.updateDashboard))
	mux.HandleFunc("DELETE "+auth.Path+"/dashboards/{id}", s.withPerson(s.deleteDashboard))
	mux.HandleFunc("GET "+auth.Path+"/dashboards/{id}/run", s.withPerson(s.runDashboard))
}

func (s *Service) withPerson(h func(http.ResponseWriter, *http.Request, access.Person) error) http.HandlerFunc {
	return s.Auth.Require(func(w http.ResponseWriter, r *http.Request, u auth.User) error {
		p, err := access.Load(r.Context(), s.DB, u)
		if err != nil {
			return err
		}
		return h(w, r, p)
	})
}

func scanReport(row pgx.Row, c *tables.Catalog, p access.Person) (Report, int, error) {
	var r Report
	var tableID int
	err := row.Scan(
		&r.ID, &r.Name, &r.Description, &tableID, &r.Query, &r.ChartType,
		&r.Aggregate, &r.GroupBy, &r.Bucket, &r.MetricField, &r.TargetQuery,
		&r.Sort, &r.Limit, &r.Shared,
	)
	if err != nil {
		return r, 0, err
	}
	if t := c.OfID(tableID); t != nil {
		r.Table = t.Name
		r.TableLabel = t.Label
	}
	r.CanEdit = !r.Shared || p.Administrator
	return r, tableID, nil
}

const reportSelectCols = `replace(r.id::text, '-', ''), r.name, r.description, r.table_id, r.query, r.chart_type,
	r.aggregate, r.group_by, r.bucket, r.metric_field, r.target_query, r.sort, r.row_limit, r.user_id IS NULL`

func (s *Service) listReports(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	tableFilter := strings.TrimSpace(r.URL.Query().Get("table"))
	rows, err := s.DB.Query(r.Context(), `SELECT `+reportSelectCols+`
		FROM saved_reports r
		WHERE r.user_id IS NULL OR r.user_id = $1::uuid
		ORDER BY r.user_id IS NOT NULL, lower(r.name), r.id`, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()

	list := []Report{}
	for rows.Next() {
		rep, tableID, err := scanReport(rows, c, p)
		if err != nil {
			return err
		}
		if c.OfID(tableID) == nil || !s.mayRead(c, rep, p) {
			continue
		}
		if tableFilter != "" && rep.Table != tableFilter {
			continue
		}
		list = append(list, rep)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"reports": list})
	return nil
}

func (s *Service) loadVisibleReport(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person, lock string) (Report, error) {
	if !records.IsID(id) {
		return Report{}, errNoReport
	}
	row := tx.QueryRow(ctx, `SELECT `+reportSelectCols+`
		FROM saved_reports r
		WHERE r.id = $1::uuid AND (r.user_id IS NULL OR r.user_id = $2::uuid)`+lock, id, p.ID)
	rep, _, err := scanReport(row, c, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return rep, errNoReport
	}
	return rep, err
}

func (s *Service) getReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var rep Report
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		rep, err = s.loadVisibleReport(r.Context(), tx, c, r.PathValue("id"), p, "")
		return err
	})
	if err != nil {
		return err
	}
	if !s.mayRead(c, rep, p) {
		return httpapi.Fail(http.StatusForbidden, "You can't read everything that this report is about.")
	}
	httpapi.JSON(w, http.StatusOK, rep)
	return nil
}

func (s *Service) createReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[Report](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t, rep, err := s.validateReport(c, in, p)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		if err := checkReportRoom(r.Context(), tx, rep.Shared, p); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(), `INSERT INTO saved_reports (
				user_id, name, description, table_id, query, chart_type, aggregate,
				group_by, bucket, metric_field, target_query, sort, row_limit
			) VALUES ($1::text::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING replace(id::text, '-', '')`,
			ownerID(rep.Shared, p), rep.Name, rep.Description, t.ID, rep.Query, rep.ChartType,
			rep.Aggregate, rep.GroupBy, rep.Bucket, rep.MetricField, rep.TargetQuery, rep.Sort, rep.Limit,
		).Scan(&rep.ID)
		if err != nil {
			return err
		}
		if rep.Shared {
			return history.Log(r.Context(), tx, p.Email, history.ReportChanged, rep.Table, rep.ID, map[string]any{
				"name": rep.Name,
				"new":  rep,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, rep)
	return nil
}

func (s *Service) updateReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[Report](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	t, rep, err := s.validateReport(c, in, p)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoReport
	}
	rep.ID = id
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		was, err := s.loadVisibleReport(r.Context(), tx, c, id, p, " FOR UPDATE")
		if err != nil {
			return err
		}
		if was.Shared && !p.Administrator {
			return httpapi.Fail(http.StatusForbidden, "Only administrators can change shared reports.")
		}
		if was.Shared && !rep.Shared {
			// Ensure a shared dashboard doesn't reference a report being made personal.
			var usedByShared bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS (
				SELECT 1 FROM dashboard_widgets w
				JOIN dashboards d ON d.id = w.dashboard_id
				WHERE w.report_id = $1::uuid AND d.user_id IS NULL
			)`, id).Scan(&usedByShared); err != nil {
				return err
			}
			if usedByShared {
				return httpapi.Fail(http.StatusConflict, "Remove this report from shared dashboards before making it personal.")
			}
		}
		if was.Shared != rep.Shared {
			if err := checkReportRoom(r.Context(), tx, rep.Shared, p); err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(), `UPDATE saved_reports
			SET user_id = $2::text::uuid, name = $3, description = $4, table_id = $5, query = $6,
				chart_type = $7, aggregate = $8, group_by = $9, bucket = $10, metric_field = $11,
				target_query = $12, sort = $13, row_limit = $14, updated_at = date_trunc('second', now())
			WHERE id = $1::uuid`,
			id, ownerID(rep.Shared, p), rep.Name, rep.Description, t.ID, rep.Query,
			rep.ChartType, rep.Aggregate, rep.GroupBy, rep.Bucket, rep.MetricField,
			rep.TargetQuery, rep.Sort, rep.Limit,
		)
		if err != nil {
			return err
		}
		if was.Shared || rep.Shared {
			return history.Log(r.Context(), tx, p.Email, history.ReportChanged, rep.Table, id, map[string]any{
				"name": rep.Name,
				"old":  was,
				"new":  rep,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, rep)
	return nil
}

func (s *Service) deleteReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoReport
	}
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		was, err := s.loadVisibleReport(r.Context(), tx, c, id, p, " FOR UPDATE")
		if err != nil {
			return err
		}
		if was.Shared && !p.Administrator {
			return httpapi.Fail(http.StatusForbidden, "Only administrators can change shared reports.")
		}
		if _, err := tx.Exec(r.Context(), "DELETE FROM saved_reports WHERE id = $1::uuid", id); err != nil {
			return err
		}
		if was.Shared {
			return history.Log(r.Context(), tx, p.Email, history.ReportChanged, was.Table, id, map[string]any{
				"name": was.Name,
				"old":  was,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) runAdHoc(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[RunRequest](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	res, err := s.runAggregate(r.Context(), c, in.spec(), p)
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, res)
	return nil
}

func (s *Service) runSavedReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var rep Report
	var res *records.ReportResult
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := limitTime(r.Context(), tx, queryTimeout); err != nil {
			return err
		}
		var err error
		rep, err = s.loadVisibleReport(r.Context(), tx, c, r.PathValue("id"), p, "")
		if err != nil {
			return err
		}
		res, err = records.RunReport(r.Context(), tx, c, rep.spec(), p, s.now())
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"report": rep, "result": res})
	return nil
}

func writeCSV(w http.ResponseWriter, name string, res *records.ReportResult) error {
	data, err := ExportCSV(res)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, SafeFilename(name)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

func (s *Service) exportAdHoc(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[RunRequest](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	res, err := s.runAggregate(r.Context(), c, in.spec(), p)
	if err != nil {
		return err
	}
	name := in.Name
	if name == "" {
		name = res.Table
	}
	return writeCSV(w, name, res)
}

func (s *Service) exportSavedReport(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var rep Report
	var res *records.ReportResult
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := limitTime(r.Context(), tx, queryTimeout); err != nil {
			return err
		}
		var err error
		rep, err = s.loadVisibleReport(r.Context(), tx, c, r.PathValue("id"), p, "")
		if err != nil {
			return err
		}
		res, err = records.RunReport(r.Context(), tx, c, rep.spec(), p, s.now())
		return err
	})
	if err != nil {
		return err
	}
	return writeCSV(w, rep.Name, res)
}

// --- Dashboards ---

// readable has the reports among ids that p may know about.
func (s *Service) readable(ctx context.Context, tx pgx.Tx, c *tables.Catalog, ids []string, p access.Person) (map[string]Report, error) {
	found := map[string]Report{}
	rows, err := tx.Query(ctx, `SELECT `+reportSelectCols+`
		FROM saved_reports r
		WHERE r.id = ANY($1::text[]::uuid[]) AND (r.user_id IS NULL OR r.user_id = $2::uuid)`, ids, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		rep, _, err := scanReport(rows, c, p)
		if err != nil {
			return nil, err
		}
		if s.mayRead(c, rep, p) {
			found[rep.ID] = rep
		}
	}
	return found, rows.Err()
}

// loadWidgets has the widgets of dashboards. Of a report that p can't read, or that
// became someone's own, only the place remains.
func (s *Service) loadWidgets(ctx context.Context, tx pgx.Tx, c *tables.Catalog, ids []string, p access.Person) (map[string][]Widget, error) {
	byDash := map[string][]Widget{}
	rows, err := tx.Query(ctx, `SELECT replace(dashboard_id::text, '-', ''), replace(id::text, '-', ''),
			replace(report_id::text, '-', ''), title, width, position
		FROM dashboard_widgets
		WHERE dashboard_id = ANY($1::text[]::uuid[])
		ORDER BY position, id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reportIDs := []string{}
	for rows.Next() {
		var dashID string
		var w Widget
		if err := rows.Scan(&dashID, &w.ID, &w.ReportID, &w.Title, &w.Width, &w.Position); err != nil {
			return nil, err
		}
		byDash[dashID] = append(byDash[dashID], w)
		reportIDs = append(reportIDs, w.ReportID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	known, err := s.readable(ctx, tx, c, reportIDs, p)
	if err != nil {
		return nil, err
	}
	for _, widgets := range byDash {
		for i := range widgets {
			if rep, ok := known[widgets[i].ReportID]; ok {
				widgets[i].ReportName, widgets[i].Table, widgets[i].ChartType = rep.Name, rep.Table, rep.ChartType
			}
		}
	}
	return byDash, nil
}

func (s *Service) listDashboards(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	list := []Dashboard{}
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT replace(id::text, '-', ''), name, description, is_default, user_id IS NULL
			FROM dashboards
			WHERE user_id IS NULL OR user_id = $1::uuid
			ORDER BY is_default DESC, is_default = (user_id IS NULL), lower(name), id`, p.ID)
		if err != nil {
			return err
		}
		ids := []string{}
		for rows.Next() {
			var d Dashboard
			d.Widgets = []Widget{}
			if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.IsDefault, &d.Shared); err != nil {
				rows.Close()
				return err
			}
			d.CanEdit = !d.Shared || p.Administrator
			ids = append(ids, d.ID)
			list = append(list, d)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()

		byDash, err := s.loadWidgets(r.Context(), tx, c, ids, p)
		if err != nil {
			return err
		}
		for i := range list {
			if ws := byDash[list[i].ID]; ws != nil {
				list[i].Widgets = ws
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{"dashboards": list})
	return nil
}

func (s *Service) loadVisibleDashboard(ctx context.Context, tx pgx.Tx, c *tables.Catalog, id string, p access.Person, forUpdate bool) (Dashboard, error) {
	if !records.IsID(id) {
		return Dashboard{}, errNoDashboard
	}
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	var d Dashboard
	d.Widgets = []Widget{}
	err := tx.QueryRow(ctx, `SELECT replace(id::text, '-', ''), name, description, is_default, user_id IS NULL
		FROM dashboards
		WHERE id = $1::uuid AND (user_id IS NULL OR user_id = $2::uuid)`+lock, id, p.ID).
		Scan(&d.ID, &d.Name, &d.Description, &d.IsDefault, &d.Shared)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errNoDashboard
	}
	if err != nil {
		return d, err
	}
	d.CanEdit = !d.Shared || p.Administrator
	byDash, err := s.loadWidgets(ctx, tx, c, []string{d.ID}, p)
	if err != nil {
		return d, err
	}
	if ws := byDash[d.ID]; ws != nil {
		d.Widgets = ws
	}
	return d, nil
}

func (s *Service) getDashboard(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var d Dashboard
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		d, err = s.loadVisibleDashboard(r.Context(), tx, c, r.PathValue("id"), p, false)
		return err
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Service) validateDashboard(ctx context.Context, tx pgx.Tx, c *tables.Catalog, d Dashboard, p access.Person) (Dashboard, error) {
	if d.Shared && !p.Administrator {
		return d, httpapi.Fail(http.StatusForbidden, "Only administrators can change shared dashboards.")
	}
	wrong := map[string]string{}
	d.Name = strings.TrimSpace(d.Name)
	d.Description = strings.TrimSpace(d.Description)
	if n := utf8.RuneCountInString(d.Name); n == 0 || n > maxName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxName)
	}
	if utf8.RuneCountInString(d.Description) > maxDescription {
		wrong["description"] = fmt.Sprintf("Enter at most %d characters.", maxDescription)
	}
	if len(d.Widgets) > maxWidgets {
		wrong["widgets"] = fmt.Sprintf("Add at most %d widgets to a dashboard.", maxWidgets)
		return d, httpapi.Invalid(wrong)
	}
	if d.Widgets == nil {
		d.Widgets = []Widget{}
	}
	for i := range d.Widgets {
		w := &d.Widgets[i]
		w.Title = strings.TrimSpace(w.Title)
		if utf8.RuneCountInString(w.Title) > maxName {
			wrong[fmt.Sprintf("widgets.%d.title", i)] = fmt.Sprintf("Enter at most %d characters.", maxName)
		}
		if w.Width == 0 {
			w.Width = 1
		}
		if !slices.Contains([]int{1, 2}, w.Width) {
			wrong[fmt.Sprintf("widgets.%d.width", i)] = "Choose width 1 or 2."
		}
		if !records.IsID(w.ReportID) {
			wrong[fmt.Sprintf("widgets.%d.reportId", i)] = "Choose a saved report."
			continue
		}
		// Until this is saved, nobody can make the report personal.
		rep, err := s.loadVisibleReport(ctx, tx, c, w.ReportID, p, " FOR KEY SHARE")
		if err != nil && !errors.Is(err, errNoReport) {
			return d, err
		}
		if err != nil || !s.mayRead(c, rep, p) {
			wrong[fmt.Sprintf("widgets.%d.reportId", i)] = "There is no such report."
			continue
		}
		if d.Shared && !rep.Shared {
			wrong[fmt.Sprintf("widgets.%d.reportId", i)] = "Shared dashboards can only use shared reports."
			continue
		}
		w.ReportName = rep.Name
		w.Table = rep.Table
		w.ChartType = rep.ChartType
		w.Position = i + 1
	}
	if len(wrong) > 0 {
		return d, httpapi.Invalid(wrong)
	}
	d.CanEdit = !d.Shared || p.Administrator
	return d, nil
}

func saveWidgets(ctx context.Context, tx pgx.Tx, dashID string, widgets []Widget) ([]Widget, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM dashboard_widgets WHERE dashboard_id = $1::uuid", dashID); err != nil {
		return nil, err
	}
	out := make([]Widget, 0, len(widgets))
	for i, w := range widgets {
		w.Position = i + 1
		if err := tx.QueryRow(ctx, `INSERT INTO dashboard_widgets (dashboard_id, report_id, title, width, position)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5) RETURNING replace(id::text, '-', '')`,
			dashID, w.ReportID, w.Title, w.Width, w.Position).Scan(&w.ID); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

func (s *Service) createDashboard(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[Dashboard](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	var d Dashboard
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		err := lockDashboards(r.Context(), tx, p)
		if err != nil {
			return err
		}
		d, err = s.validateDashboard(r.Context(), tx, c, in, p)
		if err != nil {
			return err
		}
		if err := checkDashboardRoom(r.Context(), tx, d.Shared, p); err != nil {
			return err
		}
		owner := ownerID(d.Shared, p)
		if d.IsDefault {
			if _, err := tx.Exec(r.Context(), "UPDATE dashboards SET is_default = false WHERE user_id IS NOT DISTINCT FROM $1::text::uuid AND is_default", owner); err != nil {
				return err
			}
		}
		if err := tx.QueryRow(r.Context(), `INSERT INTO dashboards (user_id, name, description, is_default)
			VALUES ($1::text::uuid, $2, $3, $4) RETURNING replace(id::text, '-', '')`,
			owner, d.Name, d.Description, d.IsDefault).Scan(&d.ID); err != nil {
			return err
		}
		d.Widgets, err = saveWidgets(r.Context(), tx, d.ID, d.Widgets)
		if err != nil {
			return err
		}
		if d.Shared {
			return history.Log(r.Context(), tx, p.Email, history.DashboardChanged, "dashboards", d.ID, map[string]any{
				"name": d.Name,
				"new":  d,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusCreated, d)
	return nil
}

func (s *Service) updateDashboard(w http.ResponseWriter, r *http.Request, p access.Person) error {
	in, err := httpapi.Read[Dashboard](w, r)
	if err != nil {
		return err
	}
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoDashboard
	}
	var d Dashboard
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		if err := lockDashboards(r.Context(), tx, p); err != nil {
			return err
		}
		was, err := s.loadVisibleDashboard(r.Context(), tx, c, id, p, true)
		if err != nil {
			return err
		}
		if was.Shared && !p.Administrator {
			return httpapi.Fail(http.StatusForbidden, "Only administrators can change shared dashboards.")
		}
		d, err = s.validateDashboard(r.Context(), tx, c, in, p)
		if err != nil {
			return err
		}
		if was.Shared != d.Shared {
			if err := checkDashboardRoom(r.Context(), tx, d.Shared, p); err != nil {
				return err
			}
		}
		d.ID = id
		owner := ownerID(d.Shared, p)
		if d.IsDefault {
			if _, err := tx.Exec(r.Context(), "UPDATE dashboards SET is_default = false WHERE user_id IS NOT DISTINCT FROM $1::text::uuid AND id <> $2::uuid AND is_default", owner, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(r.Context(), `UPDATE dashboards
			SET user_id = $2::text::uuid, name = $3, description = $4, is_default = $5, updated_at = date_trunc('second', now())
			WHERE id = $1::uuid`, id, owner, d.Name, d.Description, d.IsDefault); err != nil {
			return err
		}
		d.Widgets, err = saveWidgets(r.Context(), tx, id, d.Widgets)
		if err != nil {
			return err
		}
		if was.Shared || d.Shared {
			return history.Log(r.Context(), tx, p.Email, history.DashboardChanged, "dashboards", id, map[string]any{
				"name": d.Name,
				"old":  was,
				"new":  d,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, d)
	return nil
}

func (s *Service) deleteDashboard(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	if !records.IsID(id) {
		return errNoDashboard
	}
	err = pgx.BeginFunc(r.Context(), s.DB, func(tx pgx.Tx) error {
		was, err := s.loadVisibleDashboard(r.Context(), tx, c, id, p, true)
		if err != nil {
			return err
		}
		if was.Shared && !p.Administrator {
			return httpapi.Fail(http.StatusForbidden, "Only administrators can change shared dashboards.")
		}
		if _, err := tx.Exec(r.Context(), "DELETE FROM dashboards WHERE id = $1::uuid", id); err != nil {
			return err
		}
		if was.Shared {
			return history.Log(r.Context(), tx, p.Email, history.DashboardChanged, "dashboards", id, map[string]any{
				"name": was.Name,
				"old":  was,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) runDashboard(w http.ResponseWriter, r *http.Request, p access.Person) error {
	c, err := s.Tables.Load(r.Context())
	if err != nil {
		return err
	}
	now := s.now()
	out := DashboardRunResult{Widgets: []WidgetResult{}, GeneratedAt: now}
	err = pgx.BeginTxFunc(r.Context(), s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := limitTime(r.Context(), tx, queryTimeout); err != nil {
			return err
		}
		dash, err := s.loadVisibleDashboard(r.Context(), tx, c, r.PathValue("id"), p, false)
		if err != nil {
			return err
		}
		out.Dashboard = dash
		if len(dash.Widgets) == 0 {
			return nil
		}
		reportIDs := make([]string, 0, len(dash.Widgets))
		for _, w := range dash.Widgets {
			reportIDs = append(reportIDs, w.ReportID)
		}
		known, err := s.readable(r.Context(), tx, c, reportIDs, p)
		if err != nil {
			return err
		}
		// All of them together may take as long as one report alone.
		end := time.Now().Add(queryTimeout)
		for _, widget := range dash.Widgets {
			rep, ok := known[widget.ReportID]
			if !ok {
				out.Widgets = append(out.Widgets, WidgetResult{Widget: widget, Forbidden: true})
				continue
			}
			if err := limitTime(r.Context(), tx, time.Until(end)); err != nil {
				return err
			}
			res, err := records.RunReport(r.Context(), tx, c, rep.spec(), p, now)
			if err != nil {
				if isForbiddenErr(err) {
					out.Widgets = append(out.Widgets, WidgetResult{Widget: widget, Forbidden: true})
					continue
				}
				var known *httpapi.Error
				if errors.As(err, &known) && known.Status == http.StatusBadRequest {
					out.Widgets = append(out.Widgets, WidgetResult{Widget: widget, Report: &rep, Error: known.Message})
					continue
				}
				return err
			}
			out.Widgets = append(out.Widgets, WidgetResult{Widget: widget, Report: &rep, Result: res})
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpapi.JSON(w, http.StatusOK, out)
	return nil
}
