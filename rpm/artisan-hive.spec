# Artisan Hive node daemon and CLI, built from a pinned commit of the Hive
# repository (manifests/components.env). Hive's own CI runs its test suite.
%global debug_package %{nil}
%global go_tags remote containers_image_openpgp exclude_graphdriver_btrfs exclude_graphdriver_devicemapper btrfs_noversion

Name:           artisan-hive
Version:        %{hive_version}^git%{hive_commit}
Release:        1%{?dist}
Summary:        Artisan Hive node daemon (podraft-daemon) and CLI (podraftctl)
License:        Proprietary
URL:            https://gitlab.developer.co.zw/developerprince/developerprince-podman-hive
Source0:        artisan-hive-%{hive_commit}.tar.gz

BuildRequires:  golang >= 1.26
BuildRequires:  systemd-rpm-macros
Requires:       podman
Requires:       container-selinux
# Gateway podraft-daemon configures on nodes that run workloads.
Requires:       nginx
%{?systemd_requires}

%description
The Artisan Hive node daemon runs on every cluster node: scheduler (on the
elected leader), workload runner, gateway and HTTP API. podraftctl is its CLI.

%prep
%autosetup -p1 -n artisan-hive-%{hive_commit}

%build
export CGO_ENABLED=0
for c in podraft-daemon podraftctl; do
  go build -trimpath -mod=readonly -tags "%{go_tags}" \
    -ldflags "-s -w -X main.version=v%{hive_version}-dev+%{hive_commit}" -o bin/$c ./cmd/$c
done

# Hive's own unit, so its sandbox stays in step, with image-owned paths:
# vendor defaults, then the cluster's addresses and TLS files written by
# artisan-bootstrap, then this node's settings, then the enrolled node ID.
# $ARTISAN_CLUSTER_ARGS is apart from $PODRAFT_EXTRA_ARGS, so a node that
# overrides the latter keeps its TLS flags.
sed -e 's|^ExecStart=/usr/local/bin/|ExecStart=%{_bindir}/|' \
    -e 's|^EnvironmentFile=.*|EnvironmentFile=%{_prefix}/lib/podraft/podraft-daemon.env\nEnvironmentFile=-/etc/artisan/cluster.env\nEnvironmentFile=-/etc/podraft/podraft-daemon.env\nEnvironmentFile=-/etc/artisan/node.env|' \
    -e 's|^    \$PODRAFT_EXTRA_ARGS$|    $ARTISAN_CLUSTER_ARGS $PODRAFT_EXTRA_ARGS|' \
    -e '/^#/d' deployments/systemd/podraft-daemon.service > podraft-daemon.service
grep -q '^ExecStart=%{_bindir}/podraft-daemon' podraft-daemon.service
test "$(grep -c '^EnvironmentFile=' podraft-daemon.service)" = 4
grep -q '^    $ARTISAN_CLUSTER_ARGS $PODRAFT_EXTRA_ARGS$' podraft-daemon.service

cat > podraft-daemon.env <<'ENV'
# Image-owned defaults of podraft-daemon.service. Do not edit: put this
# node's settings in /etc/podraft/podraft-daemon.env, which overrides them.
# PODRAFT_NODE_ID comes from enrollment (/etc/artisan/node.env).
PODRAFT_ETCD_ENDPOINTS=http://127.0.0.1:2379
PODRAFT_PODMAN_SOCKET=unix:///run/podman/podman.sock
PODRAFT_SECRETS_KEY_FILE=/etc/podraft/secrets.key
PODRAFT_EXTRA_ARGS=--authorization-mode=RBAC --enable-os-lifecycle
ENV

# Hive's host-port firewall (its ADR 0022), printed by its own installer: there is
# one copy of the rules, and it is Hive's. It has no peers, so it lets nobody in;
# artisan-hostports.service loads it and artisan-bootstrap adds the peers.
#
# Hive stops containers from reaching the ports of the peers a node knows. Here the
# list is empty at first and can be old, so one more chain stops them everywhere
# (artisan-os ADR 0006). The empty set tells artisan-bootstrap that the loaded table
# is this one, not one that install.sh made on the node.
sed '/^if \[ "$HOSTPORT_FIREWALL_ONLY" = "1" \]; then$/,$d' install.sh > hostport-functions.sh
cat > hostports.sh <<'SH'
set -euo pipefail
. ./hostport-functions.sh
echo '# Image-owned, from install.sh of Hive %{hive_commit}. Peers are not in this file:'
echo '# see artisan-hostport-peers.service. Ignore what is said about install.sh below.'
hostport_ruleset "$HOSTPORT_RANGE" "" ""
cat <<NFT
table inet artisan_hostports {
    set artisan_os {
        type ipv4_addr
    }
    chain containers {
        type filter hook forward priority filter - 10; policy accept;
        iifname "podman*" ct state new meta l4proto { tcp, udp } th dport $HOSTPORT_RANGE counter drop comment "containers, any destination"
    }
}
NFT
SH
env -i PATH="$PATH" NODE_ID=build bash hostports.sh > hostports.nft
# What artisan-bootstrap and Artisan Cloud's port range rely on.
for want in 'delete table inet artisan_hostports' 'set peers4 {' 'set peers6 {' 'th dport 30000-30999 jump hostports' 'counter drop comment "everyone else"' 'th dport 30000-30999 counter drop comment "containers, any destination"'; do
  grep -qF -- "$want" hostports.nft
done
if grep -q 'elements =' hostports.nft; then echo "the image's rules must have no peers" >&2; exit 1; fi
# Where internal/hostports in artisan-os reads the nodes and their addresses.
grep -q 'StatusPrefix = "/podraft/nodes/"' pkg/node/keys.go
grep -q 'SpecPrefix = "/podraft/nodespecs/"' pkg/node/keys.go
grep -q 'NodeInternalIP NodeAddressType = "InternalIP"' pkg/types/node.go

%check
# Artisan OS relies on both: disk pressure measured on /var, which is not the
# read-only image, and etcd connections that notice a member without power.
CGO_ENABLED=0 go test -mod=readonly -tags "%{go_tags}" ./pkg/node/ ./pkg/etcdconn/

%install
install -Dm0755 bin/podraft-daemon %{buildroot}%{_bindir}/podraft-daemon
install -Dm0755 bin/podraftctl     %{buildroot}%{_bindir}/podraftctl
install -Dm0644 podraft-daemon.service %{buildroot}%{_unitdir}/podraft-daemon.service
install -Dm0644 podraft-daemon.env %{buildroot}%{_prefix}/lib/podraft/podraft-daemon.env
install -Dm0644 hostports.nft %{buildroot}%{_prefix}/lib/podraft/hostports.nft
install -Dm0644 deployments/systemd/podraft-daemon.env.example %{buildroot}%{_docdir}/%{name}/podraft-daemon.env.example
install -dm0750 %{buildroot}%{_sysconfdir}/podraft

%post
%systemd_post podraft-daemon.service

%preun
%systemd_preun podraft-daemon.service

%files
%{_bindir}/podraft-daemon
%{_bindir}/podraftctl
%{_unitdir}/podraft-daemon.service
%dir %{_prefix}/lib/podraft
%{_prefix}/lib/podraft/podraft-daemon.env
%{_prefix}/lib/podraft/hostports.nft
%dir %attr(0750,root,root) %{_sysconfdir}/podraft
%doc %{_docdir}/%{name}/podraft-daemon.env.example
