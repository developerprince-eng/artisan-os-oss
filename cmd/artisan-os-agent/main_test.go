package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHiveURLs(t *testing.T) {
	dir := t.TempDir()
	const enrolled = "https://198.19.7.11:7480"
	check := func(want ...string) {
		t.Helper()
		if got := hiveURLs(dir, enrolled); !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	list := func(data string) {
		if err := os.WriteFile(filepath.Join(dir, "control-plane.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check(enrolled)
	list("{")
	check(enrolled)
	list(`{"hive_urls": ["https://198.19.7.12:7480", "https://198.19.7.13:7480"]}`)
	check("https://198.19.7.12:7480", "https://198.19.7.13:7480")
}
