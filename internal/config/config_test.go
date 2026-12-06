package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadPrecedenceAndDuration(t *testing.T) {
	etc, vendor := t.TempDir(), t.TempDir()
	EtcDir, VendorDir = etc, vendor
	cfg := DefaultAgent()
	if p, err := Load("os-agent.json", &cfg); err != nil || p != "" {
		t.Fatalf("no files: %q %v", p, err)
	}
	os.WriteFile(filepath.Join(vendor, "os-agent.json"), []byte(`{"interval":"1m","hive_url":"https://v"}`), 0o644)
	os.WriteFile(filepath.Join(etc, "os-agent.json"), []byte(`{"interval":"5s"}`), 0o644)
	cfg = DefaultAgent()
	if p, err := Load("os-agent.json", &cfg); err != nil || p != filepath.Join(etc, "os-agent.json") || cfg.Interval.Duration != 5*time.Second {
		t.Fatalf("%q %v %+v", p, err, cfg)
	}
	if cfg.TokenFile == "" {
		t.Fatal("defaults lost")
	}
	os.WriteFile(filepath.Join(etc, "broker.json"), []byte(`{"timeout":5}`), 0o644)
	var b Broker
	if _, err := Load("broker.json", &b); err == nil {
		t.Fatal("numeric duration accepted")
	}
	os.WriteFile(filepath.Join(etc, "broker.json"), []byte(`{"timeout":"bogus"}`), 0o644)
	if _, err := Load("broker.json", &b); err == nil {
		t.Fatal("bad duration accepted")
	}
	data, _ := json.Marshal(Duration{time.Minute})
	if string(data) != `"1m0s"` {
		t.Fatal(string(data))
	}
	if DefaultBootstrap().MinFreeBytes == 0 {
		t.Fatal("bootstrap defaults")
	}
}
