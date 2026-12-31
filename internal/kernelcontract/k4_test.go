package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"artisan-os/internal/vulngate"
)

func runBashScript(t *testing.T, script string, env []string, args ...string) (string, error) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("shell contract tests run on Linux/WSL")
	}
	cmdArgs := append([]string{script}, args...)
	cmd := exec.Command("bash", cmdArgs...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestUpstreamBaseIncludesZstdAndRockyUnchangedK4(t *testing.T) {
	root := repoRoot(t)
	upstreamBytes, err := os.ReadFile(filepath.Join(root, "image", "base", "artisan-base-upstream.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(upstreamBytes), "  - zstd\n") {
		t.Error("image/base/artisan-base-upstream.yaml must include zstd under packages to satisfy bootc container lint")
	}

	rockyBytes, err := os.ReadFile(filepath.Join(root, "image", "base", "artisan-base.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rockyText := string(rockyBytes)
	if strings.Contains(rockyText, "artisan-kernel") || strings.Contains(rockyText, "zstd") {
		t.Error("default Rocky manifest image/base/artisan-base.yaml must remain unchanged")
	}
}

func TestLibShRefusesRockyReposForUpstreamK4(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("shell contract tests run on Linux/WSL")
	}
	root := repoRoot(t)
	lib := filepath.Join(root, "scripts", "lib.sh")

	cases := []struct {
		name string
		env  []string
		want string
	}{
		{
			name: "refuses Rocky BASE_REPOSITORY",
			env:  []string{"KERNEL_FLAVOR=upstream", "BASE_REPOSITORY=localhost/artisan/rocky-bootc"},
			want: "refuses Rocky BASE_REPOSITORY",
		},
		{
			name: "refuses Rocky RELEASE_REPOSITORY",
			env:  []string{"KERNEL_FLAVOR=upstream", "RELEASE_REPOSITORY=host18.example.internal/artisan/os"},
			want: "refuses Rocky RELEASE_REPOSITORY",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			cmd := exec.Command("bash", "-euo", "pipefail", "-c", "source \"$1\"", "_", lib)
			cmd.Env = append(os.Environ(), append(tc.env, "OUT="+outDir)...)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected failure, got success: %s", out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("expected error containing %q, got: %s", tc.want, out)
			}
		})
	}
}

func TestPublishRefusesUpstreamFlavorK4(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "publish.sh")

	for _, sub := range []string{"dist", "gitlab", "fetch", "github"} {
		t.Run(sub, func(t *testing.T) {
			outDir := t.TempDir()
			out, err := runBashScript(t, script, []string{
				"KERNEL_FLAVOR=upstream",
				"OUT=" + outDir,
			}, sub)
			if err == nil {
				t.Fatalf("publish.sh %s succeeded for upstream flavor: %s", sub, out)
			}
			if !strings.Contains(out, "cannot be published") {
				t.Errorf("unexpected error for publish.sh %s: %s", sub, out)
			}
		})
	}
}

