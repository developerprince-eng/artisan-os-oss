package bootc

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

type recRunner struct {
	out  []byte
	err  error
	args [][]string
	// status answers "bootc status" when set.
	status string
}

func (r *recRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.args = append(r.args, append([]string{name}, args...))
	if r.status != "" && args[0] == "status" {
		return []byte(r.status), nil
	}
	return r.out, r.err
}

const statusJSON = `{"apiVersion":"org.containers.bootc/v1","kind":"BootcHost",
"spec":{"image":{"image":"registry.example/artisan/os","transport":"registry"}},
"status":{"staged":{"image":{"image":{"image":"registry.example/artisan/os@sha256:bbbb","transport":"registry"},"version":"10.1.1","imageDigest":"sha256:bbbb"},"downloadOnly":false},
"booted":{"image":{"image":{"image":"registry.example/artisan/os","transport":"registry"},"version":"10.1.0","imageDigest":"sha256:aaaa"}},
"rollback":null,"type":"bootcHost"}}`

var heldJSON = strings.Replace(statusJSON, `"downloadOnly":false`, `"downloadOnly":true`, 1)

func TestInspectParsesSlots(t *testing.T) {
	r := &recRunner{out: []byte(statusJSON)}
	st, err := (&Client{Runner: r}).Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Booted.Digest != "sha256:aaaa" || st.Booted.Version != "10.1.0" || st.Staged == nil || st.Staged.Digest != "sha256:bbbb" || st.StagedHeld || st.Rollback != nil {
		t.Fatalf("status = %+v", st)
	}
	if st, err := ParseStatus([]byte(heldJSON)); err != nil || !st.StagedHeld {
		t.Fatalf("held status = %+v, %v", st, err)
	}
	if got := strings.Join(r.args[0], " "); got != DefaultBinary+" status --format=json" {
		t.Fatalf("args = %s", got)
	}
}

func TestParseStatusErrors(t *testing.T) {
	if _, err := ParseStatus([]byte("{")); err == nil {
		t.Fatal("want decode error")
	}
	if _, err := ParseStatus([]byte(`{"kind":"Other"}`)); err == nil {
		t.Fatal("want kind error")
	}
	if _, err := ParseStatus([]byte(`{"kind":"BootcHost","status":{}}`)); !errors.Is(err, ErrNotBootc) {
		t.Fatalf("err = %v", err)
	}
	r := &recRunner{err: errors.New("boom")}
	if _, err := (&Client{Runner: r}).Inspect(context.Background()); err == nil {
		t.Fatal("want runner error")
	}
}

func TestStageRollbackReboot(t *testing.T) {
	r := &recRunner{status: heldJSON}
	c := &Client{Runner: r, Binary: "/bin/bootc"}
	ref := "registry.example/artisan/os@sha256:" + strings.Repeat("c", 64)
	if err := c.Stage(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if err := c.Stage(context.Background(), "registry.example/artisan/os:latest"); err == nil {
		t.Fatal("tag refs must be refused")
	}
	if err := c.Release(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := (Rebooter{Runner: r}).Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/bin/bootc switch --download-only --transport registry --enforce-container-sigpolicy --retain " + ref,
		"/bin/bootc status --format=json",
		"/bin/bootc switch --from-downloaded",
		"/bin/bootc rollback",
		"/usr/bin/systemctl reboot --message=artisan-os: maintenance reboot requested by Hive",
	}
	for i, w := range want {
		if got := strings.Join(r.args[i], " "); got != w {
			t.Errorf("call %d = %q, want %q", i, got, w)
		}
	}
}

func TestExecRunner(t *testing.T) {
	if _, err := (ExecRunner{}).Run(context.Background(), "artisan-definitely-missing-binary"); err == nil {
		t.Fatal("want error for missing binary")
	}
	if New().Binary != DefaultBinary {
		t.Fatal("default binary")
	}
}

func TestImageVersion(t *testing.T) {
	ref := "registry.example/artisan/os@sha256:" + strings.Repeat("c", 64)
	auth := t.TempDir() + "/auth.json"
	old := authFiles
	t.Cleanup(func() { authFiles = old })
	authFiles = []string{"/does/not/exist", auth}

	r := &recRunner{out: []byte(`{"config":{"Labels":{"org.opencontainers.image.version":"0.3.0"}}}`)}
	c := &Client{Runner: r}
	if v, err := c.ImageVersion(context.Background(), ref); err != nil || v != "0.3.0" {
		t.Fatalf("version %q, %v", v, err)
	}
	if got := strings.Join(r.args[0], " "); got != DefaultSkopeo+" inspect --config docker://"+ref {
		t.Fatalf("args = %s", got)
	}
	if err := os.WriteFile(auth, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.Skopeo = "/bin/skopeo"
	if _, err := c.ImageVersion(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.args[1], " "); got != "/bin/skopeo inspect --config --authfile "+auth+" docker://"+ref {
		t.Fatalf("args = %s", got)
	}

	if _, err := c.ImageVersion(context.Background(), "registry.example/artisan/os:latest"); err == nil {
		t.Fatal("tag accepted")
	}
	for _, out := range []string{"{", "{}", `{"config":{"Labels":{"other":"1"}}}`} {
		if _, err := (&Client{Runner: &recRunner{out: []byte(out)}}).ImageVersion(context.Background(), ref); err == nil {
			t.Errorf("%s accepted", out)
		}
	}
	if _, err := (&Client{Runner: &recRunner{err: errors.New("boom")}}).ImageVersion(context.Background(), ref); err == nil {
		t.Fatal("want run error")
	}
}

// bootc 1.17.1 answers "Image specification is unchanged." to --download-only
// for an image that is already staged, and leaves it to boot at any restart.
func TestStageHoldsAnImageThatWasStagedWithoutAHold(t *testing.T) {
	ref := "registry.example/artisan/os@sha256:" + strings.Repeat("c", 64)
	r := &recRunner{status: statusJSON}
	if err := (&Client{Runner: r}).Stage(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.args[len(r.args)-1], " "); got != DefaultOSTree+" admin lock-finalization" {
		t.Fatalf("last call = %s", got)
	}

	r = &recRunner{err: errors.New("no signature")}
	if err := (&Client{Runner: r}).Stage(context.Background(), ref); err == nil || len(r.args) != 1 {
		t.Fatalf("err = %v, calls = %v", err, r.args)
	}
	// Not knowing whether it is held is a failure too.
	if err := (&Client{Runner: &recRunner{status: "{"}}).Stage(context.Background(), ref); err == nil {
		t.Fatal("staged without knowing whether it is held")
	}
}
