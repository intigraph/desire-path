# Stored text and privacy

`dp ingest` stores every tool call it receives in the local SQLite database
(`~/.dp/desires.db` by default). Besides the call itself (tool, session,
outcome, turn, timing), a row's metadata can hold the call's response text, and
a failed call's desire holds its input. That makes the database a second copy
of whatever the tools returned. This page says what dp keeps, what it never
keeps, and who can read it.

## What is stored

| Where | What text | When |
|-------|-----------|------|
| `invocations.metadata.tool_response` | The tool's response | Every call, unless the tool is no-store |
| `invocations.metadata.tool_input` | The tool's input | Only calls that match the configured `[entity_use]` reads: a `read_tools` pattern, or a shell call that matches a `read_commands` entry. Both are empty by default, so by default no invocation keeps its input |
| `desires.tool_input`, `desires.error` | Input and error text | Failed calls |
| `recoveries.tool_input` | The corrected input | A success that follows a failure |

## Retention

By default nothing is deleted after a time: rows and their text are kept
until you remove the database. `response_retention_days` sets how many days
of response text [`dp prune`](commands/prune.md) keeps. It is **off by
default** (`0`, keep for good); **30 days** is the recommended value when you
turn it on. A prune drops the response text (`tool_response` and its copies
in metadata) of invocations, and of desires, older than that, and keeps the
row, its sizes (`tool_response_bytes`, ...) and every count:

```bash
dp config response_retention_days 30
dp entity-use --jobs <job-record-dir> > entity-use.tsv   # first, when enabled
dp prune --vacuum
```

Pruning runs only in that command, never in a hook. When the entity-use
export is enabled it reads these responses, so it must run first: `dp prune`
refuses, and drops nothing, until a finished export has read up to the
cutoff, and leaves alone every invocation written after that export started.
It reports the rows touched and the bytes before and after; the file only
shrinks with `--vacuum`. The input kept on desires and recoveries, and error
text, are not pruned.

## No-store tools

A call whose tool name matches a **no-store** pattern keeps its row but no
text: its response, input and error text are dropped before anything is
written. The row records the byte sizes that were dropped
(`tool_response_bytes`, `tool_input_bytes`, `error_bytes`), the pattern that
matched (`no_store`), and an error placeholder if the call failed, so counts,
failure rates and sizes still work.

The built-in patterns cover tools that carry a person's own content:

| Pattern | Covers |
|---------|--------|
| `mcp__*mail*` | Mail (e.g. Gmail MCP tools) |
| `mcp__*calendar*`, `mcp__*gcal*` | Calendar |
| `mcp__*drive*`, `mcp__*docs*`, `mcp__*document*` | Drives and documents |
| `mcp__*playwright*`, `mcp__*browser*`, `mcp__*chrome*` | Browser page text and snapshots |
| `*computer_use*`, `*computer-use*` | Screen control |
| `mcp__*lifegraph*` | Personal-data graphs |

Patterns are case-insensitive globs over the tool name. A pattern
`source:<name>` matches every call from that source (for example
`source:cursor`). Configure them in `~/.dp/config.toml`:

```bash
# Add patterns for your own private tools (a JSON array)
dp config no_store '["mcp__*crm*","source:cursor"]'

# Drop the built-in list and use only your own patterns
dp config no_store_defaults off
```

The rule applies to new calls. Rows stored before the change keep their text.

## Credential redaction

Whatever text is still stored goes through a credential redaction pass at
ingest: the input kept on desires and recoveries, error text, and every
metadata value, `tool_response` and the kept read `tool_input` included. Each
match is replaced by `<redacted>`; the surrounding text stays. The row records
how many values were replaced as `redacted_credentials`, never the values.

The pattern set (in `internal/redact`) covers:

- `Authorization`, `Proxy-Authorization`, `PRIVATE-TOKEN`, `Token`,
  `*-Token`, `*-Key`, `*-Secret` and `Api-Key` header values, with an
  `Authorization` value's `Bearer`, `Basic` or `Token` scheme, and bare
  `Bearer` tokens;
