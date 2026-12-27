# dp ingest

Ingest tool call data from a source plugin

## Usage

    dp ingest [flags]

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| --source | "" | Source plugin name (required) |

## Examples

    $ cat payload.json | dp ingest --source claude-code
    Ingested 3 desires from claude-code

    $ curl https://api.example.com/tool-calls | dp ingest --source custom-plugin
    Ingested 12 desires from custom-plugin

    $ dp ingest --source nonexistent < data.json
    Error: source plugin "nonexistent" not found
    Available sources: claude-code, cursor

## Details

The ingest command reads raw data from stdin and uses a source plugin to parse it into desire records. Unlike `dp record`, which expects pre-formatted JSON, `dp ingest` delegates parsing to a plugin that understands the source's native format.

The `--source` flag is required. If omitted, the command will error and list available source plugins.

Source plugins are responsible for:
- Parsing the input format
- Extracting tool names, errors, inputs, and metadata
- Handling batches of tool calls

This command is useful for bulk imports, integrating with custom AI tools, or processing historical data that wasn't captured in real-time.

Plugins are discovered from the `source/` package. To add a new source, implement the Source interface and register it in the plugin registry.

## Job attribution and Quipu read inputs

Every row records, in `metadata`, `job_agent` and `job_task`: the values of
the hook process's agent and task environment variables, when they are set.
The variable names are `agent_env` and `task_env` in the `[entity_use]` table
of the config file (default `DP_AGENT` and `DP_TASK`). A hook runs as a child
of the agent, so it inherits them; a value over 200 bytes is dropped.

dp drops tool inputs, with one exception: the input of a Quipu read is kept as
`tool_input` in `metadata`, beside the stored `tool_response`, so the read's
target (the item shown, the query asked, the URL fetched) is not lost. What a
read is comes from the same `[entity_use]` table that `dp entity-use` uses:
a tool whose name matches a `read_tools` glob and no `write_tools` glob, or a
shell call that positively matches the closed read allowlist. Every other
call is not a read, including any command dp cannot parse, and its input is
dropped. Every call in the command must be a read call of a read program, or a
pure output filter in a later stage of a `|` pipeline: any other call beside a
read (`git log && tool show x`, `tool show x | tee f`, `bash script.sh`,
`eval`, `sh -c`, `xargs tool create`) makes the whole command not a read, and
so does an indirect part: a heredoc or here-string, a command or process
substitution (`$(…)`, `` `…` ``, `<(…)`), a function, a declaration
(`export`, `local`), a test or arithmetic command, or `time`.

- a program's call is a read when its leading words, with its flags and their
  values skipped, match a `read_commands` entry (`"tool show"` matches
  `tool --db x show y`). Every flag must be listed for the program in `flags`
  or `value_flags`; an unknown flag, whose value could move the subcommand,
  makes the call not a read. `tool --db x create` is not a read.
- curl is a read when `read_commands` holds `"curl"`, every flag in the call is
  one dp knows (`-K`/`--config`, `-Q` and `--next` are never reads), it uploads
  nothing (`-T`, `--upload-file`), and either it sends GET or HEAD with no
  body flag at all, or it sends POST (`-X POST`, or a body from `-d`,
  `--data*`, `--json`, `-F` or `--form*`) to URLs whose paths all match
  `read_paths`. Any body flag on a GET or HEAD (`-X GET … -d x`, `-I -d x`,
  `-G -d x`) makes the call not a read, whatever its path. Combined short
  flags are parsed, so `-sX DELETE`, `-sXPOST` and `-sd {}` are seen. With no
  `read_paths`, no POST is a read.
- a pure output filter keeps a read a read: `curl -s "$Q/entity/x" | jq .x`,
  `tool list | sort | uniq -c | head -n 5` and `tool show x | wc -l` are
  reads. A filter is one of `head`, `tail`, `jq`, `wc`, `sort`, `uniq`,
  `cut`, `tr`, `grep`, `egrep`, `rg` and `column`, named without a path, after
  the first stage of a `|` pipeline whose other stages are reads or filters.
  It reads only its standard input: it has no file operand, no redirect of
  any kind (`> f`, `>> f`, `2>/dev/null`, `< f`), no assignment
  (`X=1 head`), and every flag in it is on that filter's list of
  output-only flags. So these are not reads: `| tee f`, `| head f`,
  `| jq .x f.json`, `| jq --rawfile x f`, `--slurpfile`, `-f`/`--from-file`,
  `-L` or `--args`, `| sort -o f`, `-T` or `--compress-program`,
  `| grep -r x .`, `-R`, `-f`, `--file`, `| rg --pre cmd`, `| tail -f`, and an
  interactive pager (`less`, `more`). A filter word must be quoted or plain:
  an unquoted `$X`, which could split into flags, or a glob (`*`, `?`, `[`,
  `{`, `~`), which could name files, makes it not a filter. A filter in the
  first stage (`head f | tool show x`), after a non-read (`git log | head`),
  after `&&` or `;`, behind `|&`, `!`, or inside `( )` or `{ }` is not a
  filter, and is not a read.

