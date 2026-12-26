# Hook spool limits and drain safety

Implemented. Tests verify the byte and call limits independently, check that the drain retains partial
writes for an hour, and refuses linked calls before reading them.

The Unix drain opens calls without following links or waiting for a FIFO writer.
Tests replace entries during open and check that the next regular call drains.
Three fresh partial writes plus an encoded call fit exactly at the byte limit.
Reducing the limit by one byte refuses the call.
