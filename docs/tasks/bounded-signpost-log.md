# Bounded signpost event log

- In progress: cap active log at 4 MiB with one retained generation.
- Verify: threshold equality, rollover, legacy oversized logs, retained complete
  records, private modes, process contention/concurrent appends, filesystem
  failures, and compatibility with the bounded evidence reader.
- Validation and source publication pending; deployment is separate.
