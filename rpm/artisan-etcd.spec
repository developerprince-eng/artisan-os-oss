# etcd for control-plane and combined nodes: Rocky Linux 10 has no package.
# Repackages the upstream release binaries, verified against the pinned
# SHA-256 (manifests/components.env).
%global debug_package %{nil}
%global __strip /bin/true
%ifarch x86_64
%global etcd_arch amd64
%endif
%ifarch aarch64
%global etcd_arch arm64
%endif

Name:           artisan-etcd
Version:        %{etcd_version}
Release:        1%{?dist}
Summary:        etcd key-value store for Artisan Hive control-plane nodes
License:        Apache-2.0
URL:            https://etcd.io
Source0:        etcd-v%{version}-linux-%{etcd_arch}.tar.gz
ExclusiveArch:  x86_64 aarch64

BuildRequires:  systemd-rpm-macros
Provides:       etcd = %{version}
Conflicts:      etcd
%{?systemd_requires}

%description
etcd holds the desired state and leader election of an Artisan Hive cluster.

%prep
echo "%{etcd_sha256}  %{SOURCE0}" | sha256sum -c -
%autosetup -n etcd-v%{version}-linux-%{etcd_arch}

%build
cat > etcd.service <<'UNIT'
[Unit]
Description=etcd key-value store (Artisan Hive state)
Documentation=https://etcd.io/docs/
After=network-online.target
Wants=network-online.target
# The member is named after the enrolled node: Hive's quorum guard matches
# etcd member names with node IDs.
ConditionPathExists=/etc/artisan/node.env

[Service]
Type=notify
User=etcd
Group=etcd
EnvironmentFile=/usr/lib/etcd/etcd.env
EnvironmentFile=-/etc/etcd/etcd.env
EnvironmentFile=/etc/artisan/node.env
ExecStart=/usr/bin/etcd --name=${PODRAFT_NODE_ID}
Restart=always
RestartSec=5s
TimeoutStartSec=5min
LimitNOFILE=65536
StateDirectory=etcd
StateDirectoryMode=0700
NoNewPrivileges=yes
CapabilityBoundingSet=
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6

[Install]
WantedBy=multi-user.target
UNIT
cat > etcd.env <<'ENV'
# Image-owned defaults: a single member reachable from this node only.
# "artisan-bootstrap create-cluster" writes the node's address, TLS files and
# membership to /etc/etcd/etcd.env, which overrides these.
ETCD_DATA_DIR=/var/lib/etcd
ETCD_LISTEN_CLIENT_URLS=http://127.0.0.1:2379
ETCD_ADVERTISE_CLIENT_URLS=http://127.0.0.1:2379
# Hive writes a heartbeat every few seconds; without compaction etcd grows
# without bound.
ETCD_AUTO_COMPACTION_MODE=periodic
ETCD_AUTO_COMPACTION_RETENTION=1h
# Hive and etcdctl speak gRPC. The JSON gateway in front of it is not used, and
# its library has a flaw without a fix (CVE-2026-37236,
# security/vulnerability-exceptions.json).
ETCD_ENABLE_GRPC_GATEWAY=false
ENV
echo 'u etcd - "etcd key-value store" /var/lib/etcd /usr/sbin/nologin' > etcd.sysusers
echo 'd /var/lib/etcd 0700 etcd etcd -' > etcd.tmpfiles

%install
for b in etcd etcdctl etcdutl; do install -Dm0755 $b %{buildroot}%{_bindir}/$b; done
install -Dm0644 etcd.service  %{buildroot}%{_unitdir}/etcd.service
install -Dm0644 etcd.env      %{buildroot}%{_prefix}/lib/etcd/etcd.env
install -Dm0644 etcd.sysusers %{buildroot}%{_sysusersdir}/artisan-etcd.conf
install -Dm0644 etcd.tmpfiles %{buildroot}%{_tmpfilesdir}/artisan-etcd.conf
install -dm0755 %{buildroot}%{_sysconfdir}/etcd

%check
./etcd --version | grep -q "etcd Version: %{version}"

%post
%systemd_post etcd.service

%preun
%systemd_preun etcd.service

%files
%{_bindir}/etcd
%{_bindir}/etcdctl
%{_bindir}/etcdutl
%{_unitdir}/etcd.service
%dir %{_prefix}/lib/etcd
%{_prefix}/lib/etcd/etcd.env
%{_sysusersdir}/artisan-etcd.conf
%{_tmpfilesdir}/artisan-etcd.conf
%dir %{_sysconfdir}/etcd
