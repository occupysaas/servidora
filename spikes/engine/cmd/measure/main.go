// Measure compares three ways to store a table that extends another, with a
// million rows. It creates and drops its own schema, spike_measure, in the
// database that TEST_DATABASE_URL names. Use a throwaway database.
package main

import (
	"context"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	rows   = 1_000_000
	users  = 5_000
	repeat = 200
)

// kinds of task and their share of the rows. Row n is an incident when
// n%10 < 6, a request when it is < 9, and a change otherwise.
var kinds = []struct{ name, where string }{
	{"incident", "n%10<6"}, {"request", "n%10 BETWEEN 6 AND 8"}, {"change", "n%10=9"},
}

const shared = `number text NOT NULL, short_description text NOT NULL, state int NOT NULL,
 priority int NOT NULL, assigned_to int, opened_at timestamptz NOT NULL,
 s1 text, s2 text, s3 text, s4 text, s5 text, s6 text`
const sharedNames = "number,short_description,state,priority,assigned_to,opened_at,s1,s2,s3,s4,s5,s6"

func own(kind string) string {
	return fmt.Sprintf("%[1]s_category int, %[1]s_a text, %[1]s_b text, %[1]s_c text, %[1]s_d text", kind)
}
func ownNames(kind string) string {
	return fmt.Sprintf("%[1]s_category,%[1]s_a,%[1]s_b,%[1]s_c,%[1]s_d", kind)
}

const id = "md5(n::text)::uuid"
const sharedValues = `'TASK'||lpad(n::text,7,'0'), 'Something is wrong with thing '||n, 1+(hashint4(n)&7),
 1+(hashint4(n+1)&3), (hashint4(n+2)&2147483647)%5000, timestamptz '2026-01-01'+n*interval '20 seconds',
 'shared '||n,'shared two','x','y',NULL,NULL`

// Category 0 is rare: about one row in ten thousand.
const ownValues = `CASE WHEN n%10000=0 THEN 0 ELSE 1+(hashint4(n+3)&15) END, 'own '||n, 'own two', NULL, NULL`

func setup() []string {
	s := []string{"DROP SCHEMA IF EXISTS spike_measure CASCADE", "CREATE SCHEMA spike_measure"}
	index := func(t string, class bool) {
		s = append(s, "CREATE UNIQUE INDEX ON "+t+"(number)", "CREATE INDEX ON "+t+"(assigned_to,opened_at DESC)", "CREATE INDEX ON "+t+"(opened_at DESC)")
		if class {
			s = append(s, "CREATE INDEX ON "+t+"(class,opened_at DESC)")
		}
	}
	// joined: shared fields in the parent's table, own fields in the child's.
	s = append(s, "CREATE TABLE j_task(id uuid PRIMARY KEY, class text NOT NULL,"+shared+")")
	for _, k := range kinds {
		s = append(s,
			fmt.Sprintf("INSERT INTO j_task SELECT %s,'%s',%s FROM generate_series(1,%d) n WHERE %s", id, k.name, sharedValues, rows, k.where),
			fmt.Sprintf("CREATE TABLE j_%s(id uuid PRIMARY KEY,%s)", k.name, own(k.name)),
			fmt.Sprintf("INSERT INTO j_%s SELECT %s,%s FROM generate_series(1,%d) n WHERE %s", k.name, id, ownValues, rows, k.where),
			fmt.Sprintf("CREATE INDEX ON j_%[1]s(%[1]s_category)", k.name),
			fmt.Sprintf("ALTER TABLE j_%s ADD FOREIGN KEY(id) REFERENCES j_task ON DELETE CASCADE", k.name))
	}
	index("j_task", true)
	// wide: one table for the whole family.
	all := ""
	for _, k := range kinds {
		all += "," + own(k.name)
	}
	s = append(s, "CREATE TABLE w_task(id uuid PRIMARY KEY, class text NOT NULL,"+shared+all+")")
	for _, k := range kinds {
		s = append(s, fmt.Sprintf("INSERT INTO w_task(id,class,%s,%s) SELECT %s,'%s',%s,%s FROM generate_series(1,%d) n WHERE %s",
			sharedNames, ownNames(k.name), id, k.name, sharedValues, ownValues, rows, k.where))
	}
	index("w_task", true)
	for _, k := range kinds {
		s = append(s, fmt.Sprintf("CREATE INDEX ON w_task(%[1]s_category) WHERE class='%[1]s'", k.name))
	}
	// separate: every table repeats the shared fields. A view unites them.
	var parts []string
	for _, k := range kinds {
		t := "s_" + k.name
		s = append(s, fmt.Sprintf("CREATE TABLE %s(id uuid PRIMARY KEY,%s,%s)", t, shared, own(k.name)),
			fmt.Sprintf("INSERT INTO %s SELECT %s,%s,%s FROM generate_series(1,%d) n WHERE %s", t, id, sharedValues, ownValues, rows, k.where),
			fmt.Sprintf("CREATE INDEX ON %s(%s_category)", t, k.name))
		index(t, false)
		parts = append(parts, fmt.Sprintf("SELECT id,'%s'::text AS class,%s FROM %s", k.name, sharedNames, t))
	}
	s = append(s, "CREATE VIEW s_task AS "+strings.Join(parts, " UNION ALL "))
	return append(s, "VACUUM ANALYZE")
}

