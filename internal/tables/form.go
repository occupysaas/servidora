package tables

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/occupysaas/servidora/internal/history"
	"github.com/occupysaas/servidora/internal/httpapi"
)

const maxSections = 50

// Section is a part of a form with a heading, which can be empty.
type Section struct {
	Label  string   `json:"label"`
	Fields []string `json:"fields"`
}

// Form says how the form of a table is arranged. Fields that it doesn't name,
// such as ones added later, come at the end.
type Form struct {
	Sections []Section `json:"sections"`
	// Hidden are fields that this form leaves out.
	Hidden []string `json:"hidden"`
}

// Arranged returns the sections of the table's form, with every field that
// belongs on it. Fields that need a value are always there.
func (t *Table) Arranged() []Section {
	var form Form
	for level := t; level != nil; level = level.parent {
		if level.Form != nil {
			form = *level.Form
			break
		}
	}
	placed := map[string]bool{}
	var sections []Section
	for _, s := range form.Sections {
		shown := Section{s.Label, []string{}}
		for _, name := range s.Fields {
			if f := t.Field(name); f != nil {
				placed[name] = true
				if !f.Hidden {
					shown.Fields = append(shown.Fields, name)
				}
			}
		}
		sections = append(sections, shown)
	}
	for _, name := range form.Hidden {
		if f := t.Field(name); f != nil && !f.Mandatory {
			placed[name] = true
		}
	}
	if len(sections) == 0 {
		sections = []Section{{Fields: []string{}}}
	}
	last := &sections[len(sections)-1]
	var long []string // these look better below the others, unless someone placed them
	for _, f := range t.All() {
		switch {
		case placed[f.Name] || f.Hidden:
		case f.Type == Journal || f.Type == Text && f.MaxLength > defaultText:
			long = append(long, f.Name)
		default:
			last.Fields = append(last.Fields, f.Name)
		}
	}
	last.Fields = append(last.Fields, long...)
	return sections
}

// SetForm arranges the form of a table. Without sections, the table goes back
// to what it had before anyone arranged it.
func (s *Service) SetForm(ctx context.Context, by, table string, form Form) (*Table, error) {
	return s.change(ctx, table, func(tx *edit, c *Catalog) error {
		t := c.Table(table)
		if t == nil {
			return errNoTable
		}
		if len(form.Sections) > maxSections {
			return httpapi.Fail(http.StatusBadRequest, fmt.Sprintf("A form can't have more than %d sections.", maxSections))
		}
		wrong, seen := map[string]string{}, map[string]bool{}
		check := func(names []string, part string) {
			for i, name := range names {
				if t.Field(name) == nil {
					wrong[fmt.Sprintf("%s.%d", part, i)] = "The table has no field with this name."
				} else if seen[name] {
					wrong[fmt.Sprintf("%s.%d", part, i)] = "This field is there twice."
				}
				seen[name] = true
			}
		}
		for i := range form.Sections {
			section := &form.Sections[i]
			section.Label = strings.TrimSpace(section.Label)
			if section.Label != "" && !line(section.Label, maxLabel) {
				wrong[fmt.Sprintf("sections.%d.label", i)] = fmt.Sprintf("Enter a label of up to %d characters.", maxLabel)
			}
			if section.Fields == nil {
				section.Fields = []string{}
			}
			check(section.Fields, fmt.Sprintf("sections.%d.fields", i))
		}
		check(form.Hidden, "hidden")
		if len(form.Sections) == 0 && len(form.Hidden) > 0 {
			wrong["sections"] = "A form needs at least one section."
		}
		if len(wrong) > 0 {
			return httpapi.Invalid(wrong)
		}
		if form.Hidden == nil {
			form.Hidden = []string{}
		}
		var now *Form
		var data *string
		if len(form.Sections) > 0 {
			text, err := json.Marshal(form)
			if err != nil {
				return err
			}
			json := string(text)
			now, data = &form, &json
		}
		if reflect.DeepEqual(t.Form, now) {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE tables SET form = $2::text::jsonb WHERE id = $1", t.ID, data); err != nil {
			return err
		}
		return history.Log(ctx, tx, by, history.FormChanged, table, "", map[string]any{"old": t.Form, "new": now})
	})
}
