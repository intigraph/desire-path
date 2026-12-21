# Apt release notification

Status — implemented, awaiting next-release verification. Human review and merge are required for workflow changes.

## Setup and verification

For immediate notification, configure the Actions secret `APT_DISPATCH_TOKEN` with Contents write access
to `scbrown/apt`. The release workflow's built-in token has no permissions in
the notification job.

If the secret is missing or empty, **Notify apt** warns and succeeds without
sending a request. Check the next scheduled update in `scbrown/apt` for the
new package version.

When configured, **Notify apt** runs after GoReleaser publishes the archives.
It sends
`release-published` with the source repository and resolved tag. This covers
release PR merges, version tag pushes and manual version runs. Ordinary main
pushes without a release skip the job.

On the next release with dispatch enabled, check **Notify apt** and confirm a
corresponding publish run in `scbrown/apt` with event `repository_dispatch`.
HTTP 204 confirms acceptance only. Check the downstream run for package publication.

## Recovery

Transport errors and responses other than HTTP 204 still fail the job.
If notification fails, the release is already published. Check the secret,
its access to the target and GitHub availability. Check for an existing
downstream run before retrying a timeout. Re-run only **Notify apt** in
Actions once the issue is resolved.

Run `python3 scripts/test-apt-dispatch.py` with PyYAML, Bash and jq installed
to exercise the workflow offline with a fake token and a stub for curl.