func TestPromoteRefusesUpstreamToCanaryStableAndProdKeysK4(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "promote.sh")
	digest := "sha256:" + strings.Repeat("a", 64)

	writeMeta := func(t *testing.T, dir, repo, flavor string) string {
		t.Helper()
		meta := filepath.Join(dir, "release.json")
		body := "{\"os_version\":\"0.2.0\",\"image\":\"" + repo + "@" + digest + "\""
		if flavor != "" {
			body += ",\"kernel_flavor\":\"" + flavor + "\""
		}
		body += "}\n"
		if err := os.WriteFile(meta, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return meta
	}

	cases := []struct {
		name    string
		flavor  string
		metaFlv string
		repo    string
		channel string
		env     []string
		want    string
	}{
		{
			name:    "upstream cannot promote to canary",
			flavor:  "upstream",
			metaFlv: "upstream",
			repo:    "localhost/artisan/os-upstream",
			channel: "canary",
			want:    "cannot be promoted to canary",
		},
		{
			name:    "upstream cannot promote to stable",
			flavor:  "upstream",
			metaFlv: "upstream",
			repo:    "localhost/artisan/os-upstream",
			channel: "stable",
			want:    "cannot be promoted to stable",
		},
		{
			name:    "rocky flavor still blocks upstream metadata to stable",
			flavor:  "rocky",
			metaFlv: "upstream",
			repo:    "localhost/artisan/os-upstream",
			channel: "stable",
			want:    "cannot be promoted to stable",
		},
		{
			name:    "upstream metadata cannot target Rocky release repo",
			flavor:  "upstream",
			metaFlv: "upstream",
			repo:    "host18.example.internal/artisan/os",
			channel: "dev",
			want:    "Rocky release repository",
		},
		{
			name:    "upstream dev promotion refuses prod COSIGN_PUBLIC_KEY alone",
			flavor:  "upstream",
			metaFlv: "upstream",
			repo:    "localhost/artisan/os-upstream",
			channel: "dev",
			env:     []string{"COSIGN_PUBLIC_KEY=/tmp/prod.pub"},
			want:    "UPSTREAM_COSIGN_PUBLIC_KEY is required",
		},
		{
			name:    "upstream dev promotion refuses identical prod and upstream keys",
			flavor:  "upstream",
			metaFlv: "upstream",
			repo:    "localhost/artisan/os-upstream",
			channel: "dev",
			env:     []string{"COSIGN_PUBLIC_KEY=/tmp/same.pub", "UPSTREAM_COSIGN_PUBLIC_KEY=/tmp/same.pub"},
			want:    "must not match production COSIGN_PUBLIC_KEY",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := t.TempDir()
			meta := writeMeta(t, outDir, tc.repo, tc.metaFlv)
			env := append([]string{"KERNEL_FLAVOR=" + tc.flavor, "OUT=" + outDir}, withStubTools(t, "jq", "skopeo")...)
			env = append(env, tc.env...)
			out, err := runBashScript(t, script, env, tc.channel, meta)
			if err == nil {
				t.Fatalf("expected failure, got success: %s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("expected error containing %q, got: %s", tc.want, out)
			}
		})
	}
}

