package catalog

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/tables"
)

const (
	maxQuestions = 100 // of one item
	maxChoices   = 200 // of one question
	maxLabel     = 200
	maxHint      = 500
	maxText      = 10_000
	shortText    = 255
)

var validName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`)

// Question is one thing that an item asks. Its kinds are those of fields,
// without journals.
type Question struct {
	// Name stays when the label changes. Answers are stored under it.
	Name      string      `json:"name"`
	Label     string      `json:"label"`
	Hint      string      `json:"hint,omitempty"`
	Type      tables.Type `json:"type"`
	Mandatory bool        `json:"mandatory"`
	// MaxLength is for text. Above 255 the form has room for several lines.
	MaxLength int `json:"maxLength,omitempty"`
	// Decimals is for numbers.
	Decimals int `json:"decimals,omitempty"`
	// Table is where a reference points to. People can choose what they can read.
	Table   string          `json:"table,omitempty"`
	Choices []tables.Option `json:"choices,omitempty"`
}

// check cleans up the questions of an item, or says what is wrong.
func check(c *tables.Catalog, questions []Question) error {
	if len(questions) > maxQuestions {
		return httpapi.Invalid(map[string]string{"questions": fmt.Sprintf("An item can't have more than %d questions.", maxQuestions)})
	}
	wrong, seen := map[string]string{}, map[string]bool{}
	for i := range questions {
		q := &questions[i]
		bad := func(part, text string) { wrong[fmt.Sprintf("questions.%d.%s", i, part)] = text }
		q.Label, q.Hint = strings.TrimSpace(q.Label), strings.TrimSpace(q.Hint)
		switch {
		case !validName.MatchString(q.Name):
			bad("name", "Use up to 80 small letters a to z, digits and _, and start with a letter.")
		case seen[q.Name]:
			bad("name", "Another question has this name.")
		}
		seen[q.Name] = true
		if !line(q.Label, maxLabel) {
			bad("label", fmt.Sprintf("Enter a question of up to %d characters.", maxLabel))
		}
		if q.Hint != "" && !line(q.Hint, maxHint) {
			bad("hint", fmt.Sprintf("Enter one line of up to %d characters.", maxHint))
		}
		// What another kind has isn't kept.
		length, decimals, table, choices := q.MaxLength, q.Decimals, q.Table, q.Choices
		q.MaxLength, q.Decimals, q.Table, q.Choices = 0, 0, "", nil
		switch q.Type {
		case tables.Text:
			if q.MaxLength = length; length == 0 {
				q.MaxLength = shortText
			}
			if q.MaxLength < 1 || q.MaxLength > maxText {
				bad("maxLength", fmt.Sprintf("Enter a whole number from 1 to %d.", maxText))
			}
		case tables.Number:
			if q.Decimals = decimals; decimals < 0 || decimals > 9 {
				bad("decimals", "Enter a whole number from 0 to 9.")
			}
		case tables.Date, tables.DateTime:
		case tables.YesNo:
			q.Mandatory = false // it always has a value
		case tables.Reference:
			if q.Table = table; c.Table(table) == nil {
				bad("table", "There is no table with this name.")
			}
		case tables.Choice:
			if len(choices) < 1 || len(choices) > maxChoices {
				bad("choices", fmt.Sprintf("Enter 1 to %d choices.", maxChoices))
				break
			}
			values := map[string]bool{}
			for _, o := range choices {
				o.Value, o.Label = strings.TrimSpace(o.Value), strings.TrimSpace(o.Label)
				if !line(o.Value, 100) || !line(o.Label, 100) {
					bad("choices", "Every choice needs a value and a label of up to 100 characters.")
				} else if values[o.Value] {
					bad("choices", fmt.Sprintf("%q is there twice.", o.Value))
				}
				values[o.Value] = true
				q.Choices = append(q.Choices, o)
			}
			if q.Mandatory && !slices.ContainsFunc(q.Choices, func(o tables.Option) bool { return o.Active }) {
				bad("choices", "A question that needs an answer needs an active choice.")
			}
		default:
			bad("type", "Choose text, number, date, date_time, yes_no, choice or reference.")
		}
	}
	if len(wrong) > 0 {
		return httpapi.Invalid(wrong)
	}
	return nil
}

// line says whether text is one line of 1 to max characters.
func line(text string, max int) bool {
	return text != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= max && !strings.ContainsFunc(text, unicode.IsControl)
}
