package hostinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, p, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReader(t *testing.T) {
	root := t.TempDir()
	r := Reader{Root: root}
	if _, err := r.BootID(); err == nil {
		t.Fatal("missing boot id")
	}
	if _, err := r.MachineID(); err == nil {
		t.Fatal("missing machine id")
	}
	if r.OSVersion() != "" || r.SELinuxEnforcing() || r.CPUFlags() != nil {
		t.Fatal("empty root")
	}
	write(t, root, "/proc/sys/kernel/random/boot_id", "abc-123\n")
	write(t, root, "/etc/machine-id", strings.Repeat("0", 32)+"\n")
	if _, err := r.MachineID(); err == nil {
		t.Fatal("uninitialized machine id accepted")
	}
	write(t, root, "/etc/machine-id", strings.Repeat("f", 32)+"\n")
	write(t, root, "/proc/sys/kernel/osrelease", "6.12.0-55.el10.x86_64\n")
	write(t, root, "/etc/os-release", "VERSION_ID=\"10.1\"\n")
	write(t, root, "/sys/fs/selinux/enforce", "1")
	write(t, root, "/proc/cpuinfo", "processor\t: 0\nflags\t\t: fpu avx avx2 bmi1 bmi2 f16c fma abm movbe xsave\n")

	if id, err := r.BootID(); err != nil || id != "abc-123" {
		t.Fatalf("boot id %q %v", id, err)
	}
	if id, _ := r.MachineID(); id != strings.Repeat("f", 32) {
		t.Fatal("machine id")
	}
	if r.KernelVersion() != "6.12.0-55.el10.x86_64" || r.OSVersion() != "10.1" || !r.SELinuxEnforcing() {
		t.Fatal("facts")
	}
	if m := MissingX86_64v3(r.CPUFlags()); len(m) != 0 {
		t.Fatalf("missing %v", m)
	}
	if m := MissingX86_64v3(map[string]bool{"avx": true}); len(m) == 0 {
		t.Fatal("expected missing flags")
	}
	write(t, root, "/usr/lib/os-release", "# comment\nVERSION_ID=10.1\nARTISAN_OS_VERSION='0.1.0'\n")
	if r.OSVersion() != "0.1.0" {
		t.Fatalf("artisan version %q", r.OSVersion())
	}
	write(t, root, "/proc/sys/kernel/random/boot_id", "\n")
	if _, err := r.BootID(); err == nil {
		t.Fatal("empty boot id accepted")
	}
	if (Reader{}).path("/x") == "" {
		t.Fatal("default root")
	}
}
