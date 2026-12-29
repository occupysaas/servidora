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

- **joined:** shared fields in the parent's table, own fields in the child's
- **wide:** one table for the whole family
- **separate:** each table repeats the shared fields, and a view unites them

PostgreSQL 18.7 (Debian 18.7-1.pgdg13+5), 1000000 rows in each layout, loaded in 48 s

Milliseconds, median / 95th percentile

| Operation | joined | wide | separate |
|---|---|---|---|
| one incident by id | 0.09 / 0.17 | 0.05 / 0.16 | 0.07 / 0.12 |
| all tasks, newest 50 | 0.17 / 0.24 | 0.16 / 0.26 | 0.21 / 0.29 |
| my open tasks, newest 50 | 0.27 / 0.37 | 0.26 / 0.37 | 0.36 / 0.45 |
| incidents, newest 50 | 0.31 / 0.42 | 0.20 / 0.31 | 0.21 / 0.29 |
| incidents of a common category, open, newest 50 | 2.65 / 3.56 | 0.54 / 0.68 | 0.39 / 0.49 |
| incidents of a rare category, open, newest 50 | 0.59 / 0.73 | 0.25 / 0.35 | 0.23 / 0.30 |
| count incidents by category and priority (20 runs) | 57.27 / 68.20 | 23.42 / 30.42 | 20.97 / 24.20 |
| add an incident, then change it | 9.13 / 19.12 | 7.52 / 10.31 | 7.26 / 10.26 |
| size with indexes, MB | 424 | 343 | 301 |

| Adding a field, no other work | ms |
|---|---|
| joined: shared field, empty | 15.29 |
| joined: shared field with a fixed default | 13.11 |
| joined: field of incidents only | 3.76 |
| wide: any field | 3.47 |
| separate: shared field, in three tables and the view | 8.89 |
| joined: index on a shared field, built concurrently | 392.73 |
| joined: a default that must be calculated, which rewrites the table | 9111.97 |
| joined: limit the length of a text field, for new values | 6.44 |

| Adding a shared field (joined) while four people save | field added after, ms | tries | saves | slowest save, ms |
|---|---|---|---|---|
| nothing else | 29.56 | 1 | 236 | 50.82 |
| a report reads for 3 s | 2811.40 | 3 | 423 | 1017.23 |
