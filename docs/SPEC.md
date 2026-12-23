# Real-time ETL pipeline spec

Dec 23, 2026 · @Bien

## Summary

This service streams [Suki](https://github.com/bienthehuman/suki)’s stock movements into a live warehouse dashboard, built with [Laravel Go](https://laravel.com/go). It reads Suki’s stock ledger without changing Suki’s code, keeps its own PostgreSQL reporting store, and pushes updates to the browser within 2 seconds.

**Working name:** Agos, Filipino for “flow”. Rename it freely.

**Why Suki:** `stock_movements` is append-only, so it already behaves like an event stream. Suki’s README also lists moving reports off the primary database as a next step at scale. This project is one answer to that.

**What it proves:** a Go pipeline can copy a busy ledger with no lost or double-counted rows, survive a crash mid-batch, and show the totals live. A command compares its totals with Suki’s to prove it.

## Goals and limits

Version 1 is done when every target below passes on one laptop. The numbers are proposed targets, not measured results.

| Target | Measure |
| --- | --- |
| Sustained load | 1,000 movements per second for 10 minutes |
| Burst | 5,000 per second for 60 seconds, backlog cleared within 60 seconds |
| Commit in the source to stored in PostgreSQL | p95 of 1 second or less |
| Commit in the source to visible on the dashboard | p95 of 2 seconds or less |
| Accuracy | 0 missing and 0 double-counted movements after every test |
| Memory | Pipeline process stays under 256 MB during the burst |

**Out of scope for version 1**

- Writing anything back to Suki
- Orders, invoices and customers: stock movements only
- Reserved stock, so the dashboard shows on-hand quantity, not available quantity
- Suki’s other databases: this reads MySQL 8.4 only
- Kafka, Kubernetes and paid hosting

## Architecture

One Laravel Go codebase runs as two processes: a pipeline that moves data and a web app that shows it. PostgreSQL is the source of truth for the dashboard, so a missed live update never loses data.

*Diagram: Every movement reaches the dashboard through one checkpointed pipeline (Data flow from Suki's ledger to the live dashboard)*

+ Pipeline process (Go)
  + Reader · polls by movement ID · rechecks missing IDs
  + Bounded queue · full queue slows reader
  + Worker pool · checks and batches rows · retries failed batches
  + Publisher · one combined update · per second at most
+ Suki MySQL · stock\_movements ledger · products, warehouses · read-only login
+ PostgreSQL · movements and totals · checkpoint, gap list
+ Reverb · WebSocket server private channel
+ Live dashboard (Inertia + React) · stock flow, top movers, pipeline health
+ Suki MySQL → Reader
+ Reader → Bounded queue
+ Bounded queue → Worker pool
+ Worker pool → PostgreSQL
+ PostgreSQL → Publisher
+ Publisher → Reverb
+ Reverb → Live dashboard (Inertia + React): live update
+ PostgreSQL → Live dashboard (Inertia + React): page data

### Key decisions

| Decision | Reason |
| --- | --- |
| Read the ledger by polling, every 200 ms | Suki needs no code change. A change-data-capture tool would add infrastructure for one table |
| Goroutines for ingestion, not the framework’s job queue | One queued job per movement adds a database or Redis write for each row |
| Bounded queue between reader and workers | When PostgreSQL slows down, the reader waits instead of filling memory |
| Save rows, totals and progress safely in PostgreSQL | A crash can cause a batch to be read again, but never counted twice |
| Send at most one live update per second | 1,000 movements per second would otherwise mean 1,000 screen refreshes |
| No Redis in version 1 | PostgreSQL and Reverb cover the need. Add it only if a load test shows a reason |

### The hard part: movements that commit out of order

Movement 41 can be created before 42 but commit after it. A reader that has already moved past 42 would then miss 41 forever.

[Talaan](https://github.com/bienthehuman/talaan/blob/main/docs/writeups/pull-gap.md) fixes this same problem with a lock on the writer. Agos can’t change the writer, so it must solve it on the reader:

1. When the reader sees 40 then 42, it processes 42 and records 41 as a gap.
2. It rechecks open gaps on every poll for 5 minutes.
3. If 41 appears, it is processed normally. If not, it is marked as abandoned, because MySQL also leaves gaps when a transaction rolls back.
4. The reconcile command catches anything that arrives after the 5 minutes, and repairs it.

## Data and requirements

### Tables in PostgreSQL

| Table | Key | Holds |
| --- | --- | --- |
| `movements` | Suki’s movement `id` | Product, warehouse, signed quantity, type, reference, Suki’s `created_at`, and our `stored_at` |
| `stock_positions` | product + warehouse | On-hand quantity, the sum of all movements |
| `minute_totals` | warehouse + minute + type | Movement count, units in, units out |
| `products`, `warehouses` | Suki’s `id` | Names, SKU and reorder point, refreshed every 60 seconds |
| `pipeline_checkpoint` | source name | Highest ID below which every batch is saved |
| `pipeline_gaps` | movement `id` | First seen, status: open, filled or abandoned |
| `rejected_movements` | movement `id` | Raw row and the reason it failed checks |

Times are stored in UTC and shown in Asia/Manila.

### Pipeline rules

1. **Read only.** Connect with a MySQL login that has `SELECT` on `stock_movements`, `products` and `warehouses`, and nothing else.
2. **No double counting.** Insert movements with `ON CONFLICT DO NOTHING`, then update totals only from the rows that were really inserted, in the same transaction.
3. **Safe progress.** Move the checkpoint only when every lower batch is saved, even if a later worker finishes first.
4. **No deadlock loops.** Update total rows in a fixed sorted order, and retry a deadlocked transaction up to 3 times.
5. **Retries.** Wait longer after each connection failure, up to 30 seconds, and keep going without a restart.
6. **Bad rows.** Put an invalid row in `rejected_movements` and continue. Never drop one silently.
7. **Clean shutdown.** On a stop signal, stop reading, finish queued batches within 10 seconds, then exit.
8. **Reconcile.** A command compares row counts and on-hand sums with Suki, lists differences, and repairs them with `--fix`.

### Dashboard

Signed-in users see one page with a warehouse filter:

- Units in and out today
- Movements per minute for the last 60 minutes, by type
- Top 10 moving products in the last hour
- Products with on-hand stock at or below their reorder point
- Pipeline health: rows per second, delay, open gaps, rejected rows and last movement time

If no update arrives for 10 seconds, the page says the data may be out of date. After a reconnect, it reloads its data from PostgreSQL.

## Testing

Each guarantee has a test that tries to break it, run in CI against real MySQL and PostgreSQL. CI also runs Go’s race detector.

| Guarantee | Test |
| --- | --- |
| No movement is lost when commits land out of order | Concurrent writers commit with random delays. Every ID arrives once |
| The gap check is really needed | The same test with gap tracking off must lose rows |
| Rolled-back movements don’t block progress | Force rollbacks. Gaps become abandoned and the reader continues |
| A crash never double counts | Kill the process mid-batch, restart, then reconcile with 0 differences |
| A database outage heals by itself | Stop PostgreSQL for 30 seconds under load, then the backlog clears |
| Memory stays bounded | Slow the writes down. The queue never passes its limit |
| Suki can’t be changed | `INSERT`, `UPDATE` and `DELETE` with the reader login are refused |
| Private data stays private | A signed-out visitor can’t join the dashboard channel |

### Load test

- **Setup:** a generator writes to a separate MySQL database with the same ledger columns. It must refuse to run against Suki’s own database.
- **Realism:** mix movement types, use 20 parallel writers, roll back 1% of transactions and delay 1% before commit.
- **Delay measurement:** the generator logs each commit time in milliseconds. Suki’s `created_at` only stores whole seconds, so it can’t measure this.
- **Runs:** compare 1, 2, 4 and 8 workers, and publish the results with the laptop’s specs, including any missed target.
- **Finish:** every run ends with reconcile. A fast run with one wrong total is a failed run.

## Delivery plan

The work ships as eight small pull requests, with at most two open at a time. PRs 1 to 6 can be reviewed from a phone through CI. PRs 7 and 8 need the laptop.

| PR | Scope | Accept when |
| --- | --- | --- |
| 1 | Laravel Go scaffold with a pinned version, `AGENTS.md` rules, CI | A clean checkout builds and CI passes |
| 2 | PostgreSQL tables, the test copy of the ledger, read-only login | Migrations run from empty, and writes with the reader login fail |
| 3 | Load generator | It holds the requested rate within 5% and refuses Suki’s database |
| 4 | Reader, queue, workers, checkpoint | The crash and memory tests pass |
| 5 | Gap tracking | The out-of-order test passes, and fails with tracking off |
| 6 | Totals and the reconcile command | Reconcile finds and repairs a planted error |
| 7 | Live dashboard | An update shows within 2 seconds, and the page recovers after a disconnect |
| 8 | Load test, results, README and demo recording | Every target has a published result |

### Rules for the agent

- One PR per row, stacked on the one before it. Stop when two are open.
- Never push to `main`, and never weaken a test to make it pass.
- Follow the bundled Laravel Go docs. If something isn’t documented, say so in the PR instead of guessing.
- Every PR lists its manual test steps and anything it could not verify.
- Stop and ask if a task needs a change to Suki.

Run PRs 1 and 2 by hand first. Turn on the scheduled task only after both have been reviewed and merged cleanly.

## Risks

| Risk | Response |
| --- | --- |
| Laravel Go is a new beta, and its API may change | Pin the version, and keep pipeline code in plain Go packages that don’t import the framework |
| Migrations only go forward | Rebuild the local database when switching between stacked PRs |
| Suki changes its ledger columns | Check the expected columns at startup and stop with a clear message |
| Reading adds load to Suki’s database | Read by primary key in batches of up to 5,000, with a small connection limit |
| Suki’s real traffic is low | Say clearly that load results come from generated data |

## Portfolio presentation

The README should let a reviewer see the result in two minutes:

- A short recording: ship an order in Suki, and watch the dashboard change
- The load test results, with the hardware they ran on
- The guarantees table, linking each claim to its test
- A short write-up comparing Talaan’s writer-side fix with this reader-side fix
- A note on how the work was built: an AI agent opened stacked PRs, and each was reviewed before merging

## Open decisions

- [ ] Keep the name Agos, or choose another
- [ ] Confirm the 1,000 per second target once the laptop’s specs are known
- [ ] Public repository from the first commit, or after PR 8

## Sources

- [Suki repository](https://github.com/bienthehuman/suki), read at commit `258769a`
- [Talaan: the pull gap](https://github.com/bienthehuman/talaan/blob/main/docs/writeups/pull-gap.md)
- [Laravel Go overview](https://laravel.com/go)
- [Laravel Go: database](https://laravel.com/go/docs/database), including named connections for a second database
- [Laravel Go: broadcasting](https://laravel.com/go/docs/broadcasting)
- [Laravel Go hands-on review](https://azukiazusa.dev/en/blog/try-laravel-go), for the beta limits
