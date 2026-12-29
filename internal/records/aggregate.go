package records

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxGroupBy   = 10
	maxAggFields = 50
	maxHaving    = 20
	maxGroups    = maxPage
)

// HavingClause filters aggregated groups after GROUP BY.
type HavingClause struct {
	Aggregate string // count, avg, sum, min, max
	Field     string // optional for count; required for avg/sum/min/max
	Operator  string // =, !=, <, <=, >, >=
	Value     string
}

// AggregateSpec describes a ServiceNow Aggregate API request.
type AggregateSpec struct {
	Query        string
	Count        bool
	AvgFields    []string
	SumFields    []string
	MinFields    []string
	MaxFields    []string
	GroupBy      []string
	Having       []HavingClause
	DisplayValue string // "", "false", "true", "all"
}

// GroupField is one field-value pair inside a grouped aggregate row.
type GroupField struct {
	Field        string `json:"field"`
	Value        string `json:"value"`
	DisplayValue string `json:"display_value,omitempty"`
}

// AggregateStats holds the computed aggregate metrics for a table or group.
type AggregateStats struct {
	Count string            `json:"count,omitempty"`
	Avg   map[string]string `json:"avg,omitempty"`
	Sum   map[string]string `json:"sum,omitempty"`
	Min   map[string]string `json:"min,omitempty"`
	Max   map[string]string `json:"max,omitempty"`
}

// AggregateRow is one group entry when sysparm_group_by is used.
type AggregateRow struct {
	Stats         AggregateStats `json:"stats"`
	GroupByFields []GroupField   `json:"groupby_fields"`
}

// AggregateResult contains either a single ungrouped stats object or grouped rows.
type AggregateResult struct {
	Grouped bool
	Single  AggregateStats
	Groups  []AggregateRow
}

