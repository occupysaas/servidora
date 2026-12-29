package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	// DefaultReportLimit is the default number of grouped buckets returned.
	DefaultReportLimit = 25
	// MaxReportLimit is the hard cap on grouped buckets per report execution.
	MaxReportLimit = 100
)

// ReportSpec declares a safe, parameterized aggregation query on any table.
type ReportSpec struct {
	Table       string
	Query       string
	Aggregate   string // count, sum, avg, min, max, percent
	GroupBy     string
	Bucket      string // value, day, week, month, age
	MetricField string
	TargetQuery string
	Sort        string // value_desc, value_asc, label_asc, label_desc
	Limit       int
}

// ReportRow is one group or bucket in a report result.
type ReportRow struct {
	Key        string      `json:"key"`
	Label      string      `json:"label"`
	Count      int64       `json:"count"`
	Matched    int64       `json:"matched,omitempty"`
	Value      json.Number `json:"value"`
	Share      float64     `json:"share"`
	DrillQuery string      `json:"drillQuery,omitempty"`
}

// ReportResult is the full output of running a declarative report.
type ReportResult struct {
	Table        string      `json:"table"`
	TableLabel   string      `json:"tableLabel"`
	Aggregate    string      `json:"aggregate"`
	GroupBy      string      `json:"groupBy,omitempty"`
	GroupByLabel string      `json:"groupByLabel,omitempty"`
	Bucket       string      `json:"bucket"`
	MetricField  string      `json:"metricField,omitempty"`
	MetricLabel  string      `json:"metricLabel,omitempty"`
	TotalRecords int64       `json:"totalRecords"`
	TotalMatched int64       `json:"totalMatched,omitempty"`
	SummaryValue json.Number `json:"summaryValue"`
	TotalGroups  int64       `json:"totalGroups"`
	Truncated    bool        `json:"truncated,omitempty"`
	BaseQuery    string      `json:"baseQuery,omitempty"`
	Rows         []ReportRow `json:"rows"`
	GeneratedAt  time.Time   `json:"generatedAt"`
}

// CanReadTable says whether p can read any records of t (directly or through a
// child table that extends t).
func CanReadTable(c *tables.Catalog, t *tables.Table, p access.Person) bool {
	if t == nil {
		return false
	}
	return open(c, p)[t]
}

// NormalizeReport fills in defaults on spec without mutating the caller's copy.
func NormalizeReport(spec ReportSpec) ReportSpec {
	spec.Table = strings.TrimSpace(spec.Table)
	spec.Query = strings.TrimSpace(spec.Query)
	spec.Aggregate = strings.TrimSpace(spec.Aggregate)
	if spec.Aggregate == "" {
		spec.Aggregate = "count"
	}
	spec.GroupBy = strings.TrimSpace(spec.GroupBy)
	spec.Bucket = strings.TrimSpace(spec.Bucket)
	if spec.Bucket == "" || spec.GroupBy == "" {
		spec.Bucket = "value"
	}
	spec.MetricField = strings.TrimSpace(spec.MetricField)
	spec.TargetQuery = strings.TrimSpace(spec.TargetQuery)
	// Nothing stays that isn't used, because nobody would check who may see it.
	if spec.Aggregate != "percent" {
		spec.TargetQuery = ""
	}
	if !slices.Contains([]string{"sum", "avg", "min", "max"}, spec.Aggregate) {
		spec.MetricField = ""
	}
	spec.Sort = strings.TrimSpace(spec.Sort)
	if spec.Sort == "" {
		if spec.Bucket == "day" || spec.Bucket == "week" || spec.Bucket == "month" || spec.Bucket == "age" {
			spec.Sort = "label_asc"
		} else {
			spec.Sort = "value_desc"
		}
	}
	return spec
}

type preparedReport struct {
	spec        ReportSpec
	table       *tables.Table
	builder     *builder
	whereSQL    string
	targetSQL   string
	groupCol    column
	hasGroup    bool
	metricCol   column
	hasMetric   bool
	groupLabel  string
	metricLabel string
	now         time.Time
}

