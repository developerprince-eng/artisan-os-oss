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
	for _, want := range []string{"artisan-kernel-core", "artisan-kernel-modules", "- kernel-core", "dracut --no-hostonly"} {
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
