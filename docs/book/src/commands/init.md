# dp init

Install source-specific agent configuration:

```bash
dp init --source claude-code
```

The Claude Code installer merges `~/.claude/settings.json` and installs ingestion
for successful and failed tool calls, plus search-guidance and correction hooks.
See [Using agents](../integrations/index.md) for the complete hook list and
[capture-only configuration](../integrations/claude-code.md) for the minimal alternative.

Before it installs the hooks, `dp init` creates the local store (or migrates it
to the current schema). Hooks never create or migrate the store. `dp init`, `dp migrate` and
ordinary non-hook commands (`dp list`, `dp export` and the rest) do. After an
upgrade with a new migration, run `dp migrate` (or any ordinary command) once;
until then calls are counted as `store_migrating` misses and nothing is
recorded.
See [Creating and migrating the store](ingest.md#creating-and-migrating-the-store).

## Flags

| flag | purpose |
|---|---|
| `--source` | Select a source plugin; see `dp sources` |
| `--settings` | Override the source-specific settings path |
| `--signpost-url` | Configure and verify a search backend |
| `--signpost-log` | Choose a signposting event log; `-` disables it |
| `--signpost-search-mode` | Request hybrid, semantic, or keyword search |
| `--skip-signpost-url-check` | Explicitly install before the backend is available |

Use `dp init --help` to inspect the installed version's flags. `--track-all` and
`--claude-code` are not flags in v0.4.0. Ingestion already captures both outcomes.

Signpost logs are bounded to a 4 MiB active file plus one previous generation
at `<log>.1`. Records larger than 64 KiB are rejected; retained records are never
split. Writers use a private persistent `<log>.lock` file and a nonblocking OS
lock. Contention or filesystem errors skip the receipt without changing hook
output. Do not remove the lock file while writers run. New directories use 0700;
managed files use 0600. Keep the parent directory trusted.

The evidence command continues to read only the bounded active-file tail.
For offline analysis across rotation, snapshot both files while writers are
stopped and read `.1` before the active log. Older history expires; coverage
reports must disclose this retention limit. See the
[rotation design](../../../plans/011-bounded-signpost-log.md) for failure behavior.