// ValidateReport checks spec against the catalog and the caller's read rights.
// It returns a 403 *httpapi.Error if the caller lacks read access to the table or
// any referenced field, or field-level validation errors in wrong.
func ValidateReport(c *tables.Catalog, spec ReportSpec, p access.Person, now time.Time) (*tables.Table, map[string]string, error) {
	prep, wrong, err := prepareReport(c, spec, p, now)
	if err != nil {
		return nil, nil, err
	}
	if len(wrong) > 0 {
		return nil, wrong, nil
	}
	return prep.table, nil, nil
}

func prepareReport(c *tables.Catalog, spec ReportSpec, p access.Person, now time.Time) (*preparedReport, map[string]string, error) {
	spec = NormalizeReport(spec)
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	wrong := map[string]string{}

	t := c.Table(spec.Table)
	if t == nil {
		wrong["table"] = "There is no such table."
		return nil, wrong, nil
	}
	if !CanReadTable(c, t, p) {
		return nil, nil, httpapi.Fail(http.StatusForbidden, "You can't read this table.")
	}

	if !slices.Contains([]string{"count", "sum", "avg", "min", "max", "percent"}, spec.Aggregate) {
		wrong["aggregate"] = "Choose count, sum, avg, min, max, or percent."
	}
	if !slices.Contains([]string{"value", "day", "week", "month", "age"}, spec.Bucket) {
		wrong["bucket"] = "Choose value, day, week, month, or age."
	}
	if !slices.Contains([]string{"value_desc", "value_asc", "label_asc", "label_desc"}, spec.Sort) {
		wrong["sort"] = "Choose value_desc, value_asc, label_asc, or label_desc."
	}
	if spec.Limit < 1 || spec.Limit > MaxReportLimit {
		wrong["limit"] = fmt.Sprintf("Enter a number from 1 to %d.", MaxReportLimit)
	}
	if len(spec.Query) > maxListQuery {
		wrong["query"] = fmt.Sprintf("Enter at most %d characters.", maxListQuery)
	}
	if len(spec.TargetQuery) > maxListQuery {
		wrong["targetQuery"] = fmt.Sprintf("Enter at most %d characters.", maxListQuery)
	}

	b := newBuilder(c, t, p)
	b.strict = true
	b.now = func() time.Time { return now }

	prep := &preparedReport{
		spec:    spec,
		table:   t,
		builder: b,
		now:     now,
	}

	if spec.Query != "" && wrong["query"] == "" {
		sql, err := b.condition1(spec.Query)
		if err != nil {
			if isForbidden(err) {
				return nil, nil, err
			}
			wrong["query"] = err.Error()
		} else {
			prep.whereSQL = sql
		}
	}

	if spec.Aggregate == "percent" {
		if spec.TargetQuery == "" {
			wrong["targetQuery"] = "Enter a condition that defines targets met."
		} else if wrong["targetQuery"] == "" {
			sql, err := b.condition1(spec.TargetQuery)
			if err != nil {
				if isForbidden(err) {
					return nil, nil, err
				}
				wrong["targetQuery"] = err.Error()
			} else {
				prep.targetSQL = sql
			}
		}
	}

	needsMetric := slices.Contains([]string{"sum", "avg", "min", "max"}, spec.Aggregate)
	if needsMetric {
		if spec.MetricField == "" {
			wrong["metricField"] = "Choose a number field for this calculation."
		} else {
			col, ok, err := b.column(spec.MetricField)
			if err != nil {
				if isForbidden(err) {
					return nil, nil, err
				}
				wrong["metricField"] = err.Error()
			} else if col.hidden {
				return nil, nil, httpapi.Fail(http.StatusForbidden, "You can't read the field "+spec.MetricField+".")
			} else if !ok {
				wrong["metricField"] = "There is no field " + spec.MetricField + "."
			} else if col.kind != tables.Number {
				wrong["metricField"] = "Choose a number field for this calculation."
			} else {
				prep.metricCol = col
				prep.hasMetric = true
				prep.metricLabel = columnLabel(spec.MetricField, col)
			}
		}
	}

	if spec.GroupBy != "" {
		col, ok, err := b.column(spec.GroupBy)
		if err != nil {
			if isForbidden(err) {
				return nil, nil, err
			}
			wrong["groupBy"] = err.Error()
		} else if col.hidden {
			return nil, nil, httpapi.Fail(http.StatusForbidden, "You can't read the field "+spec.GroupBy+".")
		} else if !ok {
			wrong["groupBy"] = "There is no field " + spec.GroupBy + "."
		} else if col.kind == tables.Journal {
			wrong["groupBy"] = "Journal fields can't be grouped."
		} else {
			prep.groupCol = col
			prep.hasGroup = true
			prep.groupLabel = columnLabel(spec.GroupBy, col)
			if spec.Bucket != "value" && col.kind != tables.Date && col.kind != tables.DateTime {
				wrong["bucket"] = "Choose a date or date-time field for time or age grouping."
			}
		}
	}

	if len(wrong) > 0 {
		return nil, wrong, nil
	}
	return prep, nil, nil
}

