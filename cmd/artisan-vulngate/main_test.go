package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	const report = `{"distro":{"name":"rockylinux","version":"10.3"},"matches":[
	 {"vulnerability":{"id":"CVE-2026-1","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"crun","version":"1.31","type":"rpm"}},
	 {"vulnerability":{"id":"GO-2026-2","severity":"High","fix":{"state":"fixed","versions":["1.2"]}},"artifact":{"name":"stdlib","version":"go1","type":"go-module","locations":[{"path":"/usr/bin/x"}]}},
	 {"vulnerability":{"id":"GO-2026-2","severity":"High","fix":{"state":"fixed","versions":["0.2"]}},"artifact":{"name":"golang.org/x/net","version":"v0.1","type":"go-module","locations":[{"path":"/usr/bin/x"}]}}]}`
	const excuse = `{"vulnerabilities":["CVE-2026-1"],"packages":["crun"],"version":"1.31","status":"not-affected","reason":"It is not in the installed build.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"},
	 {"vulnerabilities":["GO-2026-2"],"packages":["stdlib","golang.org/x/net"],"paths":["/usr/bin/x"],"status":"accepted-risk","approved_by":"owner","reason":"Only our own registry is contacted.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"}`
	root, out := t.TempDir(), t.TempDir()
	put := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exceptions := filepath.Join(root, "security", "vulnerability-exceptions.json")
	put(exceptions, `{"exceptions":[]}`)
	put(filepath.Join(out, "kernel-modules.txt"), "kernel/net/ipv6/ipv6.ko\n")
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)

	var b strings.Builder
	if _, err := run(root, out, "x86_64", "", now, &b); err == nil {
		t.Fatal("passed without a report")
	}
	put(filepath.Join(out, "vulnerabilities.json"), report)
	passed, err := run(root, out, "x86_64", "", now, &b)
	if err != nil || passed {
		t.Fatalf("open findings: passed=%v err=%v", passed, err)
	}
	// The same advisory in two modules of one binary is shown twice.
	for _, want := range []string{"GO-2026-2 stdlib go1, fixed in 1.2", "GO-2026-2 golang.org/x/net v0.1, fixed in 0.2", "    CVE-2026-1\n", "FAILED: 3 open"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
	proposal, err := os.ReadFile(filepath.Join(out, "accepted-risk-proposal.json"))
	if err != nil {
		t.Fatal(err)
	}
	put(exceptions, string(proposal))
	if _, err := run(root, out, "x86_64", "", now, &b); err == nil {
		t.Error("an unsigned proposal was accepted as it is")
	}
	put(exceptions, `{"exceptions":[`+excuse+`]}`)
	if passed, err := run(root, out, "x86_64", "", now, &b); err != nil || !passed {
		t.Errorf("everything excused: passed=%v err=%v\n%s", passed, err, b.String())
	}
}

func TestRunCustomExceptionsIsolation(t *testing.T) {
	const report = `{"distro":{"name":"rockylinux","version":"10.3"},"matches":[
	 {"vulnerability":{"id":"CVE-2026-1","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"crun","version":"1.31","type":"rpm"}}]}`
	const rockyExcuse = `{"exceptions":[{"vulnerabilities":["CVE-2026-1"],"packages":["crun"],"version":"1.31","status":"not-affected","reason":"Rocky package build is not affected by this issue.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"}]}`
	root, out := t.TempDir(), t.TempDir()
	put := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(root, "security", "vulnerability-exceptions.json"), rockyExcuse)
	upstreamExc := filepath.Join(root, "security", "vulnerability-exceptions-upstream.json")
	put(upstreamExc, `{"exceptions":[]}`)
	put(filepath.Join(out, "kernel-modules.txt"), "kernel/net/ipv6/ipv6.ko\n")
	put(filepath.Join(out, "vulnerabilities.json"), report)
	now := time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)

	var bRocky strings.Builder
	passed, err := run(root, out, "x86_64", "", now, &bRocky)
	if err != nil || !passed {
		t.Fatalf("default Rocky exceptions should excuse finding: passed=%v err=%v\n%s", passed, err, bRocky.String())
	}
	var bUpstream strings.Builder
	passed, err = run(root, out, "x86_64", upstreamExc, now, &bUpstream)
	if err != nil || passed {
		t.Fatalf("upstream empty exceptions must not inherit Rocky exceptions: passed=%v err=%v\n%s", passed, err, bUpstream.String())
	}
	if !strings.Contains(bUpstream.String(), "FAILED: 1 open") {
		t.Errorf("expected 1 open finding for upstream, got:\n%s", bUpstream.String())
	}
}

func putFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// gateFixture is a repository root and output directory holding a valid,
// minimal set of gate inputs that each test can then break.
type gateFixture struct{ root, out string }

func newGateFixture(t *testing.T, exceptions, report string) gateFixture {
	t.Helper()
	f := gateFixture{t.TempDir(), t.TempDir()}
	putFile(t, filepath.Join(f.root, "security", "vulnerability-exceptions.json"), exceptions)
	putFile(t, filepath.Join(f.out, "kernel-modules.txt"), "kernel/net/ipv6/ipv6.ko\n")
	putFile(t, filepath.Join(f.out, "vulnerabilities.json"), report)
	return f
}

const oneHigh = `{"distro":{"name":"rockylinux","version":"10.3"},"matches":[
 {"vulnerability":{"id":"CVE-2026-1","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"crun","version":"1.31","type":"rpm"}}]}`

var gateNow = time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC)

