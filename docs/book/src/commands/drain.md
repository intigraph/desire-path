# dp drain

Store the tool calls that hooks have put down.

```text
dp drain [--json]
```

With the [hook spool](ingest.md#hook-spool) on, a hook only puts its call down
and starts `dp drain`, which stores the waiting calls, oldest first, and ends
when none is left. You do not normally run it yourself. Run it by hand:

- after turning `hook_spool` off, to store what still waits;
- when [`dp stats`](stats.md) shows calls that keep waiting: it prints why they
  cannot be stored.

Only one drain runs at a time; a second one ends at once and stores nothing.
A drain that a hook started waits up to three seconds for more calls before it
ends, and for one minute at most.

The drain removes unfinished `.new` files last modified more than an hour ago.
It refuses symbolic links in place of waiting calls and continues processing
regular files.
