package compat

import (
	"net/http"
	"strings"

	"github.com/occupysaas/servidora/internal/access"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/records"
)

func parseHaving(raw string) ([]records.HavingClause, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []records.HavingClause
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.Split(entry, "^")
		if len(parts) != 4 {
			return nil, httpapi.Fail(http.StatusBadRequest, "sysparm_having clauses must have the form <aggregate>^<field>^<operator>^<value>.")
		}
		out = append(out, records.HavingClause{
			Aggregate: strings.TrimSpace(parts[0]),
			Field:     strings.TrimSpace(parts[1]),
			Operator:  strings.TrimSpace(parts[2]),
			Value:     parts[3],
		})
	}
	return out, nil
}

func (s *Service) aggregate(w http.ResponseWriter, r *http.Request, p access.Person) error {
	ctx := r.Context()
	c, err := s.Tables.Load(ctx)
	if err != nil {
		return err
	}
	t := c.Table(r.PathValue("table"))
	if t == nil {
		return httpapi.Fail(http.StatusNotFound, "There is no such table.")
	}

	q := r.URL.Query()
	count := false
	switch strings.ToLower(strings.TrimSpace(q.Get("sysparm_count"))) {
	case "", "false":
	case "true":
		count = true
	default:
		return httpapi.Fail(http.StatusBadRequest, "sysparm_count must be true or false.")
	}
	if nd := strings.ToLower(strings.TrimSpace(q.Get("sysparm_query_no_domain"))); nd != "" && nd != "true" && nd != "false" {
		return httpapi.Fail(http.StatusBadRequest, "sysparm_query_no_domain must be true or false.")
	}

	having, err := parseHaving(q.Get("sysparm_having"))
	if err != nil {
		return err
	}

	spec := records.AggregateSpec{
		Query:        q.Get("sysparm_query"),
		Count:        count,
		AvgFields:    splitCSV(q.Get("sysparm_avg_fields")),
		SumFields:    splitCSV(q.Get("sysparm_sum_fields")),
		MinFields:    splitCSV(q.Get("sysparm_min_fields")),
		MaxFields:    splitCSV(q.Get("sysparm_max_fields")),
		GroupBy:      splitCSV(q.Get("sysparm_group_by")),
		Having:       having,
		DisplayValue: q.Get("sysparm_display_value"),
	}

	res, err := records.Aggregate(ctx, s.DB, c, t, p, spec)
	if err != nil {
		return err
	}
	if res.Grouped {
		httpapi.JSON(w, http.StatusOK, map[string]any{"result": res.Groups})
		return nil
	}
	httpapi.JSON(w, http.StatusOK, map[string]any{
		"result": map[string]any{"stats": res.Single},
	})
	return nil
}
