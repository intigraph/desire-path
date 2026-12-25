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
dropped. Each call in the command that names a read program must be a read:

- a program's call is a read when its leading words, with its flags and their
  values skipped, match a `read_commands` entry (`"tool show"` matches
  `tool --db x show y`). Every flag must be listed for the program in `flags`
  or `value_flags`; an unknown flag, whose value could move the subcommand,
  makes the call not a read. `tool --db x create` is not a read.
- curl is a read when `read_commands` holds `"curl"`, every flag in the call is
  one dp knows (`-K`/`--config`, `-Q` and `--next` are never reads), it uploads
  nothing (`-T`), and either it sends GET or HEAD with no body, or it sends
  POST (`-X POST`, or a body from `-d`, `--data*`, `--json` or `-F`) to URLs
  whose paths all match `read_paths`. Combined short flags are parsed, so
  `-sX DELETE`, `-sXPOST` and `-sd {}` are seen. With no `read_paths`, no POST
  is a read.
- a read program named anywhere else (`xargs tool create`,
  `sh -c 'tool create'`) makes the command not a read.

With none configured (the default), no input is kept. See
[dp entity-use](./entity-use.md#configuration).

Before it is stored, credential values in the input are replaced with
`<redacted>`: `Authorization`, `Cookie` (the whole value), `PRIVATE-TOKEN` and
other token or key headers; inside a `curl` command, its `-u`/`--user`,
`-b`/`--cookie` and `--oauth2-bearer` values (other programs' `-u` only when
it carries `user:password`); secret query or form parameters, bare or quoted
(`-d 'password=…'`, `?private_token=…`, `?key=…`); the whole userinfo of a
URL (`https://user:…@host`, `https://…@host`); JSON members written inside a
command string (`-d '{"token":"…"}'`, escaped quotes included) whose key says
token, password, secret, authorization, cookie, credential or key; and JSON
keys of the input whose name says token, password, secret, cookie or
credential, or ends in `key` (`private_key`, `sshKey`). The rules live in one
package, `internal/redact`, shared with stored responses; the key-suffix and
`key=` rules apply to inputs only, since a response's `key` is often data. An
input over 64 KiB is recorded as `tool_input_omitted: "oversize"`. Like the
response, the input stays in the local store; ingest sends it nowhere.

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
dp waits up to one second for it. `outcome_source` in metadata says which was
used, and `unknown` means the record did not appear in time (not a failure).

The recording command is `dp adoption-hook --phase post`, the line dp's hook
bundle already registers on Codex's `PostToolUse` for every tool, and the line
`dp init --source codex` installs. Upgrading dp therefore adds no hook line, and
Codex asks no new hook-trust question. Claude Code payloads reaching the same
command are left to their own ingest hook. `dp ingest --source codex` also
accepts a `PostToolUse` payload.

A Codex hook fails open: any dp error, a panic, or the time limit
(`DP_CODEX_HOOK_BUDGET`, default `3s`, which bounds a locked store) is reported
on stderr and the hook exits 0 with nothing on stdout, so the turn goes on.

Responses of mail, calendar, drive, docs, browser and computer-use tools are not
stored (`tool_response_withheld`); the call, its outcome and its input are, and
an MCP error message from such a tool is replaced by a generic one.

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
