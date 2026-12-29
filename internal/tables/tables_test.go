package tables

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/servidora/internal/httpapi"
	"github.com/occupysaas/servidora/internal/store/storetest"
)

func newService(t *testing.T) *Service { return &Service{DB: storetest.New(t)} }

// must is for must(t)(s.Create(...)), which has to work.
func must(t *testing.T) func(*Table, error) *Table {
	return func(made *Table, err error) *Table {
		t.Helper()
		var known *httpapi.Error
		if errors.As(err, &known) {
			t.Fatal(known.Message, known.Fields)
		}
		if err != nil {
			t.Fatal(err)
		}
		return made
	}
}

func (s *Service) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.DB.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (s *Service) scan(t *testing.T, sql string, args ...any) (text string) {
	t.Helper()
	if err := s.DB.QueryRow(t.Context(), sql, args...).Scan(&text); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return text
}

const who = "(class, created_by, updated_by"

var every = []Field{
	{Name: "title", Label: "Title", Type: Text, Mandatory: true, MaxLength: 80},
	{Name: "notes", Label: "Notes", Type: Text},
	{Name: "cost", Label: "Cost", Type: Number, Decimals: 2},
	{Name: "due", Label: "Due", Type: Date},
	{Name: "seen", Label: "Seen", Type: DateTime},
	{Name: "done", Label: "Done", Type: YesNo},
	{Name: "size", Label: "Size", Type: Choice, Choices: []Option{{"s", "Small", true}, {"l", "Large", true}}},
	{Name: "part_of", Label: "Part of", Type: Reference, Table: "thing"},
	{Name: "comments", Label: "Comments", Type: Journal},
}

func TestEveryType(t *testing.T) {
	t.Parallel()
	s := newService(t)
	made := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: " Thing ", Fields: every}))
	if made.Label != "Thing" || len(made.Fields) != len(every) || made.Field("notes").MaxLength != 255 ||
		made.Field("part_of").Table != "thing" || len(made.Field("size").Choices) != 2 || made.Field("nothing") != nil {
		t.Errorf("got %+v", made)
	}
	types := s.scan(t, `SELECT string_agg(format_type(atttypid, atttypmod), ',' ORDER BY attnum) FROM pg_attribute
		WHERE attrelid = $1::regclass AND attname LIKE 'f%'`, made.SQL())
	if want := "character varying(80),character varying(255),numeric(18,2),date,timestamp with time zone,boolean,character varying(100),uuid"; types != want {
		t.Errorf("columns = %s, want %s", types, want)
	}
}

// builtIn is how many tables Servidora brings along.
const builtIn = 26

func TestExtend(t *testing.T) {
	t.Parallel()
	s := newService(t)
	text := func(name string) []Field { return []Field{{Name: name, Label: "A", Type: Text}} }
	low := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "low", Label: "Low", Extends: "task", Prefix: "LOW", Fields: text("one")}))
	if low.Extends != "task" || low.Prefix != "LOW" || len(low.Fields) != 1 || low.Field("number") == nil || low.All()[0].Name != "number" {
		t.Errorf("got %+v", low)
	}
	must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "lower", Label: "Lower", Extends: "low", Fields: text("two")}))
	must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "beside", Label: "Beside", Extends: "task", Fields: text("two")})) // not in one record with the other

	// A name means one field in every record.
	for table, name := range map[string]string{"lower": "number", "low": "two", "task": "two", "beside": "state"} {
		_, err := s.AddField(t.Context(), "ada@example.com", table, text(name)[0])
		refused(t, table+"."+name, err, "name")
	}
	for wrong, table := range map[string]Table{
		"extends":       {Name: "a", Label: "A", Extends: "nothing"},
		"numberPrefix":  {Name: "a", Label: "A", Prefix: "NUM"}, // has no field for it
		"fields.0.name": {Name: "a", Label: "A", Extends: "low", Fields: text("one")},
	} {
		_, err := s.Create(t.Context(), "ada@example.com", table)
		refused(t, wrong, err, wrong)
	}
	_, err := s.Create(t.Context(), "ada@example.com", Table{Name: "a", Label: "A", Extends: "task", Prefix: "x'"})
	refused(t, "a wrong prefix", err, "numberPrefix")
	_, err = s.Create(t.Context(), "ada@example.com", Table{Name: "a", Label: "A", Extends: "sys_user"})
	refused(t, "another kind of person", err, "extends")
	label := "B"
	if _, err := s.ChangeField(t.Context(), "ada@example.com", "low", "number", FieldChange{Label: &label}); err == nil {
		t.Error("a field changed through a table that only inherits it")
	}
	above := "lower"
	for i := range 3 {
		name := fmt.Sprintf("deep_%d", i)
		must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: name, Label: "Deep", Extends: above}))
		above = name
	}
	_, err = s.Create(t.Context(), "ada@example.com", Table{Name: "deeper", Label: "Deeper", Extends: above})
	refused(t, "a sixth level", err, "extends")

	// What Servidora brings along can grow too, also with a reference to people.
	person := must(t)(s.AddField(t.Context(), "ada@example.com", "sys_user", Field{Name: "boss", Label: "Boss", Type: Reference, Table: "sys_user", Default: "me"}))
	if f := person.Field("boss"); f.Default != "" || s.scan(t, "SELECT count(*)::text FROM pg_indexes WHERE schemaname = 'public' AND indexname = $1", fmt.Sprintf("i%d", f.ID)) != "1" {
		t.Errorf("got %+v", f)
	}
}

