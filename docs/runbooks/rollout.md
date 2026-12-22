# Roll out an OS release

Before you start: take a backup of Hive's state and check that it opens (Hive's
`docs/backup-restore.md`). A rollback returns the software, not the data it wrote.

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

Workloads leave a node once another one has downloaded their image, and the node
restarts only when they run there. If one does not, the rollout **pauses** and
names it.

A node refuses a release older than the one it runs. To go back further than one
step, publish a newer version with the old content.

A drain that cannot finish (pinned or unplaceable workloads) **pauses** the
rollout instead of forcing evictions. Nodes hosting native operator databases
pause it too: fail them over first, or create the rollout with
`allow_operator_outage` after accepting the outage.
