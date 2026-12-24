# Two fixes for movements that commit out of order

[Talaan](https://github.com/bienthehuman/talaan) and Agos both read a growing table by asking for rows with an ID above the last one they saw. Both would lose rows without extra care. They fix it at opposite ends, because only one of them controls the writer.

## The problem

A database hands out IDs in order, but transactions commit in any order:

1. Writer A gets ID 41. Writer B gets ID 42.
2. B commits first. The reader sees 42 and moves past it.
3. A commits 41. The reader now asks for IDs above 42, so it never sees 41.

Nothing fails. The row is just missing.

## Talaan: make the writer wait

In [Talaan's fix](https://github.com/bienthehuman/talaan/blob/main/docs/writeups/pull-gap.md), every write takes one PostgreSQL advisory lock before it gets its number, and holds it until it commits. Numbers then become visible in order, so the reader needs no extra logic.

The cost is that writes happen one at a time.

## Agos: let the reader check again

Agos reads Suki's ledger and can't change how Suki writes to it. So the reader does the work:

1. When it sees 40 and then 42, it saves 42 and records 41 as a gap. Both are saved in one transaction, so a crash can't lose the gap.
2. It rechecks open gaps on every poll for 5 minutes.
3. If 41 appears, it is saved like any other movement. If not, the gap is marked as abandoned, because MySQL also skips the IDs of transactions that roll back.
4. `pipeline:reconcile` finds and repairs anything that commits even later.

## Side by side

| | Talaan | Agos |
| --- | --- | --- |
| Where the fix is | Writer | Reader |
| Needs a change to the writer | Yes | No |
| Effect on writers | One write at a time | None, apart from the extra reads |
| Late rows | Can't happen | Saved when they commit |
| Rolled-back IDs | Don't matter | Rechecked for 5 minutes, then abandoned |
| What is left over | Nothing | A row that commits after 5 minutes needs reconcile |

Use the lock when you own the writer and its write rate allows it. Track gaps when you don't.

## Proof

Both projects keep a test that turns the fix off and must lose rows, so the main test can't pass by luck:

- Talaan: `test_without_the_lock_a_puller_skips_changes`
- Agos: `TestMovementsAreLostWithoutGapTracking` in [`tests/feature/gaps_test.go`](../tests/feature/gaps_test.go)