type query struct {
	name                   string
	joined, wide, separate string
	args                   func(*rand.Rand) []any
}

func none(*rand.Rand) []any { return nil }

// The joined queries don't filter on class, as the engine doesn't: the join
// alone keeps incidents, and tables that extend incident.
var queries = []query{
	{"one incident by id",
		"SELECT * FROM j_task JOIN j_incident USING(id) WHERE id=$1",
		"SELECT * FROM w_task WHERE id=$1 AND class='incident'",
		"SELECT * FROM s_incident WHERE id=$1",
		func(r *rand.Rand) []any { return []any{uuidOf(r.IntN(rows/10)*10 + 1)} }},
	{"all tasks, newest 50",
		"SELECT * FROM j_task ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_task ORDER BY opened_at DESC LIMIT 50", none},
	{"my open tasks, newest 50",
		"SELECT * FROM j_task WHERE assigned_to=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task WHERE assigned_to=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_task WHERE assigned_to=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		func(r *rand.Rand) []any { return []any{r.IntN(users)} }},
	{"incidents, newest 50",
		"SELECT * FROM j_task JOIN j_incident USING(id) ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task WHERE class='incident' ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_incident ORDER BY opened_at DESC LIMIT 50", none},
	{"changes (a tenth of all tasks), newest 50",
		"SELECT * FROM j_task JOIN j_change USING(id) ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task WHERE class='change' ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_change ORDER BY opened_at DESC LIMIT 50", none},
	{"incidents of a common category, open, newest 50",
		"SELECT * FROM j_task JOIN j_incident USING(id) WHERE incident_category=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task WHERE class='incident' AND incident_category=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_incident WHERE incident_category=$1 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		func(r *rand.Rand) []any { return []any{1 + r.IntN(16)} }},
	{"incidents of a rare category, open, newest 50",
		"SELECT * FROM j_task JOIN j_incident USING(id) WHERE incident_category=0 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM w_task WHERE class='incident' AND incident_category=0 AND state<6 ORDER BY opened_at DESC LIMIT 50",
		"SELECT * FROM s_incident WHERE incident_category=0 AND state<6 ORDER BY opened_at DESC LIMIT 50", none},
	{"count incidents by category and priority (20 runs)",
		"SELECT count(*) FROM j_task JOIN j_incident USING(id) WHERE incident_category=$1 AND priority=2",
		"SELECT count(*) FROM w_task WHERE class='incident' AND incident_category=$1 AND priority=2",
		"SELECT count(*) FROM s_incident WHERE incident_category=$1 AND priority=2",
		func(r *rand.Rand) []any { return []any{1 + r.IntN(16)} }},
}

func uuidOf(n int) string {
	var s string
	must(pool.QueryRow(ctx, "SELECT md5($1::int::text)::uuid::text", n).Scan(&s))
	return s
}

var (
	ctx  = context.Background()
	pool *pgxpool.Pool
)

func must(e error) {
	if e != nil {
		log.Fatal(e)
	}
}
func exec(sql string, args ...any) time.Duration {
	at := time.Now()
	if _, e := pool.Exec(ctx, sql, args...); e != nil {
		log.Fatalf("%s: %v", sql, e)
	}
	return time.Since(at)
}
func ms(d time.Duration) string { return fmt.Sprintf("%.2f", float64(d.Microseconds())/1000) }
func spread(d []time.Duration) string {
	slices.Sort(d)
	return ms(d[len(d)/2]) + " / " + ms(d[len(d)*95/100])
}

func timed(n int, one func(i int)) string {
	for i := range 10 {
		one(-1 - i)
	}
	d := make([]time.Duration, n)
	for i := range d {
		at := time.Now()
		one(i)
		d[i] = time.Since(at)
	}
	return spread(d)
}

func read(sql string, args []any) {
	r, e := pool.Query(ctx, sql, args...)
	must(e)
	for r.Next() {
		_, e = r.Values()
		must(e)
	}
	must(r.Err())
}

// write adds one incident in the given layout, then changes a shared and an
// own field of it, in one transaction each.
func write(layout string, n int) {
	const v = "'N'||$1::int,'New',1,2,3,now(),'a','b','c','d',NULL,NULL"
	insert := map[string][]string{
		"joined":   {"INSERT INTO j_task SELECT md5('w'||$1::int)::uuid,'incident'," + v, "INSERT INTO j_incident SELECT md5('w'||$1::int)::uuid,3,'a','b',NULL,NULL"},
		"wide":     {"INSERT INTO w_task(id,class," + sharedNames + "," + ownNames("incident") + ") SELECT md5('w'||$1::int)::uuid,'incident'," + v + ",3,'a','b',NULL,NULL"},
		"separate": {"INSERT INTO s_incident(id," + sharedNames + "," + ownNames("incident") + ") SELECT md5('w'||$1::int)::uuid," + v + ",3,'a','b',NULL,NULL"},
	}[layout]
	update := map[string][]string{
		"joined":   {"UPDATE j_task SET state=2 WHERE id=md5('w'||$1::int)::uuid", "UPDATE j_incident SET incident_a='z' WHERE id=md5('w'||$1::int)::uuid"},
		"wide":     {"UPDATE w_task SET state=2,incident_a='z' WHERE id=md5('w'||$1::int)::uuid"},
		"separate": {"UPDATE s_incident SET state=2,incident_a='z' WHERE id=md5('w'||$1::int)::uuid"},
	}[layout]
	for _, group := range [][]string{insert, update} {
		must(pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			for _, q := range group {
				if _, e := tx.Exec(ctx, q, n); e != nil {
					return e
				}
			}
			return nil
		}))
	}
}