With none configured (the default), no input is kept. See
[dp entity-use](./entity-use.md#configuration).

A kept input goes through three steps, in this order. First the no-store
rule: a no-store tool keeps no input at all (see
[Stored text and privacy](../privacy.md)). Then the size limit, measured on the
input as the harness sent it, before any redaction: an input over 64 KiB is
recorded as `tool_input_omitted: "oversize"` and its text is not stored. Last,
an input within the limit has its credential values replaced with
`<redacted>`; the same pass then runs once more over the whole row (input,
error text and metadata) as it is written. The values replaced are
`Authorization` (with its `Bearer`, `Basic` or `Token` scheme), `Cookie` (the
whole value), `PRIVATE-TOKEN`, a bare `Token` header and other
token or key headers; inside a `curl` command, its `-u`/`--user`,
`-b`/`--cookie` and `--oauth2-bearer` values (other programs' `-u` only when
it carries `user:password`); secret query or form parameters, bare or quoted
(`-d 'password=…'`, `?private_token=…`, `?key=…`); the whole userinfo of a
URL (`https://user:…@host`, `https://…@host`); JSON members written inside a
command string (`-d '{"token":"…"}'`, escaped quotes included) whose key says
token, password, secret, authorization, cookie, credential or key; and JSON
keys of the input whose name says token, password, secret, cookie or
credential, or ends in `key` (`private_key`, `sshKey`). The rules live in one
package, `internal/redact`, shared with stored responses; the key-suffix and
`key=` rules apply to inputs only, since a response's `key` is often data.
Like the response, the input stays in the local store; ingest sends it nowhere.

Inputs are kept only in a local store. With `store_mode = "remote"` every row
is sent to `dp serve`, so ingest keeps no input at all; job attribution and
the rest of the row are recorded as before.

## Codex tool calls

Codex has no `PostToolUseFailure` event: `PostToolUse` fires once for every
completed call, failed or not. dp records each one as an invocation with the
real tool name (`Bash`, `apply_patch`, `mcp__<server>__<tool>`), the session as
`instance_id`, `turn_id`, `tool_use_id`, the rollout as `transcript_path`, and
the `tool_response` Codex delivered. Calls made from inside Codex's code tool
arrive under the inner tool's name, so a Quipu MCP call is recognisable as
`mcp__…__quipu_…` and a shell call by `command_argv0`.

A failed call is an invocation with `is_error` and a desire. The outcome comes
from the payload when it carries one (an `error` field, an MCP result's
`isError`, the `Exit code: N` header apply_patch output starts with). A shell
call's response is only its output, so its exit code is read from the call's
`item_completed` record in the rollout, which Codex writes while the hook runs;
dp waits up to one second for it, cut short so that 300 ms of the hook's total
time limit remain for writing the row. `outcome_source` in metadata says which was
used, and `unknown` means the record did not appear in time (not a failure).
Such a call is stored as a call without an error, labelled `unknown`, on
purpose: nearly every Codex call succeeds, so recording a call whose outcome
was not seen as failed would invent failures. A count of failures leaves these
calls out; select `outcome_source = "unknown"` to see how many outcomes were
not known.

The recording command is `dp adoption-hook --phase post`, the line dp's hook
bundle already registers on Codex's `PostToolUse` for every tool, and the line
`dp init --source codex` installs. Upgrading dp therefore adds no hook line, and
Codex asks no new hook-trust question. Claude Code payloads reaching the same
command are left to their own ingest hook. `dp ingest --source codex` also
accepts a `PostToolUse` payload.

Codex runs every hook it finds, so the line must be there once. When
`dp init --source codex` finds it more than once across the files one Codex
process reads (the file it writes, the user config under `CODEX_HOME` or
`~/.codex`, and the project's `.codex/config.toml`), for example because a
rendered hook bundle put it in a second file, it warns on stderr (and under
`warnings` with `--json`) that each call would be recorded that many times.
dp warns rather than dropping one of the rows: the two hooks run at the same
time, and neither can tell that the other is a copy. Remove the line from all
but one file.

A Codex hook fails open under the same total time limit as every tool-call
hook; see [Hook time limit](#hook-time-limit) below.

Responses of mail, calendar, drive, docs, browser and computer-use tools are not
stored (`tool_response_withheld`); the call, its outcome and its input are, and
an MCP error message from such a tool is replaced by a generic one. The rule
fails closed: the tool name is lower-cased, every character that is not a
letter or digit is removed, and the name is withheld if what is left contains
`mail`, `calendar`, `gcal`, `drive`, `docs`, `browser`, `chrome`, `playwright`
or `computeruse` anywhere. So `google_drive`, `gmailapi`, `GDOCSReader`,
`onedriveclient`, `computer-use` and `browserbase_session_create` are withheld,
and so is an ordinary name that happens to contain a marker, such as
`mailer_config_lint`. The only exceptions are a short list of exact, whole tool
names known to be safe: `docstring_check`, `list_drivers` and `screwdriver`.

## Hook time limit

The per-call hook (`dp ingest` for Claude Code, `dp adoption-hook --phase post`
for Codex) has one total time limit for the whole run, measured from the start
of the dp process: reading stdin, extracting fields, applying the no-store rule
and credential redaction ([Stored text and privacy](../privacy.md)), opening
the store, writing the record and any network round trip together. The default
is one second. A run that is not known to be a hook before its input is read
starts counting once the input shows it is one: `dp ingest` without a
harness's hook signal. The limit of `dp adoption-hook --phase post` always
counts from the start of the process, reading stdin included, whatever the
environment says (a Codex process started from a Claude Code session inherits
`CLAUDE_PROJECT_DIR`). The same line also runs under Claude Code, so the run is
told apart by its own payload: once a top-level `transcript_path` that is not
a Codex rollout, or a `hook_event_name` other than `PostToolUse`, has arrived,
the run is not a Codex call, and a limit that runs out ends it without counting
a miss. A payload that never arrives, or stalls before either field, is
counted as a Codex timeout.
A missed record is better than a waiting agent.

When the limit runs out, or the record cannot be written (a busy or unavailable
store, an unreachable remote store, a payload dp cannot read, a panic), the
call passes: dp exits 0, writes nothing to stdout, and reports the reason in one
stderr line. The miss is counted under one reason from a fixed set: `timeout`,
`store_busy`, `store_unavailable`, `store_migrating`, `remote_unreachable`,
`input_unreadable`, `payload_invalid`, `panic`, `partial`, `adoption_abandoned`,
`spool_full`, `spool_unavailable`, `other`. [`dp stats`](stats.md) shows the counts.
`remote_unreachable` is a network cause only (a dial, DNS, timeout or
connection error); an answer from the remote store, such as a 5xx status, is
not counted as one.

The count is one line appended to `hook-misses.log` next to the database
(`~/.dp/hook-misses.log` by default). It needs no store, so a miss is counted
even when the store is the reason. The append has its own 50 ms cap; a counter
that cannot be written is reported on stderr and dropped, never waited on.
A limit that runs out after the record is written (for example during the
metrics push) is not a miss, with two exceptions. If only the invocation row
was written and the limit ran out, or an error stopped the hook, before the
rest of the record (a failed call's desire), the miss is counted as `partial`,
whatever the cause. If the Codex call was
recorded but the limit ran out while the adoption collector
(`DP_SIGNPOST_ADOPTION_DIR`) was still observing it, the lost observation is
counted as `adoption_abandoned`.

Set the limit with `DP_HOOK_TIME_LIMIT` or the `hook_time_limit` config key,
both a Go duration such as `1s` or `750ms`; the environment variable wins.
The older per-call `DP_CODEX_HOOK_BUDGET` is still read, but it can only lower
the limit, never raise it above the total. Waits inside the hook (the store's
busy timeout, remote and metrics requests) are all cut off by the total, and
the wait for a Codex rollout record ends early enough to write the row with an
unknown outcome rather than miss it.

### Hook spool

By default the hook itself writes the record, so a slow or locked store uses up
its time limit and the call is missed. With `hook_spool` on, the hook only puts
the call down as one file and returns. A process of its own, [`dp drain`](drain.md),
then does the slow part: it redacts the call and writes it to the store. A slow
store delays a record, but does not lose it.

```bash
dp config hook_spool true     # or DP_HOOK_SPOOL=1
```

The files are in `hook-spool` next to the database (`~/.dp/hook-spool` by
default). Until the drain has stored it, a waiting file holds the call as the
harness gave it, **before redaction**. The folder and its files can be read by
the owner only, and a file is removed as soon as its call is stored, normally
within a second. Leave the spool off if even that is too much.

- A record keeps the time of the call, its ID, and the `DP_*` variables of its
  own hook. A call that was stored, but whose file could not be removed, is not
  stored twice.
- While the store cannot be used, calls wait. A call that has waited for a day
  is given up and counted as a miss.
- A new call counts as `spool_full` if it would exceed 20,000 waiting calls
  or 512 MiB including the encoded record. Partial `.new` files use bytes
  but take no call slots. Other write failures count as `spool_unavailable`.
- [`dp stats`](stats.md) shows how many calls wait, and how old the oldest is.
- The drain migrates the store if it has to, since no hook waits for it.

`--json` and a payload piped in by hand do not use the spool. After turning it
off, run `dp drain` once to store what still waits.

### Creating and migrating the store

Hooks never create or migrate the store. `dp init`, `dp migrate` and
ordinary non-hook commands (`dp list`, `dp export` and the rest) do. After an
upgrade with a new migration, run `dp migrate` (or any ordinary command) once;
until then calls are counted as `store_migrating` misses and nothing is
recorded.

The hooks are every command dp installs on a tool call: `dp ingest`,
`dp record` (Kiro's default and older Claude Code settings),
`dp adoption-hook --phase post` (Codex), `dp pave-correct` and
`dp pave-check`. None of them creates or migrates the store, because the time
limit could end the process part way and a migration on a large database can
take longer than the limit on every call. A hook that finds no store yet, or a
store with an older schema, changes nothing and lets the call pass. A
recording hook counts the miss as `store_migrating` and its stderr line says to
run `dp migrate`; a pave hook has no opinion and stays silent.

[`dp migrate`](migrate.md) has no time limit, says from which schema to which
it went, and exits 0 when the store is already current. A new install creates
its store in `dp init`, before the hooks are installed. While the store needs
a migration, [`dp stats`](stats.md) says so, with the number of
`store_migrating` misses since the store was last written and the remedy
`run dp migrate`; it does not migrate the store itself.

Each migration runs in one SQLite transaction (`BEGIN IMMEDIATE`, waiting up
to the 5 s busy timeout for another writer) that also writes its schema
version. A process stopped at any point leaves the store at the version before
that migration, and the next open applies it again. A store left half migrated
by an earlier release, which ran each statement on its own, is repaired on the
next open: a column or table the migration adds that is already there is
skipped, then the version is recorded.

Whether a run is a hook is decided from the hook's own signal before the
limit starts. `--source codex` is always a hook (every Codex line dp installs
is one), and so is a run with `CLAUDE_PROJECT_DIR` or `CURSOR_PROJECT_DIR` set,
which Claude Code and Cursor set for the hook commands they run: for these the
limit counts from the start of the process, reading stdin included. A run
without that signal has no limit while its input arrives; only when the input
turns out to name a `hook_event_name` does the limit start, from that moment.

A payload piped in by hand, one without `hook_event_name` or typed at a
terminal, is not a hook: it has no time limit, however slowly its producer
writes, and its errors still exit non-zero.

## Codex Stop hooks

Configure a native Codex Stop hook with `dp init --source codex`, or install the
complete bundle with `dp hooks install`. The fixed command
`dp ingest --source codex` reads the hook JSON from stdin; turn JSON must never
be appended as an argument. This allows long turns to pass the operating
system's single-argument limit.

```sh
printf '%s' '{"hook_event_name":"Stop","session_id":"example-session","cwd":"/project","turn_id":"turn-1"}' | dp ingest --source codex
```

This records one `agent_turn` invocation with the session as `instance_id` and
`turn_id` in metadata. Stop requires a nonempty string session ID. Hook events
other than PostToolUse and Stop are refused. Assistant prose and transcript contents are not recorded by
this adapter. Existing notify payloads with `type: agent-turn-complete` and
`thread-id` still parse, but new installations use Stop because notify delivers
its entire payload through argv. Only the exact old dp notify command is retired;
foreign notify commands and other hooks are preserved.
