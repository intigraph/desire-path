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

Default receipts still reject duplicates. Ordinary schema 8 rows lose event
identity. See the [prospective design](../plans/012-agy-receipt-recovery.md).

Run `python3 scripts/test-agy-lost-receipt.py ./dp` against a local build.
The fixture discards first stdout, retries twice, changes the event and then
filters the tool. Each default repeat must fail with empty stdout and leave one
invocation and one desire unchanged. Independent first writes demonstrate
the same stored evidence after excluding writer time for both a withheld
command change and an error whitespace change. Add `--require-identity`
to reproduce the failing prerequisite (exit 1). The POSIX fixture also tests
opt-in recovery with two concurrent processes and a temporary synthetic key. Distinguishing those two
controls alone would still be insufficient to certify arbitrary events.

### Opt-in recovery (implemented)

Use `--agy-receipt --agy-recovery-key PATH` on the first attempt and all retries.
The file must contain exactly 32 random bytes in a trusted directory outside
the database. Use a private regular file with mode 0400 or 0600. Symlinks and
platforms without these modes are unsupported. The command never creates
keys. Loss or rotation prevents verification of previous completions.

The first eligible delivery creates an optional `agy_completions` table
inside the same immediate SQLite transaction as the call. Each entry holds
the version, source, session, call and one HMAC-SHA256 tag. The tag binds
the exact stdin bytes (including whitespace), outcome, configuration,
an opaque fingerprint of companion settings (including declared agent),
and all invocation and desire columns,
including argument desires and linked companions. No extra event text is
saved. Existing databases need no schema upgrade.

Resend identical bytes under the same policy to retrieve the original
receipt. A retry checks the stored rows without running ingestion again.
Legacy or partial records, altered evidence, duplicate JSON keys at any
depth, replacement characters, credential redaction and no-store calls
fail with empty stdout. Never fall back to ordinary ingestion on refusal.
A later success with corrected arguments can recategorize the original
failure as `wrong-argument`. That changes a signed column. Retrying the
original failure then fails with empty stdout, even though the later
success can still be confirmed. Recovery never refreshes a stale proof.

Receipt lookup checks both TEXT and BLOB representations of each key field.
A byte-equivalent BLOB key or duplicate candidate invalidates replay.
Surviving row IDs, call identities and recovery references also block first
delivery when stored as byte-equivalent BLOBs.

If only a recovery row survives, its reference to the original or companion
desire ID still prevents reuse. Both identical and changed retries fail with
empty stdout. The check runs before ingestion in the same transaction.

The database and key directory must be trusted. Loss of the whole database
or deletion of every trace of a call is indistinguishable from first use.

Run `go test ./internal/cli -run TestAgyRecovery` for isolated key, crash,
concurrency, tampering and lost-output fixtures. Review key custody, hook
latency on large stores, and any changes to the signed fields or policy
before enabling this mode.