func TestWrongDefinitions(t *testing.T) {
	t.Parallel()
	s := newService(t)
	must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing", Fields: every[:1]}))
	long := strings.Repeat("x", 101)
	for _, tc := range []struct {
		wrong string
		field Field
	}{
		{"name", Field{Name: "", Label: "A", Type: Text}},
		{"name", Field{Name: "Upper", Label: "A", Type: Text}},
		{"name", Field{Name: "1a", Label: "A", Type: Text}},
		{"name", Field{Name: "a; DROP TABLE users", Label: "A", Type: Text}},
		{"name", Field{Name: strings.Repeat("a", 81), Label: "A", Type: Text}},
		{"name", Field{Name: "sys_id", Label: "A", Type: Text}},
		{"name", Field{Name: "title", Label: "Again", Type: Text}},
		{"label", Field{Name: "a", Label: " ", Type: Text}},
		{"label", Field{Name: "a", Label: long, Type: Text}},
		{"label", Field{Name: "a", Label: "two\nlines", Type: Text}},
		{"type", Field{Name: "a", Label: "A", Type: "json"}},
		{"type", Field{Name: "a", Label: "A"}},
		{"maxLength", Field{Name: "a", Label: "A", Type: Text, MaxLength: -1}},
		{"maxLength", Field{Name: "a", Label: "A", Type: Text, MaxLength: 100_001}},
		{"maxLength", Field{Name: "a", Label: "A", Type: Date, MaxLength: 5}},
		{"decimals", Field{Name: "a", Label: "A", Type: Number, Decimals: 10}},
		{"decimals", Field{Name: "a", Label: "A", Type: Text, Decimals: 1}},
		{"table", Field{Name: "a", Label: "A", Type: Reference}},
		{"table", Field{Name: "a", Label: "A", Type: Reference, Table: "nothing"}},
		{"table", Field{Name: "a", Label: "A", Type: Text, Table: "thing"}},
		{"choices", Field{Name: "a", Label: "A", Type: Choice}},
		{"choices", Field{Name: "a", Label: "A", Type: Text, Choices: []Option{{"a", "A", true}}}},
		{"choices", Field{Name: "a", Label: "A", Type: Choice, Choices: []Option{{"a", "A", true}, {" a ", "B", true}}}},
		{"choices", Field{Name: "a", Label: "A", Type: Choice, Choices: []Option{{"", "A", true}}}},
		{"mandatory", Field{Name: "a", Label: "A", Type: YesNo, Mandatory: true}},
	} {
		_, err := s.AddField(t.Context(), "ada@example.com", "thing", tc.field)
		refused(t, fmt.Sprintf("%+v", tc.field), err, tc.wrong)
	}
	_, err := s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Again"})
	refused(t, "a second table", err, "name")
	_, err = s.Create(t.Context(), "ada@example.com", Table{Name: "sys_user", Label: "People"})
	refused(t, "a table of Servidora's own", err, "name")
	_, err = s.Create(t.Context(), "ada@example.com", Table{Name: "other", Label: "Other", Fields: []Field{every[0], {Name: "x", Label: "X", Type: "json"}}})
	refused(t, "a wrong field in a new table", err, "fields.1.type")

	// None of that left anything behind.
	c, err := s.Load(t.Context())
	if err != nil || len(c.Tables) != builtIn+1 || len(c.Table("thing").Fields) != 1 {
		t.Errorf("the catalog is %+v, %v", c, err)
	}
	if n := s.scan(t, "SELECT count(*)::text FROM pg_tables WHERE schemaname = 'records' AND tablename ~ '^t[0-9]+$'"); n != "1" {
		t.Errorf("there are %s tables", n)
	}
}

