# Load test results

**These runs were on a cloud machine. The spec sets its targets for one laptop, and the laptop runs are still pending.**

All load comes from the generator. Suki's real traffic is far lower.

## Setup

| | |
| --- | --- |
| Date | December 24, 2026 |
| Machine | Cloud container, 4 cores of an Intel Xeon at 2.10 GHz, 15 GB of memory, Linux |
| Software | Go 1.27.5, PostgreSQL 16.16, MySQL 8.4.13 in Docker |
| Everything on one machine | Generator, both databases, pipeline, web app, Reverb and Chromium |

The generator uses 20 parallel writers, rolls back 1% of transactions, and holds another 1% open for 100 to 500 ms before committing.

## Targets

| Target | 1,000 per second for 10 minutes | 5,000 per second for 60 seconds |
| --- | --- | --- |
| Committed per second, within 5% | 1,000 | 4,989 |
| Commit to stored, p95 of 1 s or less | 0.24 s | 0.25 s |
| Commit to visible, p95 of 2 s or less | 1.08 s | 1.10 s |
| Backlog cleared within 60 s | 0.12 s | 0.04 s |
| Pipeline memory under 256 MB | 39 MB | 39 MB |
| Movements stored | 600,003 of 600,003 | 300,003 of 300,003 |
| Differences found by reconcile | 0 | 0 |

No target was missed. Both runs used 4 workers. The slowest movement was stored after 0.29 s and visible after 1.23 s.

## Workers

Each run was 5,000 per second for 60 seconds, without the dashboard.

| Workers | Committed per second | Commit to stored, p95 | Backlog cleared | Memory | Differences |
| --- | --- | --- | --- | --- | --- |
| 1 | 4,981 | 0.25 s | 0.10 s | 38 MB | 0 |
| 2 | 4,978 | 0.24 s | 0.06 s | 38 MB | 0 |
| 4 | 4,985 | 0.25 s | 0.04 s | 38 MB | 0 |
| 8 | 4,982 | 0.25 s | 0.24 s | 39 MB | 0 |

At this rate the number of workers makes no real difference, because one worker already keeps up. Most of the delay is the 200 ms between polls. These runs don't show how many workers would help at a higher rate.

## How it is measured

- The generator logs each commit time just before it sends the commit.
- **Stored** is when another connection can see the movement in PostgreSQL. It is checked about every 50 ms, so a delay can read up to that much too high.
- **Visible** is when the movement is counted in the open page in Chromium.
- Both compare counts: the 500th movement to be committed has arrived when 500 are there. When movements arrive in a different order than they were committed, a single delay is approximate.
- **Backlog cleared** is the time from the end of the load until the last movement is stored.
- **Memory** is the most physical memory the pipeline process ever used.

To repeat the runs, see [Load testing](../README.md#load-testing).
