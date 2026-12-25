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
| `--kinds` | `gazetteer,item` | Extractors to run |
| `--until` | none | Only rows recorded before this RFC 3339 time |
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

The command reads successful Quipu reads that have a stored `tool_response`.
A Quipu read is a non-writing Quipu MCP tool, or a shell call whose
`command_argv0` includes `sd`, `st-context`, `cy` or `curl`.

Two extractors run over each response text:

- **gazetteer**: the labels of governed Quipu classes, matched as the
  [entity legend](./legend.md) matches them. A label that names several
  entities yields a row for each.
- **item**: work-item ids by the rule
  `(?<![\w/.-])(aegis-[a-z0-9]{2,6}(?:\.\d+)*)(?![\w-])`, the same rule the
  transcript-side entity-use table uses, so both name items alike.

A row joins to its job through the `shanty_agent` and `shanty_task` it was
recorded with (see [dp ingest](./ingest.md)). Rows recorded before those
fields existed join through `--jobs`, by the session ids in each record's
`usage.sessions[].id`. A row that joins to no job is counted and skipped.

The database is opened read-only and read in pages of 500 rows, one short query
each, so a hook writing at the same time is not held up. The command does not
run against a remote store.
