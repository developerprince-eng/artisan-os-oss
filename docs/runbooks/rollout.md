# Roll out an OS release

1. The release pipeline promotes a tested, signed digest and registers it
   (`make promote CHANNEL=canary` with `HIVE_URL`/`HIVE_TOKEN_FILE`), or
   register it in Hub → *OS Lifecycle* → *Register release*. Mark it
   **not rollback-safe** if it changes persistent state irreversibly.
2. Hub → *New rollout*: pick nodes in order (the first is the canary), keep
   *max unavailable* at 1 unless capacity allows more, and keep *wait for
   approval after the canary* on for production.
3. Each node goes **Verify → Stage** (download while workloads run) **→
   Preflight** (capacity, etcd quorum, native operator databases) **→ Drain
   → Reboot → Validate** (new boot ID, expected digest, all health gates,
   node Ready, for the whole observation window) **→ Uncordon**.
4. After the canary, review it and **Approve**. **Pause** stops before the
   next action; **Abort** stops for good and leaves nodes as they are.

A drain that cannot finish (pinned or unplaceable workloads) **pauses** the
rollout instead of forcing evictions. Nodes hosting native operator databases
pause it too: fail them over first, or create the rollout with
`allow_operator_outage` after accepting the outage.
