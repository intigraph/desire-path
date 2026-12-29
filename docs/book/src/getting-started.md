# Getting started

Install a release, ingest one synthetic failure, and query it before connecting an agent.

## Install a release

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

## Build from source (optional)

With Go 1.24.2 or later, you can build from the tagged Go module instead.
Its module path still uses `github.com/scbrown/desire-path`.

```bash
go install github.com/scbrown/desire-path/cmd/dp@v0.19.2
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
dp version
```

This build can report `dp dev` because `go install` omits the release linker flags.

To build the current checkout with Git metadata:

```bash
git clone https://github.com/intigraph/desire-path.git
cd desire-path
make install
dp version
```

## First success in three commands

This uses a separate temporary database and requires Python 3:

```bash
DP_DEMO=$(mktemp -d)
printf '%s\n' '{"tool_name":"read_file","error":"unknown tool","session_id":"demo"}' | dp --db "$DP_DEMO/desires.db" ingest --source claude-code --json > "$DP_DEMO/record.json"
dp --db "$DP_DEMO/desires.db" paths --json | python3 -c 'import json,sys; p=json.load(sys.stdin)[0]; print(p["pattern"], p["count"])'
```

Expected stdout:

```text
read_file 1
```

`ingest` records the invocation and, because the payload has an error, its failure
pattern. The saved `record.json` carries the generated ID and timestamp. Run the
three commands again to get another isolated database and the same output.

## Connect your agent

Follow [Using agents](integrations/index.md). Once calls accumulate, try
`dp paths --top 5`, `dp inspect read_file`, and `dp similar read_file`.
`dp alias read_file Read` records an intended mapping; it does not by itself
install interception. See [pave](commands/pave.md) for that separate setup.

## Troubleshooting

- **Wrong version:** check `command -v dp`. A different binary may appear earlier on PATH.
- **Metrics diagnostic:** if stderr reports that no metrics were pushed,
  check the local query result. Ingestion works without a metrics gateway.
- **No failures yet:** `dp paths` needs failed invocations. Use the synthetic fixture above
  to distinguish an empty history from a broken setup.
- **Hook not found:** the agent process needs the same PATH that contains `dp`.

See [configuration](configuration.md) for persistent settings and database paths.
