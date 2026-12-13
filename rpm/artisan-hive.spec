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
# Fixes not yet in the pinned commit; each patch says when to drop it.
Patch0:         hive-disk-pressure-var.patch
Patch1:         hive-etcd-keepalive.patch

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

%check
# The packages the patches change.
CGO_ENABLED=0 go test -mod=readonly -tags "%{go_tags}" ./pkg/node/ ./pkg/etcdconn/

%install
install -Dm0755 bin/podraft-daemon %{buildroot}%{_bindir}/podraft-daemon
install -Dm0755 bin/podraftctl     %{buildroot}%{_bindir}/podraftctl
install -Dm0644 podraft-daemon.service %{buildroot}%{_unitdir}/podraft-daemon.service
install -Dm0644 podraft-daemon.env %{buildroot}%{_prefix}/lib/podraft/podraft-daemon.env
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
%dir %attr(0750,root,root) %{_sysconfdir}/podraft
%doc %{_docdir}/%{name}/podraft-daemon.env.example