func isForbidden(err error) bool {
	var e *httpapi.Error
	return errors.As(err, &e) && e.Status == http.StatusForbidden
}

var standardLabels = map[string]string{
	"sys_id":         "ID",
	"sys_class_name": "Table",
	"sys_created_on": "Created",
	"sys_created_by": "Created by",
	"sys_updated_on": "Updated",
	"sys_updated_by": "Updated by",
	"sys_mod_count":  "Updates",
}

func columnLabel(name string, col column) string {
	if col.field != nil {
		return col.field.Label
	}
	if lbl, ok := standardLabels[name]; ok {
		return lbl
	}
	return name
}

// RunReport executes a safe, parameterized, access-enforced aggregation query
// inside tx. The caller is expected to set a read-only transaction and timeout.
func RunReport(ctx context.Context, tx pgx.Tx, c *tables.Catalog, spec ReportSpec, p access.Person, now time.Time) (*ReportResult, error) {
	prep, wrong, err := prepareReport(c, spec, p, now)
	if err != nil {
		return nil, err
	}
	if len(wrong) > 0 {
		return nil, httpapi.Invalid(wrong)
	}
	b := prep.builder
	where := b.permit(prep.table, "a", tables.Read)
	if prep.whereSQL != "" {
		where = "(" + where + ") AND (" + prep.whereSQL + ")"
	}
	res := &ReportResult{
		Table:        prep.table.Name,
		TableLabel:   prep.table.Label,
		Aggregate:    prep.spec.Aggregate,
		GroupBy:      prep.spec.GroupBy,
		GroupByLabel: prep.groupLabel,
		Bucket:       prep.spec.Bucket,
		MetricField:  prep.spec.MetricField,
		MetricLabel:  prep.metricLabel,
		BaseQuery:    prep.spec.Query,
		Rows:         []ReportRow{},
		GeneratedAt:  prep.now,
	}

	if !prep.hasGroup {
		return runSummaryOnly(ctx, tx, prep, where, res)
	}
	return runGrouped(ctx, tx, prep, where, res)
}

func runSummaryOnly(ctx context.Context, tx pgx.Tx, prep *preparedReport, where string, res *ReportResult) (*ReportResult, error) {
	b := prep.builder
	matchedExpr := "0::bigint"
	valExpr := "COUNT(*)::numeric"
	switch prep.spec.Aggregate {
	case "percent":
		matchedExpr = "COUNT(*) FILTER (WHERE (" + prep.targetSQL + "))::bigint"
		valExpr = "CASE WHEN COUNT(*) = 0 THEN 0 ELSE ROUND((COUNT(*) FILTER (WHERE (" + prep.targetSQL + ")))::numeric * 100.0 / COUNT(*), 1)::numeric END"
	case "sum":
		valExpr = "COALESCE(SUM(" + prep.metricCol.sql + "), 0)::numeric"
	case "avg":
		valExpr = "COALESCE(ROUND(AVG(" + prep.metricCol.sql + ")::numeric, 2), 0)::numeric"
	case "min":
		valExpr = "COALESCE(MIN(" + prep.metricCol.sql + "), 0)::numeric"
	case "max":
		valExpr = "COALESCE(MAX(" + prep.metricCol.sql + "), 0)::numeric"
	}
	sql := "SELECT COUNT(*)::bigint, " + matchedExpr + ", trim_scale(" + valExpr + ")::text" + b.from() + " WHERE " + where
	if b.err != nil {
		return nil, b.err
	}
	if err := tx.QueryRow(ctx, sql, b.args...).Scan(&res.TotalRecords, &res.TotalMatched, &res.SummaryValue); err != nil {
		return nil, mapTimeout(ctx, err)
	}
	return res, nil
}

