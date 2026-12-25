# Desire Path as the capture of entity use: measured

**Question.** Should Desire Path (dp) be the layer that captures and
categorizes which Quipu entities a task read and used, before anything new is
built (a server-side capture, a new hook, or a permanent transcript parser)?

**Recommendation: (b).** dp should be one source beside the transcripts, not
the only capture. For Claude Code reads on host A, dp's capture is about as
complete as the transcripts and outlives them. dp has no record of what was
delivered into the context, records no Codex tool calls, and on host B a
quarter of the stored Quipu responses look cut off. See
[Recommendation](#recommendation).

All figures were measured on 2026-12-25 between 00:28Z and 00:45Z, read-only,
on host A (this one). Anything not measured is marked UNKNOWN with the reason.
This report contains only counts and sizes: no stored tool response, no entity
name and no host-specific path.

## Method

- **dp data.** One `sqlite3 -readonly ... ".backup"` of the dp database (0.7 s,
  480 MB), taken at 00:28:12Z. Every query ran against that copy, so dp's
  writers were blocked once, for under a second. The copy was deleted after
  the run.
- **Transcripts.** Claude Code session transcripts. Lines of type
  `api-request-blob` are skipped, because they repeat earlier tool calls.
- **Job join.** The shantytown job records (one JSON file per job), matched on
  the session ids in `usage.sessions[].id`.
- **Matcher.** The installed `dp` binary. `dp legend-refresh` built a
  gazetteer in a scratch directory (`DP_LEGEND_GAZETTEER` pointed there), and
  `dp signpost` ran with `DP_LEGEND=1` on copies of sampled responses. The
  binary shows at most 5 entities per text but counts every hit. For the
  set comparisons in Q4 and Q5, the matcher was ported to Python. On the 300
  sampled texts the port gives the same hit count as dp in 300 of 300 cases,
  and dp's shown set is a subset of the port's set in 300 of 300 cases.
- Nothing in dp, its hooks, its database or its configuration was changed.
  No Rust or Go build was run.

## Starting figures, checked

| Figure | Before the study | Measured here (snapshot at 00:28Z) |
|---|---:|---:|
| Rows in `invocations` | 56,344 | 56,512 |
| Claude Code rows / sessions | 55,732 / 312 | 55,894 / 315 |
| Codex rows / sessions | 618 / 25 | 618 / 25 |
| Rows in `desires` | 2,763 | 2,768 |
| Quipu MCP calls | 1,231 | 1,235 |
| ...of which keep `tool_response` | 1,141 | 1,145 |
| ...of which keep `tool_input` | 0 | 0 |
| First row | 2026-10-07 | 2026-10-07T01:10Z |

All 90 Quipu calls that lack a `tool_response` are failure rows
(`is_error = 1`). dp stores the error text for those. Successful rows have no
`tool_input`, because the `invocations` table has no column for it. dp parses
the input and then drops it, keeping only `command_argv0` and `command_shape`
for Bash. Codex rows on host A are all `agent_turn`: Codex tool calls are not
recorded on this host.

## Q1. Coverage

A Quipu read is one of these:

- a Quipu MCP read tool: search, query, ask, entity, shapes and the other
  non-writing tools;
- a Bash command that runs `sd show/list/search/...`, `st-context` or `cy`;
- a Bash command that runs `curl` against the Quipu server.

Each read found in a transcript was looked up in dp by `tool_use_id`. dp's
stored response was then compared with the transcript's structured result.

| Sample | Sessions with a Quipu read | Read calls | Complete in dp | Error row in dp | Cut off in both | Missing from dp | Missing or cut off |
|---|---:|---:|---:|---:|---:|---:|---:|
| Job sessions | 35 | 104 | 91 (87.5%) | 6 (5.8%) | 1 (1.0%) | 6 (5.8%) | **6.7%** |
| All Claude sessions with a transcript | 122 | 2,432 | 2,247 (92.4%) | 124 (5.1%) | 13 (0.5%) | 48 (2.0%) | **2.5%** |

Calls in the job sample, by kind: 48 Quipu MCP, 48 `sd`, 5 `st-context`,
3 `cy` and 0 `curl`.

- **Cut off by dp: 0.** Every response dp stored has the same text as the
  transcript's result. The largest stored Quipu response on host A is 82,309
  characters. No response on host A is between 32,769 and 33,500 characters.
- **Cut off in both: 13 calls (0.5%).** Of all stored Quipu MCP responses,
  29 of 1,145 (2.5%) are only Claude Code's "exceeds maximum allowed tokens"
  pointer to a saved file. The entity text never reached the hook or the
  transcript.
- **Missing: 48 calls in 30 sessions.** They are spread out, not whole
  sessions lost. The cause is UNKNOWN: dp logs no ingest failures, so it
  could not be measured.
- **Recognisable without the input.** Of 1,841 Bash Quipu reads that dp has,
  1,491 (81%) can be identified from dp's own `command_argv0`. The other 19%
  ran their Quipu command inside a script or variable. Even for the 81%, the
  target (which item, which query, which URL) is in the input, and dp drops
  the input.
- **Transcripts expire; dp keeps everything.** 104 of 315 dp Claude sessions
  (33,088 rows, last active 2026-11-24 or earlier) no longer have a
  transcript. 578 of the 1,145 stored Quipu responses (50%) now exist only in
  dp.

Against the threshold (more than 10% missing or cut off justifies a server
capture): host A is below it, at 6.7% for job sessions and 2.5% overall.

## Q2. Join to the seed

| | Count |
|---|---:|
| Job records on host A (spawned 2026-10-28 to 2026-12-25) | 141 |
| ...with a session id | 122 |
| ...whose session is in dp | **116** (83 distinct seeds) |
| ...not in dp, with 0 tool calls in the transcript | 5 |
| ...not in dp, started after the snapshot | 1 |
| dp sessions that join to a job | 116 of 340 (34%) |

All jobs on host A use Claude Code. The other dp sessions are interactive or
long-running crew sessions and have no task link.

The join works, but only through the job record: dp itself carries nothing
about the task. For dp to carry it, the job environment already has the
values. `SHANTY_AGENT` holds the job name, and `SHANTY_TASK` holds the task in
the form `eph-task-<item>`. Both are set in this job's shell. That the hook
process inherits them is INFERRED, because hooks run as children of the
session, but this was not tested. Recording both in `metadata` at ingest
costs about 60 bytes a row.

## Q3. Categorization

The gazetteer has 8,996 labels in the 40 governed classes, built at
2026-12-25T00:33Z. The sample was 200 Quipu MCP responses and 100 `sd` or
`st-context` responses, drawn at random with a fixed seed.

| | Quipu MCP (200) | sd / st-context (100) |
|---|---:|---:|
| Calls with at least 1 entity | 60 (30%) | 26 (26%) |
| Entities per call: mean / median / p90 / max | 5.17 / 0 / 5 / 180 | 0.52 / 0 / 2 / 11 |
| `dp signpost` time per call, median / p90 | 20 / 26 ms | 22 / 30 ms |

- **Precision: 49 of 50 (98%).** 50 matches were drawn at random and checked
  by hand. The one miss was a file path that ends in a DatabaseService's
  label.
- **Recall is limited by the gazetteer, not by the matcher.** The 200 MCP
  responses carry 1,646 distinct ontology ids in IRI or CURIE form. This
  count includes class and predicate names, so it is an upper bound. Of
  those ids, 911 (55%) are gazetteer entities. Work items are not in the
  gazetteer at all, yet 85 of the 100 `sd` responses contain work item ids
  (mean 3.7 per call).
- **`how = read` rows: yes, from the data dp already has.** For the 116
  joined jobs, dp's stored Quipu-read responses yield 275
  (seed, attempt, entity, read) rows, covering 25 jobs and 23 seeds. Over all
  stored responses they yield 576 gazetteer rows, plus 835 work item rows by
  id.
- **`how = delivered` rows: no.** dp records only `PostToolUse` (54,496 rows)
  and `PostToolUseFailure` (1,398 rows). It records no `SessionStart` or
  `UserPromptSubmit` hook, so it never sees memory pins, launch prompts or
  session-start injections. Its own legend stage could log what it delivers
  (the stage keeps a decision log), but the stage is off and the log does not
  exist on host A.

## Q4. The "used" label

dp cannot see the end report. The report is the input of the report command,
and dp drops inputs. The comparison below therefore takes the report text
from the job record (`result.summary`) and checks it against what dp stored
for the same session.

| 116 job reports | Gazetteer entities | Other work items |
|---|---:|---:|
| Named in reports | 26 (in 22 reports) | 23 |
| ...read through a Quipu call (dp) | 6 (23%) | 12 (52%) |
| ...present in any tool response of the session (dp) | 21 (81%) | 18 (78%) |
| ...in no stored response | 5 (19%) | 5 (22%) |

In the other direction, 6 of the 275 entities read through Quipu (2.2%) are
named in the report. dp can therefore check a report's list, flagging
entities the session never read (19 to 22% here) and offering candidates it
read. Reading is not using, though, and dp cannot label "used". The
unflagged 19 to 22% may have come from the delivered context or from the
agent's own knowledge: UNKNOWN which, because dp has no delivered record.

## Q5. Agreement with the transcript tables

The comparison partner is the transcript-derived `entity_use` table of the
sibling study (published 2026-12-25, window up to 00:21Z, 5,849 rows:
4,230 delivered, 1,384 read and 235 produced). 116 attempts appear in both
sources, and only `how = read` is compared.

| | Count |
|---|---:|
| Entities read, transcript table | 1,211 |
| Entities read, dp + gazetteer (all responses) | 576 |
| In both | 71 |
| Transcript-read entities that are gazetteer entities | 72, of which dp finds **71 (98.6%)** |
| Work item ids read: transcript table / dp responses, same id rule / both | 725 / 835 / **704 (97.1%)** |

- **Only in the transcript table**, by type: 722 items, 232 repos (written as
  `owner/name`, while the gazetteer uses its own repo ids), 43 nodes,
  40 schema terms, 30 principals, 21 PRs and 20 directives (IRIs outside the
  gazetteer). The gap comes from what each extractor matches, not from what
  was captured. With the transcript table's id rule applied to dp's
  responses, the item sets agree at 97%.
- **Only in dp**, by gazetteer type: 109 Service, 76 Directive,
  62 CrewMember, 56 Script, 52 GitRepo and 51 Host. These are bare-name
  mentions with no IRI, which the transcript extractor does not look for.
- **Only the transcript table has `delivered` and `produced`** (4,465 rows).
  dp has neither.

## Q6. Cost and privacy

**Growth.** The database file is 480 MB after 79 days, about 6.1 MB a day.
Over the last 14 days it averaged 752 rows and 4.9 MB of metadata a day. The
busiest day was 2026-12-24, with 5,732 rows and 28 MB, when jobs ran on
host A. `tool_response` makes up 87% of metadata bytes (356 of 407 MB). dp
has no retention for `invocations`: the store deletes only aliases and doc
mappings.

**Privacy.** The stored responses hold text that must never leave the host:

- personal mail, calendar and document tool responses, stored in full;
- strings shaped like credentials. A regex scan finds them; the scan was a
  heuristic and was not checked by hand, and its counts are kept off this
  public report.

`output_scan` is not a credential scan. It records only whether the output
was searched for error signatures (`scanned`: 36,069 rows; absent: 20,443).
No credential filter runs on what dp stores. Any ML export must therefore be
derived on the host and contain only ids, types, counts and sizes, as the
sibling tables do.

## Q7. Host B

Not run from here. This is the one read-only query for the owner of host B to
run, about 0.4 s on host A's 480 MB copy:

```sh
sqlite3 -readonly ~/.dp/desires.db "SELECT
  (SELECT count(*) FROM invocations) AS rows_total,
  (SELECT group_concat(source || '=' || n, ' ') FROM (SELECT source, count(*) AS n FROM invocations GROUP BY source)) AS rows_by_source,
  (SELECT count(*) FROM invocations WHERE tool_name LIKE 'mcp__%quipu%') AS quipu_calls,
  (SELECT count(*) FROM invocations WHERE tool_name LIKE 'mcp__%quipu%' AND json_extract(metadata, '\$.tool_response') IS NOT NULL) AS quipu_with_response,
  (SELECT min(timestamp) FROM invocations) AS first_row,
  (SELECT max(timestamp) FROM invocations) AS last_row;"
```

Host B's owner had already posted these counts on the work item at
2026-12-25T00:24Z. They are reported by that owner and were **not measured
here**:

- 617,439 rows (claude-code 570,857, codex 46,587);
- Quipu calls with `tool_response`: 7,413 of 7,486 (99%);
- date range 2026-07-14 to the time of the read; database 4.0 GB.

Two further points from the same post, also not verified here:

- 288 of 1,245 Quipu responses in the last 24 hours (23%) have one of two
  sizes just above 32,768 characters, which suggests a cut at 32 KB. Host A
  has no response in that size band, so the cause is UNKNOWN.
- No row on host B has a Quipu tool name for Codex, although the Codex
  transcripts show 481 Quipu calls made from inside Codex's code tool in the
  same 24 hours.

## Recommendation

**(b) dp is one source beside transcripts.**

- **What makes dp a source.** On host A, dp has 98% of Claude Code's Quipu
  reads, with the same text as the transcripts. It joins to the seed for 116 of
  122 job sessions, and the other 6 had no tool call or started after the
  snapshot. It keeps the 50% of Quipu responses whose transcripts have
  expired. Its matcher is 98% precise.
- **Why dp is not the only capture.** It has none of the delivered context
  (4,230 of the sibling table's 5,849 rows). It records no Codex tool calls,
  on either host. On host B, 23% of Quipu responses look cut at 32 KB, which
  is over the 10% threshold. That figure is reported by host B's owner, not
  measured here.

What adding dp as the `read` source would take, as dp changes for a later job
(estimated sizes):

1. **Task field.** Record `SHANTY_AGENT` and `SHANTY_TASK` in `metadata` at
   ingest: about 60 B a row, or about 0.05 MB a day at the 14-day mean
   (0.3 MB on the busiest day). A small change in the ingest path.
2. **Input capture for reads.** Keep `tool_input` for Quipu MCP tools and for
   Bash commands whose `command_argv0` names `sd`, `st-context`, `cy` or
   `curl`. The mean failed-call input is 0.7 KB, and at about 16 Quipu calls
   a day that is about 15 KB a day. Keeping it for every call would be about
   0.5 MB a day, 10% more growth. Either way it needs the same credential
   handling as the responses.
3. **Entity-use export.** A `dp` command that runs the existing matcher plus
   an id rule over stored responses. It would emit only
   (seed, attempt, entity, type, how=read, count) rows: about 1,400 rows for
   the 116 joined jobs, about 0.15 MB, and no response text.

The delivered and produced rows, and all Codex use, stay with the transcript
parser.

## Not measured (UNKNOWN)

- Why 48 reads are missing from dp: dp logs no ingest failures.
- Whether the hook process inherits `SHANTY_AGENT` and `SHANTY_TASK`:
  inferred, not tested.
- The cause of host B's 32 KB cluster: there is no host B access from here,
  and host A has no such cluster.
- Whether unmatched report entities came from the delivered context: dp has
  no delivered record.
