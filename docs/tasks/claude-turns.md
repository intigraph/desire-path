# Claude turn attribution

Implemented with synthetic regression tests. Live verification remains open.

A nonblank top-level Claude hook `agent_id` sets `turn_id` to `subagent`
with zero length. A child may outlive the parent turn that launched it.
Counting child steps in a guessed parent would distort `dp turns`.
Exclude markers from the main-session population when measuring coverage.
Every empty turn ID in that population still counts as missing.

A rewrite with reversed prompt timestamps alone preserved lookup. With an
11 MiB tool result, the former 10 MiB scanner limit repeatedly stopped the
cursor before the same line. Both readers now accept records up to 32 MiB
including the newline. Larger records and malformed JSON can still block
lookup. Confirming this mechanism in a specific session requires the record
size or reader error at the stalled offset.
