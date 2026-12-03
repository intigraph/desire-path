# Command desires

- Implemented; focused tests pass: bounded argument-sensitive shape report and idiom observations.
- Implemented; before exit 1, after exit 0: shared relative/RFC3339 paths/list filtering.
- Pending: live seven-day replay against the operator database.
- Pending: governed connector schema and event-driven Chaski deployment;
  verify a threshold crossing from two declared agents creates exactly one
  recruitment or admin notice. Source tests do not establish live acceptance.

- Implemented: normalized `command_shapes` metadata on parsed shell invocations
  and companion desires, preserving observed-error text and attribution uncertainty.
  Regression probe: observed-error ingestion previously had no named shapes;
  both an idiom match and a command without a matching idiom now retain them.
- Proposed: explicit expected/observed outcome evidence with invocation correlation
  for confirmed silent-success mismatches; idiom matches remain unverified.
