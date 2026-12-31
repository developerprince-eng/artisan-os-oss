package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLibShFlavorIsolationAndPrecedenceK3(t *testing.T) {
	root := repoRoot(t)
	lib := filepath.Join(root, "scripts", "lib.sh")

	// 1. Default flavor is rocky and preserves manifests/base.env defaults
	tmpRocky := t.TempDir()

	cmd := exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"; printf "%s|%s|%s" "$KERNEL_FLAVOR" "$BASE_REPOSITORY" "$RELEASE_REPOSITORY"`, "_", lib)
	if runtime.GOOS != "linux" {
		t.Skip("shell contract tests run on Linux/WSL")
	}
	cmd.Env = append(os.Environ(), "OUT="+tmpRocky, "KERNEL_FLAVOR=", "BASE_REPOSITORY=", "RELEASE_REPOSITORY=", "BASE_IMAGE=")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("default rocky lib.sh failed: %v: %s", err, string(b))
	}
	if got := string(b); got != "rocky|localhost/artisan/rocky-bootc|host18.example.internal/artisan/os" {
		t.Fatalf("unexpected rocky defaults: got %q", got)
	}

	// 2. Upstream flavor isolates repositories and sets EXPECTED_KERNEL_RELEASE
	tmpUp := t.TempDir()
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"; printf "%s|%s|%s|%s" "$KERNEL_FLAVOR" "$BASE_REPOSITORY" "$RELEASE_REPOSITORY" "$EXPECTED_KERNEL_RELEASE"`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+tmpUp, "KERNEL_FLAVOR=upstream", "BASE_REPOSITORY=", "RELEASE_REPOSITORY=", "BASE_IMAGE=")
	b, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("upstream lib.sh failed: %v: %s", err, string(b))
	}
	if got := string(b); got != "upstream|localhost/artisan/rocky-bootc-upstream|localhost/artisan/os-upstream|7.3.11-artisan.1.x86_64" {
		t.Fatalf("unexpected upstream defaults: got %q", got)
	}

	// 3. Caller env overrides take precedence over manifests
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"; printf "%s|%s" "$BASE_REPOSITORY" "$RELEASE_REPOSITORY"`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+tmpUp, "KERNEL_FLAVOR=upstream", "BASE_REPOSITORY=localhost/custom/base", "RELEASE_REPOSITORY=localhost/custom/os")
	b, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("caller override failed: %v: %s", err, string(b))
	}
	if got := string(b); got != "localhost/custom/base|localhost/custom/os" {
		t.Fatalf("caller overrides clobbered: got %q", got)
	}

	// 4. Negative: invalid KERNEL_FLAVOR fails closed
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+tmpUp, "KERNEL_FLAVOR=invalid-flavor")
	if b, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected invalid KERNEL_FLAVOR to fail, got: %s", string(b))
	}

	// 5. Negative: flavor collision in $OUT/base.env fails closed (rocky base.env + upstream flavor)
	if err := os.WriteFile(filepath.Join(tmpRocky, "base.env"), []byte("BASE_IMAGE=localhost/artisan/rocky-bootc@sha256:0000\nBASE_KERNEL_FLAVOR=rocky\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+tmpRocky, "KERNEL_FLAVOR=upstream")
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "flavor collision") {
		t.Fatalf("expected flavor collision error, err=%v out=%s", err, string(b))
	}

	// 6. Negative: flavor collision in $OUT/base.env fails closed (upstream base.env + rocky flavor)
	if err := os.WriteFile(filepath.Join(tmpUp, "base.env"), []byte("BASE_IMAGE=localhost/artisan/rocky-bootc-upstream@sha256:1111\nBASE_KERNEL_FLAVOR=upstream\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+tmpUp, "KERNEL_FLAVOR=rocky")
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "flavor collision") {
		t.Fatalf("expected reverse flavor collision error, err=%v out=%s", err, string(b))
	}

	// 7. Negative: unpinned BASE_IMAGE fails closed
	cmd = exec.Command("bash", "-euo", "pipefail", "-c", `source "$1"; require_pinned BASE_IMAGE`, "_", lib)
	cmd.Env = append(os.Environ(), "OUT="+t.TempDir(), "KERNEL_FLAVOR=upstream", "BASE_IMAGE=localhost/artisan/rocky-bootc-upstream:latest")
	if b, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(b), "not pinned by digest") {
		t.Fatalf("expected unpinned BASE_IMAGE failure, err=%v out=%s", err, string(b))
	}
}

