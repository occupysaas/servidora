package tables

import (
	"fmt"
	"testing"
)

func TestForm(t *testing.T) {
	t.Parallel()
	s := newService(t)
	const by = "ada@example.com"
	text := func(names ...string) (fields []Field) {
		for _, name := range names {
			fields = append(fields, Field{Name: name, Label: name, Type: Text})
		}
		return fields
	}
	shown := func(table string) string {
		t.Helper()
		c, err := s.Load(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(c.Table(table).Arranged())
	}
	want := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	must(t)(s.Create(t.Context(), by, Table{Name: "top", Label: "Top", Fields: text("a", "b", "c")}))
	must(t)(s.Create(t.Context(), by, Table{Name: "low", Label: "Low", Extends: "top", Fields: text("d")}))
	want("nobody arranged it", shown("low"), "[{ [a b c d]}]")

	form := Form{Sections: []Section{{"First", []string{"c"}}, {" Second ", []string{"a"}}}, Hidden: []string{"b"}}
	must(t)(s.SetForm(t.Context(), by, "top", form))
	want("top", shown("top"), "[{First [c]} {Second [a]}]")
	want("low has the form of top", shown("low"), "[{First [c]} {Second [a d]}]")
	must(t)(s.AddField(t.Context(), by, "top", text("e")[0]))
	want("a new field", shown("top"), "[{First [c]} {Second [a e]}]")

	yes, no := true, false
	must(t)(s.ChangeField(t.Context(), by, "top", "b", FieldChange{Mandatory: &yes}))
	want("a field that needs a value", shown("top"), "[{First [c]} {Second [a b e]}]")
	if _, err := s.ChangeField(t.Context(), by, "top", "b", FieldChange{Hidden: &yes}); err == nil {
		t.Error("a field that needs a value was hidden")
	}
	must(t)(s.ChangeField(t.Context(), by, "top", "b", FieldChange{Mandatory: &no}))
	must(t)(s.ChangeField(t.Context(), by, "top", "c", FieldChange{Hidden: &yes}))
	want("a hidden field", shown("top"), "[{First []} {Second [a e]}]")
	must(t)(s.ChangeField(t.Context(), by, "top", "c", FieldChange{Hidden: &no}))

	must(t)(s.SetForm(t.Context(), by, "low", Form{Sections: []Section{{"", []string{"d"}}}}))
	want("low has its own", shown("low"), "[{ [d a b c e]}]")
	must(t)(s.SetForm(t.Context(), by, "low", Form{}))
	want("back to that of top", shown("low"), "[{First [c]} {Second [a e d]}]")

	for what, bad := range map[string]Form{
		"unknown field":      {Sections: []Section{{"", []string{"x"}}}},
		"field of low":       {Sections: []Section{{"", []string{"d"}}}},
		"twice":              {Sections: []Section{{"", []string{"a"}}, {"", []string{"a"}}}},
		"shown and hidden":   {Sections: []Section{{"", []string{"a"}}}, Hidden: []string{"a"}},
		"only hidden":        {Hidden: []string{"a"}},
		"label of two lines": {Sections: []Section{{"a\nb", nil}}},
		"too many sections":  {Sections: make([]Section, maxSections+1)},
	} {
		if _, err := s.SetForm(t.Context(), by, "top", bad); err == nil {
			t.Errorf("%s: no error", what)
		}
	}

	// Long text comes last until someone places it.
	must(t)(s.Create(t.Context(), by, Table{Name: "long", Label: "Long", Fields: append([]Field{{Name: "story", Label: "Story", Type: Text, MaxLength: 5000}}, text("a")...)}))
	want("long text", shown("long"), "[{ [a story]}]")
	must(t)(s.SetForm(t.Context(), by, "long", Form{Sections: []Section{{"", []string{"story", "a"}}}}))
	want("long text that someone placed", shown("long"), "[{ [story a]}]")

	// A field can't need a value that nobody can choose.
	must(t)(s.AddField(t.Context(), by, "long", Field{Name: "size", Label: "Size", Type: Choice, Mandatory: true, Choices: []Option{{"s", "S", true}}}))
	if _, err := s.ChangeField(t.Context(), by, "long", "size", FieldChange{Choices: &[]Option{{"s", "S", false}}}); err == nil {
		t.Error("the last choice of a field that needs a value became inactive")
	}
	same := 254
	must(t)(s.ChangeField(t.Context(), by, "sys_user", "email", FieldChange{MaxLength: &same}))

	label := "Upper"
	changed := must(t)(s.ChangeTable(t.Context(), by, "top", TableChange{Hidden: &yes}))
	want("hidden", fmt.Sprint(changed.Hidden, " ", changed.Label), "true Top")
	changed = must(t)(s.ChangeTable(t.Context(), by, "top", TableChange{Label: &label, Hidden: &no}))
	want("shown again", fmt.Sprint(changed.Hidden, " ", changed.Label), "false Upper")
	want("log", s.scan(t, "SELECT string_agg(action, ' ' ORDER BY id) FROM admin_log WHERE table_name = 'low'"), "table_created form_changed form_changed")
}