func TestSbomScanSignIsolationK4(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "sbom-scan-sign.sh")
	digest := "sha256:" + strings.Repeat("b", 64)

	fakeBin := t.TempDir()
	for _, tool := range []string{"cosign", "grype", "syft", "podman"} {
		p := filepath.Join(fakeBin, tool)
		if err := os.WriteFile(p, []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	pathEnv := "PATH=" + fakeBin + ":" + os.Getenv("PATH")

	prepOut := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "image.digest"), []byte(digest+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sbom.syft.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	cases := []struct {
		name string
		sub  string
		env  []string
		want string
	}{
		{
			name: "sign refuses upstream by default even with COSIGN_KEY",
			sub:  "sign",
			env:  []string{"KERNEL_FLAVOR=upstream", "COSIGN_KEY=/tmp/prod.key"},
			want: "refuses signing by default",
		},
		{
			name: "sign refuses upstream without UPSTREAM_COSIGN_KEY even with ALLOW_UPSTREAM_LAB_SIGN=1",
			sub:  "sign",
			env:  []string{"KERNEL_FLAVOR=upstream", "ALLOW_UPSTREAM_LAB_SIGN=1", "COSIGN_KEY=/tmp/prod.key"},
			want: "UPSTREAM_COSIGN_KEY",
		},
		{
			name: "sign refuses upstream when UPSTREAM_COSIGN_KEY matches COSIGN_KEY",
			sub:  "sign",
			env:  []string{"KERNEL_FLAVOR=upstream", "ALLOW_UPSTREAM_LAB_SIGN=1", "COSIGN_KEY=/tmp/k", "UPSTREAM_COSIGN_KEY=/tmp/k"},
			want: "must not match production COSIGN_KEY",
		},
		{
			name: "scan refuses Rocky vulnerability-exceptions.json for upstream flavor",
			sub:  "scan",
			env:  []string{"KERNEL_FLAVOR=upstream", "VULN_EXCEPTIONS_FILE=" + filepath.Join(root, "security", "vulnerability-exceptions.json")},
			want: "refuses Rocky vulnerability exceptions file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := prepOut(t)
			env := append([]string{"OUT=" + outDir, pathEnv}, tc.env...)
			out, err := runBashScript(t, script, env, tc.sub)
			if err == nil {
				t.Fatalf("expected failure, got success: %s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("expected error containing %q, got: %s", tc.want, out)
			}
		})
	}
}

func TestBuildImageRefusesProductionKeysForUpstreamK4(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, "scripts", "build-image.sh")
	outDir := t.TempDir()
	rpmsDir := filepath.Join(outDir, "rpms")
	if err := os.MkdirAll(rpmsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rpmsDir, "dummy.rpm"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runBashScript(t, script, append([]string{
		"KERNEL_FLAVOR=upstream",
		"OUT=" + outDir,
		"BASE_IMAGE=localhost/artisan/rocky-bootc-upstream@sha256:" + strings.Repeat("c", 64),
		"RELEASE_KEYS_DIR=" + filepath.Join(root, "security", "keys"),
	}, withStubTools(t, "podman")...))
	if err == nil {
		t.Fatalf("expected build-image.sh to refuse production keys for upstream, got: %s", out)
	}
	if !strings.Contains(out, "refuses production release keys directory") {
		t.Errorf("unexpected error: %s", out)
	}
}

func TestBuildRpmsSupportsPodmanNetworkK4(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, "scripts", "build-rpms.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "PODMAN_NETWORK") || !strings.Contains(text, "--network=") {
		t.Error("scripts/build-rpms.sh must pass PODMAN_NETWORK through to podman run")
	}
}

func TestUpstreamVulnerabilityExceptionsFileIsCleanK4(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "security", "vulnerability-exceptions-upstream.json"))
	if err != nil {
		t.Fatal(err)
	}
	excs, err := vulngate.ParseExceptions(data)
	if err != nil {
		t.Fatalf("failed to parse security/vulnerability-exceptions-upstream.json: %v", err)
	}
	for _, e := range excs {
		for _, pkg := range e.Packages {
			if pkg == "kernel" || pkg == "kernel-core" || pkg == "kernel-modules" || pkg == "kernel-modules-core" {
				t.Errorf("Rocky kernel package %q must not appear in upstream exceptions", pkg)
			}
		}
	}
}

func TestGitLabCIIsolatesExperimentalUpstreamJobK4(t *testing.T) {
	root := repoRoot(t)
	b, err := os.ReadFile(filepath.Join(root, ".gitlab-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)

	for _, job := range []string{
		"go-test:", "shellcheck:", "images:", "github-packages:",
		"release-image:", "evidence:", "disk-images:", "kvm:",
		"promote-canary:", "promote-stable:",
	} {
		if !strings.Contains(text, "\n"+job+"\n") {
			t.Errorf(".gitlab-ci.yml missing existing job %s", job)
		}
	}

	idx := strings.Index(text, "\nexperimental-upstream-kernel:\n")
	if idx < 0 {
		t.Fatal(".gitlab-ci.yml missing experimental-upstream-kernel job")
	}
	block := text[idx:]

	for _, want := range []string{
		"KERNEL_FLAVOR: upstream",
		"PUSH: \"0\"",
		"when: manual",
		"allow_failure: true",
		"build/upstream-7.3.11",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("experimental-upstream-kernel job missing %q", want)
		}
	}
	for _, forbidden := range []string{
		"make sign",
		"publish-gitlab",
		"publish-github",
		"make promote",
		"CI_COMMIT_TAG",
	} {
		if strings.Contains(block, forbidden) {
			t.Errorf("experimental-upstream-kernel job must not contain %q", forbidden)
		}
	}
}