func runGrouped(ctx context.Context, tx pgx.Tx, prep *preparedReport, where string, res *ReportResult) (*ReportResult, error) {
	b := prep.builder
	var rawKeyExpr, rawLabelExpr string
	switch prep.spec.Bucket {
	case "value":
		rawKeyExpr = prep.groupCol.value()
		rawLabelExpr = b.display(prep.groupCol)
	case "day", "week", "month":
		ts := timestampExpr(prep.groupCol)
		fmtStr := "YYYY-MM-DD"
		if prep.spec.Bucket == "month" {
			fmtStr = "YYYY-MM"
		}
		expr := fmt.Sprintf("to_char(date_trunc('%s', %s), '%s')", prep.spec.Bucket, ts, fmtStr)
		rawKeyExpr = expr
		rawLabelExpr = expr
	case "age":
		nowParam := b.arg(prep.now.Format(time.RFC3339)) + "::timestamptz"
		ts := timestamptzExpr(prep.groupCol)
		age := fmt.Sprintf("EXTRACT(EPOCH FROM (%s - %s))", nowParam, ts)
		expr := fmt.Sprintf(
			"CASE WHEN %s IS NULL THEN 'empty' WHEN %s < 0 THEN 'future' WHEN %s < 86400 THEN 'lt_24h' WHEN %s < 259200 THEN '1_3d' WHEN %s < 604800 THEN '3_7d' WHEN %s < 2592000 THEN '7_30d' ELSE 'gt_30d' END",
			prep.groupCol.sql, age, age, age, age, age,
		)
		rawKeyExpr = expr
		rawLabelExpr = expr
	}

	targetBool := "FALSE"
	if prep.spec.Aggregate == "percent" {
		targetBool = "COALESCE((" + prep.targetSQL + "), FALSE)"
	}
	metricExpr := "NULL::numeric"
	if prep.hasMetric {
		metricExpr = prep.metricCol.sql + "::numeric"
	}

	groupValExpr := "COUNT(*)::numeric"
	summaryOverExpr := "COALESCE(SUM(cnt) OVER (), 0)::numeric"
	switch prep.spec.Aggregate {
	case "percent":
		groupValExpr = "CASE WHEN COUNT(*) = 0 THEN 0 ELSE ROUND((COUNT(*) FILTER (WHERE is_match))::numeric * 100.0 / COUNT(*), 1)::numeric END"
		summaryOverExpr = "CASE WHEN SUM(cnt) OVER () = 0 THEN 0 ELSE ROUND((SUM(matched) OVER ())::numeric * 100.0 / (SUM(cnt) OVER ()), 1)::numeric END"
	case "sum":
		groupValExpr = "COALESCE(SUM(metric_val), 0)::numeric"
		summaryOverExpr = "COALESCE(SUM(m_sum) OVER (), 0)::numeric"
	case "avg":
		groupValExpr = "COALESCE(ROUND(AVG(metric_val)::numeric, 2), 0)::numeric"
		summaryOverExpr = "COALESCE(ROUND((SUM(m_sum) OVER () / NULLIF(SUM(m_cnt) OVER (), 0))::numeric, 2), 0)::numeric"
	case "min":
		groupValExpr = "COALESCE(MIN(metric_val), 0)::numeric"
		summaryOverExpr = "COALESCE(MIN(m_min) OVER (), 0)::numeric"
	case "max":
		groupValExpr = "COALESCE(MAX(metric_val), 0)::numeric"
		summaryOverExpr = "COALESCE(MAX(m_max) OVER (), 0)::numeric"
	}

	orderExpr := buildGroupOrder(prep.spec.Bucket, prep.spec.Sort)
	limitParam := b.arg(prep.spec.Limit)

	// Wrapping in base -> grouped guarantees b.display(groupCol) is evaluated once,
	// unreadable reference targets (raw_lbl IS NULL) mask raw_k to '' with zero ID leak,
	// and window functions give exact totals across all groups before LIMIT.
	sql := "WITH base AS (SELECT " + rawKeyExpr + " AS raw_k, " + rawLabelExpr + " AS raw_lbl, " + targetBool + " AS is_match, " + metricExpr + " AS metric_val" +
		b.from() + " WHERE " + where + "), " +
		"grouped AS (SELECT CASE WHEN raw_lbl IS NULL THEN '' ELSE coalesce(raw_k, '') END AS k, coalesce(raw_lbl, '') AS lbl, " +
		"COUNT(*)::bigint AS cnt, COUNT(*) FILTER (WHERE is_match)::bigint AS matched, " + groupValExpr + " AS val, " +
		"COALESCE(SUM(metric_val), 0) AS m_sum, COUNT(metric_val)::bigint AS m_cnt, " +
		"bool_or(raw_k IS NOT NULL) AS elsewhere, MIN(metric_val) AS m_min, MAX(metric_val) AS m_max " +
		"FROM base GROUP BY 1, 2) " +
		"SELECT k, lbl, cnt, matched, trim_scale(val)::text, elsewhere, " +
		"COUNT(*) OVER ()::bigint, COALESCE(SUM(cnt) OVER (), 0)::bigint, COALESCE(SUM(matched) OVER (), 0)::bigint, trim_scale(" + summaryOverExpr + ")::text" +
		" FROM grouped ORDER BY " + orderExpr + " LIMIT " + limitParam

	if b.err != nil {
		return nil, b.err
	}

	rows, err := tx.Query(ctx, sql, b.args...)
	if err != nil {
		return nil, mapTimeout(ctx, err)
	}
	defer rows.Close()

	for rows.Next() {
		var row ReportRow
		var totalGroups, totalRecords, totalMatched int64
		var summaryVal json.Number
		var hasValue bool
		if err := rows.Scan(&row.Key, &row.Label, &row.Count, &row.Matched, &row.Value, &hasValue, &totalGroups, &totalRecords, &totalMatched, &summaryVal); err != nil {
			return nil, err
		}
		res.TotalGroups = totalGroups
		res.TotalRecords = totalRecords
		res.TotalMatched = totalMatched
		res.SummaryValue = summaryVal
		// Records that point to one which p can't read are here too, and no
		// condition finds them together with the empty ones.
		if row.Key != "" || !hasValue {
			row.DrillQuery = buildDrillQuery(prep.spec.Query, prep.spec.GroupBy, prep.groupCol.kind, prep.spec.Bucket, row.Key, prep.now)
		}
		res.Rows = append(res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, mapTimeout(ctx, err)
	}

	if res.TotalRecords > 0 {
		for i := range res.Rows {
			res.Rows[i].Share = math.Round(float64(res.Rows[i].Count)*1000.0/float64(res.TotalRecords)) / 10.0
		}
	}
	res.Truncated = res.TotalGroups > int64(len(res.Rows))
	return res, nil
}

func timestampExpr(col column) string {
	if col.kind == tables.Date {
		return col.sql + "::timestamp"
	}
	return "(" + col.sql + " AT TIME ZONE 'UTC')"
}

func timestamptzExpr(col column) string {
	if col.kind == tables.Date {
		return "(" + col.sql + "::timestamp AT TIME ZONE 'UTC')"
	}
	return col.sql
}

func buildGroupOrder(bucket, sort string) string {
	if bucket == "age" && (sort == "label_asc" || sort == "label_desc") {
		rank := "CASE k WHEN 'lt_24h' THEN 1 WHEN '1_3d' THEN 2 WHEN '3_7d' THEN 3 WHEN '7_30d' THEN 4 WHEN 'gt_30d' THEN 5 WHEN 'future' THEN 6 ELSE 7 END"
		if sort == "label_desc" {
			return rank + " DESC"
		}
		return rank + " ASC"
	}
	switch sort {
	case "value_asc":
		return "val ASC, cnt ASC, (k = '') ASC, lbl ASC, k ASC"
	case "label_asc":
		return "(k = '') ASC, lbl ASC, k ASC"
	case "label_desc":
		return "(k = '') ASC, lbl DESC, k DESC"
	default:
		return "val DESC, cnt DESC, (k = '') ASC, lbl ASC, k ASC"
	}
}

func buildDrillQuery(base, field string, kind tables.Type, bucket, key string, now time.Time) string {
	// Some values can't be written in a query, or would mean something else there.
	if field == "" || strings.Contains(key, "^") || strings.HasPrefix(key, "javascript:") || strings.TrimSpace(key) != key {
		return ""
	}
	var extra string
	switch bucket {
	case "value":
		if key == "" {
			extra = field + "ISEMPTY"
		} else {
			extra = field + "=" + key
		}
	case "day":
		if key == "" {
			extra = field + "ISEMPTY"
		} else if kind == tables.Date {
			extra = field + "=" + key
		} else {
			extra = field + ">=" + key + " 00:00:00^" + field + "<=" + key + " 23:59:59"
		}
	case "week":
		if key == "" {
			extra = field + "ISEMPTY"
		} else if t, err := time.Parse(time.DateOnly, key); err == nil {
			end := t.AddDate(0, 0, 6).Format(time.DateOnly)
			if kind == tables.Date {
				extra = field + ">=" + key + "^" + field + "<=" + end
			} else {
				extra = field + ">=" + key + " 00:00:00^" + field + "<=" + end + " 23:59:59"
			}
		}
	case "month":
		if key == "" {
			extra = field + "ISEMPTY"
		} else if t, err := time.Parse("2006-01", key); err == nil {
			start := t.Format(time.DateOnly)
			end := t.AddDate(0, 1, -1).Format(time.DateOnly)
			if kind == tables.Date {
				extra = field + ">=" + start + "^" + field + "<=" + end
			} else {
				extra = field + ">=" + start + " 00:00:00^" + field + "<=" + end + " 23:59:59"
			}
		}
	case "age":
		fmtTime := func(t time.Time) string {
			if kind == tables.Date {
				return t.UTC().Format(time.DateOnly)
			}
			return t.UTC().Format(dateTimeLayout)
		}
		switch key {
		case "empty":
			extra = field + "ISEMPTY"
		case "future":
			extra = field + ">" + fmtTime(now)
		case "lt_24h":
			extra = field + ">" + fmtTime(now.Add(-24*time.Hour)) + "^" + field + "<=" + fmtTime(now)
		case "1_3d":
			extra = field + ">" + fmtTime(now.Add(-72*time.Hour)) + "^" + field + "<=" + fmtTime(now.Add(-24*time.Hour))
		case "3_7d":
			extra = field + ">" + fmtTime(now.Add(-7*24*time.Hour)) + "^" + field + "<=" + fmtTime(now.Add(-72*time.Hour))
		case "7_30d":
			extra = field + ">" + fmtTime(now.Add(-30*24*time.Hour)) + "^" + field + "<=" + fmtTime(now.Add(-7*24*time.Hour))
		case "gt_30d":
			extra = field + "<=" + fmtTime(now.Add(-30*24*time.Hour))
		}
	}
	if extra == "" {
		return ""
	}
	all := combineEncodedQuery(base, extra)
	if _, err := parse(all); err != nil || len(all) > maxListQuery {
		return "" // A long filter can leave no room for another condition.
	}
	return all
}

func combineEncodedQuery(base, extra string) string {
	if base == "" {
		return extra
	}
	if extra == "" {
		return base
	}
	parts := strings.Split(base, "^NQ")
	for i := range parts {
		parts[i] = parts[i] + "^" + extra
	}
	return strings.Join(parts, "^NQ")
}

func mapTimeout(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" && ctx.Err() == nil {
		return httpapi.Fail(http.StatusServiceUnavailable, "The report took too long. Add a filter to narrow the records.")
	}
	return err
}
