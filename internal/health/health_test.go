package health

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"artisan-os/internal/hostinfo"
)

type unitRunner map[string]string

func (u unitRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	state := u[args[len(args)-1]]
	if state != "active" {
		return []byte(state + "\n"), errors.New("exit 3")
	}
	return []byte("active\n"), nil
}

func TestChecks(t *testing.T) {
	c := Checker{
		Config: Config{SELinux: true, Units: []string{"podraft-daemon.service", "etcd.service", "bad unit"}, Paths: []string{"/ok", "/missing"}},
		Info:   hostinfo.Reader{Root: t.TempDir()},
		Runner: unitRunner{"podraft-daemon.service": "active", "etcd.service": "failed"},
		Stat: func(p string) (os.FileInfo, error) {
			if p == "/ok" {
				return nil, nil
			}
			return nil, os.ErrNotExist
		},
	}
	got := map[string]bool{}
	for _, h := range c.Run(context.Background()) {
		got[h.Name] = h.Passed
	}
	want := map[string]bool{
		"selinux-enforcing": false, "unit:podraft-daemon.service": true, "unit:etcd.service": false,
		"unit:bad unit": false, "path:/ok": true, "path:/missing": false,
	}
	for k, v := range want {
		if p, ok := got[k]; !ok || p != v {
			t.Errorf("%s = %v (present %v), want %v", k, p, ok, v)
		}
	}
}

func TestRequireAddsMissingUnits(t *testing.T) {
	c := Config{Units: []string{"podraft-daemon.service", "nginx.service"}}
	c.Require("etcd.service", "nginx.service")
	if got := strings.Join(c.Units, " "); got != "podraft-daemon.service nginx.service etcd.service" {
		t.Fatalf("units = %s", got)
	}
}
