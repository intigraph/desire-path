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
follows that record. A skipped verification is not a pass.
