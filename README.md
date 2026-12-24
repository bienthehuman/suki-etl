# Agos

Agos (Filipino for "flow") streams [Suki](https://github.com/bienthehuman/suki)'s stock movements into a live warehouse dashboard. It reads Suki's append-only stock ledger without changing Suki, keeps its own PostgreSQL reporting store, and is built with [Laravel for Go](https://laravel.com/go).

**Status:** scaffold, reporting tables, a test ledger, a load generator a pipeline that copies and totals movements, a command that checks it against the ledger, and a live dashboard. The load test results are not published yet. See the [spec](docs/SPEC.md) and [progress](docs/PROGRESS.md).

## Requirements

- Go 1.27 or later
- Node.js 22.18 or later in the 22.x line, or 24.11 or later in the 24.x line
- PostgreSQL 16
- MySQL 8.4, for the test ledger

## Setup

```shell
cp .env.example .env        # then set DATABASE_URL to match your PostgreSQL login
createdb agos
docker run -d --name agos-mysql -e MYSQL_ROOT_PASSWORD=secret -p 127.0.0.1:3306:3306 mysql:8.4
npm ci
go run . key:generate
go run . migrate
go run . db:seed             # adds test@example.com with the password "password"
go run . ledger:create       # wait for MySQL to finish starting first
npm run build
go run .                    # http://localhost:8000
```

`npm run dev` runs the server, queue worker and Vite together, with reloading.

## Checks

CI runs these on every pull request:

```shell
gofmt -l .                  # prints nothing when formatted
go vet ./...
go mod tidy -diff
go test -race ./...         # needs PostgreSQL and MySQL
npm run check
npm run types:check
npm run build
```

Tests create and use their own databases, named `agos_test_1` and up, beside the one in `DATABASE_URL`. The ledger tests also create and drop MySQL databases and logins named `agos_test_*` on the server in `LEDGER_ADMIN_URL`.

## The ledger Agos reads

Agos reads the MySQL database in `SUKI_DATABASE_URL` with a login that can only select from `stock_movements`, `products` and `warehouses`.

For development and tests, `ledger:create` builds a copy of those three tables and that login. The copy matches Suki's migrations at commit `258769a`, except that `created_by` has no foreign key, because there is no `users` table. The command refuses any database that already holds tables it didn't make, so it can't touch Suki's own.

To read a real Suki instead, have its database administrator create the login:

```sql
CREATE USER 'agos_reader'@'%' IDENTIFIED BY 'a-strong-password';
GRANT SELECT ON suki.stock_movements TO 'agos_reader'@'%';
GRANT SELECT ON suki.products TO 'agos_reader'@'%';
GRANT SELECT ON suki.warehouses TO 'agos_reader'@'%';
```

## Running the pipeline

`pipeline:run` copies movements from the ledger into PostgreSQL until it's stopped:

```shell
go run . pipeline:run --workers=4 --batch=5000 --queue=8
```

- One reader polls the ledger by ID every 200 ms and fills a bounded queue. When PostgreSQL slows down, the queue fills and the reader waits.
- Workers save each batch, its stock positions and its minute totals in one transaction. The checkpoint moves only when every lower batch is saved, and a batch that is read twice changes nothing.
- A movement can commit after one with a higher ID. When IDs are skipped, the pipeline records them in `pipeline_gaps` and rechecks them on every poll for 5 minutes. Late movements are saved as usual, and IDs that never appear are marked as abandoned, because MySQL also skips the IDs of rolled-back transactions.
- Product names, warehouse names and reorder points are copied from the ledger every 60 seconds.
- At most once per second, it records its health and tells open dashboards to update. If Reverb is down, movements are still copied.
- When a database goes away, the pipeline keeps retrying, waiting up to 30 seconds between attempts.
- On Ctrl+C or `SIGTERM` it stops reading and has 10 seconds to save what is queued.
- Rows that fail a check go to `rejected_movements` with the reason.

It refuses to start if its login can do more than read the three tables, or if a column it reads is missing.

## The dashboard

The dashboard needs three processes, each in its own terminal:

```shell
go run . reverb:start       # the WebSocket server, on port 8080
go run . pipeline:run
go run .                    # http://localhost:8000/dashboard
```

Signed-in users see units in and out today, movements per minute, top moving products, low stock and the pipeline's health, for all warehouses or one. Updates carry no data. They tell the page to read PostgreSQL again, so a missed update never leaves a wrong number behind.

If no update arrives for 10 seconds, the page says its data may be out of date. An idle pipeline still reports every 5 seconds, so a quiet ledger doesn't trigger that.

`db:seed` is for development only, because its password is public. The Reverb key in `.env` is built into the page, so run `npm run build` again after changing it.

## Checking against the ledger

`pipeline:reconcile` compares every movement up to the checkpoint with the ledger, then checks that the totals add up. It lists the differences and fails if there are any:

```shell
go run . pipeline:reconcile
go run . pipeline:reconcile --fix   # repair them from the ledger
```

It can run while the pipeline does. Newer movements that the pipeline hasn't reached yet are counted but not compared. With `--fix`, the pipeline waits while the totals are corrected.

When you update from a version that didn't keep totals, stop the pipeline, run `go run . migrate`, then start it again.

## Generating load

`ledger:load` writes generated movements to the test ledger:

```shell
go run . ledger:load --rate=1000 --duration=10m
```

It uses 20 parallel writers, mixes Suki's movement types, rolls back 1% of transactions and holds 1% open for 100 to 500 ms before committing. It fails if the committed rate misses the target by more than 5%, and refuses any database that `ledger:create` didn't make.

Each committed movement is logged to a CSV file in `storage/logs` with its ID and commit time in milliseconds. The time is taken just before the commit is sent, so delays measured from it are never understated.

## Versions

Laravel for Go is in beta, so its version is pinned in `go.mod` (currently v0.5.0). Agent and contributor rules are in [AGENTS.md](AGENTS.md).
