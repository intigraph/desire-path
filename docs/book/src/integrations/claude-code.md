# Claude Code

Ensure `dp` is available on the PATH inherited by the agent process, then run:

```bash
dp init --source claude-code
```

The default installer adds ingestion, signposting, and correction hooks;
[Using agents](index.md) lists them. Inspect `~/.claude/settings.json` after
installation. Existing settings are merged rather than replaced.

## Capture-only configuration

If you want only capture, merge the following into your existing settings and
retain any unrelated hooks. This is a manual alternative to the broader installer:

```json
{
  "hooks": {
    "PostToolUse": [{"matcher": ".*", "hooks": [{"type": "command", "command": "dp ingest --source claude-code"}]}],
    "PostToolUseFailure": [{"matcher": ".*", "hooks": [{"type": "command", "command": "dp ingest --source claude-code"}]}]
  }
}
```

Both events use the same ingest path. Errors become failure patterns; successful
calls remain invocations. `record` is a deprecated compatibility command.
`--track-all` is no longer an installation flag: ingestion captures both outcomes.

Hooks never create or migrate the store; `dp init`, `dp migrate` and
ordinary non-hook commands do. With this manual setup run `dp migrate` once
after installing, and again after an upgrade with a new migration (or any
ordinary command once): until then calls are counted as `store_migrating`
misses and nothing is recorded. See
[Creating and migrating the store](../commands/ingest.md#creating-and-migrating-the-store).

## Verify capture

First run the [isolated fixture](../getting-started.md#first-success-in-three-commands)
to test the binary and storage. Then generate a tool event in the agent and check
`dp list` and `dp paths`. A shell fixture proves ingestion, not that the agent
executed the configured hook.

If no events arrive, inspect PATH and the installed settings. Check that the
agent's user can write `~/.dp/desires.db`, and look at the missed records in
`dp stats`. The standard installed command hooks are not marked asynchronous.
The ingest hook has one total time limit, one second by default, after which
the call passes and the miss is counted; see
[Hook time limit](../commands/ingest.md#hook-time-limit).

## Corrections and signposting

Aliases are stored mappings. [Pave](../commands/pave.md) describes the separate
PreToolUse interception setup. Signposting is optional search guidance with its
own [evaluation contract](https://github.com/scbrown/desire-path/blob/main/docs/plans/009-signposting-eval.md).

## Data handling

Captured inputs and errors can contain project data. Keep the local database
and [exports](../commands/export.md) within the intended audience.
See [configuration](../configuration.md) for database and capture settings.
