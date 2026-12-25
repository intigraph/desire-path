# Metrics

`dp ingest` can push its numbers to a Prometheus Pushgateway. This is off until
you set a gateway:

```sh
export DESIRE_PATH_METRICS_PUSHGATEWAY=http://user@gateway.example
export DESIRE_PATH_METRICS_PASSWORD_FILE=/path/to/secret
```

With no gateway set, `dp ingest` pushes nothing and prints nothing about it;
`dp ingest --verbose` gives the reason. Once a gateway is set, every push result
is printed on stderr, and a failed push never fails the ingest.

## Series

| Job | Labels | Series |
|-----|--------|--------|
| `desire_path` | `instance` | `desire_path_desires_total`, `desire_path_unique_paths`, `desire_path_desires_last_24h`, `desire_path_desires_last_7d` |
| `desire_path_producer` | `instance`, `source` | `desire_path_producer_run_timestamp_seconds`, `desire_path_producer_duration_seconds`, `desire_path_producer_exit_status` |

`instance` is the host name. Each host has its own store, so the `desire_path`
numbers describe one store. Set `DESIRE_PATH_METRICS_INSTANCE` if the host name
changes or is not unique, or if one host pushes from more than one store. Two
stores with the same `instance` overwrite each other.

The Prometheus scrape of the gateway needs `honor_labels: true`. Without it,
Prometheus replaces `instance` with the gateway's own address.

## Moving from series without an instance

Older versions pushed one group with no `instance` label. Do these in order:

1. Change dashboards and alerts first. These forms read both old and new series:

   | Question | Query |
   |----------|-------|
   | One store | `desire_path_desires_total{instance="laptop"}` (new series only) |
   | Each store | `max by (instance) (desire_path_desires_total)` |
   | All stores together | `sum(max by (instance) (desire_path_desires_total))` |
   | Hosts that stopped ingesting | `time() - max by (instance, source) (desire_path_producer_run_timestamp_seconds)` |

   `desire_path_unique_paths` cannot be summed: two stores can hold the same path.
2. Upgrade `dp` on every host that already pushes. An old `dp` keeps writing the
   group with no `instance`.
3. Delete the old groups. A Pushgateway keeps a group until it is deleted, so
   until then the old totals stay frozen and are counted twice in the sum:

   ```sh
   curl -X DELETE http://gateway.example/metrics/job/desire_path
   curl -X DELETE http://gateway.example/metrics/job/desire_path_producer/source/claude-code
   ```

   Repeat the second command for each `source`. Each command deletes only the
   group with exactly that key, so the new groups stay.
4. Turn on metrics on further hosts.

Going back to an older `dp` brings the old group back. Delete the `instance`
groups in that case.
