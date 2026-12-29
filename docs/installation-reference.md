<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/banner-light.svg">
    <img alt="Desire Path" src="https://raw.githubusercontent.com/intigraph/desire-path/main/docs/assets/banner-dark.svg" width="660">
  </picture>
</p>
<h1 align="center">Desire Path</h1>
<p align="center"><em>👣 Find the tool calls your agents get wrong, and turn repeats into fixes.</em></p>
<p align="center">
  <a href="https://github.com/intigraph/desire-path/blob/main/LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT"></a>
  <a href="https://github.com/intigraph/desire-path/actions/workflows/ci.yml"><img src="https://github.com/intigraph/desire-path/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/intigraph/tambo"><img src="https://img.shields.io/badge/stack-quipu-8B5E3C.svg" alt="Quipu stack"></a>
</p>

**Desire Path (`dp`) is a CLI and a set of agent hooks for developers who want
fewer repeated tool-call failures. It stores calls locally, ranks recurring
failures, and records mappings from mistaken tool names to real ones.**
The name comes from the trails people wear through grass: evidence of where a path is needed.

## Why you would want it

- Find repeated failures across sessions instead of reading each transcript.
- Compare mistaken tool names with known tools and record the intended mapping.
- Use the failure history to improve instructions, tool names, or integrations.

