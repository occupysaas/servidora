package engine

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// start gives each test its own empty schema.
func start(t *testing.T) (*Engine, context.Context) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	c, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	name := "spike_engine"
	c.ConnConfig.RuntimeParams["search_path"] = name
	db, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = db.Exec(ctx, "DROP SCHEMA IF EXISTS "+name+" CASCADE") }
	drop()
	t.Cleanup(func() { drop(); db.Close() })
	if _, err = db.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	e, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	return e, ctx
}

// family makes task, incident and request (which extend it), and
// major_incident (which extends incident).
func family(t *testing.T) (*Engine, context.Context) {
	t.Helper()
	e, ctx := start(t)
	for _, x := range [][2]string{{"task", ""}, {"incident", "task"}, {"request", "task"}, {"major_incident", "incident"}} {
		check(t, e.CreateTable(ctx, x[0], x[1]))
	}
	check(t, e.AddField(ctx, "task", Field{Name: "number", Type: "text"}))
	check(t, e.AddField(ctx, "task", Field{Name: "priority", Type: "number"}))
	check(t, e.AddField(ctx, "incident", Field{Name: "severity", Type: "number"}))
	check(t, e.AddField(ctx, "request", Field{Name: "item", Type: "text"}))
	check(t, e.AddField(ctx, "major_incident", Field{Name: "bridge", Type: "text"}))
	return e, ctx
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, e *Engine, ctx context.Context, table string, v map[string]any) string {
	t.Helper()
	id, err := e.Insert(ctx, table, "", v)
	check(t, err)
	return id
}

func TestListCrossesTheFamily(t *testing.T) {
	e, ctx := family(t)
	add(t, e, ctx, "request", map[string]any{"number": "T1", "priority": 1, "item": "laptop"})
	add(t, e, ctx, "incident", map[string]any{"number": "T2", "priority": 1, "severity": 2})
	add(t, e, ctx, "major_incident", map[string]any{"number": "T3", "priority": 1, "severity": 1, "bridge": "room 5"})
	add(t, e, ctx, "incident", map[string]any{"number": "T4", "priority": 4, "severity": 2})

	tasks, err := e.List(ctx, "task", "number", Filter{"priority", 1})
	check(t, err)
	if len(tasks) != 3 || tasks[0]["class"] != "request" || tasks[1]["class"] != "incident" || tasks[2]["class"] != "major_incident" {
		t.Fatalf("tasks: %v", tasks)
	}
	if _, there := tasks[1]["severity"]; there {
		t.Error("a list of tasks shows a field of incidents")
	}
	incidents, err := e.List(ctx, "incident", "number", Filter{"severity", 1}, Filter{"priority", 1})
	check(t, err)
	if len(incidents) != 1 || incidents[0]["number"] != "T3" || incidents[0]["class"] != "major_incident" {
		t.Fatalf("incidents by own and shared field: %v", incidents)
	}
	major, err := e.List(ctx, "major_incident", "")
	check(t, err)
	if len(major) != 1 || major[0]["bridge"] != "room 5" || major[0]["severity"] != int64(1) || major[0]["number"] != "T3" {
		t.Fatalf("three levels: %v", major)
	}
}

func TestFieldNamesAreUniqueInAFamily(t *testing.T) {
	e, ctx := family(t)
	for _, x := range []struct{ table, field, why string }{
		{"major_incident", "number", "a table above has it"},
		{"task", "bridge", "a table below has it"},
	} {
		if e.AddField(ctx, x.table, Field{Name: x.field, Type: "text"}) == nil {
			t.Errorf("%s.%s was added although %s", x.table, x.field, x.why)
		}
	}
	check(t, e.AddField(ctx, "request", Field{Name: "severity", Type: "text"})) // a sibling's name is free
	if _, err := e.Insert(ctx, "incident", "", map[string]any{"item": "laptop"}); err == nil {
		t.Error("an incident took a field of requests")
	}
	tasks, err := e.List(ctx, "task", "")
	check(t, err)
	if len(tasks) != 0 {
		t.Errorf("a refused record left %v behind", tasks)
	}
}

func TestReferenceToAParentTakesAnyOfItsTables(t *testing.T) {
	e, ctx := family(t)
	check(t, e.CreateTable(ctx, "comment", ""))
	check(t, e.AddField(ctx, "comment", Field{Name: "about", Type: "reference", Target: "task"}))
	check(t, e.AddField(ctx, "comment", Field{Name: "major", Type: "reference", Target: "major_incident"}))
	incident := add(t, e, ctx, "incident", map[string]any{"number": "T1"})
	add(t, e, ctx, "comment", map[string]any{"about": incident})
	if _, err := e.Insert(ctx, "comment", "", map[string]any{"major": incident}); err == nil {
		t.Error("a reference to major incidents took an ordinary incident")
	}
	if _, err := e.Insert(ctx, "comment", "", map[string]any{"about": "00000000000000000000000000000001"}); err == nil {
		t.Error("a reference took a record that doesn't exist")
	}
}

func TestImportedRecordsKeepTheirIDs(t *testing.T) {
	e, ctx := family(t)
	const id = "a1b2c3d4e5f60718293a4b5c6d7e8f90" // made up
	got, err := e.Insert(ctx, "incident", id, nil)
	check(t, err)
	list, err := e.List(ctx, "task", "")
	check(t, err)
	if got != id || len(list) != 1 || list[0]["id"] != id {
		t.Fatalf("got %s and %v", got, list)
	}
	if _, err = e.Insert(ctx, "request", id, nil); err == nil {
		t.Error("two records of one family share an id")
	}
	if _, err = e.Insert(ctx, "request", "not an id", nil); err == nil {
		t.Error("a malformed id was taken")
	}
}

func TestAddFieldsWhilePeopleSave(t *testing.T) {
	e, ctx := family(t)
	stop := make(chan struct{})
	saved := make([]int, 4)
	var wg sync.WaitGroup
	for w := range saved {
		wg.Go(func() {
			for {
				if _, err := e.Insert(ctx, "major_incident", "", map[string]any{"number": "T", "severity": 1}); err != nil {
					t.Error(err)
					return
				}
				saved[w]++
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	for _, x := range [][2]string{{"task", "one"}, {"incident", "two"}, {"major_incident", "three"}} {
		check(t, e.AddField(ctx, x[0], Field{Name: x[1], Type: "text"}))
	}
	close(stop)
	wg.Wait()
	total := 0
	for _, n := range saved {
		total += n
	}
	list, err := e.List(ctx, "major_incident", "")
	check(t, err)
	if len(list) != total {
		t.Fatalf("%d records, but %d saves succeeded", len(list), total)
	}
	if _, there := list[0]["one"]; !there {
		t.Error("the new shared field is missing")
	}
}
