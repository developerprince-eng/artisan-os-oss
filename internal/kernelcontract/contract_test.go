package kernelcontract_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func parseEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`+"`"+``)
	}
	return out
}

func TestKernelManifestK1Contract(t *testing.T) {
	root := repoRoot(t)
	env := parseEnvFile(t, filepath.Join(root, "manifests", "kernel.env"))

	if env["KERNEL_VERSION"] != "7.3.11" {
		t.Fatalf("expected KERNEL_VERSION=7.3.11, got %q", env["KERNEL_VERSION"])
	}
	shaRe := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !shaRe.MatchString(env["KERNEL_TAR_XZ_SHA256"]) {
		t.Fatalf("KERNEL_TAR_XZ_SHA256 is not a 64-hex SHA-256: %q", env["KERNEL_TAR_XZ_SHA256"])
	}
	fprRe := regexp.MustCompile(`^[0-9A-F]{40}$`)
	if !fprRe.MatchString(env["KERNEL_GPG_FINGERPRINT"]) {
		t.Fatalf("KERNEL_GPG_FINGERPRINT is not a 40-hex fingerprint: %q", env["KERNEL_GPG_FINGERPRINT"])
	}
	if !strings.Contains(env["KERNEL_BUILDER_BASE_IMAGE"], "@sha256:") {
		t.Fatalf("KERNEL_BUILDER_BASE_IMAGE must be digest-pinned: %q", env["KERNEL_BUILDER_BASE_IMAGE"])
	}

	keyData, err := os.ReadFile(filepath.Join(root, env["KERNEL_GPG_KEY_FILE"]))
	if err != nil {
		t.Fatalf("read pinned GPG key: %v", err)
	}
	if strings.Contains(strings.ToUpper(string(keyData)), "PRIVATE KEY") {
		t.Fatalf("pinned GPG key file must not contain private key material")
	}
	if !strings.Contains(string(keyData), "BEGIN PGP PUBLIC KEY BLOCK") {
		t.Fatalf("pinned GPG key file missing armored PGP public key header")
	}
}

// TestKernelSpecDevelMakefilePlacement guards the artisan-kernel-devel layout:
// arch/x86/Makefile must be installed under usr/src/kernels/<kver>/arch/x86/,
// never into usr/src/kernels/<kver>/ where it collides with the top-level
// Makefile and aborts %install ("cp: will not overwrite just-created ...").
func TestKernelSpecDevelMakefilePlacement(t *testing.T) {
	root := repoRoot(t)
	specBytes, err := os.ReadFile(filepath.Join(root, "rpm", "artisan-kernel.spec"))
	if err != nil {
		t.Fatalf("read artisan-kernel.spec: %v", err)
	}
	develRoot := "%{buildroot}/usr/src/kernels/%{kver}/"
	sawArchMakefile := false
	for _, line := range strings.Split(string(specBytes), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "cp" || strings.HasPrefix(line, "#") {
			continue
		}
		dest := fields[len(fields)-1]
		srcs := fields[2 : len(fields)-1]
		has := func(want string) bool {
			for _, s := range srcs {
				if s == want {
					return true
				}
			}
			return false
		}
		if dest == develRoot && has("arch/x86/Makefile") {
			t.Errorf("arch/x86/Makefile is copied into %s, colliding with the top-level Makefile: %s", dest, line)
		}
		if dest == develRoot+"arch/x86/" && has("arch/x86/Makefile") {
			sawArchMakefile = true
		}
	}
	if !sawArchMakefile {
		t.Errorf("artisan-kernel.spec does not install arch/x86/Makefile into %sarch/x86/", develRoot)
	}
}

func TestKernelSpecAndIsolationK2Contract(t *testing.T) {
	root := repoRoot(t)

	specBytes, err := os.ReadFile(filepath.Join(root, "rpm", "artisan-kernel.spec"))
	if err != nil {
		t.Fatalf("read artisan-kernel.spec: %v", err)
	}
	spec := string(specBytes)
	for _, want := range []string{
		"License:        GPL-2.0-only",
		"%package core",
		"%package modules",
		"%package devel",
		"/usr/lib/modules/%{kver}/vmlinuz",
		"%license COPYING",
	} {
		if !strings.Contains(spec, want) {
			t.Errorf("artisan-kernel.spec missing %q", want)
		}
	}
	if regexp.MustCompile(`(?m)^/usr/include`).MatchString(spec) || strings.Contains(spec, "%{buildroot}/usr/include") {
		t.Errorf("artisan-kernel.spec must not install into /usr/include (must not replace EL10 kernel-headers)")
	}

	// Existing 3-RPM build contract must stay intact
	buildRpmsBytes, err := os.ReadFile(filepath.Join(root, "scripts", "build-rpms.sh"))
	if err != nil {
		t.Fatalf("read build-rpms.sh: %v", err)
	}
	buildRpms := string(buildRpmsBytes)
	if !strings.Contains(buildRpms, "for spec in artisan-os artisan-hive artisan-etcd") {
		t.Errorf("scripts/build-rpms.sh no longer preserves the 3-RPM build list")
	}
	if !strings.Contains(buildRpms, "expected 3 RPMs") {
		t.Errorf("scripts/build-rpms.sh no longer enforces the 3-RPM count check")
	}

	// Kernel RPM builder must use isolated output dir ($OUT/kernel-rpms)
	buildKernelBytes, err := os.ReadFile(filepath.Join(root, "scripts", "build-kernel-rpms.sh"))
	if err != nil {
		t.Fatalf("read build-kernel-rpms.sh: %v", err)
	}
	buildKernel := string(buildKernelBytes)
	if !strings.Contains(buildKernel, `rpm_out="$OUT/kernel-rpms"`) {
		t.Errorf("scripts/build-kernel-rpms.sh must isolate output to $OUT/kernel-rpms")
	}
	if strings.Contains(buildKernel, `rm -rf "$OUT/rpms"`) {
		t.Errorf("scripts/build-kernel-rpms.sh must never touch $OUT/rpms")
	}
}

// withStubTools returns env entries that put a stub for each named tool first
// on PATH, so a script's tool-presence checks pass on hosts without those
// tools (the CI go-test image has no jq, skopeo or podman). The stubs only
// answer the calls a script makes before the refusal under test; any other
// call fails, so a test cannot pass by accident further into the script.
func withStubTools(t *testing.T, tools ...string) []string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range tools {
		body, ok := stubTools[tool]
		if !ok {
			t.Fatalf("no stub defined for %s", tool)
		}
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
}

var stubTools = map[string]string{
	"podman": "#!/bin/sh\nexit 1\n",
	"skopeo": "#!/bin/sh\nexit 1\n",
	// Enough of jq for promote.sh to read release metadata before it refuses.
	"jq": `#!/bin/sh
filter=""
file=""
for a in "$@"; do
  case "$a" in
    -*) ;;
    *) if [ -z "$filter" ]; then filter="$a"; else file="$a"; fi ;;
  esac
done
[ -n "$file" ] || exit 2
case "$filter" in
  ".kernel_flavor // empty") key=kernel_flavor ;;
  ".image") key=image ;;
  *) echo "jq stub: unsupported filter $filter" >&2; exit 2 ;;
esac
sed -n "s/.*\"$key\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" "$file"
`,
}