// Aggregate executes an ACL-enforced aggregate query over table t.
func Aggregate(ctx context.Context, db *pgxpool.Pool, c *tables.Catalog, t *tables.Table, p access.Person, spec AggregateSpec) (*AggregateResult, error) {
	if !spec.Count && len(spec.AvgFields) == 0 && len(spec.SumFields) == 0 && len(spec.MinFields) == 0 && len(spec.MaxFields) == 0 {
		return nil, httpapi.Fail(http.StatusBadRequest, "Request at least one aggregate parameter (sysparm_count, sysparm_avg_fields, sysparm_sum_fields, sysparm_min_fields, or sysparm_max_fields).")
	}
	if len(spec.GroupBy) > maxGroupBy {
		return nil, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_group_by can list at most %d fields.", maxGroupBy))
	}
	if len(spec.AvgFields) > maxAggFields || len(spec.SumFields) > maxAggFields || len(spec.MinFields) > maxAggFields || len(spec.MaxFields) > maxAggFields {
		return nil, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("Each aggregate parameter can list at most %d fields.", maxAggFields))
	}
	if len(spec.Having) > maxHaving {
		return nil, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("sysparm_having can have at most %d clauses.", maxHaving))
	}
	if len(spec.Having) > 0 && len(spec.GroupBy) == 0 {
		return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having requires sysparm_group_by.")
	}
	disp := strings.ToLower(spec.DisplayValue)
	if disp != "" && disp != "false" && disp != "true" && disp != "all" {
		return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_display_value must be true, false or all.")
	}

	q, err := parse(spec.Query)
	if err != nil {
		return nil, err
	}

	b := newBuilder(c, t, p)
	permit := b.permit(t, "a", tables.Read)
	if permit == "FALSE" {
		return nil, httpapi.Fail(http.StatusForbidden, "You can't read this table.")
	}
	where, err := b.where(q)
	if err != nil {
		return nil, err
	}
	if where == "" {
		where = "TRUE"
	}

	resolveField := func(name string, requireNumber bool) (column, error) {
		col, ok, err := b.column(name)
		if err != nil {
			return column{}, err
		}
		if col.hidden {
			return column{}, httpapi.Fail(http.StatusForbidden, "You can't read the field "+name+".")
		}
		if !ok {
			return column{}, httpapi.Fail(http.StatusBadRequest, "There is no field "+name+".")
		}
		if col.kind == tables.Journal {
			return column{}, httpapi.Fail(http.StatusBadRequest, "Journal fields can't be aggregated or grouped: "+name)
		}
		if requireNumber && col.kind != tables.Number {
			return column{}, httpapi.Fail(http.StatusBadRequest, "Field "+name+" is not a number.")
		}
		return col, nil
	}

	// Build CTE projections for group-by columns and aggregated columns.
	var baseCols []string
	type aggField struct {
		alias string
		col   column
	}
	aggByName := map[string]aggField{}
	ensureAggField := func(name string, requireNumber bool) (aggField, error) {
		if existing, ok := aggByName[name]; ok {
			if requireNumber && existing.col.kind != tables.Number {
				return aggField{}, httpapi.Fail(http.StatusBadRequest, "Field "+name+" is not a number.")
			}
			return existing, nil
		}
		col, err := resolveField(name, requireNumber)
		if err != nil {
			return aggField{}, err
		}
		alias := fmt.Sprintf("f%d", len(aggByName))
		expr := col.sql
		if col.kind == identity || col.kind == tables.Reference {
			expr = col.sql + "::text"
		}
		baseCols = append(baseCols, expr+" AS "+alias)
		af := aggField{alias: alias, col: col}
		aggByName[name] = af
		return af, nil
	}

	type groupCol struct {
		name      string
		valAlias  string
		dispAlias string
	}
	var groups []groupCol
	for i, name := range spec.GroupBy {
		col, err := resolveField(name, false)
		if err != nil {
			return nil, err
		}
		g := groupCol{name: name}
		switch disp {
		case "true":
			g.dispAlias = fmt.Sprintf("gd%d", i)
			baseCols = append(baseCols, b.display(col)+" AS "+g.dispAlias)
		case "all":
			g.valAlias = fmt.Sprintf("gv%d", i)
			g.dispAlias = fmt.Sprintf("gd%d", i)
			baseCols = append(baseCols, col.value()+" AS "+g.valAlias)
			baseCols = append(baseCols, b.display(col)+" AS "+g.dispAlias)
		default:
			g.valAlias = fmt.Sprintf("gv%d", i)
			baseCols = append(baseCols, col.value()+" AS "+g.valAlias)
		}
		groups = append(groups, g)
	}

	var outerCols []string
	var groupExprs []string
	var orderExprs []string
	for _, g := range groups {
		if g.valAlias != "" {
			outerCols = append(outerCols, g.valAlias)
			groupExprs = append(groupExprs, g.valAlias)
			orderExprs = append(orderExprs, g.valAlias+" NULLS FIRST")
		}
		if g.dispAlias != "" {
			outerCols = append(outerCols, g.dispAlias)
			groupExprs = append(groupExprs, g.dispAlias)
			orderExprs = append(orderExprs, g.dispAlias+" NULLS FIRST")
		}
	}

	if spec.Count {
		outerCols = append(outerCols, "count(*)::text")
	}
	avgNames := dedup(spec.AvgFields)
	for _, name := range avgNames {
		af, err := ensureAggField(name, true)
		if err != nil {
			return nil, err
		}
		outerCols = append(outerCols, "trim_scale(round(avg("+af.alias+"), 4))::text")
	}
	sumNames := dedup(spec.SumFields)
	for _, name := range sumNames {
		af, err := ensureAggField(name, true)
		if err != nil {
			return nil, err
		}
		outerCols = append(outerCols, "trim_scale(sum("+af.alias+"))::text")
	}
	minNames := dedup(spec.MinFields)
	for _, name := range minNames {
		af, err := ensureAggField(name, false)
		if err != nil {
			return nil, err
		}
		outerCols = append(outerCols, minMaxExpr("min", af.alias, af.col.kind))
	}
	maxNames := dedup(spec.MaxFields)
	for _, name := range maxNames {
		af, err := ensureAggField(name, false)
		if err != nil {
			return nil, err
		}
		outerCols = append(outerCols, minMaxExpr("max", af.alias, af.col.kind))
	}

	var havingExprs []string
	for _, h := range spec.Having {
		op, ok := havingOps[h.Operator]
		if !ok {
			return nil, httpapi.Fail(http.StatusBadRequest, "Unsupported operator in sysparm_having: "+h.Operator)
		}
		switch strings.ToLower(h.Aggregate) {
		case "count":
			if h.Field != "" {
				if _, err := resolveField(h.Field, false); err != nil {
					return nil, err
				}
			}
			n, err := strconv.ParseInt(strings.TrimSpace(h.Value), 10, 64)
			if err != nil {
				return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having count value must be a whole number.")
			}
			havingExprs = append(havingExprs, "count(*) "+op+" "+b.arg(n)+"::bigint")
		case "avg", "sum":
			if h.Field == "" {
				return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having "+h.Aggregate+" requires a field.")
			}
			af, err := ensureAggField(h.Field, true)
			if err != nil {
				return nil, err
			}
			val := strings.TrimSpace(h.Value)
			if len(val) > 100 || !plainNumber.MatchString(val) {
				return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having "+h.Aggregate+" value must be a number.")
			}
			fn := strings.ToLower(h.Aggregate)
			havingExprs = append(havingExprs, fn+"("+af.alias+") "+op+" "+b.arg(val)+"::numeric")
		case "min", "max":
			if h.Field == "" {
				return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having "+h.Aggregate+" requires a field.")
			}
			af, err := ensureAggField(h.Field, false)
			if err != nil {
				return nil, err
			}
			norm, ok, err := b.normal(af.col, h.Value)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("%q isn't a value for field %s in sysparm_having.", h.Value, h.Field))
			}
			fn := strings.ToLower(h.Aggregate)
			havingExprs = append(havingExprs, havingMinMaxExpr(fn, af.alias, af.col.kind)+" "+op+" "+b.arg(norm)+"::"+cast(af.col.kind))
		default:
			return nil, httpapi.Fail(http.StatusBadRequest, "Unsupported aggregate in sysparm_having: "+h.Aggregate)
		}
	}

	if len(baseCols) == 0 {
		baseCols = []string{"1"}
	}
	if b.err != nil {
		return nil, b.err
	}

	sql := "WITH base AS (SELECT " + strings.Join(baseCols, ", ") + b.from() + " WHERE " + permit + " AND (" + where + ")) " +
		"SELECT " + strings.Join(outerCols, ", ") + " FROM base"
	if len(groupExprs) > 0 {
		sql += " GROUP BY " + strings.Join(groupExprs, ", ")
	}
	if len(havingExprs) > 0 {
		sql += " HAVING " + strings.Join(havingExprs, " AND ")
	}
	if len(orderExprs) > 0 {
		sql += " ORDER BY " + strings.Join(orderExprs, ", ") + " LIMIT " + strconv.Itoa(maxGroups+1)
	}

	res := &AggregateResult{Grouped: len(groups) > 0}
	err = pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '60s'"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sql, b.args...)
		if err != nil {
			return err
		}
		defer rows.Close()

		res.Groups = []AggregateRow{}
		for rows.Next() {
			raw := make([]*string, len(outerCols))
			dest := make([]any, len(outerCols))
			for i := range raw {
				dest[i] = &raw[i]
			}
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			idx := 0
			readStr := func() string {
				v := raw[idx]
				idx++
				if v == nil {
					return ""
				}
				return *v
			}
			var gFields []GroupField
			for _, g := range groups {
				gf := GroupField{Field: g.name}
				switch disp {
				case "true":
					gf.Value = readStr()
				case "all":
					gf.Value = readStr()
					gf.DisplayValue = readStr()
				default:
					gf.Value = readStr()
				}
				gFields = append(gFields, gf)
			}
			var st AggregateStats
			if spec.Count {
				st.Count = readStr()
			}
			if len(avgNames) > 0 {
				st.Avg = make(map[string]string, len(avgNames))
				for _, name := range avgNames {
					st.Avg[name] = readStr()
				}
			}
			if len(sumNames) > 0 {
				st.Sum = make(map[string]string, len(sumNames))
				for _, name := range sumNames {
					st.Sum[name] = readStr()
				}
			}
			if len(minNames) > 0 {
				st.Min = make(map[string]string, len(minNames))
				for _, name := range minNames {
					st.Min[name] = readStr()
				}
			}
			if len(maxNames) > 0 {
				st.Max = make(map[string]string, len(maxNames))
				for _, name := range maxNames {
					st.Max[name] = readStr()
				}
			}
			if res.Grouped {
				res.Groups = append(res.Groups, AggregateRow{Stats: st, GroupByFields: gFields})
				if len(res.Groups) > maxGroups {
					return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("The query has more than %d groups. Narrow it with sysparm_query.", maxGroups))
				}
			} else {
				res.Single = st
			}
		}
		return rows.Err()
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" && ctx.Err() == nil {
		return nil, httpapi.Fail(http.StatusServiceUnavailable, "The query took too long. Narrow it with sysparm_query.")
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

