# dp migrate

Create the local store, or bring it to the current schema.

```text
dp migrate [--json]
```

Hooks never create or migrate the store. `dp init`, `dp migrate` and
ordinary non-hook commands (`dp list`, `dp export` and the rest) do. After an
upgrade with a new migration, run `dp migrate` (or any ordinary command) once;
until then calls are counted as `store_migrating` misses and nothing is
recorded.

`dp migrate` has no time limit and is safe to run again. It prints the schema
version before and after:

```text
$ dp migrate
Store /home/me/.dp/desires.db: schema 7 -> 8.
$ dp migrate
Store /home/me/.dp/desires.db is current (schema 8).
```

A store that is already current is left as it is, and the command exits 0.
With `--json` it prints `path`, `from`, `to` and `migrated`. With a remote
store it changes nothing: the server migrates its own store.

Each migration runs in one transaction with its schema version, so a
`dp migrate` that is stopped part way leaves the store at the version before
that migration, and the next run applies it again.

[`dp stats`](stats.md#a-store-that-needs-migration) shows when the store
needs a migration and how many calls were missed since. See
[Creating and migrating the store](ingest.md#creating-and-migrating-the-store).