func refused(t *testing.T, what string, err error, field string) {
	t.Helper()
	var known *httpapi.Error
	if !errors.As(err, &known) || known.Fields[field] == "" {
		t.Errorf("%s: %v (%+v), want an error about %s", what, err, known, field)
	}
}

func TestChangeField(t *testing.T) {
	t.Parallel()
	s := newService(t)
	made := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing", Fields: every}))
	title := made.Field("title")
	s.exec(t, "INSERT INTO "+made.SQL()+who+", "+title.Column()+") SELECT $1, 'ada', 'ada', repeat('x', 80)", made.ID)
	file := s.scan(t, "SELECT relfilenode::text FROM pg_class WHERE oid = $1::regclass", made.SQL())

	label, no, length := "Headline", false, 200
	changed := must(t)(s.ChangeField(t.Context(), "ada@example.com", "thing", "title", FieldChange{Label: &label, Mandatory: &no, MaxLength: &length}))
	if f := changed.Field("title"); f.Label != label || f.Mandatory || f.MaxLength != 200 || f.ID != title.ID {
		t.Errorf("got %+v", f)
	}
	s.exec(t, "UPDATE "+made.SQL()+" SET "+title.Column()+" = repeat('x', 200)")
	if after := s.scan(t, "SELECT relfilenode::text FROM pg_class WHERE oid = $1::regclass", made.SQL()); after != file {
		t.Error("a longer text rewrote the table")
	}

	sizes := []Option{{"m", "Medium", true}, {"l", "Large", true}, {"s", "Tiny", false}}
	changed = must(t)(s.ChangeField(t.Context(), "ada@example.com", "thing", "size", FieldChange{Choices: &sizes}))
	if got := changed.Field("size").Choices; len(got) != 3 || got[0].Value != "m" || got[2] != sizes[2] {
		t.Errorf("choices = %+v", got)
	}
	fewer, shorter, more := sizes[:2], 100, []Option{{"a", "A", true}}
	for _, tc := range []struct {
		field, wrong string
		change       FieldChange
	}{
		{"size", "choices", FieldChange{Choices: &fewer}},
		{"title", "choices", FieldChange{Choices: &more}},
		{"title", "maxLength", FieldChange{MaxLength: &shorter}},
		{"cost", "maxLength", FieldChange{MaxLength: &shorter}},
	} {
		_, err := s.ChangeField(t.Context(), "ada@example.com", "thing", tc.field, tc.change)
		refused(t, tc.field, err, tc.wrong)
	}
	if _, err := s.ChangeField(t.Context(), "ada@example.com", "thing", "nothing", FieldChange{}); !errors.Is(err, errNoField) {
		t.Errorf("a missing field gave %v", err)
	}
	if _, err := s.AddField(t.Context(), "ada@example.com", "nothing", every[0]); !errors.Is(err, errNoTable) {
		t.Errorf("a missing table gave %v", err)
	}
}

