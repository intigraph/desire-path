# dp record (deprecated)

`record` is a compatibility entrypoint. New integrations should use
[`dp ingest --source <name>`](ingest.md), which records invocations and also
stores failed calls as desires. See the [first-success fixture](../getting-started.md)
for a complete example.

Run as a tool-call hook (Kiro's default hook line, and older Claude Code
settings), `record` takes the hook path of `dp ingest`: one total
[time limit](ingest.md#hook-time-limit), the call always passes, and it never
creates or migrates the store (see
[Creating and migrating the store](ingest.md#creating-and-migrating-the-store)).
