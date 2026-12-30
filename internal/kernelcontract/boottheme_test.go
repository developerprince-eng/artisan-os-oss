package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readBootThemeScript(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "rootfs", "usr", "libexec", "artisan", "artisan-boot-theme"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// On BIOS boots /boot sits under a systemd automount. findmnt lists the
// automount (rw) before the read-only bind mount of /boot, so the boot theme
// script must read the last line, the mount that actually holds /boot.
func TestBootThemeReadsMountHoldingBoot(t *testing.T) {
	script := readBootThemeScript(t)
	if !strings.Contains(script, "| tail -n 1; }") || !strings.Contains(script, "boot_mount OPTIONS") {
		t.Error("artisan-boot-theme must read the last findmnt line (the mount holding /boot)")
	}
	if strings.Contains(script, "findmnt -no OPTIONS --target") {
		t.Error("artisan-boot-theme still tests findmnt output that starts with the automount on BIOS")
	}
	unit, err := os.ReadFile(filepath.Join(repoRoot(t), "rootfs", "usr", "lib", "systemd", "system", "artisan-boot-theme.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "PrivateMounts=yes") {
		t.Error("artisan-boot-theme.service must keep PrivateMounts=yes so the rw remount stays private")
	}
}

// Runs the real script as root in a private mount namespace where /boot is a
// read-only tmpfs, as /boot is on a bootc system.
func TestBootThemeInstallsOnReadOnlyBoot(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell tests run on Linux/WSL")
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root to mount tmpfs")
	}
	for _, tool := range []string{"mount", "unshare", "findmnt"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available", tool)
		}
	}
	script := filepath.Join(repoRoot(t), "rootfs", "usr", "libexec", "artisan", "artisan-boot-theme")
	run := strings.Join([]string{
		"set -e",
		"mkdir -p /boot /usr/share/artisan",
		"mount -t tmpfs tmpfs /boot",
		"mkdir -p /boot/grub2 /usr/share/artisan/grub-theme",
		"echo theme > /usr/share/artisan/grub-theme/theme.txt",
		"mount -o remount,ro /boot",
		"bash " + script,
		"test -f /boot/grub2/themes/artisan/theme.txt",
		"echo theme-present",
		"bash " + script,
	}, "\n")
	out, err := exec.Command("unshare", "-m", "bash", "-c", run).CombinedOutput()
	if err != nil && strings.Contains(string(out), "unshare failed: Operation not permitted") {
		t.Skip("unshare is not permitted here (for example inside the RPM build container)")
	}
	if err != nil {
		t.Fatalf("theme install on read-only /boot failed: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "installed the boot menu theme") || !strings.Contains(string(out), "theme-present") {
		t.Errorf("theme was not installed: %s", out)
	}
	if strings.Count(string(out), "installed the boot menu theme") != 1 {
		t.Errorf("second run should find the theme unchanged: %s", out)
	}
}

// The BIOS shape of findmnt output: an rw automount line followed by the ro
// mount. The old check looked at the whole output prefixed with a comma, which
// starts with rw; the last line is ro.
func TestBootThemeDetectsReadOnlyUnderAutomount(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell tests run on Linux/WSL")
	}
	script := "stacked=$'rw,relatime,fd=49,pgrp=1\\nro,relatime,seclabel'\n" +
		"last=$(printf '%s\\n' \"$stacked\" | tail -n 1)\n" +
		"[[ \",$last,\" == *,ro,* ]] && echo last-readonly || echo last-writable\n" +
		"[[ \",$stacked,\" == *,ro,* ]] && echo whole-readonly || echo whole-writable\n"
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash failed: %v: %s", err, out)
	}
	if got := strings.Fields(string(out)); len(got) != 2 || got[0] != "last-readonly" || got[1] != "whole-writable" {
		t.Errorf("unexpected result: %q", string(out))
	}
}
