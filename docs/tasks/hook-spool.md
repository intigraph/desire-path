# Hook spool limits and drain safety

Implemented. Tests verify the byte and call limits independently, check that the drain retains partial
writes for an hour, and refuses linked calls before reading them.

The Unix drain opens calls without following links or waiting for a FIFO writer.
Tests replace entries during open and check that the next regular call drains.
Three fresh partial writes plus an encoded call fit exactly at the byte limit.
Reducing the limit by one byte refuses the call.

The single drain keeps the opened file pinned while storing it. To clean up,
it moves the live claim atomically to a fresh drain-only `.retired` name.
It removes the detached file only if its identity matches the open file.
A replacement gets a fresh `.call` name, so a later arrival at either the
producer or claim name survives too. Both suffixes count toward the limits
and retain the timestamp for recovery after interruption. This assumes the
owner-only spool and a single drain. Producers never write retired names.

Tests replace the live claim during success, panic and expiry. Each checks
that the replacement survives intact and drains exactly once on the next pass.

Windows opens the reparse point itself and rejects reparse attributes before
reading. Symlink tests skip only for Windows ERROR_PRIVILEGE_NOT_HELD.
