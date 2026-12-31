%global debug_package %{nil}
%global _build_id_links none
%global __os_install_post /usr/lib/rpm/brp-compress %{nil}

%{!?kernel_version: %global kernel_version 7.3.11}
%{!?kernel_release: %global kernel_release artisan.1}
%global kver %{kernel_version}-%{kernel_release}.%{_arch}

Name:           artisan-kernel
Version:        %{kernel_version}
Release:        %{kernel_release}
Summary:        Artisan OS experimental upstream Linux kernel (%{kver})
License:        GPL-2.0-only
URL:            https://www.kernel.org/
ExclusiveArch:  x86_64

Source0:        linux-%{version}.tar.xz
Source1:        artisan-x86_64.config
Source2:        series

BuildRequires:  gcc, binutils, make, bison, flex, bc, perl-interpreter
BuildRequires:  elfutils-libelf-devel, openssl-devel, dwarves, kmod, xz, rsync

Requires:       artisan-kernel-core = %{version}-%{release}
Requires:       artisan-kernel-modules = %{version}-%{release}
Provides:       installonlypkg(kernel)
Provides:       artisan-kernel = %{version}-%{release}

%description
Meta-package for the Artisan OS experimental upstream Linux kernel
(ADR 0008). Built from verified kernel.org source for x86_64 without
replacing Rocky Linux 10 userspace kernel-headers.

%package core
Summary:        Artisan OS experimental upstream Linux kernel core image
License:        GPL-2.0-only
Provides:       installonlypkg(kernel)
Provides:       kernel-uname-r = %{kver}
Provides:       kernel-core-uname-r = %{kver}
Provides:       artisan-kernel-core = %{version}-%{release}
Requires(post): kmod

%description core
Core vmlinuz, System.map, config, and built-in module metadata for the
Artisan OS experimental upstream Linux %{version} kernel (%{kver}).

%package modules
Summary:        Artisan OS experimental upstream Linux kernel loadable modules
License:        GPL-2.0-only
Requires:       artisan-kernel-core = %{version}-%{release}
Provides:       kernel-modules-uname-r = %{kver}
Provides:       artisan-kernel-modules = %{version}-%{release}

%description modules
Loadable kernel modules for the Artisan OS experimental upstream Linux
%{version} kernel (%{kver}).

%package devel
Summary:        Development headers and kbuild metadata for %{kver}
License:        GPL-2.0-only
Provides:       kernel-devel-uname-r = %{kver}
Provides:       artisan-kernel-devel = %{version}-%{release}

%description devel
Minimal kernel headers and build metadata under /usr/src/kernels/%{kver}.
Does not replace EL10 userspace kernel-headers in /usr/include.

%prep
%setup -q -n linux-%{version}
cp %{SOURCE1} .config
# Apply patches listed in series (ignoring comments and blank lines)
while IFS= read -r p || [ -n "$p" ]; do
  p="${p%%#*}"
  p="${p#${p%%[![:space:]]*}}"
  p="${p%${p##*[![:space:]]}}"
  [ -z "$p" ] && continue
  patch -p1 < "%{_sourcedir}/$p"
done < %{SOURCE2}

%build
export KBUILD_BUILD_USER=artisan
export KBUILD_BUILD_HOST=artisan-builder
make ARCH=x86_64 KERNELRELEASE=%{kver} olddefconfig
make -j%{?_smp_build_ncpus:%{_smp_build_ncpus}}%{!?_smp_build_ncpus:4} ARCH=x86_64 KERNELRELEASE=%{kver} bzImage modules

%install
rm -rf %{buildroot}
moddir=%{buildroot}/usr/lib/modules/%{kver}
install -d -m0755 "$moddir" %{buildroot}/usr/src/kernels/%{kver}
make ARCH=x86_64 KERNELRELEASE=%{kver} INSTALL_MOD_PATH=%{buildroot}/usr INSTALL_MOD_STRIP=1 DEPMOD=/bin/true modules_install
install -m0755 arch/x86/boot/bzImage "$moddir/vmlinuz"
install -m0644 System.map "$moddir/System.map"
install -m0644 .config "$moddir/config"
rm -f "$moddir/build" "$moddir/source"
depmod -b %{buildroot}/usr -F System.map %{kver}
# Minimal kbuild metadata for artisan-kernel-devel
cp -a Makefile Module.symvers .config include %{buildroot}/usr/src/kernels/%{kver}/
install -d -m0755 %{buildroot}/usr/src/kernels/%{kver}/arch/x86
# arch/x86/Makefile must land in arch/x86/, not beside the top-level Makefile
# (cp refuses to overwrite the just-created Makefile with it).
cp -a arch/x86/Makefile arch/x86/include %{buildroot}/usr/src/kernels/%{kver}/arch/x86/
ln -s /usr/src/kernels/%{kver} "$moddir/build"

%posttrans modules
depmod -a %{kver} >/dev/null 2>&1 || true

%files
%license COPYING LICENSES/preferred/GPL-2.0

%files core
%license COPYING LICENSES/preferred/GPL-2.0
%dir /usr/lib/modules/%{kver}
/usr/lib/modules/%{kver}/vmlinuz
/usr/lib/modules/%{kver}/System.map
/usr/lib/modules/%{kver}/config
/usr/lib/modules/%{kver}/modules.*

%files modules
/usr/lib/modules/%{kver}/kernel

%files devel
/usr/lib/modules/%{kver}/build
/usr/src/kernels/%{kver}

%changelog
* Wed Dec 30 2026 Artisan Platform Engineer <dev@developerprince.eng> - %{kernel_version}-%{kernel_release}
- Initial experimental upstream Linux %{kernel_version} kernel RPM for Artisan OS (ADR 0008)
