# Lost AGY receipts

## Decision

Keep duplicate rejection. Schema 8 cannot establish exact event identity.
The stable invocation ID covers the version, session and call. The desire
ID derives from that ID. Neither binds the input or response. The timestamp
comes from the writer and the retry has no copy of it. Under no-store,
equal-length changes can preserve every other column. Even with normal
storage the extractor trims error whitespace. A successful call can also
have an argument desire, and writes happen separately. Finding an invocation
alone cannot establish that all required writes finished.

## Minimal prospective change

Reserve a separate opt-in mode for both first delivery and retries. Require
the existing local configuration, strict envelope, event and tool checks
on every attempt. Reject ambiguous JSON throughout, including duplicate
nested keys. Refuse withheld or redacted events and any legacy rows without
proof. Never infer proof from the retry.

For eligible first deliveries, add one local completion record unique on
version, source, session and call. Bind the exact validated stdin bytes
before normalization with a versioned HMAC using a private local key
outside SQLite. Include the outcome and an authenticated manifest of the
required stored rows, their IDs, timestamps and contents using unambiguous
framing. Store no extra payload text. Commit the record and all required
rows together after verifying their values and cardinality. Serialize
competing writers. Emit the existing receipt only after commit.

On a repeat, verify the key, event binding and complete manifest in one
consistent snapshot. Require exactly one matching invocation and exactly
the expected desires and companions. Any mismatch, extra candidate, missing
key, changed policy, pruned evidence or read failure yields nonzero status
and empty stdout. Never repair partial writes or repeat ingestion, metrics
or recovery detection. Leave ordinary JSON and default receipts unchanged.
