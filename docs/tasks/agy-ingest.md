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

## Confirmed completion receipts (in progress)

Register a single provider with this hook entry in a test bundle.

```json
{"event":"PostToolUse","harnesses":["agy"],"payload":"agy-completion-v1","command":"dp ingest --source agy --agy-receipt"}
```
