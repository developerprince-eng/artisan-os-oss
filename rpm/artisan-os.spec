%global goipath artisan-os
%{!?version: %global version 0.0.0}
%{!?source_revision: %global source_revision unknown}

Name:           artisan-os
Version:        %{version}
Release:        1%{?dist}
Summary:        Artisan OS host components: bootstrap, host broker and OS agent
License:        Proprietary
URL:            https://gitlab.com/developerprince/artisan-os
Source0:        %{name}-%{version}.tar.gz

BuildRequires:  golang >= 1.24
BuildRequires:  systemd-rpm-macros
Requires:       bootc
Requires:       systemd
Requires(pre):  shadow-utils
%{?systemd_requires}

%description
Host components of Artisan OS: first-boot enrollment (artisan-bootstrap),
the privileged host-action broker (artisan-host-broker) and the node OS
maintenance reconciler (artisan-os-agent) that Hive drives.

%prep
%autosetup

%build
export CGO_ENABLED=0
for b in artisan-bootstrap artisan-host-broker artisan-os-agent; do
  go build -trimpath -buildmode=pie -mod=readonly \
    -ldflags "-s -w -X main.version=%{version}" -o bin/$b ./cmd/$b
done

%check
go test ./...

%install
install -Dm0755 bin/artisan-bootstrap   %{buildroot}%{_bindir}/artisan-bootstrap
install -Dm0755 bin/artisan-host-broker %{buildroot}%{_bindir}/artisan-host-broker
install -Dm0755 bin/artisan-os-agent    %{buildroot}%{_bindir}/artisan-os-agent
install -Dm0644 -t %{buildroot}%{_unitdir} rootfs/usr/lib/systemd/system/*
install -Dm0644 rootfs/usr/lib/systemd/system-preset/80-artisan.preset %{buildroot}%{_presetdir}/80-artisan.preset
install -Dm0644 rootfs/usr/lib/sysusers.d/artisan.conf %{buildroot}%{_sysusersdir}/artisan.conf
install -Dm0644 rootfs/usr/lib/tmpfiles.d/artisan.conf %{buildroot}%{_tmpfilesdir}/artisan.conf
install -Dm0644 -t %{buildroot}%{_prefix}/lib/artisan rootfs/usr/lib/artisan/*.json
install -Dm0644 README.md %{buildroot}%{_docdir}/%{name}/README.md

%pre
%sysusers_create_compat rootfs/usr/lib/sysusers.d/artisan.conf

%post
%systemd_post artisan-bootstrap.service artisan-host-broker.socket artisan-os-agent.service artisan-postboot-health.service

%preun
%systemd_preun artisan-os-agent.service artisan-host-broker.socket artisan-host-broker.service

%files
%{_bindir}/artisan-*
%{_unitdir}/artisan-*
%{_presetdir}/80-artisan.preset
%{_sysusersdir}/artisan.conf
%{_tmpfilesdir}/artisan.conf
%dir %{_prefix}/lib/artisan
%config(noreplace) %{_prefix}/lib/artisan/*.json
%doc %{_docdir}/%{name}/README.md

%changelog
* Sat Dec 05 2026 DeveloperPrince - 0.1.0-1
- Initial host components (source revision %{source_revision})