func TestRunInputFailures(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f gateFixture)
		want  string
	}{
		{"missing exceptions", func(t *testing.T, f gateFixture) {
			os.Remove(filepath.Join(f.root, "security", "vulnerability-exceptions.json"))
		}, "vulnerability-exceptions.json"},
		{"invalid exceptions", func(t *testing.T, f gateFixture) {
			putFile(t, filepath.Join(f.root, "security", "vulnerability-exceptions.json"), "{not json")
		}, "decode exceptions"},
		{"missing kernel modules", func(t *testing.T, f gateFixture) {
			os.Remove(filepath.Join(f.out, "kernel-modules.txt"))
		}, "kernel-modules.txt"},
		{"empty kernel modules", func(t *testing.T, f gateFixture) {
			putFile(t, filepath.Join(f.out, "kernel-modules.txt"), "\n")
		}, "kernel module list is empty"},
		{"undecodable report", func(t *testing.T, f gateFixture) {
			putFile(t, filepath.Join(f.out, "vulnerabilities.json"), "{not json")
		}, "decode the grype report"},
		{"proposal path is a directory", func(t *testing.T, f gateFixture) {
			os.Mkdir(filepath.Join(f.out, "accepted-risk-proposal.json"), 0o755)
		}, "accepted-risk-proposal.json"},
		{"summary path is a directory", func(t *testing.T, f gateFixture) {
			os.Mkdir(filepath.Join(f.out, "vulnerability-gate.txt"), 0o755)
		}, "vulnerability-gate.txt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newGateFixture(t, `{"exceptions":[]}`, oneHigh)
			tc.setup(t, f)
			var b strings.Builder
			passed, err := run(f.root, f.out, "x86_64", "", gateNow, &b)
			if err == nil {
				t.Fatalf("expected an error, got passed=%v\n%s", passed, b.String())
			}
			if passed {
				t.Error("a failed run must not report passed")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestWriteNotesCriticalKnownExploitedWhyAndUnused(t *testing.T) {
	const report = `{"distro":{"name":"rockylinux","version":"10.3"},"matches":[
 {"vulnerability":{"id":"CVE-2026-10","severity":"Critical","fix":{"state":"not-fixed"},"knownExploited":[{"cve":"CVE-2026-10"}]},"artifact":{"name":"kernel-core","version":"6.12.0","type":"rpm"}},
 {"vulnerability":{"id":"CVE-2026-11","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"openssl-libs","version":"3.5.0","type":"rpm"}},
 {"vulnerability":{"id":"CVE-2026-12","severity":"Low"},"artifact":{"name":"bash","version":"5.2","type":"rpm"}}]}`
	const exceptions = `{"exceptions":[
 {"vulnerabilities":["CVE-2026-11"],"packages":["openssl-libs"],"version":"3.4.0","status":"not-affected","reason":"Only the older 3.4 build was examined for this.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"},
 {"vulnerabilities":["CVE-2026-99"],"packages":["zlib-ng-compat"],"version":"2.2.3","status":"not-affected","reason":"Nothing in this image matches this entry any more.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"}]}`
	f := newGateFixture(t, exceptions, report)
	var b strings.Builder
	passed, err := run(f.root, f.out, "x86_64", "", gateNow, &b)
	if err != nil || passed {
		t.Fatalf("passed=%v err=%v\n%s", passed, err, b.String())
	}
	for _, want := range []string{
		"CVE-2026-10 CRITICAL KNOWN EXPLOITED",
		"CVE-2026-11 (exception is for version 3.4.0)",
		"Unused exception, delete it: zlib-ng-compat CVE-2026-99",
		"FAILED: 2 open High or Critical findings",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %q in\n%s", want, b.String())
		}
	}
	summary, err := os.ReadFile(filepath.Join(f.out, "vulnerability-gate.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(summary) != b.String() {
		t.Error("vulnerability-gate.txt differs from the printed summary")
	}
}

func TestCLIExitCodesAndFlags(t *testing.T) {
	rocky := newGateFixture(t, `{"exceptions":[]}`, oneHigh)
	clean := newGateFixture(t, `{"exceptions":[{"vulnerabilities":["CVE-2026-1"],"packages":["crun"],"version":"1.31","status":"not-affected","reason":"The affected code is not built into this package.","evidence":"looked","added":"2027-01-01","expires":"2027-02-01"}]}`, oneHigh)
	upstreamExc := filepath.Join(rocky.root, "security", "vulnerability-exceptions-upstream.json")
	putFile(t, upstreamExc, `{"exceptions":[]}`)

	cases := []struct {
		name string
		args []string
		want int
		err  string
	}{
		{"open findings exit 1", []string{"-root", rocky.root, "-out", rocky.out}, 1, ""},
		{"all excused exit 0", []string{"-root", clean.root, "-out", clean.out, "-arch", "x86_64"}, 0, ""},
		{"exceptions flag selects the upstream file", []string{"-root", clean.root, "-out", clean.out, "-exceptions", upstreamExc}, 1, ""},
		{"missing report exits 2", []string{"-root", rocky.root, "-out", filepath.Join(rocky.out, "absent")}, 2, "error:"},
		{"unknown flag exits 2", []string{"-no-such-flag"}, 2, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := cli(tc.args, &stdout, &stderr, gateNow); got != tc.want {
				t.Errorf("exit code %d, want %d\nstdout:\n%s\nstderr:\n%s", got, tc.want, stdout.String(), stderr.String())
			}
			if tc.err != "" && !strings.Contains(stderr.String(), tc.err) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tc.err)
			}
		})
	}
}