// alter changes tables in one transaction that gives up on a lock after a
// second, and tries again. It returns the time taken and the attempts.
func alter(statements ...string) (time.Duration, int) {
	at := time.Now()
	for try := 1; ; try++ {
		e := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, e := tx.Exec(ctx, "SET LOCAL lock_timeout='1s'"); e != nil {
				return e
			}
			for _, q := range statements {
				if _, e := tx.Exec(ctx, q); e != nil {
					return e
				}
			}
			return nil
		})
		if e == nil {
			return time.Since(at), try
		}
		if pe, ok := e.(*pgconn.PgError); !ok || pe.Code != "55P03" {
			log.Fatal(e)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func main() {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		log.Fatal("set TEST_DATABASE_URL to a throwaway database")
	}
	c, e := pgxpool.ParseConfig(url)
	must(e)
	c.ConnConfig.RuntimeParams["search_path"] = "spike_measure"
	c.MaxConns = 12
	pool, e = pgxpool.NewWithConfig(ctx, c)
	must(e)
	defer pool.Close()
	var version string
	must(pool.QueryRow(ctx, "SHOW server_version").Scan(&version))
	at := time.Now()
	for _, q := range setup() {
		exec(q)
	}
	fmt.Printf("PostgreSQL %s, %d rows in each layout, loaded in %.0f s\n\n", version, rows, time.Since(at).Seconds())

	fmt.Println("Milliseconds, median / 95th percentile\n\n| Operation | joined | wide | separate |\n|---|---|---|---|")
	r := rand.New(rand.NewPCG(3, 3))
	for _, q := range queries {
		n := repeat
		if strings.HasPrefix(q.name, "count") {
			n = 20
		}
		fmt.Printf("| %s |", q.name)
		// Every layout gets the same inputs, run once untimed to warm the cache.
		args := make([][]any, n)
		for i := range args {
			args[i] = q.args(r)
		}
		for _, sql := range []string{q.joined, q.wide, q.separate} {
			for _, a := range args {
				read(sql, a)
			}
			fmt.Printf(" %s |", timed(n, func(i int) { read(sql, args[max(i, 0)]) }))
		}
		fmt.Println()
	}
	fmt.Print("| add an incident, then change it |")
	for _, l := range []string{"joined", "wide", "separate"} {
		fmt.Printf(" %s |", timed(repeat, func(i int) { write(l, i) }))
	}
	fmt.Print("\n| size with indexes, MB |")
	for _, p := range []string{"j", "w", "s"} {
		var mb int64
		must(pool.QueryRow(ctx, `SELECT (sum(pg_total_relation_size(c.oid))/1048576)::bigint FROM pg_class c JOIN pg_namespace n ON n.oid=relnamespace
			WHERE nspname='spike_measure' AND relkind='r' AND relname LIKE $1||'\_%'`, p).Scan(&mb))
		fmt.Printf(" %d |", mb)
	}

	fmt.Println("\n\n| Adding a field, no other work | ms |\n|---|---|")
	one := func(name string, q ...string) { d, _ := alter(q...); fmt.Printf("| %s | %s |\n", name, ms(d)) }
	one("joined: shared field, empty", "ALTER TABLE j_task ADD new1 text")
	one("joined: shared field with a fixed default", "ALTER TABLE j_task ADD new2 int NOT NULL DEFAULT 5")
	one("joined: field of incidents only", "ALTER TABLE j_incident ADD new1 text")
	one("joined: shared field with a calculated default that is the same for all rows", "ALTER TABLE j_task ADD new4 timestamptz DEFAULT now()")
	one("wide: any field", "ALTER TABLE w_task ADD new1 text")
	one("separate: shared field, in three tables and the view", "ALTER TABLE s_incident ADD new1 text", "ALTER TABLE s_request ADD new1 text", "ALTER TABLE s_change ADD new1 text",
		"CREATE OR REPLACE VIEW s_task AS SELECT id,'incident'::text AS class,"+sharedNames+",new1 FROM s_incident UNION ALL SELECT id,'request',"+sharedNames+",new1 FROM s_request UNION ALL SELECT id,'change',"+sharedNames+",new1 FROM s_change")
	fmt.Printf("| joined: index on a shared field, built concurrently | %s |\n", ms(exec("CREATE INDEX CONCURRENTLY ON j_task(new2)")))
	fmt.Printf("| joined: a default calculated for each row, which rewrites the table | %s |\n", ms(exec("ALTER TABLE j_task ADD new3 uuid DEFAULT gen_random_uuid()")))
	fmt.Printf("| joined: limit the length of a text field, for new values | %s |\n", ms(exec("ALTER TABLE j_task ADD CONSTRAINT l CHECK(length(new1)<=80) NOT VALID")))

	// Four people keep saving while a field is added, first alone and then
	// behind a report that holds the table for three seconds.
	fmt.Println("\n| Adding a shared field (joined) while four people save | field added after, ms | tries | saves | slowest save, ms |\n|---|---|---|---|---|")
	for i, report := range []bool{false, true} {
		var wg sync.WaitGroup
		var mu sync.Mutex
		stop, saves, slowest := make(chan struct{}), 0, time.Duration(0)
		for w := range 4 {
			wg.Go(func() {
				for n := 1_000_000 * (1 + w + 4*i); ; n++ {
					select {
					case <-stop:
						return
					default:
					}
					at := time.Now()
					write("joined", n)
					d := time.Since(at)
					mu.Lock()
					saves++
					slowest = max(slowest, d)
					mu.Unlock()
				}
			})
		}
		time.Sleep(500 * time.Millisecond)
		name := "nothing else"
		if report {
			name = "a report reads for 3 s"
			wg.Go(func() { read("SELECT count(*), pg_sleep(3) FROM (SELECT 1 FROM j_task LIMIT 1) x", nil) })
			time.Sleep(200 * time.Millisecond)
		}
		d, tries := alter(fmt.Sprintf("ALTER TABLE j_task ADD busy%d text", i))
		time.Sleep(500 * time.Millisecond)
		close(stop)
		wg.Wait()
		fmt.Printf("| %s | %s | %d | %d | %s |\n", name, ms(d), tries, saves, ms(slowest))
	}
	exec("DROP SCHEMA spike_measure CASCADE")
}
