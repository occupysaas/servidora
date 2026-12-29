package records

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

// where turns the groups of a query into SQL. As documented, it leaves out
// conditions on fields that don't exist.
func (b *builder) where(q query) (string, error) {
	var groups []string
	for _, group := range q.groups {
		var parts []string
		for _, part := range group {
			var any []string
			for _, c := range part {
				sql, ok, err := b.condition(c)
				if err != nil {
					return "", err
				}
				if ok {
					any = append(any, "("+sql+")")
				}
			}
			if len(any) > 0 {
				parts = append(parts, "("+strings.Join(any, " OR ")+")")
			}
		}
		if len(parts) > 0 {
			groups = append(groups, "("+strings.Join(parts, " AND ")+")")
		}
	}
	if len(groups) == 0 {
		return "", nil
	}
	return strings.Join(groups, " OR "), nil
}

// order always ends with the ID, so that pages never overlap. IDs grow with
// time, so without any other order the oldest record comes first.
func (b *builder) order(q query) (string, error) {
	sql := " ORDER BY "
	for _, o := range q.order {
		col, ok, err := b.column(o.field)
		if err != nil {
			return "", err
		}
		if !ok || col.hidden {
			if err := b.missing(o.field, col); err != nil {
				return "", err
			}
			continue
		}
		if col.kind == tables.Journal {
			continue
		}
		by := col.sql
		if col.kind == tables.Choice {
			by = asNumber(col.sql) + map[bool]string{true: " DESC NULLS LAST"}[o.descending] + ", " + by
		}
		if col.kind == tables.Reference {
			by = b.display(col)
		}
		if o.descending {
			by += " DESC NULLS LAST"
		}
		sql += by + ", "
	}
	return sql + b.base + ".id", nil
}

var comparisons = map[string]string{
	"=": "=", "!=": "<>", "<": "<", "<=": "<=", ">": ">", ">=": ">=",
	"GT_FIELD": ">", "LT_FIELD": "<", "GT_OR_EQUALS_FIELD": ">=", "LT_OR_EQUALS_FIELD": "<=",
	"SAMEAS": "=", "NSAMEAS": "IS DISTINCT FROM",
}

// condition returns SQL, or false if there is no such field. Apart from ISEMPTY
// and NSAMEAS, a condition is never true for a field without a value.
func (b *builder) condition(c condition) (string, bool, error) {
	col, ok, err := b.column(c.field)
	if err != nil {
		return "", false, err
	}
	if !ok || col.hidden {
		return "", false, b.missing(c.field, col)
	}
	as := func(sql string) (string, bool, error) { return sql, true, nil }
	if c.operator == "" || strings.HasPrefix(c.operator, "IN_") || col.kind == tables.Journal {
		return "", false, unsupported(c.field + c.operator + c.value)
	}
	switch c.operator {
	case "ISEMPTY", "EMPTYSTRING":
		return as(col.sql + " IS NULL")
	case "ISNOTEMPTY":
		return as(col.sql + " IS NOT NULL")
	case "ANYTHING":
		return as("TRUE")

	case "SAMEAS", "NSAMEAS", "GT_FIELD", "LT_FIELD", "GT_OR_EQUALS_FIELD", "LT_OR_EQUALS_FIELD":
		if strings.Contains(c.value, "@") {
			return "", false, unsupported(c.field + c.operator + c.value)
		}
		other, ok, err := b.column(c.value)
		if err != nil {
			return "", false, err
		}
		if !ok || other.hidden {
			return "", false, b.missing(c.value, other)
		}
		if family(col.kind) != family(other.kind) || other.kind == tables.Journal {
			return "", false, unsupported("comparing " + c.field + " with " + c.value)
		}
		sql := col.sql + " " + comparisons[c.operator] + " " + other.sql
		if col.kind == tables.Choice && other.kind == tables.Choice && strings.HasSuffix(c.operator, "FIELD") {
			a, b := asNumber(col.sql), asNumber(other.sql)
			sql = "CASE WHEN " + a + " IS NOT NULL AND " + b + " IS NOT NULL THEN " + a + " " + comparisons[c.operator] + " " + b + " ELSE " + sql + " END"
		}
		return as(sql)

	case "LIKE", "*", "NOT LIKE", "!*", "STARTSWITH", "ENDSWITH", "%":
		text := col.value()
		if col.kind == tables.Reference {
			text = b.display(col)
		}
		p := b.arg(c.value) + "::text"
		switch c.operator {
		case "LIKE", "*":
			return as("strpos(" + text + ", " + p + ") > 0")
		case "NOT LIKE", "!*":
			return as("strpos(" + text + ", " + p + ") = 0")
		case "STARTSWITH":
			return as("starts_with(" + text + ", " + p + ")")
		}
		return as("right(" + text + ", length(" + p + ")) = " + p)

	case "IN", "NOT IN":
		var known []string
		if c.value == myGroups && col.kind == tables.Reference {
			known, c.value = slices.Clone(b.me.Groups), ""
		}
		for _, v := range strings.Split(c.value, ",") {
			text, ok, err := b.normal(col, v)
			if err != nil {
				return "", false, err
			}
			if ok {
				known = append(known, text)
			} else if b.strict && v != "" {
				return "", false, impossible(col, v)
			}
		}
		list := b.arg(known) + "::text[]::" + cast(col.kind) + "[]"
		if known == nil {
			list = "'{}'::" + cast(col.kind) + "[]"
			b.args = b.args[:len(b.args)-1]
		}
		if c.operator == "IN" {
			return as(col.sql + " = ANY(" + list + ")")
		}
		return as(col.sql + " <> ALL(" + list + ") AND " + col.sql + " IS NOT NULL")

	case "BETWEEN":
		from, to, found := strings.Cut(c.value, "@")
		if !found {
			return "", false, unsupported(c.field + c.operator + c.value)
		}
		return b.between(col, from, to)
	case "ON", "NOTON":
		// The name of the day, its start and its end.
		parts := strings.Split(c.value, "@")
		if len(parts) != 3 || col.kind != tables.DateTime && col.kind != tables.Date {
			return "", false, unsupported(c.field + c.operator + c.value)
		}
		sql, ok, err := b.between(col, parts[1], parts[2])
		if err == nil && c.operator == "NOTON" {
			sql = "NOT (" + sql + ")"
		}
		return sql, ok, err
	}

	if c.value == "" && (c.operator == "=" || c.operator == "!=") {
		return as(col.sql + map[string]string{"=": " IS NULL", "!=": " IS NOT NULL"}[c.operator])
	}
	if c.loose {
		if col.kind == tables.Choice {
			for _, o := range col.field.Choices {
				if o.Label == c.value && !hasChoice(col.field, c.value) {
					c.value = o.Value
					break
				}
			}
		}
		if _, isID := recordID(c.value); col.kind == tables.Reference && !isID {
			return as(b.display(col) + " " + comparisons[c.operator] + " " + b.arg(c.value) + "::text")
		}
	}
	return b.compare(col, c.operator, c.value)
}

