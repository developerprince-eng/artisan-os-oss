# Enroll an Artisan OS node

1. **Issue a token** — Hub → *OS Lifecycle* → *Enrollment tokens*: pick the
   role (worker, combined, control-plane, operator), optionally bind it to the
   node name, and a lifetime. Or:
   `curl -X POST $HIVE/api/v1/os/enrollment-tokens -d '{"role":"worker","node":"node-4","ttl":"1h"}'`
   The token is shown once.
2. **Provision the machine** with the QCOW2 or the installer ISO
   (`artisan.disk=/dev/disk/by-id/<target>` is mandatory on bare metal) and
   give it, through cloud-init or the kickstart `%post`:
   * `/etc/artisan/bootstrap.json` → `{"hive_url": "https://hive:7480", "ca_file": "/etc/artisan/hive-ca.pem"}`
   * `/etc/artisan/enrollment.token` (mode 0600)
3. **Boot.** `artisan-bootstrap.service` validates the host, enrolls and
   enables the role's services. Check with
   `journalctl -u artisan-bootstrap` and Hub → *OS Lifecycle* → *Nodes*.

## If it is quarantined

`/var/lib/artisan/quarantine.json` holds the reason (failed preflight,
refused token, cloned machine ID). Fix the cause, issue a new token if the
old one was used, then remove the file and `systemctl restart
artisan-bootstrap`. A cloned VM needs a fresh machine ID
(`rm /etc/machine-id && systemd-machine-id-setup`) and a reboot first.
