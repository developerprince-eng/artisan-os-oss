package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "b.json")
	if err := WriteJSONAtomic(p, map[string]int{"x": 1}, 0o600); err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if err := ReadJSON(p, &v); err != nil || v["x"] != 1 {
		t.Fatalf("%v %v", v, err)
	}
	if err := ReadJSON(p+".missing", &v); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	os.WriteFile(p, []byte("{"), 0o600)
	if err := ReadJSON(p, &v); err == nil {
		t.Fatal("bad json")
	}
	if err := WriteJSONAtomic(p, func() {}, 0o600); err == nil {
		t.Fatal("unencodable accepted")
	}
	// A file where a directory is needed fails cleanly.
	if err := WriteFileAtomic(filepath.Join(p, "child"), nil, 0o600); err == nil {
		t.Fatal("write under a file")
	}
}
