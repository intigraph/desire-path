# Repository pendant release identity

The source update is complete. Publication, provenance checks and release
downloads use `intigraph/desire-path`. Source links use the same owner and
the exact release revision. The index retains the short name `desire-path`.

Run `python3 scripts/test-repository-share-publication.py` and
`python3 scripts/test-repository-knowledge.py` for local checks.
Live verification still requires the trusted publisher to deliver the archive,
checksum and provenance for a release containing this change.

Verification runs only when the repository variable `DP_PENDANT_PUBLICATION` is
exactly `enabled`, in lower case. Unset, empty or any other value, `ENABLED`
included, is recorded as NOT ADMITTED in the release summary, and the verifier
follows that record. If the record is missing, the verification step checks
the raw variable in Bash because Actions compares strings without regard to
case. A skipped verification is not a pass.

## Response retention

Complete. The configuration summary now gives the retention range. Both
AGENTS.md records and the configuration guide record match the updated
guidance on pruning and export marks.
