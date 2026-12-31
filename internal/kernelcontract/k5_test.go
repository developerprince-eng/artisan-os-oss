package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readRepoFileK5(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{repoRoot(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKernelBootScriptIsExperimentalAndIsolatedK5(t *testing.T) {
	script := readRepoFileK5(t, "tests", "kvm", "kernel-boot.sh")
	for _, want := range []string{
		`[[ "$KERNEL_FLAVOR" == upstream ]]`,
		"@sha256:[0-9a-f]{64}$",
		"io.artisan.os.kernel-flavor",
		"bootc install to-disk --via-loopback --generic-image",
		"OVMF_CODE.fd",
		"-serial",
		"console=ttyS0,115200n8",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("tests/kvm/kernel-boot.sh missing %q", want)
		}
	}
	for _, forbidden := range []string{"publish.sh", "promote.sh", "cosign sign", "podman push", "OVMF_CODE.secboot"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("tests/kvm/kernel-boot.sh must not use %q", forbidden)
		}
	}

	makefile := readRepoFileK5(t, "Makefile")
	if !strings.Contains(makefile, "\ntest-kernel-boot:") || !strings.Contains(makefile, "bash tests/kvm/kernel-boot.sh") {
		t.Error("Makefile missing test-kernel-boot target running tests/kvm/kernel-boot.sh")
	}
	for _, target := range []string{"dist:", "publish-gitlab:", "publish-github:", "promote:", "sign:"} {
		idx := strings.Index(makefile, "\n"+target)
		if idx < 0 {
			continue
		}
		block := makefile[idx+1:]
		if end := strings.Index(block, "\n\n"); end > 0 {
			block = block[:end]
		}
		if strings.Contains(block, "kernel-boot") {
			t.Errorf("release target %s must not depend on the experimental boot test", target)
		}
	}
	if ci := readRepoFileK5(t, ".gitlab-ci.yml"); strings.Contains(ci, "kernel-boot") {
		t.Error(".gitlab-ci.yml must not run the experimental boot test automatically")
	}
}

func TestKernelBootScriptRefusesRockyAndUnpinnedImagesK5(t *testing.T) {
	script := filepath.Join(repoRoot(t), "tests", "kvm", "kernel-boot.sh")
	pinned := "localhost/artisan/os-upstream@sha256:" + strings.Repeat("a", 64)

	out, err := runBashScript(t, script, []string{"KERNEL_FLAVOR=rocky", "IMAGE=" + pinned, "OUT=" + t.TempDir()})
	if err == nil || !strings.Contains(out, "KERNEL_FLAVOR=upstream only") {
		t.Errorf("expected refusal for the Rocky flavor, err=%v out=%s", err, out)
	}
	for _, image := range []string{"", "localhost/artisan/os-upstream:latest", "localhost/artisan/os-upstream@sha256:abc"} {
		out, err := runBashScript(t, script, []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + image, "OUT=" + t.TempDir()})
		if err == nil || !strings.Contains(out, "digest-pinned") {
			t.Errorf("expected refusal for IMAGE=%q, err=%v out=%s", image, err, out)
		}
	}
	out, err = runBashScript(t, script, []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + pinned, "FIRMWARE=secureboot", "OUT=" + t.TempDir()})
	if err == nil || !strings.Contains(out, "unknown firmware") {
		t.Errorf("expected refusal for unknown firmware, err=%v out=%s", err, out)
	}
}

func TestKernelBootScriptCleansDisksAndChecksFreeSpaceK5(t *testing.T) {
	script := readRepoFileK5(t, "tests", "kvm", "kernel-boot.sh")
	for _, want := range []string{
		`KEEP_DISKS="${KEEP_DISKS:-0}"`,
		"trap finish EXIT",
		"finish() { stop_all; cleanup_disks; }",
		"for f in disk.raw disk.qcow2 uefi.qcow2 bios.qcow2 uefi.vars; do",
		`MIN_FREE_GB="${MIN_FREE_GB:-30}"`,
		"\ncheck_free_space\n",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("tests/kvm/kernel-boot.sh missing %q", want)
		}
	}
	if strings.Contains(script, "trap stop_all EXIT") {
		t.Error("EXIT trap must run finish (stop guests and clean disk images)")
	}

	// The free-space check runs after the image checks, so use the real upstream image when present.
	pinned := "localhost/artisan/os-upstream@sha256:d721d76702026dcf7da2ff110c5ef546a291479587e60294f5b39ef58d2b837d"
	path := filepath.Join(repoRoot(t), "tests", "kvm", "kernel-boot.sh")
	base := []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + pinned, "OUT=" + t.TempDir()}

	lab := filepath.Join(t.TempDir(), "lab")
	out, err := runBashScript(t, path, append(append([]string{}, base...), "LAB="+lab, "MIN_FREE_GB=99999999"))
	if err == nil || !strings.Contains(out, "need at least 99999999 GiB") {
		t.Errorf("expected free-space refusal, err=%v out=%s", err, out)
	}
	if err == nil && strings.Contains(out, "not in local storage") {
		t.Skip("upstream image not in local storage")
	}
	if _, statErr := os.Stat(lab); statErr == nil {
		t.Error("free-space refusal must happen before LAB is created")
	}

	for _, env := range []string{"KEEP_DISKS=2", "MIN_FREE_GB=lots"} {
		out, err := runBashScript(t, path, append(append([]string{}, base...), env))
		if err == nil || !strings.Contains(out, strings.SplitN(env, "=", 2)[0]) {
			t.Errorf("expected refusal for %s, err=%v out=%s", env, err, out)
		}
	}
}

func TestKernelBootCleanupRemovesOnlyDiskImagesK5(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell contract tests run on Linux/WSL")
	}
	script := readRepoFileK5(t, "tests", "kvm", "kernel-boot.sh")
	start := strings.Index(script, "cleanup_disks() {")
	end := strings.Index(script, "finish() {")
	if start < 0 || end < start {
		t.Fatal("cleanup_disks function not found")
	}
	fn := script[start:end]
	diskImages := map[string]bool{"disk.raw": true, "disk.qcow2": true, "uefi.qcow2": true, "bios.qcow2": true, "uefi.vars": true}

	for _, keep := range []string{"0", "1"} {
		lab := t.TempDir()
		files := []string{".artisan-kernel-boot", "disk.raw", "disk.qcow2", "uefi.qcow2", "bios.qcow2", "uefi.vars",
			"results.txt", "disk.sha256", "uefi.console", "bios.console", "install.log", "uefi-qemu.cmd"}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(lab, f), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bash", "-c", fn+"\ncleanup_disks")
		cmd.Env = append(os.Environ(), "LAB="+lab, "KEEP_DISKS="+keep)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cleanup_disks KEEP_DISKS=%s failed: %v: %s", keep, err, out)
		}
		for _, f := range files {
			_, err := os.Stat(filepath.Join(lab, f))
			if keep == "0" && diskImages[f] && err == nil {
				t.Errorf("KEEP_DISKS=0: %s was not removed", f)
			}
			if (keep == "1" || !diskImages[f]) && err != nil {
				t.Errorf("KEEP_DISKS=%s: %s should be kept: %v", keep, f, err)
			}
		}
	}

	lab := t.TempDir()
	if err := os.WriteFile(filepath.Join(lab, "disk.raw"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", fn+"\ncleanup_disks")
	cmd.Env = append(os.Environ(), "LAB="+lab, "KEEP_DISKS=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("cleanup_disks without marker failed: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(lab, "disk.raw")); err != nil {
		t.Error("cleanup_disks deleted a disk outside a marked test directory")
	}
}
