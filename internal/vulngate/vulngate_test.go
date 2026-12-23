package vulngate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

func finding() Finding {
	return Finding{ID: "CVE-2026-1", Severity: "High", Package: "krb5-libs", Version: "1:1.21-1", Type: "rpm", Source: "krb5", FixState: "not-fixed"}
}

func exception(change func(*Exception)) *Exception {
	e := &Exception{
		Vulnerabilities: []string{"CVE-2026-1"}, Packages: []string{"krb5-libs"}, Status: NotAffected,
		Reason: "The flaw is in the server, which is not installed.", Evidence: "rpm -q krb5-server",
		Added: "2027-01-01", Expires: "2027-02-01", Version: "1.21-1",
	}
	if change != nil {
		change(e)
	}
	return e
}

func TestEvaluate(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "etcd.env"), []byte("GATEWAY=false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gomod := func(f *Finding) {
		f.ID, f.Aliases, f.Package, f.Version = "GO-2026-9", []string{"CVE-2026-1"}, "golang.org/x/net", "v0.1.0"
		f.Type, f.Paths, f.FixState = "go-module", []string{"/usr/bin/skopeo"}, "fixed"
	}
	goExc := func(path string) func(*Exception) {
		return func(e *Exception) {
			e.Packages, e.Version = []string{"golang.org/x/net"}, "v0.1.0"
			if path != "" {
				e.Paths = []string{path}
			}
		}
	}
	accepted := func(e *Exception) { e.Status, e.ApprovedBy, e.Version = AcceptedRisk, "owner", "" }
	for name, tc := range map[string]struct {
		finding   func(*Finding)
		exception func(*Exception)
		passes    bool
	}{
		"same version":                    {nil, nil, true},
		"another version":                 {nil, func(e *Exception) { e.Version = "1.20-1" }, false},
		"another package":                 {nil, func(e *Exception) { e.Packages = []string{"krb5"} }, false},
		"another ID":                      {nil, func(e *Exception) { e.Vulnerabilities = []string{"CVE-2026-10"} }, false},
		"last day":                        {nil, func(e *Exception) { e.Expires = "2027-01-10" }, true},
		"expired":                         {nil, func(e *Exception) { e.Expires = "2027-01-09" }, false},
		"module absent":                   {nil, func(e *Exception) { e.Version, e.AbsentModules = "", []string{"sctp"} }, true},
		"module present":                  {nil, func(e *Exception) { e.Version, e.AbsentModules = "", []string{"nvmet-rdma"} }, false},
		"module built in":                 {nil, func(e *Exception) { e.Version, e.AbsentModules = "", []string{"ipv6"} }, false},
		"other architecture":              {nil, func(e *Exception) { e.Version, e.OnlyOnArch = "", "aarch64" }, true},
		"this architecture":               {nil, func(e *Exception) { e.Version, e.OnlyOnArch = "", "x86_64" }, false},
		"setting there":                   {nil, func(e *Exception) { e.Requires = []Requirement{{"etcd.env", "GATEWAY=false"}} }, true},
		"setting gone":                    {nil, func(e *Exception) { e.Requires = []Requirement{{"etcd.env", "GATEWAY=off"}} }, false},
		"setting's file gone":             {nil, func(e *Exception) { e.Requires = []Requirement{{"none", "x"}} }, false},
		"Go module by alias":              {gomod, goExc("/usr/bin/skopeo"), true},
		"Go module in another binary":     {gomod, goExc("/usr/bin/podman"), false},
		"Go module, binary not named":     {gomod, goExc(""), false},
		"accepted":                        {nil, accepted, true},
		"accepted, and now fixed":         {func(f *Finding) { f.FixState = "fixed" }, accepted, false},
		"accepted, but exploited":         {func(f *Finding) { f.KnownExploited = true }, accepted, false},
		"not affected, though exploited":  {func(f *Finding) { f.KnownExploited = true }, nil, true},
		"accepted, expired":               {nil, func(e *Exception) { accepted(e); e.Expires = "2027-01-09" }, false},
		"accepted Go module, RPM not yet": {gomod, func(e *Exception) { goExc("/usr/bin/skopeo")(e); accepted(e) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := finding()
			if tc.finding != nil {
				tc.finding(&f)
			}
			e := exception(tc.exception)
			if err := e.check(); err != nil {
				t.Fatal(err)
			}
			img := Image{Arch: "x86_64", Modules: map[string]bool{"nvmet_rdma": true, "ipv6": true}, Root: root, Now: now}
			res := Evaluate(Report{Findings: []Finding{f}}, []*Exception{e}, img)
			if res.Passed() != tc.passes {
				t.Fatalf("passed = %v, want %v (open: %+v)", res.Passed(), tc.passes, res.Open)
			}
		})
	}
	if res := Evaluate(Report{Findings: []Finding{finding()}}, nil, Image{Now: now}); res.Passed() {
		t.Fatal("a finding without an exception passed")
	}
	if res := Evaluate(Report{}, []*Exception{exception(nil)}, Image{Now: now}); len(res.Unused) != 1 {
		t.Fatal("an unused exception was not reported")
	}
}

