# Conventional (non-bootc) Rocky Linux 10 pilot install, used only if gate G0
# finds no viable bootc base. This path has NO transactional rollback:
# nodes are updated by rolling replacement (docs/adr/0001).
text
lang en_US.UTF-8
keyboard us
timezone UTC --utc
network --bootproto=dhcp --activate --onboot=yes
selinux --enforcing
firewall --enabled --service=ssh
rootpw --lock
reboot
url --mirrorlist="https://mirrors.rockylinux.org/mirrorlist?arch=x86_64&repo=BaseOS-10"
repo --name=AppStream --mirrorlist="https://mirrors.rockylinux.org/mirrorlist?arch=x86_64&repo=AppStream-10"

%include /tmp/artisan-disk.ks

%packages --exclude-weakdeps
@core
podman
crun
netavark
aardvark-dns
passt
container-selinux
wireguard-tools
chrony
firewalld
%end

%pre --log=/tmp/artisan-pre.log
set -eu
disk=""
for arg in $(cat /proc/cmdline); do
  case "$arg" in artisan.disk=*) disk="${arg#artisan.disk=}" ;; esac
done
[ -n "$disk" ] && [ -b "$disk" ] || { echo "artisan: set artisan.disk=/dev/disk/by-id/<target>" > /dev/tty1; sleep 30; exit 1; }
dev="$(basename "$(readlink -f "$disk")")"
printf 'ignoredisk --only-use=%s\nclearpart --all --initlabel --drives=%s\nzerombr\nautopart --type=lvm\n' "$dev" "$dev" > /tmp/artisan-disk.ks
%end

%post --log=/root/artisan-post.log
# Install the signed Artisan host RPM from the internal repository.
dnf -y install artisan-os
systemctl preset artisan-bootstrap.service artisan-host-broker.socket
%end
