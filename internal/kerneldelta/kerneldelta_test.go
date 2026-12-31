package kerneldelta

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareUpstreamSBOM(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "sbom.syft.json")
	outPath := filepath.Join(dir, "sub", "sbom.scan.syft.json")

	sbom := map[string]any{
		"artifacts": []any{
			map[string]any{"id": "rpm-kcore", "name": "artisan-kernel-core", "type": "rpm", "version": "7.3.11-artisan.1"},
			map[string]any{"id": "lk-1", "name": "linux-kernel", "type": "linux-kernel", "version": "7.3.11-artisan.1.x86_64", "cpes": []any{}, "purl": "pkg:generic/linux-kernel@7.3.11-artisan.1.x86_64"},
			map[string]any{"id": "rpm-ssl", "name": "openssl-libs", "type": "rpm", "version": "3.2.2"},
			map[string]any{"id": "bin-ssl", "name": "openssl", "type": "binary", "version": "3.2.2"},
			"ignored-non-object",
			map[string]any{"id": "", "name": "no-id", "type": "rpm"},
		},
		"artifactRelationships": []any{
			map[string]any{"parent": "rpm-kcore", "child": "lk-1", "type": "ownership-by-file-overlap"},
			map[string]any{"parent": "rpm-ssl", "child": "bin-ssl", "type": "ownership-by-file-overlap"},
			map[string]any{"parent": "lk-1", "child": "mod-1", "type": "dependency-of"},
		},
	}
	raw, _ := json.Marshal(sbom)
	if err := os.WriteFile(inPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := PrepareUpstreamSBOM(inPath, outPath)
	if err != nil {
		t.Fatalf("PrepareUpstreamSBOM: %v", err)
	}
	if res.KernelRPMCount != 1 || res.LinuxKernelCount != 1 || res.RemovedRelationships != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(res.NormalizedVersions) != 1 || res.NormalizedVersions[0] != "7.3.11" {
		t.Fatalf("unexpected normalized versions: %+v", res.NormalizedVersions)
	}

	outRaw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var outDoc map[string]any
	if err := json.Unmarshal(outRaw, &outDoc); err != nil {
		t.Fatal(err)
	}
	rels := outDoc["artifactRelationships"].([]any)
	if len(rels) != 2 {
		t.Fatalf("expected 2 kept relationships (Rocky userspace + dependency-of), got %d", len(rels))
	}
	if !strings.Contains(string(outRaw), "cpe:2.3:o:linux:linux_kernel:7.3.11:*:*:*:*:*:*:*") {
		t.Fatalf("expected normalized linux_kernel CPE in output")
	}
}

func TestPrepareUpstreamSBOMErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := PrepareUpstreamSBOM(filepath.Join(dir, "missing.json"), filepath.Join(dir, "out.json")); err == nil {
		t.Fatal("expected error for missing input")
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{"invalid json", "{", "parse syft sbom"},
		{"no artifacts", `{}`, "missing artifacts"},
		{"bad kernel version", `{"artifacts":[{"id":"k","name":"artisan-kernel-core","type":"rpm"},{"id":"l","name":"linux-kernel","type":"linux-kernel","version":"badver"}]}`, "does not start with X.Y.Z"},
		{"no kernel rpm", `{"artifacts":[{"id":"l","name":"linux-kernel","type":"linux-kernel","version":"7.3.11"}]}`, "no artisan-kernel-core"},
		{"no linux kernel", `{"artifacts":[{"id":"k","name":"artisan-kernel-core","type":"rpm"}]}`, "no linux-kernel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, tc.name+".json")
			if err := os.WriteFile(p, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := PrepareUpstreamSBOM(p, filepath.Join(dir, tc.name+".out.json"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestCompareReportsAndFormat(t *testing.T) {
	dir := t.TempDir()
	rockyPath := filepath.Join(dir, "rocky.json")
	upPath := filepath.Join(dir, "upstream.json")

	rocky := `{"matches":[
		{"vulnerability":{"id":"CVE-1","severity":"Critical","fix":{"state":"not-fixed"}},"artifact":{"name":"common-pkg","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-2","severity":"High","fix":{"state":"fixed","versions":["6.12.1"]}},"artifact":{"name":"kernel-core","version":"6.12.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-3","severity":"Medium","fix":{"state":"not-fixed"}},"artifact":{"name":"foo","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-4","severity":"Low","fix":{"state":"not-fixed"}},"artifact":{"name":"bar","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-5","severity":"Negligible","fix":{"state":"not-fixed"}},"artifact":{"name":"baz","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-6","severity":"Unknown","fix":{"state":"unknown"}},"artifact":{"name":"qux","version":"1.0","type":"rpm"}}
	]}`
	upstream := `{"matches":[
		{"vulnerability":{"id":"CVE-1","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"common-pkg","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-1","severity":"Critical","fix":{"state":"not-fixed"}},"artifact":{"name":"common-pkg","version":"1.0","type":"rpm"}},
		{"vulnerability":{"id":"CVE-7","severity":"High","fix":{"state":"not-fixed"}},"artifact":{"name":"linux-kernel","version":"7.3.11","type":"linux-kernel"}},
		{"vulnerability":{"id":"CVE-8","severity":"High","fix":{"state":"fixed","versions":["2.0"]}},"artifact":{"name":"zstd","version":"1.5.5","type":"rpm"}},
		{"vulnerability":{"id":"CVE-8","severity":"High","fix":{"state":"fixed","versions":["2.0"]}},"artifact":{"name":"zstd","version":"1.5.5","type":"go-module"}}
	]}`

	_ = os.WriteFile(rockyPath, []byte(rocky), 0o644)
	_ = os.WriteFile(upPath, []byte(upstream), 0o644)

	rep, err := CompareReports(rockyPath, upPath)
	if err != nil {
		t.Fatalf("CompareReports: %v", err)
	}
	if rep.RockyTotals.Total != 6 || rep.RockyKernelMatches != 1 || rep.UpstreamKernelMatches != 1 {
		t.Fatalf("unexpected totals: %+v", rep)
	}
	if len(rep.AddedHighCrit) != 3 || len(rep.RemovedHighCrit) != 1 || len(rep.CommonHighCrit) != 1 {
		t.Fatalf("unexpected delta counts: added=%d removed=%d common=%d", len(rep.AddedHighCrit), len(rep.RemovedHighCrit), len(rep.CommonHighCrit))
	}
	if !rep.AddedHighCrit[0].IsKernel || rep.AddedHighCrit[0].ID != "CVE-7" {
		t.Fatalf("expected kernel finding sorted first within High: %+v", rep.AddedHighCrit)
	}

	txt := FormatDeltaText(rep)
	for _, want := range []string{"Rocky totals:", "Upstream totals:", "CVE-7", "[kernel]", "CVE-2", "fixed:6.12.1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("FormatDeltaText missing %q:\n%s", want, txt)
		}
	}

	// Empty added/removed formatting
	emptyTxt := FormatDeltaText(DeltaReport{})
	if !strings.Contains(emptyTxt, "(none)") {
		t.Errorf("expected (none) in empty FormatDeltaText")
	}

	// Error cases
	if _, err := CompareReports(filepath.Join(dir, "nope.json"), upPath); err == nil {
		t.Fatal("expected error for missing rocky report")
	}
	badPath := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(badPath, []byte("{"), 0o644)
	if _, err := CompareReports(rockyPath, badPath); err == nil {
		t.Fatal("expected error for invalid upstream json")
	}
}
