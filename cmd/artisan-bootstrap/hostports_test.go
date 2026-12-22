package main

import (
	"slices"
	"testing"
)

func TestHiveEtcdArgs(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if _, err := hiveEtcdArgs(get); err == nil {
		t.Error("accepted an environment without endpoints")
	}
	env["PODRAFT_ETCD_ENDPOINTS"] = "http://127.0.0.1:2379"
	common := []string{"--dial-timeout=10s", "--command-timeout=30s", "--write-out=json", "--endpoints=http://127.0.0.1:2379"}
	if got, err := hiveEtcdArgs(get); err != nil || !slices.Equal(got, common) {
		t.Errorf("without TLS: %q %v", got, err)
	}
	env["PODRAFT_ETCD_CACERT"], env["PODRAFT_ETCD_CERT"], env["PODRAFT_ETCD_KEY"] = "/ca", "/crt", "/key"
	if got, err := hiveEtcdArgs(get); err != nil || !slices.Equal(got, append(common, "--cacert=/ca", "--cert=/crt", "--key=/key")) {
		t.Errorf("with TLS: %q %v", got, err)
	}
}
