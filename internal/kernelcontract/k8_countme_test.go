package kernelcontract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeRepoDir(t *testing.T, metalink string) string {
	t.Helper()
	dir := t.TempDir()
	body := "[baseos]\nname=Rocky Linux $releasever - BaseOS\nmetalink=" + metalink + "\nenabled=1\ncountme=1\n\n" +
		"[baseos-debuginfo]\nmetalink=https://mirrors.rockylinux.org/metalink?arch=$basearch&repo=BaseOS-$releasever-debug$rltype\nenabled=0\n"
	if err := os.WriteFile(filepath.Join(dir, "rocky.repo"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runChecker(t *testing.T, dir string) (string, error) {
	t.Helper()
	root := repoRoot(t)
	cmd := exec.Command("bash", filepath.Join(root, "scripts", "check-countme-metalink.sh"), "--dir", dir)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestCountmeMetalinkChecker(t *testing.T) {
	t.Run("fails on literal rltype", func(t *testing.T) {
		out, err := runChecker(t, writeRepoDir(t, "https://mirrors.rockylinux.org/metalink?arch=$basearch&repo=BaseOS-$releasever$rltype"))
		if err == nil {
			t.Fatalf("expected failure for unresolved $rltype, got:\n%s", out)
		}
		if !strings.Contains(out, "UNRESOLVED baseos") {
			t.Fatalf("expected UNRESOLVED baseos, got:\n%s", out)
		}
	})
	t.Run("passes when rltype is resolved", func(t *testing.T) {
		out, err := runChecker(t, writeRepoDir(t, "https://mirrors.rockylinux.org/metalink?arch=$basearch&repo=BaseOS-$releasever"))
		if err != nil {
			t.Fatalf("expected pass, got %v:\n%s", err, out)
		}
		if !strings.Contains(out, "ok baseos https://mirrors.rockylinux.org/metalink?arch=x86_64&repo=BaseOS-10.3&countme=1") {
			t.Fatalf("unexpected output:\n%s", out)
		}
	})
	t.Run("fails when no countme repo exists", func(t *testing.T) {
		if out, err := runChecker(t, t.TempDir()); err == nil {
			t.Fatalf("expected failure for empty repo dir, got:\n%s", out)
		}
	})
}

func TestUpstreamBaseDropsRltype(t *testing.T) {
	root := repoRoot(t)
	up, err := os.ReadFile(filepath.Join(root, "image", "base", "Containerfile.upstream"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(up), "sed -i 's/\\$rltype//g' /target-rootfs/etc/yum.repos.d/*.repo") {
		t.Errorf("Containerfile.upstream must remove $rltype from the Rocky repo files")
	}
	rocky, err := os.ReadFile(filepath.Join(root, "image", "base", "Containerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rocky), "rltype") {
		t.Errorf("default Rocky base Containerfile must not change repo files")
	}
}
