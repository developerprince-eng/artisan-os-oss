package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestK8SoakScriptRefusals(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "tests", "kvm", "kernel-soak.sh")
	info, err := os.Stat(script)
	if err != nil {
		t.Fatalf("missing K8 soak script: %v", err)
	}
	if info.Mode()&0o111 == 0 {
		t.Errorf("tests/kvm/kernel-soak.sh must be executable")
	}

	goodDigest := "sha256:" + strings.Repeat("a", 64)
	goodImg := "localhost/artisan/os-upstream@" + goodDigest

	cases := []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "refuses rocky flavor",
			env:  []string{"KERNEL_FLAVOR=rocky", "IMAGE=" + goodImg},
			want: "KERNEL_FLAVOR=upstream only",
		},
		{
			name: "refuses unpinned image",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=localhost/artisan/os-upstream:latest"},
			want: "IMAGE must be a digest-pinned reference",
		},
		{
			name: "refuses LAB on /mnt",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "LAB=/mnt/d/soak"},
			want: "Linux filesystem",
		},
		{
			name: "refuses bad SOAK_SECONDS",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "SOAK_SECONDS=0"},
			want: "SOAK_SECONDS must be a positive integer",
		},
		{
			name: "refuses bad SAMPLE_INTERVAL",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "SAMPLE_INTERVAL=abc"},
			want: "SAMPLE_INTERVAL must be a positive integer",
		},
		{
			name: "refuses bad KEEP_DISKS",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "KEEP_DISKS=2"},
			want: "KEEP_DISKS must be 0 or 1",
		},
		{
			name: "refuses bad MIN_FREE_GB",
			env:  []string{"KERNEL_FLAVOR=upstream", "IMAGE=" + goodImg, "MIN_FREE_GB=nope"},
			want: "MIN_FREE_GB must be a whole number",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", script)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), tc.env...)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected failure, got exit 0:\n%s", out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected output containing %q, got:\n%s", tc.want, out)
			}
		})
	}
}

func TestK8MakefileWiring(t *testing.T) {
	root := repoRoot(t)
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mk), "test-kernel-soak:") {
		t.Errorf("Makefile missing test-kernel-soak target")
	}
}
