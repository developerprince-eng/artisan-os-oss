package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	var out, errBuf bytes.Buffer

	if code := run(nil, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 with no args, got %d", code)
	}
	if code := run([]string{"bogus"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 with bogus cmd, got %d", code)
	}
	if code := run([]string{"prepare-sbom", "-bad"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 with bad flag, got %d", code)
	}
	if code := run([]string{"prepare-sbom"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 with missing flags, got %d", code)
	}
	if code := run([]string{"prepare-sbom", "-in", filepath.Join(dir, "none"), "-out", filepath.Join(dir, "o")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected 1 on prepare error, got %d", code)
	}

	inSBOM := filepath.Join(dir, "in.syft.json")
	outSBOM := filepath.Join(dir, "out.syft.json")
	_ = os.WriteFile(inSBOM, []byte(`{"artifacts":[{"id":"k","name":"artisan-kernel-core","type":"rpm"},{"id":"l","name":"linux-kernel","type":"linux-kernel","version":"7.3.11-artisan.1.x86_64"}],"artifactRelationships":[{"parent":"k","child":"l","type":"ownership-by-file-overlap"}]}`), 0o644)
	out.Reset()
	if code := run([]string{"prepare-sbom", "-in", inSBOM, "-out", outSBOM}, &out, &errBuf); code != 0 {
		t.Fatalf("prepare-sbom failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "removed 1") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}

	if code := run([]string{"delta", "-bad"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 on bad delta flag, got %d", code)
	}
	if code := run([]string{"delta"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected 2 on missing delta flags, got %d", code)
	}
	if code := run([]string{"delta", "-rocky", filepath.Join(dir, "none"), "-upstream", filepath.Join(dir, "none")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected 1 on delta read error, got %d", code)
	}

	rFile := filepath.Join(dir, "r.json")
	uFile := filepath.Join(dir, "u.json")
	_ = os.WriteFile(rFile, []byte(`{"matches":[]}`), 0o644)
	_ = os.WriteFile(uFile, []byte(`{"matches":[]}`), 0o644)
	outJSON := filepath.Join(dir, "delta.json")
	outTxt := filepath.Join(dir, "delta.txt")
	out.Reset()
	if code := run([]string{"delta", "-rocky", rFile, "-upstream", uFile, "-out-json", outJSON, "-out-txt", outTxt}, &out, &errBuf); code != 0 {
		t.Fatalf("delta failed (%d): %s", code, errBuf.String())
	}
	if _, err := os.Stat(outJSON); err != nil {
		t.Fatalf("missing delta.json: %v", err)
	}
	if _, err := os.Stat(outTxt); err != nil {
		t.Fatalf("missing delta.txt: %v", err)
	}
	if code := run([]string{"delta", "-rocky", rFile, "-upstream", uFile, "-out-txt", filepath.Join(dir, "no-dir", "x")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected 1 on unwritable out-txt, got %d", code)
	}
	if code := run([]string{"delta", "-rocky", rFile, "-upstream", uFile, "-out-json", filepath.Join(dir, "no-dir", "x")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected 1 on unwritable out-json, got %d", code)
	}
}