Read [how the workflow fits together](https://intigraph.github.io/desire-path/introduction.html).

## Install

**Debian and Ubuntu (amd64 and arm64):** install from the signed apt repository, which
republishes each checksum-verified release. The package puts `dp` in
`/usr/bin`. Check the signing key's fingerprint before trusting it; the
commands stop if it does not match:

```bash
curl -fsSL https://scbrown.github.io/apt/key.gpg -o scbrown-stack.gpg \
  && gpg --show-keys --with-colons scbrown-stack.gpg \
  | grep -qx 'fpr:::::::::AB5625C5612F643BF76464DF0DC99924994EC959:' \
  && sudo install -D -m 0644 scbrown-stack.gpg /etc/apt/keyrings/scbrown-stack.gpg \
  && echo "deb [signed-by=/etc/apt/keyrings/scbrown-stack.gpg] https://scbrown.github.io/apt stable main" \
     | sudo tee /etc/apt/sources.list.d/scbrown-stack.list \
  && sudo apt update && sudo apt install desire-path
```

`apt upgrade` then picks up new releases. unattended-upgrades only installs
from origins it allows, so to have it upgrade desire-path too, add
`"origin=scbrown,codename=stable";` to `Unattended-Upgrade::Origins-Pattern`.
Channels, pinning and rollback:
[scbrown/apt](https://github.com/scbrown/apt#channels-and-pinning).

### Verified release archives

[Release v0.19.2](https://github.com/intigraph/desire-path/releases/tag/v0.19.2)
includes `checksums.txt` and six archives. Choose the one for your OS and CPU.

| System | x86-64 | ARM64 |
|---|---|---|
| Linux | `desire-path_0.19.2_linux_amd64.tar.gz` | `desire-path_0.19.2_linux_arm64.tar.gz` |
| macOS | `desire-path_0.19.2_darwin_amd64.tar.gz` | `desire-path_0.19.2_darwin_arm64.tar.gz` |
| Windows | `desire-path_0.19.2_windows_amd64.zip` | `desire-path_0.19.2_windows_arm64.zip` |

On Linux x86-64, run this in Bash. It checks the selected archive before
extracting it and replaces any existing `~/.local/bin/dp` on success.
For Linux ARM64, change `linux_amd64` to `linux_arm64`.

```bash
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  cd "$tmp"
  base=https://github.com/intigraph/desire-path/releases/download/v0.19.2
  archive=desire-path_0.19.2_linux_amd64.tar.gz
  curl -fsSLO "$base/$archive"
  curl -fsSLO "$base/checksums.txt"
  awk -v file="$archive" '$2 == file {print $1 "  " file; n++} END {exit n != 1}' checksums.txt > selected.sha256
  sha256sum --check selected.sha256
  tar -xzf "$archive" dp
  mkdir -p "$HOME/.local/bin"
  install -m 755 dp "$HOME/.local/bin/dp"
  "$HOME/.local/bin/dp" version
)
```

Expect `dp 0.19.2 (9c0e11c)`. After success, run
`export PATH="$HOME/.local/bin:$PATH"` and check `command -v dp`.

On macOS use `shasum -a 256 FILE`, or on Windows use PowerShell
`Get-FileHash -Algorithm SHA256 FILE`. Compare the result with the exact
filename in the same release's `checksums.txt`. Stop if the entry is missing
or the hash differs. Only then extract `dp` or `dp.exe` to a directory on PATH.

### Optional Go source install

With Go 1.24.2 or later, you can build from the tagged Go module instead.
Its module path still uses `github.com/scbrown/desire-path`.

```bash
go install github.com/scbrown/desire-path/cmd/dp@v0.19.2
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
dp version
```

This build can report `dp dev` because `go install` omits the release linker flags.
See [Getting started](https://intigraph.github.io/desire-path/getting-started.html) for checkout builds.

## First success in three commands

Use a temporary database and one synthetic failed call; Python 3 formats the result:

```bash
DP_DEMO=$(mktemp -d)
printf '%s\n' '{"tool_name":"read_file","error":"unknown tool","session_id":"demo"}' | dp --db "$DP_DEMO/desires.db" ingest --source claude-code --json > "$DP_DEMO/record.json"
dp --db "$DP_DEMO/desires.db" paths --json | python3 -c 'import json,sys; p=json.load(sys.stdin)[0]; print(p["pattern"], p["count"])'
```

Expected stdout:

```text
read_file 1
```

The failure became a queryable pattern without configuring an agent or touching your usual database.
An optional-metrics diagnostic may also appear on stderr; see [troubleshooting](https://intigraph.github.io/desire-path/getting-started.html#troubleshooting).

## On your own data

After your agent has recorded calls:

| question | command |
|---|---|
| Which failures repeat? | `dp paths --top 5` |
| What happened for this tool? | `dp inspect read_file` |
| What tool might have been intended? | `dp similar read_file` |
| How do I record the intended mapping? | `dp alias read_file Read` |
| How do I export the failures? | `dp export --format json` |

An alias records a mapping. Active interception is a separate [pave setup](https://intigraph.github.io/desire-path/commands/pave.html).
See the [CLI reference](https://intigraph.github.io/desire-path/commands/) for flags and all commands.

## Wire it into your agent

For Claude Code, with `dp` on the agent's PATH:

```bash
dp init --source claude-code
dp sources
```

The installer merges hooks into `~/.claude/settings.json`. It installs ingestion
for successes and failures, plus signposting and correction hooks. Review that
file after installation. [Using agents](https://intigraph.github.io/desire-path/integrations/)
explains the installed hooks and the Codex, Cursor, and Kiro source plugins.

## Before you start

| requirement | support |
|---|---|
| Release archives | Linux, macOS, Windows; amd64 and arm64 |
| Source build | Go 1.24.2+; no CGo required |
| README demo | Bash-compatible shell and Python 3 |
| Local storage | SQLite at `~/.dp/desires.db`; override with `--db` |
| Transcript cursors | One small file per session in the user cache directory (`desire-path/transcripts`), so each call reads only new transcript lines. A `.pending` folder beside it lists calls the transcript did not contain yet; a later call in the session adds their turn. No message content. Safe to delete |
| Hook capture | A supported agent and `dp` on its PATH |

Keep tool inputs and error messages in mind when sharing [exports](https://intigraph.github.io/desire-path/commands/export.html).

## What's next

- [Read the book](https://intigraph.github.io/desire-path/introduction.html)
- [Find every design and reference document](https://intigraph.github.io/desire-path/docs-map.html)
- [Configure capture for your agent](https://intigraph.github.io/desire-path/integrations/)

## 🧺 The stack

You can install and run `dp` independently of [Tambo](https://github.com/intigraph/tambo).

## Contributing

From a checkout, with [just](https://github.com/casey/just), Go, Python 3,
pre-commit, and mdBook installed:

```bash
just build
just test
just check
```

See the [development guide](https://github.com/intigraph/desire-path/blob/main/book/src/development/contributing.md).

## 📜 License

[MIT](https://github.com/intigraph/desire-path/blob/main/LICENSE).

Command argument patterns can be ranked with `dp command-shapes --since 7d --json`.
It replaces values with placeholders, counts each shape once per desire, and ranks
by count, declared distinct agents, then recency. Missing agent attribution and
unsupported inputs are reported explicitly. A submitted pipeline is evidence of
intent, not proof of which command failed. The default inventory cap is 10,000;
exceeding `--max-records` refuses rather than returning partial rankings.

With successful-call tracking (`dp init --track-all`), embedded
[`command_idioms.json`](../internal/analyze/data/command_idioms.json) rules also record
`argument-desire` observations for stdin markers, PR-read expectations and relative
time filters. These are audit candidates: a matching idiom does **not** prove the
tool ignored it. The original invocation stays successful. Inspect candidates with
`dp list --category argument-desire --since 7d`; invocation metadata carries the
rule IDs. `DP_AGENT` declares agent attribution; it is not authentication. Sessions
are never counted as agents. Successful observations are excluded from failure-family
counts. Shape reports do not publish graph facts or recruit jobs; the governed
connector and an observed Chaski threshold crossing remain separate requirements.
`dp paths --since 7d` and `dp list --since 7d` accept positive durations or RFC3339
timestamps.

Repeated failures can be measured with `dp failure-families --since <RFC3339> --until <RFC3339> --window 1h --max-records 10000 --json`. It groups by tool, parsed shell command-program shape and a bounded error class; compound commands are grouped as programs, without claiming which subcommand failed. Argument values, paths and error messages are absent from output. Unsupported wrappers and dynamic command identities are counted separately as UNKNOWN. Synthetic turn-pattern observations are excluded. `peak_window` measures the historical rolling maximum; `current_window` measures the window ending at `--until`. These are observations, not an alerting policy or a claim of complete capture.

`--max-records` defaults to 10000 and accepts 1 through 100000. The store query
loads at most the cap plus one sentinel; overflow returns an error without partial
counts. Future records after `--until` conservatively consume this candidate cap
because the existing store selector bounds only `--since`. JSON also identifies
the exact `since`/`until`, `max_records`, `input_records` and `complete: true`.
Complete means the candidate inventory fit the cap, not that normalization or
failure capture was complete: consumers must still inspect `unknown` and
`excluded`. A record cap bounds materialized rows, not total input bytes or query
latency. Prefer one current window for scheduled threshold evaluation; a historical
report requires its own bounded read-cost admission.

Local `failure-families` reads require an existing database at the current schema
version. The command opens it read-only: missing databases and schema mismatches
return an error without creating a store or migrating it. Configured remote
stores continue to use their existing read API.