func (b *builder) between(col column, from, to string) (string, bool, error) {
	low, _, err := b.compare(col, ">=", from)
	if err != nil {
		return "", false, err
	}
	high, _, err := b.compare(col, "<=", to)
	return low + " AND " + high, true, err
}

var wholeNumber = regexp.MustCompile(`^-?[0-9]{1,18}$`)

func (b *builder) compare(col column, operator, value string) (string, bool, error) {
	text, ok, err := b.normal(col, value)
	if err != nil {
		return "", false, err
	}
	if !ok {
		// No field of this type can have this value.
		if b.strict {
			return "", false, impossible(col, value)
		}
		if operator == "!=" {
			return col.sql + " IS NOT NULL", true, nil
		}
		return "FALSE", true, nil
	}
	if col.kind == tables.Choice && operator != "=" && operator != "!=" && wholeNumber.MatchString(text) {
		// Choices such as 1, 2 and 10 are numbers for people.
		return asNumber(col.sql) + " " + operator + " " + b.arg(text) + "::bigint", true, nil
	}
	return col.sql + " " + comparisons[operator] + " " + b.arg(text) + "::" + cast(col.kind), true, nil
}

// impossible refuses a value in a rule. "Is not" such a value would be true for
// every record, and so allow more than was meant.
func impossible(col column, value string) error {
	return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("%q isn't a value for a field of the type %s.", value, col.kind))
}

// asNumber is a choice as a number, or NULL if it isn't one.
func asNumber(sql string) string {
	return "(CASE WHEN " + sql + " ~ '^-?[0-9]{1,18}$' THEN " + sql + "::bigint END)"
}

// family puts types together that can be compared.
func family(k tables.Type) string { return cast(k) }

func cast(k tables.Type) string {
	switch k {
	case identity, tables.Reference:
		return "uuid"
	case tables.Number:
		return "numeric"
	case tables.Date:
		return "date"
	case tables.DateTime:
		return "timestamptz"
	case tables.YesNo:
		return "boolean"
	}
	return "text"
}

// normal writes a value the way the database reads it. It answers false if no
// field of this type can have the value.
func (b *builder) normal(col column, value string) (string, bool, error) {
	if value == myself && (col.kind == tables.Reference || col.kind == identity) {
		value = b.me.ID
	}
	if strings.HasPrefix(value, "javascript:") {
		t, ok := scriptTime(value, b.currentTime())
		if !ok || col.kind != tables.DateTime && col.kind != tables.Date {
			return "", false, unsupported(value)
		}
		value = t.Format(dateTimeLayout)
	}
	switch col.kind {
	case identity, tables.Reference:
		id, ok := recordID(value)
		return id, ok, nil
	case tables.Number:
		return value, len(value) <= 100 && plainNumber.MatchString(value), nil
	case tables.Date:
		if t, ok := parseDateTime(value); ok {
			return t.Format(time.DateOnly), true, nil
		}
		return "", false, nil
	case tables.DateTime:
		if t, ok := parseDateTime(value); ok {
			return t.Format(time.RFC3339), true, nil
		}
		return "", false, nil
	case tables.YesNo:
		yes, ok := parseYesNo(value)
		return strconv.FormatBool(yes), ok, nil
	}
	return value, true, nil
}

// Scripts that stand for the person who asks.
const (
	myself   = "javascript:gs.getUserID()"
	myGroups = "javascript:gs.getUser().getMyGroups()"
)

var daysAgo = regexp.MustCompile(`^javascript:gs\.daysAgo(Start|End)\(([0-9]{1,5})\)$`)

// scriptTime knows the few scripts that filters for days consist of.
func scriptTime(script string, now time.Time) (time.Time, bool) {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	const lastSecond = 24*time.Hour - time.Second
	switch script {
	case "javascript:gs.beginningOfToday()":
		return today, true
	case "javascript:gs.endOfToday()":
		return today.Add(lastSecond), true
	}
	m := daysAgo.FindStringSubmatch(script)
	if m == nil {
		return time.Time{}, false
	}
	days, _ := strconv.Atoi(m[2])
	day := today.AddDate(0, 0, -days)
	if m[1] == "End" {
		day = day.Add(lastSecond)
	}
	return day, true
}
