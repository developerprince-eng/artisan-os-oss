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

func TestBothBasesDropRltype(t *testing.T) {
	root := repoRoot(t)
	for _, name := range []string{"Containerfile", "Containerfile.upstream"} {
		cf, err := os.ReadFile(filepath.Join(root, "image", "base", name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(cf)
		if !strings.Contains(text, "COPY fix-countme-rltype.sh /tmp/fix-countme-rltype.sh") ||
			!strings.Contains(text, "RUN bash /tmp/fix-countme-rltype.sh /target-rootfs") {
			t.Errorf("image/base/%s must run the shared fix-countme-rltype.sh on the composed rootfs", name)
		}
		if strings.Contains(text, "rpm-ostree-countme.timer") {
			t.Errorf("image/base/%s must not mask or disable the countme timer", name)
		}
	}
}

// writeRootfs lays out a minimal composed rootfs with one Rocky repo file.
func writeRootfs(t *testing.T, metalink string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "yum.repos.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "usr", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "usr", "lib", "os-release"), []byte("ID=rocky\nVERSION_ID=10.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "[baseos]\nname=Rocky Linux $releasever - BaseOS\nmetalink=" + metalink + "\nenabled=1\ncountme=1\n"
	if err := os.WriteFile(filepath.Join(root, "etc", "yum.repos.d", "rocky.repo"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func runFix(t *testing.T, rootfs string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(repoRoot(t), "image", "base", "fix-countme-rltype.sh"), rootfs)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestFixCountmeRltype(t *testing.T) {
	t.Run("drops rltype and leaves a resolved metalink", func(t *testing.T) {
		rootfs := writeRootfs(t, "https://mirrors.rockylinux.org/metalink?arch=$basearch&repo=BaseOS-$releasever$rltype")
		if out, err := runFix(t, rootfs); err != nil {
			t.Fatalf("fix failed: %v\n%s", err, out)
		}
		repo, err := os.ReadFile(filepath.Join(rootfs, "etc", "yum.repos.d", "rocky.repo"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(repo), "$rltype") {
			t.Fatalf("$rltype still present:\n%s", repo)
		}
		dir := filepath.Join(rootfs, "etc", "yum.repos.d")
		if out, err := runChecker(t, dir); err != nil {
			t.Fatalf("checker failed after fix: %v\n%s", err, out)
		}
	})
	t.Run("fails when another variable stays unresolved", func(t *testing.T) {
		rootfs := writeRootfs(t, "https://mirrors.rockylinux.org/metalink?arch=$basearch&repo=BaseOS-$releasever$rltype$stream")
		out, err := runFix(t, rootfs)
		if err == nil {
			t.Fatalf("expected failure for unresolved $stream, got:\n%s", out)
		}
		if !strings.Contains(out, "UNRESOLVED baseos") {
			t.Fatalf("expected UNRESOLVED baseos, got:\n%s", out)
		}
	})
	t.Run("fails when the rootfs has no repo files", func(t *testing.T) {
		if out, err := runFix(t, t.TempDir()); err == nil {
			t.Fatalf("expected failure without repo files, got:\n%s", out)
		}
	})
}

// TestDefaultRockyImagesResolveCountme checks built default Rocky images with
// scripts/check-countme-metalink.sh. It runs when ARTISAN_ROCKY_BASE_IMAGE
// and/or ARTISAN_ROCKY_OS_IMAGE name digest-pinned images in local storage,
// and fails if any countme metalink still has an unresolved variable, for
// example a literal $rltype reintroduced by a later rocky-repos update.
func TestDefaultRockyImagesResolveCountme(t *testing.T) {
	root := repoRoot(t)
	targets := map[string]string{
		"base": os.Getenv("ARTISAN_ROCKY_BASE_IMAGE"),
		"os":   os.Getenv("ARTISAN_ROCKY_OS_IMAGE"),
	}
	checked := 0
	for _, name := range []string{"base", "os"} {
		ref := targets[name]
		if ref == "" {
			continue
		}
		if _, err := exec.LookPath("podman"); err != nil {
			t.Fatalf("podman not installed, cannot check %s", ref)
		}
		if err := exec.Command("podman", "image", "exists", ref).Run(); err != nil {
			t.Errorf("default Rocky %s %s is not in local storage", name, ref)
			continue
		}
		checked++
		cmd := exec.Command("bash", filepath.Join(root, "scripts", "check-countme-metalink.sh"), ref)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("default Rocky %s %s leaves a countme metalink unresolved: %v\n%s", name, ref, err, out)
		}
	}
	if checked == 0 && !t.Failed() {
		t.Skip("set ARTISAN_ROCKY_BASE_IMAGE and ARTISAN_ROCKY_OS_IMAGE to check built default Rocky images")
	}
}
