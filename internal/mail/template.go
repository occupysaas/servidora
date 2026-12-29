package mail

import (
	"strings"
)

// TemplatePlaceholders lists the supported variable names in customizable
// notification templates.
var TemplatePlaceholders = []string{
	"number",
	"short_description",
	"description",
	"state",
	"priority",
	"caller",
	"assigned_to",
	"assignment_group",
	"comment",
	"actor",
	"link",
	"watermark",
}

// RenderTemplate substitutes {name} placeholders from values without executing
// any template code. Unknown placeholders are kept literal.
func RenderTemplate(tmpl string, values map[string]string) string {
	if tmpl == "" || len(values) == 0 {
		return tmpl
	}
	var out strings.Builder
	end := 0
	for _, at := range place.FindAllStringIndex(tmpl, -1) {
		out.WriteString(tmpl[end:at[0]])
		key := tmpl[at[0]+1 : at[1]-1]
		if v, ok := values[key]; ok {
			out.WriteString(v)
		} else {
			out.WriteString(tmpl[at[0]:at[1]])
		}
		end = at[1]
	}
	out.WriteString(tmpl[end:])
	return out.String()
}

// RenderSubject renders a notification subject template and strips control
// characters and line breaks so header injection is impossible.
func RenderSubject(tmpl string, values map[string]string) string {
	return clean(RenderTemplate(tmpl, values))
}
