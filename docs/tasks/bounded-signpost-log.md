# Bounded signpost event log

- Implemented: cap active log at 4 MiB with one retained generation.
- Focused tests cover: threshold equality, rollover, legacy oversized logs, retained complete
  records, private modes, process contention/concurrent appends, filesystem
  failures, and compatibility with the bounded evidence reader.
- Draft source checkpoint published after focused validation. Repository-wide
  validation and independent review remain separate from deployment.

- PR repair: refreshed source witnesses for the signpost implementation and
  development instructions after reviewing their existing knowledge summaries.
  The repository knowledge check previously rejected the changed source files.
