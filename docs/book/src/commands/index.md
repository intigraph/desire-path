# Command Reference

The `dp` CLI provides commands for recording, analyzing, and fixing tool call failures in AI coding workflows.

## Command Categories

### Record & Ingest
Commands for capturing tool call data from AI coding tools.

- **record** - Deprecated compatibility entrypoint; use ingest
- **ingest** - Ingest tool call data from a source plugin
- **init** - Set up integration with AI coding tools
- **[migrate](migrate.md)** - Create the local store or bring it to the current schema
- **[prune](prune.md)** - Drop stored response text older than the retention
- **[drain](drain.md)** - Store the tool calls that hooks have put down

### Orientation

- **[prime](prime.md)** - Agent primer and bounded read-only live state

### Query & Analyze
Commands for exploring recorded desire paths.

- **list** - List recent desires
- **paths** - Show aggregated paths ranked by frequency
- **inspect** - Show detailed view of a specific desire path
- **stats** - Show summary statistics
- **export** - Export raw desire or invocation data
- **entity-use** - Export which Quipu entities each job read (ids and counts only)

### Map & Fix
Commands for resolving tool name mismatches.

- **similar** - Find known tools similar to a tool name
- **alias** - Create, update, or delete tool name aliases and command correction rules
- **aliases** - List all configured aliases and rules
- **pave** - Turn aliases into active tool-call intercepts

### Configure
Commands for managing configuration.

- **config** - Show or modify configuration

## All Commands

| Command | Description |
|---------|-------------|
| prime | Agent primer and bounded read-only state |
| record | Deprecated compatibility entrypoint; use ingest |
| ingest | Ingest tool call data from a source plugin |
| init | Set up integration with AI coding tools |
| migrate | Create the local store or bring it to the current schema |
| prune | Drop stored response text older than the retention |
| list | List recent desires |
| paths | Show aggregated paths ranked by frequency |
| inspect | Show detailed view of a specific desire path |
| stats | Show summary statistics |
| export | Export raw desire or invocation data |
| entity-use | Export which Quipu entities each job read (ids and counts only) |
| similar | Find known tools similar to a tool name |
| alias | Create, update, or delete tool name aliases and correction rules |
| aliases | List all configured aliases and rules |
| pave | Turn aliases into active tool-call intercepts |
| config | Show or modify configuration |

## Global Flags

All commands support these global flags:

| Flag | Default | Description |
|------|---------|-------------|
| --db PATH | ~/.dp/desires.db | Path to the SQLite database |
| --json | false | Output results as JSON |

## Additional commands

The v0.4.0 CLI also lists `sources`, `version`, `turns`, `recoveries`, `struggling`,
`env-needs`, `map`, `mappings`, `suggest`, `serve`, `eval`, and `signpost`.
`legend-refresh` builds the gazetteer for the read-time
[entity legend](./legend.md), a second stage of `signpost`.
Use `dp <command> --help` for their version-specific options.
The [docs map](../docs-map.md) routes their design notes and the
[evaluation chapters](../evaluations/index.md) describe signposting experiments.
