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
| `invocations.metadata.tool_input` | The tool's input | Quipu reads only (Quipu MCP tools, and shell calls running `sd`, `st-context`, `cy` or `curl`) |
| `desires.tool_input`, `desires.error` | Input and error text | Failed calls |
| `recoveries.tool_input` | The corrected input | A success that follows a failure |

Nothing is deleted after a time: dp has no retention setting for stored
text. Rows are kept until you remove the database.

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

- `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie`, `X-*-Token`,
  `X-*-Key`, `X-*-Secret` and `Api-Key` header values, and bare `Bearer`
  tokens;
- `curl -u` / `--user` credentials and `user:secret@` in URLs;
- `password=`, `token=`, `access_token=`, `api_key=`, `client_secret=` and
  similar parameters and assignments, including JSON `"password": "..."`;
- string values under secret-named JSON keys (`*token*`, `*password*`,
  `*secret*`, `*api_key*`, `*credential*`, ...), except usage counters such as
  `input_tokens`;
- private key blocks (`BEGIN ... PRIVATE KEY`);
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

Anyone who can reach the port can read the stored text and write rows. So
`dp serve` listens on **`127.0.0.1:7273`** by default, reachable only from the
same host. `--addr` binds elsewhere; dp prints a warning when the address is
not loopback. Only do that behind something that authenticates (an SSH tunnel,
or a reverse proxy with auth).

`POST /api/v1/ingest` applies the same no-store rule and redaction as
`dp ingest`, read from the server's own config. A client in
`store_mode = "remote"` runs ingest itself and sends the already-withheld,
already-redacted row.
