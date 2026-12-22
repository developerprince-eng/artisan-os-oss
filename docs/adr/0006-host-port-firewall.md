# 0006 Host-port firewall

* Status: Accepted, implemented
* Date: 2026-12-22

## Context

Podman publishes a port on every address of a node, past firewalld: anyone who reaches the node, and any
container on any node, can open a tenant's app directly instead of through the gateway. Hive's installer
closes that on ordinary hosts (Hive ADR 0022): the nftables table `inet artisan_hostports` lets only the
cluster's nodes reach ports 30000-30999. Its list of nodes is typed in, and Artisan OS does not run that
installer. Artisan Cloud's tenant separation depends on these rules.

## Decision

* **Hive's rules, not a copy.** `rpm/artisan-hive.spec` lets the `install.sh` of the pinned Hive commit
  print its ruleset without peers, and packages it as `/usr/lib/podraft/hostports.nft`. The build fails when
  the parts this repository relies on are gone. Rules change by moving `HIVE_REF`.
* **Closed first.** `artisan-hostports.service` loads that file before the network is up, so at first nobody
  gets in. It then adds the nodes this one knew last. It is enabled by preset, on every node.
* **The peers are Hive's nodes.** `artisan-hostport-peers.service` reads Hive's node registry from etcd, with
  the Hive daemon's own settings and certificate, when Hive starts and every minute. `control-plane.json`
  would not do: it lacks the workers, which have gateways too.
* **What counts as a node.** One that Hive has a record of. Its address comes from its heartbeat and is
  remembered in `/var/lib/artisan/hostport-peers.json`, so a node that restarts, or is off, stays in the
  list. Deleting the node from Hive takes it out.
* **Failures never open anything.** Without an answer from etcd the list stays as it is. An address that
  cannot be a node's is ignored. A damaged file means no peers until etcd answers. A missing or foreign
  table is replaced by the image's, rules and peers in one step.
* **Containers are stopped whatever the list says.** Hive drops what containers send to the published ports
  of the peers a node knows. An empty or old list would leave the way open to a node it does not know yet,
  which would take the packet for one of the node itself. So the image adds one chain to the table: containers
  open no connection to that port range, on any host.
* **Hive needs it.** `podraft-daemon.service` requires the unit, and it is one of the node's health gates. If
  the rules do not load, Hive does not start, and a rollout rolls the node back. Stopping the unit stops Hive
  and leaves the rules in place.

## Consequences

* A new node's gateway reaches the apps on the other nodes after about a minute at most.
* Containers cannot use a service on the internet that listens on a port from 30000 to 30999.
* A machine taken away for good must be deleted from Hive, or its address stays allowed. Decommissioning
  alone revokes only its identity ([runbook](../runbooks/enrollment.md#remove-a-node)).
* The health gate says that the rules were loaded, not that the list is current: a failing refresh shows in
  `systemctl --failed`, and in gateways that time out.
* This reads Hive's storage, not its API: a node's own identity may not list nodes there. The RPM build
  checks the keys. An etcd that asks for a user name and password, instead of a certificate, is not supported.
* There is no switch to turn it off, and the range is Hive's default.

## Alternatives

* **Run `install.sh` on the node.** It writes its own unit to `/etc`, which hides the image's, and still needs
  somebody to give it the list.
* **Allow the cluster's subnet.** Other machines in it would get in.
* **Follow etcd with a watch.** Faster, for one more daemon with root rights on every node.

## Verification

`internal/hostports` has unit tests for the list and each failure. `tests/kvm/cluster/hostports.sh` runs a
cluster without the firewall, updates it to an image with it, adds a node, updates again, restarts a node
without etcd and removes one. Each time it asks every port on every node from a machine outside the cluster
and from a container, and every app through every gateway.
