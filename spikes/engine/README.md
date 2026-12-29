# Table engine study

Throwaway code for roadmap item F3. The conclusions are in the
[study](../../docs/superpowers/specs/2026-12-28-f3-engine-study-design.md). Nothing here ships.

- `engine.go` is a small engine where tables are data and one can extend another.
- `cmd/measure` compares three ways to store an extended table.

Use a throwaway database. PostgreSQL 18 or later is needed, for `uuidv7()`.

```bash
podman run -d --rm --name engine-spike --memory 2g -e POSTGRES_PASSWORD=spike \
  -p 127.0.0.1:55433:5432 docker.io/library/postgres:18 -c shared_buffers=512MB -c max_wal_size=4GB
export TEST_DATABASE_URL='postgres://postgres:spike@127.0.0.1:55433/postgres'
go test -race .          # the proof
go run ./cmd/measure     # the figures, in about 80 seconds
podman stop engine-spike
```

## Figures

One run on 2026-12-28 on a desktop computer that was also doing other work, with 20 threads
and 2 GB for the database. Compare the columns with each other. They say nothing about
production.

- **joined:** shared fields in the parent's table, own fields in the child's. As in the
  engine, the join alone picks the table, with no condition on the class
- **wide:** one table for the whole family
- **separate:** each table repeats the shared fields, and a view unites them

PostgreSQL 18.7 (Debian 18.7-1.pgdg13+5), 1000000 rows in each layout, loaded in 29 s

Milliseconds, median / 95th percentile

| Operation | joined | wide | separate |
|---|---|---|---|
| one incident by id | 0.19 / 0.35 | 0.12 / 0.21 | 0.17 / 0.28 |
| all tasks, newest 50 | 0.23 / 0.30 | 0.27 / 0.37 | 0.30 / 0.41 |
| my open tasks, newest 50 | 0.38 / 0.54 | 0.37 / 0.56 | 0.39 / 0.50 |
| incidents, newest 50 | 0.40 / 0.51 | 0.20 / 0.30 | 0.19 / 0.28 |
| changes (a tenth of all tasks), newest 50 | 0.77 / 1.21 | 0.11 / 0.23 | 0.12 / 0.28 |
| incidents of a common category, open, newest 50 | 2.19 / 3.23 | 0.35 / 0.53 | 0.20 / 0.38 |
| incidents of a rare category, open, newest 50 | 0.31 / 0.57 | 0.18 / 0.24 | 0.17 / 0.24 |
| count incidents by category and priority (20 runs) | 43.65 / 58.09 | 15.12 / 17.39 | 9.46 / 9.86 |
| add an incident, then change it | 7.13 / 8.29 | 6.42 / 7.46 | 6.57 / 7.75 |
| size with indexes, MB | 424 | 343 | 301 |

| Adding a field, no other work | ms |
|---|---|
| joined: shared field, empty | 5.04 |
| joined: shared field with a fixed default | 5.51 |
| joined: field of incidents only | 3.43 |
| joined: shared field with a calculated default that is the same for all rows | 3.39 |
| wide: any field | 3.58 |
| separate: shared field, in three tables and the view | 5.98 |
| joined: index on a shared field, built concurrently | 204.37 |
| joined: a default calculated for each row, which rewrites the table | 4072.03 |
| joined: limit the length of a text field, for new values | 5.15 |

| Adding a shared field (joined) while four people save | field added after, ms | tries | saves | slowest save, ms |
|---|---|---|---|---|
| nothing else | 14.78 | 1 | 288 | 45.19 |
| a report reads for 3 s | 2812.17 | 3 | 501 | 1015.56 |
