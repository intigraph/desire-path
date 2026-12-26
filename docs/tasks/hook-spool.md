# Hook spool limits and drain safety

Implemented. Tests verify the byte and call limits independently, check that the drain retains partial
writes for an hour, and refuses linked calls before reading them.

The Unix drain opens calls without following links or waiting for a FIFO writer.
Tests replace entries during open and check that the next regular call drains.
Three fresh partial writes plus an encoded call fit exactly at the byte limit.
Reducing the limit by one byte refuses the call.

The single drain claims an opened file by renaming it within the private spool
and checking the moved file against the open descriptor. Only the drain uses
that fresh name for cleanup. A replacement at the original path stays queued
even if storage fails or panics. Claims retain the timestamp and `.call`
suffix so an interrupted drain can retry them under the same limits.

Windows opens the reparse point itself and rejects reparse attributes before
reading. The Windows swap regression requires permission to create symlinks.
