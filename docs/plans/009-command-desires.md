# Command shapes and argument desires

Track command desires in three layers. Existing failure-family identities remain
argument-free; a separate command-shapes report retains only data-declared
subcommands, flags and idioms, replacing values with placeholders. Parse shell
syntax without executing it. A submitted compound program is evidence of intent,
not proof that any particular member executed or failed. Count each shape once
per desire, rank by count, declared distinct agents, then recency, and disclose
unknown parsing and missing attribution. Sessions are not agents.

Store per-tool idiom expectations as embedded JSON data. On ingestion, record an
argument-desire for matched expectations even when the invocation succeeded.
Preserve the original success/error status; a match is a suspected mismatch that
requires verification, never a claim that a successful tool ignored its input.
Record rule IDs and normalized shapes, without copying argument values to metadata.
Success observation requires the existing `dp init --track-all` hooks.

Use one shared relative/RFC3339 time parser for paths and list, including paths
turn reports. Reject negative/zero relative windows and duration overflow.

The event-driven deployment must use a governed connector and a durable
edge/deduplication path. Do not invent a graph type or bypass
its governed writer with a new HTTP client. Connector schema, deployment, live
seven-day replay and exactly-one recruitment are separate acceptance evidence;
a local shape report is not evidence of delivery or recruitment.

Ingestion also attaches `command_shapes` metadata to parsed shell invocations
and their companion desires, including observed-error records that have no
matching idiom. This names the submitted command pattern while preserving the
original error and its uncertainty about which subprocess failed. Unsupported
or dynamic programs receive no inferred shape. The read-only report continues
to reconstruct shapes from original inputs so historical records need no backfill.

Silent wrong successes need explicit semantic evidence beyond exit status:
record an expected outcome, an independently observed outcome, and a stable
invocation correlation identifier before classifying a mismatch as confirmed.
Until such a verifier exists, successful idiom matches remain argument desires
with unverified semantic outcomes. Report consumers must preserve that distinction
when proposing fixes or recruitment.
