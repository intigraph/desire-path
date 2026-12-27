# dp entity-use

Export which Quipu entities each job read, as ids and counts only.

## Usage

```bash
dp entity-use [--jobs <dir>] [--gazetteer <file>] [--kinds gazetteer,item] [--until <time>] [--json]
```

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--jobs` | none | Directory of job records (one JSON file per job) for the session join |
| `--gazetteer` | the legend gazetteer | Gazetteer file written by `dp legend-refresh` |
| `--kinds` | `gazetteer`, plus `item` when `item_pattern` is set | Extractors to run |
| `--until` | none | Only rows recorded before this RFC 3339 time (compared as times) |
| `--json` | off | One JSON object per row instead of TSV |

## Output

One row per (seed, job, entity), TSV with a header by default:

| Column | Meaning |
|--------|---------|
| `seed` | The work item the job was for |
| `job_id` | The job's name |
| `attempt` | The job's attempt number, from its job record (empty without one) |
| `entity` | A gazetteer entity's IRI, or `item:<id>` for a work item |
| `entity_type` | The gazetteer class (`Service`, `Directive`, ...) or `item` |
| `how` | Always `read` |
| `count` | How many of the job's read calls returned text naming the entity |

A summary line on stderr gives the number of reads, how many joined to a job,
and the rows by kind. No response text, input or title is ever printed.

## Details

The export is off by default. It runs only when the `[entity_use]` table of
the config file sets `enabled = true` (see [Configuration](#configuration)).
dp emits rows; the table a consumer loads them into, and its schema, belong
to the consumer.

The command reads successful Quipu reads that have a stored `tool_response`.
A read is decided by the same classifier `dp ingest` uses to keep a read's
input: a tool whose name matches a `read_tools` glob and no `write_tools`
glob, or a shell call whose kept input matches the closed read allowlist,
`read_commands` (see [dp ingest](./ingest.md)). A shell call without a kept
input is not counted.

Two extractors run over each response text:

- **gazetteer**: the labels of governed Quipu classes, matched as the
  [entity legend](./legend.md) matches them. A label that names several
  entities yields a row for each.
- **item**: work-item ids matching `item_pattern`. A match that follows a
  word character, `/`, `.` or `-`, or that is followed by a word character or
  `-`, is not an id.

A row joins to its job through the `job_agent` and `job_task` it was recorded
with (see [dp ingest](./ingest.md)); the seed is the task with the first
matching `task_prefixes` entry removed. Only a row recorded without both of
them joins through `--jobs`, by the session ids in each job record: a job
record never overrides the attribution a row was recorded with, even when the
row's session is in a record. A job needs a non-empty job id and seed: a row
with an empty `job_agent` (or a task that is only a prefix), and a job record
with an empty job id or seed, are not jobs. The job records are only read. A
row that joins to no job is counted and skipped.

The database is opened read-only and read in pages of 500 rows, one short query
each, so a hook writing at the same time is not held up. The command does not
run against a remote store.

## Configuration

Every name that belongs to another tool is configuration. Edit the table in
`~/.dp/config.toml` directly (`dp config set` does not cover it):

| Key | Default | Meaning |
|-----|---------|---------|
| `enabled` | `false` | Turn on `dp entity-use` |
| `agent_env` | `DP_AGENT` | Variable naming the job, recorded as `job_agent` |
| `task_env` | `DP_TASK` | Variable naming the task, recorded as `job_task` |
| `task_prefixes` | none | Prefixes removed from a task to give its seed |
| `item_pattern` | none (item extractor off) | Work-item id regular expression |
| `read_tools` | none | Case-insensitive globs of read tool names |
| `write_tools` | none | Globs that exclude a matching tool (writes) |
| `read_commands` | none | The closed allowlist of shell reads: a program and the leading words of a read subcommand (`"tool show"`, `"tool comments list"`); a bare `"curl"` admits curl under the curl rule |
| `flags.<program>` | none | Flags a read call of the program may carry that take no value |
| `value_flags.<program>` | none | Flags of the program that take a value (`--db x`, `--db=x`); skipped with their value |
| `read_paths` | none (no curl POST is a read) | Globs over URL paths; a curl POST is a read only to a matching path |
| `job_record.job_id` | `job_id` | Path of the job id in a job record |
| `job_record.seed` | `seed` | Path of the work item |
| `job_record.attempt` | `attempt` | Path of the attempt |
| `job_record.sessions` | `sessions[]` | Path of the session ids; `[]` iterates an array |

An example:

```toml
[entity_use]
enabled = true
agent_env = "MY_AGENT"
task_env = "MY_TASK"
task_prefixes = ["task-"]
item_pattern = 'proj-[a-z0-9]{2,6}(?:\.[0-9]+)*'
read_tools = ["mcp__*quipu*"]
write_tools = ["*import*", "*episode*", "*share*", "*knot*", "*retract*"]
read_commands = ["tool show", "tool list", "tool search", "tool comments list", "mem recall", "curl"]
read_paths = ["/search", "/query"]

[entity_use.flags]
tool = ["--json"]

[entity_use.value_flags]
tool = ["--db", "--limit", "-l"]

[entity_use.job_record]
job_id = "name"
seed = "item"
attempt = "attempt"
sessions = "usage.sessions[].id"
```

## Export mark and pruning

A finished export writes `<db>.entity-use.json` beside the database: the
time it started (or `--until`, when earlier), the last invocation rowid it
read and the database's `schema_version`, which a `VACUUM` changes. [`dp prune`](prune.md) reads that mark and refuses to drop response
text the export has not read, so run `dp entity-use` before `dp prune`. A
failed export leaves the mark as it was, and an export over an older window
never moves it back. `dp prune --vacuum` removes the mark, and a mark from
before any `VACUUM` or migration no longer counts: run the export again.
