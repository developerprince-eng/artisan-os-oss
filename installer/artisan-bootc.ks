# Artisan OS bare-metal installation (bootc deployment via Anaconda).
#
# The target disk is never guessed: pass it on the kernel command line,
#   inst.ks=... artisan.disk=/dev/disk/by-id/<id>
# and the %pre script refuses to continue without it. All data on that disk
# is destroyed.
text
lang en_US.UTF-8
keyboard us
timezone UTC --utc
network --bootproto=dhcp --activate --onboot=yes
selinux --enforcing
firewall --enabled --service=ssh
rootpw --lock
reboot

%include /tmp/artisan-disk.ks

# Pinned by digest; the installer verifies it with the image trust policy.
ostreecontainer --url=@IMAGE_REF@ --transport=registry

%pre --log=/tmp/artisan-pre.log
set -eu
disk=""
for arg in $(cat /proc/cmdline); do
  case "$arg" in artisan.disk=*) disk="${arg#artisan.disk=}" ;; esac
done
if [ -z "$disk" ] || [ ! -b "$disk" ]; then
  echo "artisan: refusing to install: set artisan.disk=/dev/disk/by-id/<target> (got '$disk')" > /dev/tty1
  sleep 30
  exit 1
fi
dev="$(basename "$(readlink -f "$disk")")"
cat > /tmp/artisan-disk.ks <<KS
ignoredisk --only-use=$dev
clearpart --all --initlabel --drives=$dev
zerombr
bootloader --location=mbr --boot-drive=$dev
reqpart --add-boot
part / --fstype=xfs --grow --ondisk=$dev
KS
%end

%post --log=/root/artisan-post.log
# Per-machine enrollment inputs, supplied by the provisioning system; never
# baked into the image.
mkdir -p /etc/artisan
if [ -n "@HIVE_URL@" ]; then
  printf '{"hive_url": "%s"}\n' "@HIVE_URL@" > /etc/artisan/bootstrap.json
fi
%end
