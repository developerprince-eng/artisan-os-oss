package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestK7BenchScriptRefusals(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "tests", "kvm", "kernel-bench.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("missing K7 bench script: %v", err)
	}
	goodDigest := "sha256:" + strings.Repeat("a", 64)
	goodRocky := "host18.example.internal/artisan/os@" + goodDigest
	goodUp := "localhost/artisan/os-upstream@" + goodDigest

	cases := []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "refuses rocky flavor",
			env:  []string{"KERNEL_FLAVOR=rocky", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=" + goodUp},
			want: "KERNEL_FLAVOR=upstream only",
		},
		{
			name: "refuses unpinned rocky image",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=host18.example.internal/artisan/os:latest", "UPSTREAM_IMAGE=" + goodUp},
			want: "BASELINE_IMAGE must be a digest-pinned reference",
		},
		{
			name: "refuses unpinned upstream image",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=localhost/artisan/os-upstream:latest"},
			want: "UPSTREAM_IMAGE must be a digest-pinned reference",
		},
		{
			name: "refuses LAB on /mnt",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=" + goodUp, "LAB=/mnt/d/tmp"},
			want: "Linux filesystem",
		},
		{
			name: "refuses bad RUNS",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=" + goodUp, "RUNS=0"},
			want: "RUNS must be a positive integer",
		},
		{
			name: "refuses bad KEEP_DISKS",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=" + goodUp, "KEEP_DISKS=2"},
			want: "KEEP_DISKS must be 0 or 1",
		},
		{
			name: "refuses bad MIN_FREE_GB",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASELINE_IMAGE=" + goodRocky, "UPSTREAM_IMAGE=" + goodUp, "MIN_FREE_GB=abc"},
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

func TestK7WiringAndNoExceptionsAdded(t *testing.T) {
	root := repoRoot(t)

	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mk), "test-kernel-bench:") {
		t.Errorf("Makefile missing test-kernel-bench target")
	}

	sbomSh, err := os.ReadFile(filepath.Join(root, "scripts", "sbom-scan-sign.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sbomSh), "artisan-kernel-delta") || !strings.Contains(string(sbomSh), "sbom.upstream-scan.syft.json") {
		t.Errorf("scripts/sbom-scan-sign.sh missing upstream prepare-sbom wiring")
	}

	exc, err := os.ReadFile(filepath.Join(root, "security", "vulnerability-exceptions-upstream.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"CVE-2018-14625", "CVE-2021-3864", "\"kernel-core\""} {
		if strings.Contains(string(exc), forbidden) {
			t.Errorf("security/vulnerability-exceptions-upstream.json must not contain %s", forbidden)
		}
	}
	for _, want := range []string{"CVE-2016-3699", "CVE-2019-14899", "CVE-2021-20194", "CVE-2023-6610"} {
		if !strings.Contains(string(exc), want) {
			t.Errorf("security/vulnerability-exceptions-upstream.json missing approved exception %s", want)
		}
	}
}
