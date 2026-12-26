# dp prune

Drop stored response text older than the retention.

```text
dp prune [--days N] [--dry-run] [--vacuum] [--json]
```

`dp prune` removes the response text from the metadata of invocations, and
of the desires that carry a copy, recorded more than
`response_retention_days` days ago. It drops `tool_response` and the
`tool_output`, `result`, `output`, `aggregated_output`, `stdout` and
`stderr` copies, and nothing else. The row stays, with its tool, session,
outcome, timing and kept input. Each dropped value leaves its size as
`<key>_bytes`, and the row gains `response_pruned`, the time of the prune.
Counts, failure rates and sizes still work.

Retention is **off by default**: `response_retention_days = 0` keeps
responses for good, and `dp prune` then changes nothing. 30 days is the
recommended setting when you turn it on:

```bash
dp config response_retention_days 30
dp prune --dry-run      # what would be dropped
dp prune                # drop it
dp prune --vacuum       # drop it and shrink the file
```

`--days N` overrides the setting for one run. Both take at most 36500 days
(100 years): `dp prune` refuses a larger or negative value, and drops nothing. No hook
prunes: only this command does. Run it by hand or from a scheduled job.

`--dry-run` opens the database read-only: it writes nothing, never migrates
the database and never creates a missing one (a missing database is an
error). It works on a read-only copy.

## Hooks keep running

A prune walks each table in pages of 500 row numbers, up to the last row,
whether or not the rows in a page match; a dry run walks the same pages. A
page is read and rewritten in one short transaction, and the prune rests
50 ms between pages, so a hook that writes meanwhile waits for at most one
page.

## Order with the entity-use export

[`dp entity-use`](entity-use.md) reads the stored responses, so a prune
must come after it. A finished export writes `<db>.entity-use.json` beside
the database: the time it started, the last invocation it read and the
database's `schema_version`, which a `VACUUM` changes. When
`[entity_use] enabled = true`, `dp prune`:

- refuses, and drops nothing, if no export has finished over this database;
- refuses, and drops nothing, if the last export started before the cutoff;
- never touches an invocation written after that export started, even one
  with an older timestamp;
- refuses, and drops nothing, if the database was vacuumed or migrated since
  that export started: its rows may have other numbers now. Marks written by
  releases before this check are refused too.

Running `dp entity-use` again clears a refusal. So the order is:
`dp entity-use` (and load its rows), then `dp prune`. When the export is off
there is no such check.

## Report

```text
$ dp prune
Dropped response text recorded before 2026-11-25T12:00:00Z (30 days): 1200 invocations, 40 desires.
Metadata of those rows: 5400000 -> 310000 bytes (5100000 bytes of response text).
Database: 8000000 bytes (0 free) -> 8000000 bytes (5000000 free); run with --vacuum to shrink the file.
```

Dropping text frees pages inside the database file, but the file keeps its
size. `--vacuum` then runs SQLite `VACUUM`, which rewrites the file without
the free pages. It needs free disk space about the size of the database and
holds the write lock while it runs, so hook calls that arrive meanwhile wait
and may be counted as missed. A rebuild may renumber rows, so `--vacuum`
first removes the export mark (and does not vacuum if it cannot): with the
export on, the next prune needs a new `dp entity-use` run. `--vacuum` with
retention off only vacuums.

With `--json` it prints `path`, `retention_days`, `cutoff`, `dry_run`,
`pruned` (`invocations`, `desires`, `metadata_bytes_before`,
`metadata_bytes_after`, `response_bytes`), `size_before` and `size_after`
(`bytes`, `free_bytes`) and `vacuumed`.

`dp prune` works on a local database only; with `store_mode = "remote"`,
run it on the host that serves the store. It needs no migration and adds
no column.
