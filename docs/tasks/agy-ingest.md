# Native agy ingestion

Implemented in the source registry. Pipe one normalized completion from
`shantytown.agy_hooks` into an initialized store with
`dp ingest --source agy < completion.json`. No hook installation is required.

```json
{"hook_event_name":"PostToolUse","session_id":"s1","cwd":"/work","tool_name":"Bash","tool_input":{"command":"true","cwd":"/work"},"tool_response":{"error":""}}
```

Use the normalized tool name and an object for input. A nonblank
`tool_response.error` string marks either event as failed. With an empty
string, PostToolUse succeeds and PostToolUseFailure keeps its event name
as the failure reason. Missing or non-string errors and unsupported events
are rejected before storage. Hook mode can return success on a dropped
payload, so verify stored rows when testing.

Both invocations and failure desires retain source `agy`, session and cwd.
Optional `tool_use_id` or `call_id` becomes metadata `tool_use_id`. If both
are supplied they must agree. No call ID is inferred from the session.
Input and error text pass through normal no-store and credential redaction.
The extractor omits the prompt, transcript path and raw response.

`TestAgyIngest` checks a successful call, a failed call and a malformed
result against isolated SQLite storage, expecting two invocations and one desire.

## Confirmed completion receipts (implemented)

Register a single provider with this hook entry in a test bundle.

```json
{"event":"PostToolUse","harnesses":["agy"],"payload":"agy-completion-v1","command":"dp ingest --source agy --agy-receipt"}
```

The command accepts one normalized completion (up to 64 MiB) with nonblank
`session_id` and `tool_use_id`. The event must agree with the trimmed error.
Use a current local SQLite database. This mode bypasses the spool and emits
one JSON object only after SQLite reports one inserted invocation and the
stored row matches the expected timestamp, identity, metadata and outcome.
Failures also require a matching desire.

```json
{"payload":"agy-completion-v1","source":"agy","session_id":"s1","tool_use_id":"c1","outcome":"success","recorded":true}
```

The other outcome is `failure`. Unknown or duplicate envelope fields, filtered
calls, remote stores, repeated receipt requests for the same session and call,
and unconfirmed writes exit nonzero with no receipt. A missed receipt can
still leave a partial write. Inspect storage before recovery. Ordinary
`--json` continues to return an invocation.

The receipt excludes inputs and errors. Normal credential redaction applies
in storage. To withhold all input and error text as well, set
`no_store = ["source:agy"]` in the test configuration.
Receipt mode reads the store, tool filter and withholding policy together
before reading stdin. Configuration changes apply to the next invocation.
Malformed configuration prevents a receipt write.

Run `python3 scripts/test-agy-receipt.py ./dp` for an offline CLI check
using normalized completion fixtures. It verifies two receipts, one failure,
withheld text, duplicate rejection and ordinary JSON output. It also replays
a success with an insert trigger that ignores the write and checks for a
nonzero exit and empty stdout.

## Lost receipt recovery

Offline investigation complete. Schema 8 loses event identity, so recovery
remains disabled. See the [prospective design](../plans/012-agy-receipt-recovery.md).

Run `python3 scripts/test-agy-lost-receipt.py ./dp` against a local build.
The fixture discards first stdout, retries twice, changes the event and then
filters the tool. Each repeat must fail with empty stdout and leave one
invocation and one desire unchanged. Independent first writes demonstrate
the same stored evidence after excluding writer time for both a withheld
command change and an error whitespace change. Add `--require-identity`
to reproduce the failing prerequisite (exit 1). Distinguishing those two
controls alone would still be insufficient to certify arbitrary events.
