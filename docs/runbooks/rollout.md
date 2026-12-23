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

A staged release boots only at the restart Hive asks for. After any other restart the node runs what it ran
before and the staged image is gone, so a release that was refused or aborted never boots by itself. If the
rollout is still waiting in *Preflight*, Hive stages it again. If the node was already draining, the rollout
halts with "cannot activate" and the node stays cordoned: uncordon it, abort, and start a new rollout.

**Nodes that run an Artisan OS from before this was added** boot a staged image at their next restart,
whatever causes it. That includes the rollout that brings the change. If it ends early there, discard the
image before anything restarts the node ([how](recovery.md#discard-a-staged-image)).

Workloads leave a node once another one has downloaded their image, and the node
restarts only when they run there. If one does not, the rollout **pauses** and
names it.

A node refuses a release older than the one it runs. To go back further than one
step, publish a newer version with the old content.

A drain that cannot finish (pinned or unplaceable workloads) **pauses** the
rollout instead of forcing evictions. Nodes hosting native operator databases
pause it too: fail them over first, or create the rollout with
`allow_operator_outage` after accepting the outage.

## A node that does not come back

The rollout waits for `reboot_timeout`, then marks the node **Recovery** and stops. Look at its console
first. Seen in the lab: Rocky's 6.12 kernel can hang in the virtio network driver (`virtnet_poll`, "soft
lockup") after the OS has shut down and unmounted its disks. The hardware watchdog then resets the
machine two minutes later (`system.conf.d/50-artisan.conf`). A virtual machine needs a watchdog device
for that (`iTCO_wdt` on QEMU's q35, or `i6300esb`); without one, reset it by hand. Either way the node
boots the new release and the rollout goes on, if that happens within `reboot_timeout`.
