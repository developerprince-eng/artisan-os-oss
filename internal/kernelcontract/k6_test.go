package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKernelClusterScriptIsExperimentalAndIsolatedK6(t *testing.T) {
	script := readRepoFileK5(t, "tests", "kvm", "kernel-cluster.sh")
	for _, want := range []string{
		`[[ "$KERNEL_FLAVOR" == upstream ]]`,
		"@sha256:[0-9a-f]{64}$",
		"io.artisan.os.kernel-flavor",
		"tests/kvm/cluster/grow.sh",
		"-snapshot",
		"MIN_FREE_GB",
		"ROLLOUT_REPO",
		"ROCKY_RELEASE_REPOSITORY",
		"sigstoreSigned",
		"/etc/artisan/broker.json",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("tests/kvm/kernel-cluster.sh missing %q", want)
		}
	}
	for _, forbidden := range []string{"publish.sh", "promote.sh", "cosign sign", "podman push", "down.sh", "--reset", "RESET=1", "insecureAcceptAnything"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("tests/kvm/kernel-cluster.sh must not use %q", forbidden)
		}
	}
	makefile := readRepoFileK5(t, "Makefile")
	if !strings.Contains(makefile, "\ntest-kernel-cluster:") || !strings.Contains(makefile, "bash tests/kvm/kernel-cluster.sh") {
		t.Error("Makefile missing test-kernel-cluster target running tests/kvm/kernel-cluster.sh")
	}
}

func TestKernelClusterScriptRefusesUnsafeInputsK6(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell contract tests run on Linux/WSL")
	}
	path := filepath.Join(repoRoot(t), "tests", "kvm", "kernel-cluster.sh")
	goodDigest := "sha256:" + strings.Repeat("a", 64)
	goodImg := "localhost/artisan/os-upstream@" + goodDigest
	cases := []struct {
		name string
		env  []string
		want string
	}{
		{"rocky flavor", []string{"KERNEL_FLAVOR=rocky", "IMAGE=" + goodImg}, "KERNEL_FLAVOR=upstream only"},
		{"unpinned image", []string{"KERNEL_FLAVOR=upstream", "IMAGE=localhost/artisan/os-upstream:latest"}, "digest-pinned"},
		{"bad keep", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "KEEP_DISKS=2"}, "KEEP_DISKS"},
		{"bad free space", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "MIN_FREE_GB=lots"}, "MIN_FREE_GB"},
		{"lab on windows mount", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "LAB=/mnt/d/k6"}, "Linux filesystem"},
		{"rocky rollout repo", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "ROLLOUT_REPO=host18.example.internal/artisan/os"}, "Rocky release repository"},
		{"bad rollout digest", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "ROLLOUT_DIGEST=notadigest"}, "ROLLOUT_DIGEST"},
		{"missing lab ca", []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "ROLLOUT_DIGEST=" + goodDigest, "LAB_CA_FILE=/nonexistent/ca.crt"}, "LAB_CA_FILE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runBashScript(t, path, tc.env)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Errorf("expected refusal containing %q, err=%v out=%s", tc.want, err, out)
			}
		})
	}
}

func TestKernelClusterScriptIsExecutableK6(t *testing.T) {
	info, err := os.Stat(filepath.Join(repoRoot(t), "tests", "kvm", "kernel-cluster.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Error("tests/kvm/kernel-cluster.sh must be executable")
	}
	if _, err := exec.LookPath("bash"); err == nil && runtime.GOOS == "linux" {
		out, err := exec.Command("bash", "-n", filepath.Join(repoRoot(t), "tests", "kvm", "kernel-cluster.sh")).CombinedOutput()
		if err != nil {
			t.Errorf("bash -n: %v: %s", err, out)
		}
	}
}