// Two servers share a database. Each sees what the other changes.
func TestTwoServers(t *testing.T) {
	t.Parallel()
	one := newService(t)
	two := &Service{DB: one.DB}
	must(t)(one.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing"}))
	before, err := two.Load(t.Context())
	if err != nil || before.Table("thing") == nil {
		t.Fatalf("the second server has %+v, %v", before, err)
	}
	if again, _ := two.Load(t.Context()); again != before {
		t.Error("it read the catalog again without a change")
	}
	must(t)(one.AddField(t.Context(), "ada@example.com", "thing", every[1]))
	after, err := two.Load(t.Context())
	if err != nil || len(after.Table("thing").Fields) != 1 || len(before.Table("thing").Fields) != 0 {
		t.Errorf("after the change it has %+v, %v", after, err)
	}
}

// Many people change tables at the same moment, on several servers.
func TestChangesAtOnce(t *testing.T) {
	t.Parallel()
	one := newService(t)
	made := must(t)(one.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing"}))
	servers := []*Service{one, {DB: one.DB}}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			f := Field{Name: fmt.Sprintf("part_%d", i), Label: "Part", Type: Reference, Table: "thing"}
			if _, err := servers[i%2].AddField(t.Context(), "ada@example.com", "thing", f); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	c, err := one.Load(t.Context())
	if err != nil || len(c.Table("thing").Fields) != 8 {
		t.Errorf("got %+v, %v", c.Table("thing"), err)
	}
	if n := one.scan(t, "SELECT count(*)::text FROM pg_indexes WHERE schemaname = 'records' AND indexname LIKE 'i%' AND 'records.' || tablename = $1", made.SQL()); n != "8" {
		t.Errorf("there are %s indexes, want 8", n)
	}
}

func TestReferences(t *testing.T) {
	t.Parallel()
	s := newService(t)
	made := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing", Fields: every}))
	f := made.Field("part_of")
	s.exec(t, "INSERT INTO "+made.SQL()+who+") VALUES ($1, 'a', 'a')", made.ID)
	s.exec(t, "INSERT INTO "+made.SQL()+who+", "+f.Column()+") SELECT $1, 'b', 'b', id FROM "+made.SQL(), made.ID)
	s.exec(t, "DELETE FROM "+made.SQL()+" WHERE created_by = 'a'")
	if left := s.scan(t, "SELECT count(*)::text || count("+f.Column()+") FROM "+made.SQL()); left != "10" {
		t.Errorf("after deleting its target, a record gives %s", left)
	}
	// An index that a server didn't finish is made again.
	index := fmt.Sprintf("records.i%d", f.ID)
	s.exec(t, "INSERT INTO "+made.SQL()+who+") VALUES ($1, 'c', 'c')", made.ID)
	s.exec(t, "DROP INDEX "+index)
	if _, err := s.DB.Exec(t.Context(), fmt.Sprintf("CREATE UNIQUE INDEX CONCURRENTLY i%d ON %s (class)", f.ID, made.SQL())); err == nil {
		t.Fatal("two records with the same class got a unique index")
	}
	if valid := s.scan(t, "SELECT indisvalid::text FROM pg_index WHERE indexrelid = $1::regclass", index); valid != "false" {
		t.Fatalf("the half built index is valid: %s", valid)
	}
	if err := s.AddIndexes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if valid := s.scan(t, "SELECT indisvalid::text FROM pg_index WHERE indexrelid = $1::regclass", index); valid != "true" {
		t.Errorf("the index is valid: %s", valid)
	}
	if err := s.DB.QueryRow(t.Context(), "SELECT FROM pg_locks WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())").Scan(); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a lock is left: %v", err)
	}
}

// A long report holds the table. The change gives up, tries again and works
// when the report ends.
func TestBusyTable(t *testing.T) {
	t.Parallel()
	s := newService(t)
	made := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing"}))
	report, err := s.DB.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = report.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := report.Exec(t.Context(), "SELECT count(*) FROM "+made.SQL()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.AddField(t.Context(), "ada@example.com", "thing", every[1])
		done <- err
	}()
	// Until the change waits for the table, and then until it has given up once.
	for _, want := range []string{"1", "0"} {
		for s.scan(t, "SELECT count(*)::text FROM pg_locks WHERE NOT granted AND relation = $1::regclass", made.SQL()) != want {
			select {
			case err := <-done:
				t.Fatalf("the change ended early with %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	if err := report.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("the change ended with %v", err)
	}
}

// A new table with many references waits a second for all of them, not for each.
func TestPatience(t *testing.T) {
	t.Parallel()
	s := newService(t)
	made := must(t)(s.Create(t.Context(), "ada@example.com", Table{Name: "thing", Label: "Thing"}))
	err := pgx.BeginFunc(t.Context(), s.DB, func(tx pgx.Tx) error {
		e := &edit{Tx: tx, end: time.Now().Add(-time.Second)}
		if err := e.alter(t.Context(), "LOCK TABLE "+made.SQL()); err != nil {
			return err // nobody else has it, so there is nothing to wait for
		}
		var left string
		err := tx.QueryRow(t.Context(), "SHOW lock_timeout").Scan(&left)
		if left != "1ms" {
			t.Errorf("after its time is up, a try waits %s more", left)
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
}

func TestReadingJSON(t *testing.T) {
	t.Parallel()
	var f Field
	if err := json.Unmarshal([]byte(`{"name":"a","type":"choice","maxLength":0,"choices":[{"value":"x","label":"X"},{"value":"y","label":"Y","active":false}]}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.Name != "a" || f.MaxLength != -1 || !f.Choices[0].Active || f.Choices[1].Active {
		t.Errorf("got %+v", f)
	}
	f = Field{}
	if err := json.Unmarshal([]byte(`{"name":"a","maxLength":7}`), &f); err != nil || f.MaxLength != 7 {
		t.Errorf("got %+v, %v", f, err)
	}
}
