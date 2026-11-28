# Grouped capability feedback

Explicit producer feedback uses the existing invocation and desire pipeline:

```sh
printf '%s\n' '{"tool_name":"example","category":"missing-command"}' | dp ingest --source feedback
printf '%s\n' '{"tool_name":"example","category":"rejected-call","error":"scope is read-only"}' | dp ingest --source feedback
printf '%s\n' '{"tool_name":"example","category":"access-request"}' | dp ingest --source feedback
dp list --category rejected-call
```

The finite categories are `env-need`, `turn-pattern`, `missing-command`,
`rejected-call`, and `access-request`. An unknown category or rejected call
without a nonempty rejection reason is rejected before persistence. Rejection
reasons are preserved in the existing desire `error` field. Explicit feedback
creates a desire even without an execution error; it does not manufacture an
invocation failure, infer a recovery, execute a command, or grant access.
Existing automatic `env-need` classification remains unchanged. Producers
choose the explicit feedback source; ordinary harness payloads keep their
existing interpretation.

## Proposed connector boundary

The existing SQLite store remains the feedback source of truth. A future,
explicitly invoked connector will use the existing paths/similar grouping to
prepare bounded, sanitized snapshots. Group identity includes a source-instance
key, category, normalized pattern, explicit time window, and grouping version.
Counts describe that snapshot, never an unbounded cumulative total. Rejection
reasons remain distinguishable. Raw tool inputs, transcripts, session identities,
working directories and credentials stay local.

A group needs a governed concrete feedback type. A deployment must inspect its
loaded vocabulary and reuse an appropriate exact type/IRI; when none exists,
submit a shape proposal for review. A proposed type is never an admitted type.
The proposal must also reach versioned shapes files and the loaded vocabulary
before any instance is sent. This source change implements categories only;
it does not activate a connector or introduce another feedback store.

The proposed payload contains category, bounded normalized pattern, count,
first/last observation timestamps, grouping version, source hashes/record
references, optional bounded sanitized rejection reason, and work-item/source
provenance. It is evidence for a command or scope-template proposal, never an
authorization or an automatically diagnosed defect.

The connector must use the deployment's governed episode writer and its
configured registered graph, identity resolution, writer authority and provenance
formatter. Credentials remain private; missing credentials or identity refuse
before HTTP. Require a conforming outcome/transaction receipt and exact typed
group plus work-item reader read-back. Preserve uncertain writes and prepared
bytes; read before retrying. Receipt bookkeeping belongs in existing state, not
a new feedback database. No background activation, automatic access request
approval, or production write is included here.

## Scrub boundary

Before serializing a future group, call
`internal/feedback.ScrubGroupFields` on the raw local pattern and reason.
Its outward fields contain only fixed category labels and SHA-256 digests,
never raw input substrings. Seeded secret, internal-hostname and absolute
home-path controls exercise both fields. The raw rejection reason is still
available locally; the exported reason fingerprint preserves correlation.
Digests are not anonymization: low-entropy inputs can be guessed.

The versioned closed profile must permit only its reviewed summary fields and
explicit constrained writer provenance, ignoring only `rdf:type`.
Unexpected transcript, command or session properties must fail validation.
Source landing and pending schema proposals do not authorize loading or writing
instances. A connector still needs independent review of actual grouped output,
time-order/window checks and its governed transport boundary before activation.
