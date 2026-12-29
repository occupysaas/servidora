// Package reports provides declarative reports, dashboards, and CSV export
// built on Servidora's table engine and access rules.
package reports

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxReports     = 100 // personal per user, or shared across site
	maxDashboards  = 50  // personal per user, or shared across site
	maxWidgets     = 20  // widgets on a single dashboard
	maxName        = 100
	maxDescription = 300
	queryTimeout   = 10 * time.Second
)

var (
	errNoReport    = httpapi.Fail(http.StatusNotFound, "There is no such report.")
	errNoDashboard = httpapi.Fail(http.StatusNotFound, "There is no such dashboard.")
)

// Service runs reports and manages saved reports and dashboards.
type Service struct {
	DB     *pgxpool.Pool
	Tables *tables.Service
	Auth   *auth.Service
	// Now overrides time.Now for deterministic age and relative-date calculations.
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Report is a saved declarative report.
type Report struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Table       string `json:"table"`
	TableLabel  string `json:"tableLabel,omitempty"`
	Query       string `json:"query,omitempty"`
	ChartType   string `json:"chartType"`
	Aggregate   string `json:"aggregate"`
	GroupBy     string `json:"groupBy,omitempty"`
	Bucket      string `json:"bucket"`
	MetricField string `json:"metricField,omitempty"`
	TargetQuery string `json:"targetQuery,omitempty"`
	Sort        string `json:"sort"`
	Limit       *int   `json:"limit"` // nothing means the default
	Shared      bool   `json:"shared"`
	CanEdit     bool   `json:"canEdit"`
}

// RunRequest describes an ad-hoc report execution or CSV export.
type RunRequest struct {
	Name        string `json:"name,omitempty"`
	Table       string `json:"table"`
	Query       string `json:"query,omitempty"`
	ChartType   string `json:"chartType,omitempty"`
	Aggregate   string `json:"aggregate,omitempty"`
	GroupBy     string `json:"groupBy,omitempty"`
	Bucket      string `json:"bucket,omitempty"`
	MetricField string `json:"metricField,omitempty"`
	TargetQuery string `json:"targetQuery,omitempty"`
	Sort        string `json:"sort,omitempty"`
	Limit       *int   `json:"limit,omitempty"`
}

// Widget places a saved report on a dashboard.
type Widget struct {
	ID         string `json:"id,omitempty"`
	ReportID   string `json:"reportId"`
	ReportName string `json:"reportName,omitempty"`
	Table      string `json:"table,omitempty"`
	ChartType  string `json:"chartType,omitempty"`
	Title      string `json:"title,omitempty"`
	Width      int    `json:"width"`
	Position   int    `json:"position"`
}

// Dashboard is a saved collection of report widgets.
type Dashboard struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	IsDefault   bool     `json:"isDefault"`
	Shared      bool     `json:"shared"`
	CanEdit     bool     `json:"canEdit"`
	Widgets     []Widget `json:"widgets"`
}

// WidgetResult holds the evaluated output of one dashboard widget.
type WidgetResult struct {
	Widget Widget `json:"widget"`
	// Report is missing if the viewer can't read what it is about.
	Report    *Report               `json:"report,omitempty"`
	Result    *records.ReportResult `json:"result,omitempty"`
	Forbidden bool                  `json:"forbidden,omitempty"`
	Error     string                `json:"error,omitempty"`
}

// DashboardRunResult is the snapshot evaluation of an entire dashboard.
type DashboardRunResult struct {
	Dashboard   Dashboard      `json:"dashboard"`
	Widgets     []WidgetResult `json:"widgets"`
	GeneratedAt time.Time      `json:"generatedAt"`
}

func limitOf(limit *int) int {
	if limit == nil {
		return records.DefaultReportLimit
	}
	return *limit
}

func (r Report) spec() records.ReportSpec {
	return records.ReportSpec{
		Table:       r.Table,
		Query:       r.Query,
		Aggregate:   r.Aggregate,
		GroupBy:     r.GroupBy,
		Bucket:      r.Bucket,
		MetricField: r.MetricField,
		TargetQuery: r.TargetQuery,
		Sort:        r.Sort,
		Limit:       limitOf(r.Limit),
	}
}

func (r RunRequest) spec() records.ReportSpec {
	return records.ReportSpec{
		Table:       r.Table,
		Query:       r.Query,
		Aggregate:   r.Aggregate,
		GroupBy:     r.GroupBy,
		Bucket:      r.Bucket,
		MetricField: r.MetricField,
		TargetQuery: r.TargetQuery,
		Sort:        r.Sort,
		Limit:       limitOf(r.Limit),
	}
}

func normalizeChartType(chartType string, hasGroup bool) string {
	chartType = strings.TrimSpace(chartType)
	if chartType == "" {
		if hasGroup {
			return "bar"
		}
		return "number"
	}
	return chartType
}