- `Cookie` and `Set-Cookie` headers: the whole value, every `name=value` pair
  and attribute to the end of the line, not only the first pair;
- inside a `curl` command (from `curl` to the next unquoted `;`, `|`, `&` or
  newline): the values of `-u`/`--user`, `-b`/`--cookie` and
  `--oauth2-bearer`. `--user-agent` is not touched;
- for any other program, `-u`/`--user` only when the value has the
  `user:password` shape, so `git push -u origin main`, `sort -u`,
  `python -u` and `ps -u name` are stored as they were;
- `user:secret@` in URLs;
- `password=`, `token=`, `access_token=`, `api_key=`, `client_secret=` and
  similar parameters and assignments, including JSON `"password": "..."`;
- string values under secret-named JSON keys (`*token*`, `*password*`,
  `*secret*`, `*api_key*`, `*credential*`, ...), except usage counters such as
  `input_tokens`;
- private key blocks (`BEGIN ... PRIVATE KEY`);
- in stored inputs only (desires' and recoveries' `tool_input` and the kept
  read `tool_input`), also `key=` parameters and string values under JSON
  keys ending in `key` (`sshKey`, `private_key`): in a command or query such a
  value is a credential, while in a response a `key` is often data (an issue
  key, a sort key) and is left alone;
- well-known key shapes: AWS access key ids, GitHub and GitLab tokens, Slack
  tokens, `sk-` secret keys, Stripe live/test keys, Google API keys and OAuth
  access tokens, and JWTs.

It is a fixed pattern set, not an entropy scanner: a secret in an unusual
shape can pass. Use a no-store pattern for tools whose responses are
mostly secrets.

## What `dp serve` exposes

`dp serve` wraps the store in an HTTP JSON API. It has **no
authentication** and no TLS.

| Method and route | Returns or does |
|------------------|-----------------|
| `GET /api/v1/health` | `{"status":"ok"}` |
| `GET /api/v1/invocations` | Invocation rows **with metadata**, so stored tool responses and kept inputs |
| `GET /api/v1/invocations/stats` | Counts |
| `GET /api/v1/desires` | Desire rows, with failed calls' inputs, errors and metadata |
| `GET /api/v1/paths`, `/stats`, `/inspect` | Aggregates over desires (`/inspect` includes the top inputs and errors) |
| `GET /api/v1/turns`, `/turns/patterns`, `/turns/tool-stats` | Turn aggregates |
| `GET /api/v1/recoveries`, `/recoveries/stats` | Recoveries, with corrected inputs |
| `GET /api/v1/aliases`, `/aliases/rules`, `/aliases/{from}` | Aliases |
| `POST /api/v1/ingest?source=`, `/desires`, `/invocations`, `/aliases`, `/recoveries/detect` | Write to the store |
| `DELETE /api/v1/aliases/{from}` | Delete an alias |

No route prunes or vacuums the store: retention runs only through `dp prune`
on the host that holds the database.

Anyone who can reach the port can read the stored text and write rows. So
`dp serve` listens on **`127.0.0.1:7273`** by default, reachable only from the
same host. `--addr` binds elsewhere; dp prints a warning when the address is
not loopback. Only do that behind something that authenticates (an SSH tunnel,
or a reverse proxy with auth).

Every write path that stores call text applies the same no-store rule and
redaction as `dp ingest`, read from the server's own config:
`POST /api/v1/ingest`, and also `POST /api/v1/invocations` and
`POST /api/v1/desires`, which take a ready-made row. On those two, a no-store
tool's row keeps its sizes but no input, error or metadata text, and a
credential in the input, error or metadata becomes `<redacted>`. A client in
`store_mode = "remote"` runs ingest itself and sends the already-withheld,
already-redacted row.

Rows that dp writes itself go through the same step too: the correction
desires `dp pave-correct` records from a failed call (their error text, and
the corrected values, which come from the call's input) and desires written
by the `internal/record` path. The turn-pattern desires of transcript
analysis carry only tool names and counts.