func TestSingleKernelAssertionK3Contract(t *testing.T) {
	root := repoRoot(t)

	// release-metadata.sh and sbom-scan-sign.sh must NOT use head -n1 or bare wildcard cd
	rmBytes, err := os.ReadFile(filepath.Join(root, "scripts", "release-metadata.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rmBytes), "head -n1") {
		t.Errorf("scripts/release-metadata.sh must not use head -n1 on /usr/lib/modules")
	}
	if !strings.Contains(string(rmBytes), `expected exactly 1 kernel directory`) {
		t.Errorf("scripts/release-metadata.sh missing strict single-kernel directory assertion")
	}

	sbomBytes, err := os.ReadFile(filepath.Join(root, "scripts", "sbom-scan-sign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sbomBytes), "cd /usr/lib/modules/*/") {
		t.Errorf("scripts/sbom-scan-sign.sh must not use ambiguous wildcard cd /usr/lib/modules/*/")
	}
	if !strings.Contains(string(sbomBytes), `expected exactly 1 kernel directory`) {
		t.Errorf("scripts/sbom-scan-sign.sh missing strict single-kernel directory assertion")
	}

	// Upstream compose manifest excludes Rocky kernel and installs artisan-kernel-*
	yamlBytes, err := os.ReadFile(filepath.Join(root, "image", "base", "artisan-base-upstream.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yamlStr := string(yamlBytes)
	for _, want := range []string{"artisan-kernel-core", "artisan-kernel-modules", "- kernel-core", "depmod -a"} {
		if !strings.Contains(yamlStr, want) {
			t.Errorf("image/base/artisan-base-upstream.yaml missing %q", want)
		}
	}

	// Execute the single-kernel directory check against 0, 1, and 2 directories
	if runtime.GOOS != "linux" {
		return
	}
	checkSnippet := `set -- "$1"/*; [ "$#" -eq 1 ] && [ -d "$1" ]`
	d0 := t.TempDir()
	if err := exec.Command("sh", "-c", checkSnippet, "_", d0).Run(); err == nil {
		t.Fatalf("expected 0 kernel dirs to fail")
	}
	d1 := t.TempDir()
	_ = os.Mkdir(filepath.Join(d1, "7.3.11-artisan.1.x86_64"), 0755)
	if err := exec.Command("sh", "-c", checkSnippet, "_", d1).Run(); err != nil {
		t.Fatalf("expected 1 kernel dir to pass: %v", err)
	}
	d2 := t.TempDir()
	_ = os.Mkdir(filepath.Join(d2, "6.12.0-264.29.1.el10_3.x86_64"), 0755)
	_ = os.Mkdir(filepath.Join(d2, "7.3.11-artisan.1.x86_64"), 0755)
	if err := exec.Command("sh", "-c", checkSnippet, "_", d2).Run(); err == nil {
		t.Fatalf("expected 2 kernel dirs to fail")
	}
}

// Regression: rpm-ostree fails with "Packages not found: kernel" when the
// recipe's minimal/kernel.yaml requests Rocky's "kernel" while the upstream
// manifest lists it in exclude-packages. The upstream Containerfile must swap
// that fragment for one that requests the Artisan kernel, and the default
// Rocky compose must keep using the recipe fragment.
func TestUpstreamComposeReplacesRecipeKernelRequestK3(t *testing.T) {
	root := repoRoot(t)

	cf, err := os.ReadFile(filepath.Join(root, "image", "base", "Containerfile.upstream"))
	if err != nil {
		t.Fatal(err)
	}
	cfStr := string(cf)
	recipeCopy := strings.Index(cfStr, "COPY --from=recipe /usr/share/doc/bootc-base-imagectl/manifests ")
	swap := strings.Index(cfStr, "COPY upstream-kernel.yaml /usr/share/doc/bootc-base-imagectl/manifests/minimal/kernel.yaml")
	compose := strings.Index(cfStr, "bootc-base-imagectl build-rootfs --manifest=artisan-base-upstream")
	if swap < 0 {
		t.Fatal("image/base/Containerfile.upstream does not replace minimal/kernel.yaml with upstream-kernel.yaml")
	}
	if recipeCopy < 0 || swap < recipeCopy {
		t.Error("upstream-kernel.yaml must be copied after the recipe manifests so it is not overwritten")
	}
	if compose < 0 || swap > compose {
		t.Error("upstream-kernel.yaml must be copied before bootc-base-imagectl build-rootfs")
	}

	frag, err := os.ReadFile(filepath.Join(root, "image", "base", "upstream-kernel.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	inPackages := false
	var requested []string
	for _, line := range strings.Split(string(frag), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			inPackages = trimmed == "packages:"
			continue
		}
		if inPackages && strings.HasPrefix(trimmed, "- ") {
			requested = append(requested, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
		}
	}
	if len(requested) == 0 {
		t.Fatal("image/base/upstream-kernel.yaml requests no packages")
	}
	for _, pkg := range requested {
		if pkg == "kernel" || strings.HasPrefix(pkg, "kernel-") {
			t.Errorf("image/base/upstream-kernel.yaml requests Rocky kernel package %q", pkg)
		}
	}
	for _, want := range []string{"artisan-kernel-core", "artisan-kernel-modules"} {
		found := false
		for _, pkg := range requested {
			if pkg == want {
				found = true
			}
		}
		if !found {
			t.Errorf("image/base/upstream-kernel.yaml does not request %q", want)
		}
	}

	rocky, err := os.ReadFile(filepath.Join(root, "image", "base", "Containerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rocky), "upstream-kernel.yaml") || strings.Contains(string(rocky), "minimal/kernel.yaml") {
		t.Error("default Rocky image/base/Containerfile must not replace the recipe kernel manifest")
	}
}

// Regression: running dracut in the upstream compose postprocess failed twice:
// first with "Invalid tmpdir '/var/tmp'", then because /usr/lib/passwd and
// /usr/lib/group do not exist until rpm-ostree migrates them after postprocess,
// and rpm-ostree then aborted with
// assertion failed (bootdir == "usr/lib/ostree-boot") because an initramfs was
// already present under /usr/lib/modules/<kver>. rpm-ostree must be left to
// generate the initramfs itself, so the manifest must not invoke dracut or
// write an initramfs.
func TestUpstreamManifestLeavesInitramfsToRpmOstreeK3(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "image", "base", "artisan-base-upstream.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.Contains(trimmed, "dracut ") || strings.HasSuffix(trimmed, "dracut") {
			t.Errorf("image/base/artisan-base-upstream.yaml must not run dracut in postprocess: %q", trimmed)
		}
	}
	if !strings.Contains(string(b), `test ! -e "/usr/lib/modules/${kver}/initramfs.img"`) {
		t.Error("image/base/artisan-base-upstream.yaml must assert no pre-generated initramfs before rpm-ostree runs")
	}
}
