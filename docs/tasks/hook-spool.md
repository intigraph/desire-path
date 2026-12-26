# Hook spool limits and drain safety

Implemented. Tests verify the byte and call limits independently, check that the drain retains partial
writes for an hour, and refuses linked calls before reading them.
