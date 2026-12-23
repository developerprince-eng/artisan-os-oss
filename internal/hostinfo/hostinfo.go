// Package hostinfo reads host identity facts. Root is a filesystem prefix so
// tests can point it at a fixture tree; it is "/" on a node.
package hostinfo

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Reader reads identity files below Root.
type Reader struct {
	Root string
}

func (r Reader) path(p string) string {
	root := r.Root
	if root == "" {
		root = "/"
	}
	return filepath.Join(root, filepath.FromSlash(p))
}

func (r Reader) firstLine(p string) (string, error) {
	data, err := os.ReadFile(r.path(p))
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line), nil
}

// BootID changes on every boot; the OS agent compares it with the boot ID
// it journaled to prove that a requested reboot happened.
func (r Reader) BootID() (string, error) {
	id, err := r.firstLine("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", fmt.Errorf("read boot id: %w", err)
	}
	if id == "" {
		return "", fmt.Errorf("read boot id: empty")
	}
	return id, nil
}

// MachineID is unique per installation. A cloned VM that kept its source's
// machine ID is refused at enrollment.
func (r Reader) MachineID() (string, error) {
	id, err := r.firstLine("/etc/machine-id")
	if err != nil {
		return "", fmt.Errorf("read machine id: %w", err)
	}
	if len(id) != 32 || id == strings.Repeat("0", 32) {
		return "", fmt.Errorf("machine id %q is not initialized", id)
	}
	return id, nil
}

// SystemUUID is the DMI product UUID in lower case: a virtual machine's own
// UUID, which a copy of its disk in another machine does not have. It is empty
// on hardware that has none, or one shared by a whole product line.
func (r Reader) SystemUUID() string {
	id, err := r.firstLine("/sys/class/dmi/id/product_uuid")
	id = strings.ToLower(id)
	if err != nil || len(id) != 36 || strings.Trim(id, "0-") == "" || strings.Trim(id, "f-") == "" {
		return ""
	}
	return id
}

// KernelVersion is the running kernel release.
func (r Reader) KernelVersion() string {
	v, _ := r.firstLine("/proc/sys/kernel/osrelease")
	return v
}

// OSRelease parses /usr/lib/os-release (image-owned) with /etc/os-release
// as a fallback.
func (r Reader) OSRelease() map[string]string {
	for _, p := range []string{"/usr/lib/os-release", "/etc/os-release"} {
		f, err := os.Open(r.path(p))
		if err != nil {
			continue
		}
		out := map[string]string{}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
			if !ok || strings.HasPrefix(k, "#") {
				continue
			}
			out[k] = strings.Trim(v, `"'`)
		}
		f.Close()
		return out
	}
	return map[string]string{}
}

// OSVersion is the Artisan OS version stamped into the image, or the
// upstream VERSION_ID when the image carries no Artisan stamp.
func (r Reader) OSVersion() string {
	rel := r.OSRelease()
	if v := rel["ARTISAN_OS_VERSION"]; v != "" {
		return v
	}
	return rel["VERSION_ID"]
}

// SELinuxEnforcing reports whether SELinux is loaded and enforcing.
func (r Reader) SELinuxEnforcing() bool {
	v, err := r.firstLine("/sys/fs/selinux/enforce")
	return err == nil && v == "1"
}

// CPUFlags returns the flags of the first CPU in /proc/cpuinfo.
func (r Reader) CPUFlags() map[string]bool {
	f, err := os.Open(r.path("/proc/cpuinfo"))
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(k) == "flags" {
			flags := map[string]bool{}
			for _, fl := range strings.Fields(v) {
				flags[fl] = true
			}
			return flags
		}
	}
	return nil
}

// x86_64v3Flags are the CPU features the x86-64-v3 level requires beyond
// v2 (Rocky Linux 10 builds for x86-64-v3).
var x86_64v3Flags = []string{"avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "abm", "movbe", "xsave"}

// MissingX86_64v3 lists the x86-64-v3 flags the CPU lacks.
func MissingX86_64v3(flags map[string]bool) []string {
	var missing []string
	for _, f := range x86_64v3Flags {
		if !flags[f] {
			missing = append(missing, f)
		}
	}
	return missing
}
