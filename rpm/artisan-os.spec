# The Go binaries are stripped at link time; there is nothing to split out.
%global debug_package %{nil}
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
Requires:       nftables
Requires:       systemd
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
install -Dm0644 -t %{buildroot}%{_unitdir} rootfs/usr/lib/systemd/system/artisan-*
install -Dm0644 -t %{buildroot}%{_unitdir}/podraft-daemon.service.d rootfs/usr/lib/systemd/system/podraft-daemon.service.d/*
install -Dm0644 -t %{buildroot}%{_unitdir}/nginx.service.d rootfs/usr/lib/systemd/system/nginx.service.d/*
install -Dm0644 rootfs/usr/lib/systemd/system-preset/80-artisan.preset %{buildroot}%{_presetdir}/80-artisan.preset
install -Dm0644 rootfs/usr/lib/sysusers.d/artisan.conf %{buildroot}%{_sysusersdir}/artisan.conf
install -Dm0644 rootfs/usr/lib/tmpfiles.d/artisan.conf %{buildroot}%{_tmpfilesdir}/artisan.conf
install -Dm0644 -t %{buildroot}%{_prefix}/lib/artisan rootfs/usr/lib/artisan/*.json
install -Dm0644 rootfs/usr/lib/systemd/journald.conf.d/50-artisan.conf %{buildroot}%{_prefix}/lib/systemd/journald.conf.d/50-artisan.conf
install -Dm0644 rootfs/usr/lib/systemd/system.conf.d/50-artisan.conf %{buildroot}%{_prefix}/lib/systemd/system.conf.d/50-artisan.conf
# Branding: logo, icons and the boot menu theme (branding/README.md).
install -Dm0755 rootfs/usr/libexec/artisan/artisan-boot-theme %{buildroot}%{_libexecdir}/artisan/artisan-boot-theme
install -Dm0644 -t %{buildroot}%{_datadir}/artisan/grub-theme rootfs/usr/share/artisan/grub-theme/*
install -Dm0644 -t %{buildroot}%{_datadir}/artisan/logo rootfs/usr/share/artisan/logo/*.svg
install -Dm0644 rootfs/usr/lib/bootupd/grub2-static/configs.d/05_artisan-theme.cfg %{buildroot}%{_prefix}/lib/bootupd/grub2-static/configs.d/05_artisan-theme.cfg
install -Dm0644 rootfs/usr/share/icons/hicolor/scalable/apps/artisan-os.svg %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/artisan-os.svg
for s in 64 128 256 512; do
  install -Dm0644 rootfs/usr/share/icons/hicolor/${s}x$s/apps/artisan-os.png %{buildroot}%{_datadir}/icons/hicolor/${s}x$s/apps/artisan-os.png
done
install -Dm0644 rootfs/usr/share/pixmaps/artisan-os.png %{buildroot}%{_datadir}/pixmaps/artisan-os.png
install -Dm0644 README.md %{buildroot}%{_docdir}/%{name}/README.md

%post
%systemd_post artisan-bootstrap.service artisan-host-broker.socket artisan-image-trust.service artisan-os-agent.service artisan-postboot-health.service artisan-control-plane.timer artisan-hostports.service artisan-hostport-peers.timer artisan-boot-theme.service artisan-cert-signer.service

%preun
%systemd_preun artisan-cert-signer.service artisan-control-plane.timer artisan-hostport-peers.timer artisan-os-agent.service artisan-host-broker.socket artisan-host-broker.service

%files
%{_bindir}/artisan-*
%{_unitdir}/artisan-*
%{_unitdir}/podraft-daemon.service.d
%{_unitdir}/nginx.service.d
%{_presetdir}/80-artisan.preset
%{_sysusersdir}/artisan.conf
%{_tmpfilesdir}/artisan.conf
%dir %{_prefix}/lib/artisan
%{_prefix}/lib/artisan/*.json
%{_prefix}/lib/systemd/journald.conf.d/50-artisan.conf
%{_prefix}/lib/systemd/system.conf.d/50-artisan.conf
%dir %{_libexecdir}/artisan
%dir %{_datadir}/artisan
%{_libexecdir}/artisan/artisan-boot-theme
%{_datadir}/artisan/grub-theme
%{_datadir}/artisan/logo
%{_prefix}/lib/bootupd/grub2-static/configs.d/05_artisan-theme.cfg
%{_datadir}/icons/hicolor/*/apps/artisan-os.*
%{_datadir}/pixmaps/artisan-os.png
%doc %{_docdir}/%{name}/README.md

%changelog
* Sat Dec 05 2026 DeveloperPrince - 0.1.0-1
- Initial host components (source revision %{source_revision})
