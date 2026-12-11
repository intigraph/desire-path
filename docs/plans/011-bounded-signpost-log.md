# Bounded signpost event log

The event writer currently appends indefinitely. Bound each active JSONL file to
4 MiB and retain one previous generation at `<path>.1`. Reject individual records
larger than 64 KiB, including their newline. This keeps new receipts within the
existing 256 KiB evidence tail and avoids splitting records.

Serialize cooperating processes with a persistent private `<path>.lock` file and
an OS advisory lock. Acquire it nonblocking: contention returns an error rather
than waiting inside the hook. The hook already treats logging as best effort.
Never unlink the lock file; replacing its inode would split the lock domain.

Before crossing the cap, stage a bounded suffix of the old file, discarding any
clipped first record and incomplete last record, and atomically replace `.1`.
Then atomically replace the active file with the new complete event. An
incomplete active tail also triggers rotation before appending, so interrupted
records cannot swallow a later receipt. Readers can
keep their open descriptor; the active pathname never disappears. This also
bounds an oversized legacy file on the next successful append. No live logs are
modified by source development.

Create directories with 0700 and files with 0600; repair existing log and lock
file permissions. Require regular files and reject symlinks at managed file
paths. Parent directories must be trusted and writable only by the operator;
this is cooperative locking, not protection from hostile directory replacement.
Use native Unix and Windows locks; Windows readers holding the destination
open can cause replacement to fail safely rather than rotate; unsupported platforms fail logging closed.

Return filesystem errors. On an append failure attempt to truncate back to the
original size; return rollback errors too. Rotation failures leave the old active
file readable (the archive may already have advanced). Process death, device
failure and power-loss durability are not transactional guarantees. Temporary
rotation files are removed on normal error returns; interrupted processes may
leave private temporary files for operator cleanup. Retention bounds managed
active/archive files, not crash leftovers or external writers ignoring the lock.

Evidence reads remain read-only and bounded, using the active file only. Retained
generations are for offline analysis: concatenate `.1` then the active file from
a quiescent snapshot when measuring a window that crosses rotation. Retention is
finite; do not claim complete historical capture after older generations expire.
