package bootc

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type recRunner struct {
	out  []byte
	err  error
	args [][]string
}

func (r *recRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.args = append(r.args, append([]string{name}, args...))
	return r.out, r.err
}

const statusJSON = `{"apiVersion":"org.containers.bootc/v1","kind":"BootcHost",
"spec":{"image":{"image":"registry.example/artisan/os","transport":"registry"}},
"status":{"staged":{"image":{"image":{"image":"registry.example/artisan/os@sha256:bbbb","transport":"registry"},"version":"10.1.1","imageDigest":"sha256:bbbb"}},
"booted":{"image":{"image":{"image":"registry.example/artisan/os","transport":"registry"},"version":"10.1.0","imageDigest":"sha256:aaaa"}},
"rollback":null,"type":"bootcHost"}}`

func TestInspectParsesSlots(t *testing.T) {
	r := &recRunner{out: []byte(statusJSON)}
	st, err := (&Client{Runner: r}).Inspect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Booted.Digest != "sha256:aaaa" || st.Booted.Version != "10.1.0" || st.Staged == nil || st.Staged.Digest != "sha256:bbbb" || st.Rollback != nil {
		t.Fatalf("status = %+v", st)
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
	r := &recRunner{}
	c := &Client{Runner: r, Binary: "/bin/bootc"}
	ref := "registry.example/artisan/os@sha256:" + strings.Repeat("c", 64)
	if err := c.Stage(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if err := c.Stage(context.Background(), "registry.example/artisan/os:latest"); err == nil {
		t.Fatal("tag refs must be refused")
	}
	if err := c.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := (Rebooter{Runner: r}).Reboot(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/bin/bootc switch --transport registry --enforce-container-sigpolicy --retain " + ref,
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
