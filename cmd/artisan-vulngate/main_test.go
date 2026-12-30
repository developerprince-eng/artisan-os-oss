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
