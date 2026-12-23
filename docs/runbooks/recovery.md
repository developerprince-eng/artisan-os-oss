# A rollout halted, or a node is in Recovery

The OSLM never uncordons a node because time passed. A failed node stays
cordoned and the rollout is **Halted** until a person decides.

| Node phase | Meaning | What to do |
| --- | --- | --- |
| Halted (staging failed / incompatible) | Node was never disrupted. | Read the message (signature rejected, protocol range, `upgrade_from`). Fix the release, abort, start a new rollout. |
| Halted (activation failed without reboot) | Agent refused before rebooting: the staged slot holds another image, or none because the node restarted while it was draining. Node is cordoned, still on the old image. | Check `bootc status` on the node, `podraftctl node uncordon` when satisfied, abort. |
| Halted ("rolled back … stays cordoned") | Validation failed; automatic rollback succeeded and the previous image is healthy. | Investigate the failing gates (`journalctl -u artisan-os-agent`), uncordon when reviewed, abort the rollout, fix the release. |
| Recovery | Rebooted into the wrong image, did not come back, or rollback was not allowed/failed. | Use the console (BMC / `virsh console`): pick the previous boot entry, or `bootc rollback && systemctl reboot`. Confirm the booted digest in Hub, then uncordon manually. If the host cannot be recovered, replace it: decommission and enroll a new machine. |

## Discard a staged image

A node keeps a staged image after its rollout halted or was aborted. Current nodes hold it and drop it at the
next restart, so nothing needs doing. An older one boots it. To see which, on the node:

```bash
sudo bootc status --json | jq '.status.staged | {version: .image.version, held: .downloadOnly}'
```

`"held": false` boots at the next restart. Abort the rollout first, then discard the image:

```bash
sudo ostree admin status      # the first entry must end in "(staged)"
sudo ostree admin undeploy 0
```

The running and the rollback deployment stay. Without a staged entry, 0 is another deployment: do not run it.

## Data is not rolled back

Data in `/var` is never reverted by a rollback: if the failed release
migrated persistent state, restore from backup or roll forward instead.