func TestExceptionsAreRefused(t *testing.T) {
	for name, change := range map[string]func(*Exception){
		"no ID":                 func(e *Exception) { e.Vulnerabilities = nil },
		"wildcard":              func(e *Exception) { e.Vulnerabilities = []string{"CVE-2026-*"} },
		"no package":            func(e *Exception) { e.Packages = nil },
		"no reason":             func(e *Exception) { e.Reason = "ok" },
		"no evidence":           func(e *Exception) { e.Evidence = "" },
		"no expiry":             func(e *Exception) { e.Expires = "" },
		"lasts too long":        func(e *Exception) { e.Expires = "2028-01-01" },
		"expires before added":  func(e *Exception) { e.Expires = "2026-12-01" },
		"nothing to check":      func(e *Exception) { e.Version = "" },
		"unknown status":        func(e *Exception) { e.Status = "ignored" },
		"risk without approval": func(e *Exception) { e.Status = AcceptedRisk },
		"risk for too long":     func(e *Exception) { e.Status, e.ApprovedBy, e.Expires = AcceptedRisk, "owner", "2027-06-01" },
	} {
		if err := exception(change).check(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParseExceptions([]byte(`{"exceptions":[{"absent_module":["x"]}]}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("a misspelled field was accepted: %v", err)
	}
}

func TestParseReport(t *testing.T) {
	r, err := ParseReport([]byte(`{"distro":{"name":"rockylinux","version":"10.3"},"matches":[
	 {"vulnerability":{"id":"CVE-1","severity":"Medium","fix":{"state":"fixed"}},"artifact":{"name":"a","type":"rpm"}},
	 {"vulnerability":{"id":"GO-1","severity":"Critical","fix":{"state":"fixed","versions":["1.1"]},"knownExploited":[{"cve":"CVE-2"}]},
	  "relatedVulnerabilities":[{"id":"CVE-2"}],
	  "artifact":{"name":"m","version":"v1","type":"go-module","locations":[{"path":"/usr/bin/x"}]}},
	 {"vulnerability":{"id":"CVE-3","severity":"High","fix":{"state":"not-fixed"}},
	  "artifact":{"name":"kernel-core","version":"6","type":"rpm","upstreams":[{"name":"kernel"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if r.Total != 3 || len(r.Findings) != 2 {
		t.Fatalf("got %+v", r)
	}
	if f := r.Findings[0]; f.Source != "/usr/bin/x" || !f.KnownExploited || f.Aliases[0] != "CVE-2" {
		t.Errorf("Go finding: %+v", f)
	}
	if f := r.Findings[1]; f.Source != "kernel" || f.FixState != "not-fixed" {
		t.Errorf("RPM finding: %+v", f)
	}
	for _, empty := range []string{`{}`, `{"distro":{"name":"rockylinux"},"matches":[]}`, `x`} {
		if _, err := ParseReport([]byte(empty)); err == nil {
			t.Errorf("%s: an empty scan passed", empty)
		}
	}
}

func TestParseModules(t *testing.T) {
	m, err := ParseModules([]byte("kernel/net/ipv6/ipv6.ko\n./kernel/drivers/nvme/target/nvmet-rdma.ko.xz\n"))
	if err != nil || !m["ipv6"] || !m["nvmet_rdma"] || len(m) != 2 {
		t.Fatalf("%v %v", m, err)
	}
	if _, err := ParseModules(nil); err == nil {
		t.Fatal("an empty list was accepted")
	}
}

// The file in the repository parses, whatever its expiry dates: those count
// when a release is scanned, not when the tests run.
func TestRepositoryExceptions(t *testing.T) {
	data, err := os.ReadFile("../../security/vulnerability-exceptions.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseExceptions(data); err != nil {
		t.Fatal(err)
	}
}