func (s *Service) validateReport(c *tables.Catalog, r Report, p access.Person) (*tables.Table, Report, error) {
	if r.Shared && !p.Administrator {
		return nil, r, httpapi.Fail(http.StatusForbidden, "Only administrators can change shared reports.")
	}
	wrong := map[string]string{}
	r.Name = strings.TrimSpace(r.Name)
	r.Description = strings.TrimSpace(r.Description)
	if n := utf8.RuneCountInString(r.Name); n == 0 || n > maxName {
		wrong["name"] = fmt.Sprintf("Enter 1 to %d characters.", maxName)
	}
	if utf8.RuneCountInString(r.Description) > maxDescription {
		wrong["description"] = fmt.Sprintf("Enter at most %d characters.", maxDescription)
	}
	spec := records.NormalizeReport(r.spec())
	r.Table = spec.Table
	r.Query = spec.Query
	r.Aggregate = spec.Aggregate
	r.GroupBy = spec.GroupBy
	r.Bucket = spec.Bucket
	r.MetricField = spec.MetricField
	r.TargetQuery = spec.TargetQuery
	r.Sort = spec.Sort
	r.Limit = &spec.Limit
	r.ChartType = normalizeChartType(r.ChartType, r.GroupBy != "")
	if !slices.Contains([]string{"number", "bar", "line", "donut", "table"}, r.ChartType) {
		wrong["chartType"] = "Choose number, bar, line, donut, or table."
	}

	t, specWrong, err := records.ValidateReport(c, spec, p, s.now())
	if err != nil {
		return nil, r, err
	}
	for k, v := range specWrong {
		wrong[k] = v
	}
	if len(wrong) > 0 {
		return nil, r, httpapi.Invalid(wrong)
	}
	r.TableLabel = t.Label
	r.CanEdit = !r.Shared || p.Administrator
	return t, r, nil
}

func ownerID(shared bool, p access.Person) *string {
	if shared {
		return nil
	}
	return &p.ID
}

func checkReportRoom(ctx context.Context, tx pgx.Tx, shared bool, p access.Person) error {
	owner := ownerID(shared, p)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('saved_reports' || coalesce($1::text, ''), 0))", owner); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM saved_reports WHERE user_id IS NOT DISTINCT FROM $1::text::uuid", owner).Scan(&count); err != nil {
		return err
	}
	if count >= maxReports {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("There can't be more than %d reports. Delete one first.", maxReports))
	}
	return nil
}

// lockDashboards lets one change after the other at a person's dashboards, and at
// the shared ones. Always in this order, and before any of them is locked itself.
func lockDashboards(ctx context.Context, tx pgx.Tx, p access.Person) error {
	owners := []string{p.ID}
	if p.Administrator {
		owners = append(owners, "")
	}
	for _, owner := range owners {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('dashboards' || $1::text, 0))", owner); err != nil {
			return err
		}
	}
	return nil
}

// checkDashboardRoom needs lockDashboards.
func checkDashboardRoom(ctx context.Context, tx pgx.Tx, shared bool, p access.Person) error {
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM dashboards WHERE user_id IS NOT DISTINCT FROM $1::text::uuid", ownerID(shared, p)).Scan(&count); err != nil {
		return err
	}
	if count >= maxDashboards {
		return httpapi.Fail(http.StatusConflict, fmt.Sprintf("There can't be more than %d dashboards. Delete one first.", maxDashboards))
	}
	return nil
}

// mayRead says whether p may know what a report asks for. Its filter alone can
// tell what a field contains. rep is theirs or shared.
func (s *Service) mayRead(c *tables.Catalog, rep Report, p access.Person) bool {
	if !rep.Shared {
		return true // They wrote it. Running it is another matter.
	}
	_, wrong, err := records.ValidateReport(c, rep.spec(), p, s.now())
	return err == nil && (len(wrong) == 0 || p.Administrator)
}

// limitTime ends the next queries of tx after some time.
func limitTime(ctx context.Context, tx pgx.Tx, d time.Duration) error {
	_, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", strconv.FormatInt(max(1, d.Milliseconds()), 10))
	return err
}

func (s *Service) runAggregate(ctx context.Context, c *tables.Catalog, spec records.ReportSpec, p access.Person) (*records.ReportResult, error) {
	var res *records.ReportResult
	err := pgx.BeginTxFunc(ctx, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := limitTime(ctx, tx, queryTimeout); err != nil {
			return err
		}
		var err error
		res, err = records.RunReport(ctx, tx, c, spec, p, s.now())
		return err
	})
	return res, err
}

func isForbiddenErr(err error) bool {
	var e *httpapi.Error
	return errors.As(err, &e) && e.Status == http.StatusForbidden
}
