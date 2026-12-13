package main

import (
	"strings"
	"testing"
)

func TestParseGroupID(t *testing.T) {
	if gid, err := parseGroupID("etcd:x:997:\n"); err != nil || gid != 997 {
		t.Errorf("gid %d, %v", gid, err)
	}
	for _, bad := range []string{"", "etcd:x", "etcd:x:many:"} {
		if _, err := parseGroupID(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestOperatorCommandsNeedTheirOptions(t *testing.T) {
	for want, args := range map[string][]string{
		"unknown command":        {"create"},
		"--name is required":     {createCommand},
		"--node is required":     {createCommand, "--name", "prod", "--address", "198.19.7.11"},
		"--out is required":      {addCommand, "--node", "w", "--address", "198.19.7.21"},
		"unexpected argument":    {createCommand, "prod"},
		"flag provided but not ": {addCommand, "--force"},
	} {
		if err := operatorCommand(args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", args, err, want)
		}
	}
	if err := operatorCommand([]string{createCommand, "-h"}); err != nil {
		t.Errorf("help: %v", err)
	}
}