var havingOps = map[string]string{
	"=":  "=",
	"!=": "<>",
	"<":  "<",
	"<=": "<=",
	">":  ">",
	">=": ">=",
}

func minMaxExpr(fn, alias string, kind tables.Type) string {
	switch kind {
	case tables.Number:
		return "trim_scale(" + fn + "(" + alias + "))::text"
	case tables.Date:
		return "to_char(" + fn + "(" + alias + "), 'YYYY-MM-DD')"
	case tables.DateTime:
		return "to_char(" + fn + "(" + alias + ") AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS')"
	case tables.YesNo:
		if fn == "min" {
			return "bool_and(" + alias + ")::text"
		}
		return "bool_or(" + alias + ")::text"
	case identity, tables.Reference:
		return "replace(" + fn + "(" + alias + "), '-', '')"
	default:
		return fn + "(" + alias + ")"
	}
}

func havingMinMaxExpr(fn, alias string, kind tables.Type) string {
	switch kind {
	case tables.YesNo:
		if fn == "min" {
			return "bool_and(" + alias + ")"
		}
		return "bool_or(" + alias + ")"
	case identity, tables.Reference:
		return fn + "(" + alias + ")::uuid"
	default:
		return fn + "(" + alias + ")"
	}
}

func dedup(names []string) []string {
	var out []string
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
