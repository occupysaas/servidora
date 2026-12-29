package records

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/occupysaas/servidora/internal/httpapi"
)

// maxConditions is the most conditions in one query.
const maxConditions = 500

// maxOrder is the most fields to sort by.
const maxOrder = 20

// condition compares one field with a value.
type condition struct {
	field, operator, value string
	// loose also accepts what people see instead of what is stored: the label of
	// a choice, or the name of a record.
	loose bool
}

type sorting struct {
	field      string
	descending bool
}

// query is an encoded query: any of the groups must be true, in a group each
// part, and in a part any condition.
type query struct {
	groups [][][]condition
	order  []sorting
	// skipped are parts that aren't conditions.
	skipped int
}

// operators has longer ones before those that they start with.
var operators = []string{
	"GT_OR_EQUALS_FIELD", "LT_OR_EQUALS_FIELD", "GT_FIELD", "LT_FIELD",
	"STARTSWITH", "ENDSWITH", "ISNOTEMPTY", "ISEMPTY", "EMPTYSTRING", "ANYTHING",
	"NSAMEAS", "SAMEAS", "BETWEEN", "NOT LIKE", "NOT IN", "NOTON", "LIKE",
	"IN_HIERARCHY_DYNAMIC", "IN_HIERARCHY", "IN", "ON",
	"!=", "<=", ">=", "!*", "=", "<", ">", "*", "%",
}

// Names have small letters only and operators have none, so it's always clear
// where a name ends.
var fieldName = regexp.MustCompile(`^[a-z0-9_.]+`)

func parse(encoded string) (query, error) {
	q := query{groups: [][][]condition{nil}}
	count := 0
	for _, term := range strings.Split(encoded, "^") {
		if name, ok := strings.CutPrefix(term, "ORDERBYDESC"); ok {
			q.order = append(q.order, sorting{name, true})
			continue
		}
		if name, ok := strings.CutPrefix(term, "ORDERBY"); ok {
			q.order = append(q.order, sorting{name, false})
			continue
		}
		if strings.HasPrefix(term, "RLQUERY") || strings.HasPrefix(term, "javascript:") {
			return q, unsupported(term)
		}
		if rest, ok := strings.CutPrefix(term, "NQ"); ok {
			q.groups = append(q.groups, nil)
			term = rest
		}
		term, or := strings.CutPrefix(term, "OR")
		name := fieldName.FindString(term)
		if name == "" {
			if term != "" && term != "EQ" {
				q.skipped++
			}
			continue // nothing, or not a condition
		}
		c := condition{field: name}
		for _, o := range operators {
			if value, ok := strings.CutPrefix(term[len(name):], o); ok {
				c.operator, c.value = o, value
				break
			}
		}
		if count++; count > maxConditions {
			return q, httpapi.Fail(http.StatusBadRequest, "The query has too many conditions.")
		}
		last := &q.groups[len(q.groups)-1]
		if or && len(*last) > 0 {
			(*last)[len(*last)-1] = append((*last)[len(*last)-1], c)
		} else {
			*last = append(*last, []condition{c})
		}
	}
	if len(q.order) > maxOrder {
		return q, httpapi.Fail(http.StatusBadRequest, "The query sorts by too many fields.")
	}
	return q, nil
}

// unsupported refuses what the documentation has and Servidora doesn't. Leaving
// it out quietly would find more records than the program asked for.
func unsupported(what string) error {
	return httpapi.Fail(http.StatusBadRequest, "Servidora can't do this in a query yet: "+what)
}
